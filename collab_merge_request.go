package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidRequestID    = errors.New("invalid merge request id")
	ErrInvalidDocumentID   = errors.New("invalid document id")
	ErrInvalidBranchID     = errors.New("invalid branch id")
	ErrInvalidApprover     = errors.New("invalid approver")
	ErrInvalidRange        = errors.New("invalid line range")
	ErrDocumentExists      = errors.New("document already registered")
	ErrDocumentNotFound    = errors.New("document not found")
	ErrBranchExists        = errors.New("branch already registered")
	ErrBranchNotFound      = errors.New("branch not found")
	ErrRequestExists       = errors.New("merge request already exists")
	ErrRequestNotFound     = errors.New("merge request not found")
	ErrRequestState        = errors.New("merge request state conflict")
	ErrConflictNotFound    = errors.New("merge conflict not found")
	ErrConflictResolved    = errors.New("merge conflict already resolved")
	ErrConflictsUnresolved = errors.New("merge conflicts are not resolved yet")
	ErrRequestInvalidated  = errors.New("merge request invalidated by target advance")
	ErrOpenRequestLimit    = errors.New("open merge request limit reached")
	ErrTooManyConflicts    = errors.New("conflict count limit exceeded")
	ErrBadSnapshot         = errors.New("malformed merge snapshot")
)

// Merge request states.
const (
	RequestStateOpen             = "open"
	RequestStateConflictsPending = "conflicts_pending"
	RequestStateReadyToMerge     = "ready_to_merge"
	RequestStateMerged           = "merged"
	RequestStateClosed           = "closed"
	RequestStateInvalidated      = "invalidated"
)

// MergeConfig carries the hard limits of the merge queue.
type MergeConfig struct {
	MaxOpenRequestsPerDocument int
	MaxConflictsPerRequest     int
}

// LineRange is one inclusive line interval touched by a change.
type LineRange struct {
	Start int
	End   int
}

// Document is one target document under merge requests.
type Document struct {
	DocumentID    string
	TargetVersion int
	ChangeCount   int
}

// Branch is one source branch of a document.
type Branch struct {
	DocumentID  string
	BranchID    string
	BaseVersion int
	ChangeCount int
}

// Conflict is one overlapping line interval inside a merge request.
type Conflict struct {
	ConflictID    string
	Start         int
	End           int
	TargetVersion int
	Resolved      bool
}

// MergeRequest is one attempt to merge a branch into a locked target version.
type MergeRequest struct {
	RequestID           string
	DocumentID          string
	BranchID            string
	State               string
	LockedTargetVersion int
	MergeBase           int
	Conflicts           []Conflict
	ApprovedBy          string
	MergedVersion       int
	Reason              string
	CreatedAt           time.Time
}

// MergeResult is the outcome of one merged request.
type MergeResult struct {
	RequestID         string
	DocumentID        string
	PreviousVersion   int
	MergedVersion     int
	ConflictsResolved int
}

type branchKey struct {
	documentID string
	branchID   string
}

// CollabMergeRequest owns merge requests for document branches.
type CollabMergeRequest struct {
	mu            sync.Mutex
	cfg           MergeConfig
	now           time.Time
	docs          map[string]*Document
	docsMeta      map[string]map[int][]LineRange
	branches      map[branchKey]*Branch
	branchChanges map[branchKey][]LineRange
	requests      map[string]*MergeRequest
}

// NewCollabMergeRequest builds an empty merge queue.
func NewCollabMergeRequest(cfg MergeConfig) *CollabMergeRequest {
	return &CollabMergeRequest{
		cfg:           cfg,
		now:           time.Now(),
		docs:          make(map[string]*Document),
		docsMeta:      make(map[string]map[int][]LineRange),
		branches:      make(map[branchKey]*Branch),
		branchChanges: make(map[branchKey][]LineRange),
		requests:      make(map[string]*MergeRequest),
	}
}

// Config returns the limits the merge queue was built with.
func (c *CollabMergeRequest) Config() MergeConfig {
	return c.cfg
}

// SetNow moves the merge queue clock.
func (c *CollabMergeRequest) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

// RegisterDocument adds one target document.
func (c *CollabMergeRequest) RegisterDocument(documentID string) (Document, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if isBlank(documentID) {
		return Document{}, ErrInvalidDocumentID
	}
	if _, ok := c.docs[documentID]; ok {
		return Document{}, ErrDocumentExists
	}

	doc := &Document{DocumentID: documentID, TargetVersion: 1}
	c.docs[documentID] = doc
	c.docsMeta[documentID] = make(map[int][]LineRange)
	return *doc, nil
}

// RegisterBranch adds one source branch based at the current target version.
func (c *CollabMergeRequest) RegisterBranch(documentID, branchID string) (Branch, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if isBlank(documentID) {
		return Branch{}, ErrInvalidDocumentID
	}
	if isBlank(branchID) {
		return Branch{}, ErrInvalidBranchID
	}
	doc, ok := c.docs[documentID]
	if !ok {
		return Branch{}, ErrDocumentNotFound
	}

	key := branchKey{documentID: documentID, branchID: branchID}
	if _, ok := c.branches[key]; ok {
		return Branch{}, ErrBranchExists
	}

	branch := &Branch{
		DocumentID:  documentID,
		BranchID:    branchID,
		BaseVersion: doc.TargetVersion,
	}
	c.branches[key] = branch
	c.branchChanges[key] = nil
	return *branch, nil
}

// RecordBranchChange appends one changed line range to a branch.
func (c *CollabMergeRequest) RecordBranchChange(documentID, branchID string, changed LineRange) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if isBlank(documentID) {
		return ErrInvalidDocumentID
	}
	if isBlank(branchID) {
		return ErrInvalidBranchID
	}
	if !validRange(changed) {
		return ErrInvalidRange
	}
	if _, ok := c.docs[documentID]; !ok {
		return ErrDocumentNotFound
	}
	key := branchKey{documentID: documentID, branchID: branchID}
	branch, ok := c.branches[key]
	if !ok {
		return ErrBranchNotFound
	}

	c.branchChanges[key] = append(c.branchChanges[key], changed)
	branch.ChangeCount++
	return nil
}

// AdvanceTarget commits new content to the target document.
func (c *CollabMergeRequest) AdvanceTarget(documentID string, changed []LineRange) (Document, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if isBlank(documentID) {
		return Document{}, ErrInvalidDocumentID
	}
	for _, r := range changed {
		if !validRange(r) {
			return Document{}, ErrInvalidRange
		}
	}
	doc, ok := c.docs[documentID]
	if !ok {
		return Document{}, ErrDocumentNotFound
	}

	ranges := cloneRanges(changed)
	doc.TargetVersion++
	doc.ChangeCount += len(ranges)
	c.docsMeta[documentID][doc.TargetVersion] = ranges
	return *doc, nil
}

// OpenRequest opens a merge request locked to the current target version.
func (c *CollabMergeRequest) OpenRequest(requestID, documentID, branchID string) (MergeRequest, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if isBlank(requestID) {
		return MergeRequest{}, ErrInvalidRequestID
	}
	if isBlank(documentID) {
		return MergeRequest{}, ErrInvalidDocumentID
	}
	if isBlank(branchID) {
		return MergeRequest{}, ErrInvalidBranchID
	}
	doc, ok := c.docs[documentID]
	if !ok {
		return MergeRequest{}, ErrDocumentNotFound
	}
	key := branchKey{documentID: documentID, branchID: branchID}
	branch, ok := c.branches[key]
	if !ok {
		return MergeRequest{}, ErrBranchNotFound
	}

	for _, req := range c.requests {
		if req.DocumentID == documentID && req.BranchID == branchID && !isTerminal(req.State) {
			return cloneRequest(req), nil
		}
	}
	if _, ok := c.requests[requestID]; ok {
		return MergeRequest{}, ErrRequestExists
	}
	if c.cfg.MaxOpenRequestsPerDocument > 0 && c.openRequestCount(documentID) >= c.cfg.MaxOpenRequestsPerDocument {
		return MergeRequest{}, ErrOpenRequestLimit
	}

	conflicts := c.conflictsBetween(documentID, branchID, branch.BaseVersion, doc.TargetVersion)
	if c.cfg.MaxConflictsPerRequest > 0 && len(conflicts) > c.cfg.MaxConflictsPerRequest {
		return MergeRequest{}, ErrTooManyConflicts
	}

	state := RequestStateOpen
	if len(conflicts) > 0 {
		state = RequestStateConflictsPending
	}
	req := &MergeRequest{
		RequestID:           requestID,
		DocumentID:          documentID,
		BranchID:            branchID,
		State:               state,
		LockedTargetVersion: doc.TargetVersion,
		MergeBase:           branch.BaseVersion,
		Conflicts:           conflicts,
		CreatedAt:           c.now,
	}
	c.requests[requestID] = req
	return cloneRequest(req), nil
}

// ResolveConflict marks one conflict interval as resolved.
func (c *CollabMergeRequest) ResolveConflict(requestID, conflictID string) (MergeRequest, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	req, ok := c.requests[requestID]
	if !ok {
		return MergeRequest{}, ErrRequestNotFound
	}
	if req.State == RequestStateOpen {
		for _, conflict := range req.Conflicts {
			if conflict.ConflictID == conflictID && conflict.Resolved {
				return MergeRequest{}, ErrConflictResolved
			}
		}
		return MergeRequest{}, ErrRequestState
	}
	if req.State != RequestStateConflictsPending {
		return MergeRequest{}, ErrRequestState
	}

	index := -1
	for i := range req.Conflicts {
		if req.Conflicts[i].ConflictID == conflictID {
			index = i
			break
		}
	}
	if index < 0 {
		return MergeRequest{}, ErrConflictNotFound
	}
	if req.Conflicts[index].Resolved {
		return MergeRequest{}, ErrConflictResolved
	}

	req.Conflicts[index].Resolved = true
	allResolved := true
	for _, conflict := range req.Conflicts {
		if !conflict.Resolved {
			allResolved = false
			break
		}
	}
	if allResolved {
		req.State = RequestStateOpen
	}
	return cloneRequest(req), nil
}

// ApproveMerge records approval for one merge request.
func (c *CollabMergeRequest) ApproveMerge(requestID, approver string) (MergeRequest, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	req, ok := c.requests[requestID]
	if !ok {
		return MergeRequest{}, ErrRequestNotFound
	}
	if req.State != RequestStateOpen && req.State != RequestStateConflictsPending {
		return MergeRequest{}, ErrRequestState
	}
	for _, conflict := range req.Conflicts {
		if !conflict.Resolved {
			return MergeRequest{}, ErrConflictsUnresolved
		}
	}
	if isBlank(approver) {
		return MergeRequest{}, ErrInvalidApprover
	}

	req.ApprovedBy = approver
	req.State = RequestStateReadyToMerge
	return cloneRequest(req), nil
}

// Merge writes the branch content into the target document.
func (c *CollabMergeRequest) Merge(requestID string) (MergeResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	req, ok := c.requests[requestID]
	if !ok {
		return MergeResult{}, ErrRequestNotFound
	}
	if req.State != RequestStateReadyToMerge {
		return MergeResult{}, ErrRequestState
	}
	doc, ok := c.docs[req.DocumentID]
	if !ok {
		return MergeResult{}, ErrDocumentNotFound
	}
	key := branchKey{documentID: req.DocumentID, branchID: req.BranchID}
	branch, ok := c.branches[key]
	if !ok {
		return MergeResult{}, ErrBranchNotFound
	}

	if doc.TargetVersion != req.LockedTargetVersion {
		req.State = RequestStateInvalidated
		return MergeResult{}, ErrRequestInvalidated
	}

	previousVersion := doc.TargetVersion
	mergedVersion := previousVersion + 1
	changes := cloneRanges(c.branchChanges[key])

	doc.TargetVersion = mergedVersion
	doc.ChangeCount += len(changes)
	c.docsMeta[doc.DocumentID][mergedVersion] = changes
	branch.BaseVersion = mergedVersion
	branch.ChangeCount = 0
	delete(c.branchChanges, key)

	req.State = RequestStateMerged
	req.MergedVersion = mergedVersion

	resolved := 0
	for _, conflict := range req.Conflicts {
		if conflict.Resolved {
			resolved++
		}
	}
	return MergeResult{
		RequestID:         req.RequestID,
		DocumentID:        req.DocumentID,
		PreviousVersion:   previousVersion,
		MergedVersion:     mergedVersion,
		ConflictsResolved: resolved,
	}, nil
}

// Close closes one merge request without merging it.
func (c *CollabMergeRequest) Close(requestID, reason string) (MergeRequest, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	req, ok := c.requests[requestID]
	if !ok {
		return MergeRequest{}, ErrRequestNotFound
	}
	if isTerminal(req.State) {
		return MergeRequest{}, ErrRequestState
	}

	req.State = RequestStateClosed
	req.Reason = reason
	return cloneRequest(req), nil
}

// GetRequest returns one merge request record.
func (c *CollabMergeRequest) GetRequest(requestID string) (MergeRequest, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	req, ok := c.requests[requestID]
	if !ok {
		return MergeRequest{}, false
	}
	return cloneRequest(req), true
}

// ListConflicts lists the conflicts of one merge request.
func (c *CollabMergeRequest) ListConflicts(requestID string) []Conflict {
	c.mu.Lock()
	defer c.mu.Unlock()

	req, ok := c.requests[requestID]
	if !ok {
		return nil
	}
	return append([]Conflict(nil), req.Conflicts...)
}

// ListOpenRequests lists the non terminal requests of one branch.
func (c *CollabMergeRequest) ListOpenRequests(documentID, branchID string) []MergeRequest {
	c.mu.Lock()
	defer c.mu.Unlock()

	result := make([]MergeRequest, 0)
	for _, req := range c.requests {
		if req.DocumentID == documentID && req.BranchID == branchID && !isTerminal(req.State) {
			result = append(result, cloneRequest(req))
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].CreatedAt.Equal(result[j].CreatedAt) {
			return result[i].RequestID < result[j].RequestID
		}
		return result[i].CreatedAt.Before(result[j].CreatedAt)
	})
	return result
}

// DocumentState returns one document record.
func (c *CollabMergeRequest) DocumentState(documentID string) (Document, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	doc, ok := c.docs[documentID]
	if !ok {
		return Document{}, false
	}
	return *doc, true
}

// BranchState returns one branch record.
func (c *CollabMergeRequest) BranchState(documentID, branchID string) (Branch, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	branch, ok := c.branches[branchKey{documentID: documentID, branchID: branchID}]
	if !ok {
		return Branch{}, false
	}
	return *branch, true
}

func (c *CollabMergeRequest) conflictsBetween(documentID, branchID string, baseVersion, targetVersion int) []Conflict {
	changes := c.branchChanges[branchKey{documentID: documentID, branchID: branchID}]
	conflicts := make([]Conflict, 0)
	for version := baseVersion + 1; version <= targetVersion; version++ {
		for _, targetRange := range c.docsMeta[documentID][version] {
			for _, branchRange := range changes {
				if targetRange.Start > branchRange.End || branchRange.Start > targetRange.End {
					continue
				}
				start := targetRange.Start
				if branchRange.Start > start {
					start = branchRange.Start
				}
				end := targetRange.End
				if branchRange.End < end {
					end = branchRange.End
				}
				conflicts = append(conflicts, Conflict{
					Start:         start,
					End:           end,
					TargetVersion: version,
				})
			}
		}
	}

	sort.Slice(conflicts, func(i, j int) bool {
		if conflicts[i].Start != conflicts[j].Start {
			return conflicts[i].Start < conflicts[j].Start
		}
		if conflicts[i].End != conflicts[j].End {
			return conflicts[i].End < conflicts[j].End
		}
		return conflicts[i].TargetVersion < conflicts[j].TargetVersion
	})
	for i := range conflicts {
		conflicts[i].ConflictID = "conflict-" + fmt.Sprint(i+1)
	}
	return conflicts
}

func (c *CollabMergeRequest) openRequestCount(documentID string) int {
	count := 0
	for _, req := range c.requests {
		if req.DocumentID == documentID && !isTerminal(req.State) {
			count++
		}
	}
	return count
}

func isTerminal(state string) bool {
	switch state {
	case RequestStateMerged, RequestStateClosed, RequestStateInvalidated:
		return true
	default:
		return false
	}
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validRange(r LineRange) bool {
	return r.Start >= 1 && r.End >= r.Start
}

func cloneRanges(ranges []LineRange) []LineRange {
	if ranges == nil {
		return nil
	}
	return append([]LineRange(nil), ranges...)
}

func cloneRequest(req *MergeRequest) MergeRequest {
	copy := *req
	copy.Conflicts = append([]Conflict(nil), req.Conflicts...)
	return copy
}

const snapshotFormatVersion = 1

type snapshotPayload struct {
	Version   int                `json:"version"`
	Now       time.Time          `json:"now"`
	Documents []snapshotDocument `json:"documents"`
	Branches  []snapshotBranch   `json:"branches"`
	Requests  []MergeRequest     `json:"requests"`
}

type snapshotDocument struct {
	DocumentID    string                 `json:"document_id"`
	TargetVersion int                    `json:"target_version"`
	ChangeCount   int                    `json:"change_count"`
	TargetChanges []snapshotTargetChange `json:"target_changes"`
}

type snapshotTargetChange struct {
	Version int         `json:"version"`
	Ranges  []LineRange `json:"ranges"`
}

type snapshotBranch struct {
	DocumentID  string      `json:"document_id"`
	BranchID    string      `json:"branch_id"`
	BaseVersion int         `json:"base_version"`
	ChangeCount int         `json:"change_count"`
	Changes     []LineRange `json:"changes"`
}

// Snapshot serialises the merge queue for recovery.
func (c *CollabMergeRequest) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	payload := snapshotPayload{
		Version:   snapshotFormatVersion,
		Now:       c.now,
		Documents: make([]snapshotDocument, 0, len(c.docs)),
		Branches:  make([]snapshotBranch, 0, len(c.branches)),
		Requests:  make([]MergeRequest, 0, len(c.requests)),
	}

	for _, doc := range c.docs {
		versions := make([]snapshotTargetChange, 0, len(c.docsMeta[doc.DocumentID]))
		for version, ranges := range c.docsMeta[doc.DocumentID] {
			versions = append(versions, snapshotTargetChange{
				Version: version,
				Ranges:  cloneRanges(ranges),
			})
		}
		sort.Slice(versions, func(i, j int) bool { return versions[i].Version < versions[j].Version })
		payload.Documents = append(payload.Documents, snapshotDocument{
			DocumentID:    doc.DocumentID,
			TargetVersion: doc.TargetVersion,
			ChangeCount:   doc.ChangeCount,
			TargetChanges: versions,
		})
	}
	sort.Slice(payload.Documents, func(i, j int) bool {
		return payload.Documents[i].DocumentID < payload.Documents[j].DocumentID
	})

	for key, branch := range c.branches {
		payload.Branches = append(payload.Branches, snapshotBranch{
			DocumentID:  key.documentID,
			BranchID:    key.branchID,
			BaseVersion: branch.BaseVersion,
			ChangeCount: branch.ChangeCount,
			Changes:     cloneRanges(c.branchChanges[key]),
		})
	}
	sort.Slice(payload.Branches, func(i, j int) bool {
		if payload.Branches[i].DocumentID != payload.Branches[j].DocumentID {
			return payload.Branches[i].DocumentID < payload.Branches[j].DocumentID
		}
		return payload.Branches[i].BranchID < payload.Branches[j].BranchID
	})

	requestIDs := make([]string, 0, len(c.requests))
	for requestID := range c.requests {
		requestIDs = append(requestIDs, requestID)
	}
	sort.Strings(requestIDs)
	for _, requestID := range requestIDs {
		payload.Requests = append(payload.Requests, cloneRequest(c.requests[requestID]))
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the merge queue content with a snapshot payload.
func (c *CollabMergeRequest) Restore(data []byte) error {
	restored, err := c.decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = restored.now
	c.docs = restored.docs
	c.docsMeta = restored.docsMeta
	c.branches = restored.branches
	c.branchChanges = restored.branchChanges
	c.requests = restored.requests
	return nil
}

type restoredState struct {
	now           time.Time
	docs          map[string]*Document
	docsMeta      map[string]map[int][]LineRange
	branches      map[branchKey]*Branch
	branchChanges map[branchKey][]LineRange
	requests      map[string]*MergeRequest
}

func (c *CollabMergeRequest) decodeSnapshot(data []byte) (*restoredState, error) {
	var payload snapshotPayload
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return nil, ErrBadSnapshot
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, ErrBadSnapshot
	}
	if payload.Version != snapshotFormatVersion {
		return nil, ErrBadSnapshot
	}

	state := &restoredState{
		now:           payload.Now,
		docs:          make(map[string]*Document),
		docsMeta:      make(map[string]map[int][]LineRange),
		branches:      make(map[branchKey]*Branch),
		branchChanges: make(map[branchKey][]LineRange),
		requests:      make(map[string]*MergeRequest),
	}

	for _, savedDoc := range payload.Documents {
		if isBlank(savedDoc.DocumentID) || savedDoc.TargetVersion < 1 || savedDoc.ChangeCount < 0 {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.docs[savedDoc.DocumentID]; exists {
			return nil, ErrBadSnapshot
		}

		doc := &Document{
			DocumentID:    savedDoc.DocumentID,
			TargetVersion: savedDoc.TargetVersion,
			ChangeCount:   savedDoc.ChangeCount,
		}
		versions := make(map[int][]LineRange)
		for _, savedChange := range savedDoc.TargetChanges {
			if savedChange.Version < 2 || savedChange.Version > savedDoc.TargetVersion {
				return nil, ErrBadSnapshot
			}
			if _, exists := versions[savedChange.Version]; exists {
				return nil, ErrBadSnapshot
			}
			for _, r := range savedChange.Ranges {
				if !validRange(r) {
					return nil, ErrBadSnapshot
				}
			}
			versions[savedChange.Version] = cloneRanges(savedChange.Ranges)
		}
		state.docs[savedDoc.DocumentID] = doc
		state.docsMeta[savedDoc.DocumentID] = versions
	}

	for _, savedBranch := range payload.Branches {
		if isBlank(savedBranch.DocumentID) || isBlank(savedBranch.BranchID) || savedBranch.BaseVersion < 1 || savedBranch.ChangeCount < 0 {
			return nil, ErrBadSnapshot
		}
		doc, exists := state.docs[savedBranch.DocumentID]
		if !exists || savedBranch.BaseVersion > doc.TargetVersion {
			return nil, ErrBadSnapshot
		}
		key := branchKey{documentID: savedBranch.DocumentID, branchID: savedBranch.BranchID}
		if _, exists := state.branches[key]; exists {
			return nil, ErrBadSnapshot
		}
		for _, r := range savedBranch.Changes {
			if !validRange(r) {
				return nil, ErrBadSnapshot
			}
		}
		branch := &Branch{
			DocumentID:  savedBranch.DocumentID,
			BranchID:    savedBranch.BranchID,
			BaseVersion: savedBranch.BaseVersion,
			ChangeCount: savedBranch.ChangeCount,
		}
		state.branches[key] = branch
		state.branchChanges[key] = cloneRanges(savedBranch.Changes)
	}

	activePerBranch := make(map[branchKey]int)
	for _, savedRequest := range payload.Requests {
		if isBlank(savedRequest.RequestID) || isBlank(savedRequest.DocumentID) || isBlank(savedRequest.BranchID) {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.requests[savedRequest.RequestID]; exists {
			return nil, ErrBadSnapshot
		}
		doc, exists := state.docs[savedRequest.DocumentID]
		if !exists || savedRequest.LockedTargetVersion < 1 || savedRequest.LockedTargetVersion > doc.TargetVersion || savedRequest.MergeBase < 1 || savedRequest.MergeBase > savedRequest.LockedTargetVersion {
			return nil, ErrBadSnapshot
		}
		key := branchKey{documentID: savedRequest.DocumentID, branchID: savedRequest.BranchID}
		if _, exists := state.branches[key]; !exists {
			return nil, ErrBadSnapshot
		}
		if !validRequestState(savedRequest.State) {
			return nil, ErrBadSnapshot
		}
		for _, conflict := range savedRequest.Conflicts {
			if isBlank(conflict.ConflictID) || !validRange(LineRange{Start: conflict.Start, End: conflict.End}) || conflict.TargetVersion <= savedRequest.MergeBase || conflict.TargetVersion > savedRequest.LockedTargetVersion {
				return nil, ErrBadSnapshot
			}
		}
		if !isTerminal(savedRequest.State) {
			activePerBranch[key]++
			if activePerBranch[key] > 1 {
				return nil, ErrBadSnapshot
			}
		}
		requestCopy := cloneRequest(&savedRequest)
		state.requests[savedRequest.RequestID] = &requestCopy
	}

	return state, nil
}

func validRequestState(state string) bool {
	switch state {
	case RequestStateOpen, RequestStateConflictsPending, RequestStateReadyToMerge,
		RequestStateMerged, RequestStateClosed, RequestStateInvalidated:
		return true
	default:
		return false
	}
}
