package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidSubmissionID  = errors.New("invalid submission id")
	ErrInvalidAuthorID      = errors.New("invalid author id")
	ErrInvalidContentDigest = errors.New("invalid content digest")
	ErrNoteTooLong          = errors.New("revision note too long")
	ErrAuthorRevisionLimit  = errors.New("author revision limit reached")
	ErrPendingCaseLimit     = errors.New("pending case limit reached")
	ErrSubmissionNotFound   = errors.New("submission not found")
	ErrRevisionNotFound     = errors.New("revision not found")
	ErrRevisionSuperseded   = errors.New("revision superseded")
	ErrCaseNotFound         = errors.New("moderation case not found")
	ErrInvalidReviewerID    = errors.New("invalid reviewer id")
	ErrCaseState            = errors.New("moderation case state conflict")
	ErrCaseSuperseded       = errors.New("moderation case superseded")
	ErrNotCaseReviewer      = errors.New("reviewer does not own the case")
	ErrInvalidDecision      = errors.New("invalid moderation decision")
	ErrBadSnapshot          = errors.New("malformed moderation snapshot")
)

// Revision states.
const (
	RevisionStatePending    = "pending"
	RevisionStateApproved   = "approved"
	RevisionStateRejected   = "rejected"
	RevisionStateSuperseded = "superseded"
)

// Moderation case states.
const (
	CaseStatePending    = "pending"
	CaseStateInReview   = "in_review"
	CaseStateApproved   = "approved"
	CaseStateRejected   = "rejected"
	CaseStateSuperseded = "superseded"
)

// Decision values accepted by SubmitDecision.
const (
	DecisionApprove = "approve"
	DecisionReject  = "reject"
)

const snapshotVersion = 1

// ModerationConfig carries the hard limits of the moderation service.
type ModerationConfig struct {
	MaxPendingCases     int
	MaxRevisionsPerUser int
	MaxNoteLength       int
}

// Revision is one immutable author revision of a submission.
type Revision struct {
	SubmissionID  string
	Revision      int
	AuthorID      string
	ContentDigest string
	Note          string
	State         string
	SubmittedAt   time.Time
	SupersededAt  time.Time
}

// ModerationCase is the single active review of one revision.
type ModerationCase struct {
	CaseID       string
	SubmissionID string
	Revision     int
	State        string
	ReviewerID   string
	Decision     string
	Reason       string
	OpenedAt     time.Time
	ClaimedAt    time.Time
	DecidedAt    time.Time
	SupersededAt time.Time
}

// Visibility is the content visibility derived from the latest revision.
type Visibility struct {
	SubmissionID string
	Visible      bool
	Revision     int
	CaseID       string
	Reason       string
}

// DecisionReceipt is the audit record of one submitted decision.
type DecisionReceipt struct {
	CaseID       string
	SubmissionID string
	Revision     int
	Decision     string
	Visible      bool
	DecidedAt    time.Time
}

type submissionRecord struct {
	id        string
	authorID  string
	revisions []*Revision
	cases     []*caseRecord
}

type caseRecord struct {
	value ModerationCase
}

type moderationSnapshot struct {
	Version          int              `json:"version"`
	NextCaseSequence uint64           `json:"next_case_sequence"`
	Revisions        []Revision       `json:"revisions"`
	Cases            []ModerationCase `json:"cases"`
}

// FileModerationBinding owns submissions, revisions, cases and visibility.
type FileModerationBinding struct {
	mu               sync.Mutex
	cfg              ModerationConfig
	now              time.Time
	submissions      map[string]*submissionRecord
	casesByID        map[string]*caseRecord
	authorRevisions  map[string]int
	nextCaseSequence uint64
}

// NewFileModerationBinding builds an empty moderation service with the given limits.
func NewFileModerationBinding(cfg ModerationConfig) *FileModerationBinding {
	return &FileModerationBinding{
		cfg:             cfg,
		now:             time.Now(),
		submissions:     make(map[string]*submissionRecord),
		casesByID:       make(map[string]*caseRecord),
		authorRevisions: make(map[string]int),
	}
}

// Config returns the limits the service was built with.
func (b *FileModerationBinding) Config() ModerationConfig {
	return b.cfg
}

// SetNow moves the service clock used for revision and case timestamps.
func (b *FileModerationBinding) SetNow(now time.Time) {
	b.mu.Lock()
	b.now = now
	b.mu.Unlock()
}

// SubmitRevision appends the next revision and opens its pending case.
//
// A new revision is always a new review, even when its content digest matches
// the previous revision. Arrival of the revision invalidates every older case
// for the submission before the new pending case becomes observable.
func (b *FileModerationBinding) SubmitRevision(submissionID, authorID, contentDigest, note string) (Revision, error) {
	if strings.TrimSpace(submissionID) == "" {
		return Revision{}, ErrInvalidSubmissionID
	}
	if strings.TrimSpace(authorID) == "" {
		return Revision{}, ErrInvalidAuthorID
	}
	if strings.TrimSpace(contentDigest) == "" {
		return Revision{}, ErrInvalidContentDigest
	}
	if b.cfg.MaxNoteLength >= 0 && len(note) > b.cfg.MaxNoteLength {
		return Revision{}, ErrNoteTooLong
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	submission := b.submissions[submissionID]
	if submission != nil && submission.authorID != authorID {
		return Revision{}, ErrInvalidAuthorID
	}

	if b.cfg.MaxRevisionsPerUser >= 0 && b.authorRevisions[authorID] >= b.cfg.MaxRevisionsPerUser {
		return Revision{}, ErrAuthorRevisionLimit
	}

	activeContribution := 0
	if submission != nil {
		latest := submission.revisions[len(submission.revisions)-1]
		if active := findCaseLocked(submission, latest.Revision); active != nil && caseIsOutstanding(active.value.State) {
			activeContribution = 1
		}
	}
	if b.cfg.MaxPendingCases >= 0 && b.pendingCaseCountLocked()-activeContribution+1 > b.cfg.MaxPendingCases {
		return Revision{}, ErrPendingCaseLimit
	}

	if submission == nil {
		submission = &submissionRecord{id: submissionID, authorID: authorID}
		b.submissions[submissionID] = submission
	}

	now := b.now
	for _, oldRevision := range submission.revisions {
		if oldRevision.State != RevisionStateSuperseded {
			oldRevision.State = RevisionStateSuperseded
			oldRevision.SupersededAt = now
		}
	}
	for _, oldCase := range submission.cases {
		if oldCase.value.State != CaseStateSuperseded {
			oldCase.value.State = CaseStateSuperseded
			oldCase.value.SupersededAt = now
		}
	}

	revisionNumber := len(submission.revisions) + 1
	revision := &Revision{
		SubmissionID:  submissionID,
		Revision:      revisionNumber,
		AuthorID:      authorID,
		ContentDigest: contentDigest,
		Note:          note,
		State:         RevisionStatePending,
		SubmittedAt:   now,
	}
	openedCase := &caseRecord{value: ModerationCase{
		CaseID:       b.nextCaseIDLocked(),
		SubmissionID: submissionID,
		Revision:     revisionNumber,
		State:        CaseStatePending,
		OpenedAt:     now,
	}}
	submission.revisions = append(submission.revisions, revision)
	submission.cases = append(submission.cases, openedCase)
	b.casesByID[openedCase.value.CaseID] = openedCase
	b.authorRevisions[authorID]++

	return *revision, nil
}

// OpenCase returns or opens the single active case of one revision.
func (b *FileModerationBinding) OpenCase(submissionID string, revision int) (ModerationCase, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	submission := b.submissions[submissionID]
	if submission == nil || revision < 1 || revision > len(submission.revisions) {
		return ModerationCase{}, ErrRevisionNotFound
	}
	rev := submission.revisions[revision-1]
	if rev.Revision != revision {
		return ModerationCase{}, ErrRevisionNotFound
	}

	if existing := findCaseLocked(submission, revision); existing != nil {
		if rev.State == RevisionStateSuperseded || existing.value.State == CaseStateSuperseded {
			return ModerationCase{}, ErrRevisionSuperseded
		}
		return existing.value, nil
	}
	if rev.State == RevisionStateSuperseded {
		return ModerationCase{}, ErrRevisionSuperseded
	}
	if b.cfg.MaxPendingCases >= 0 && b.pendingCaseCountLocked()+1 > b.cfg.MaxPendingCases {
		return ModerationCase{}, ErrPendingCaseLimit
	}

	opened := &caseRecord{value: ModerationCase{
		CaseID:       b.nextCaseIDLocked(),
		SubmissionID: submissionID,
		Revision:     revision,
		State:        CaseStatePending,
		OpenedAt:     b.now,
	}}
	submission.cases = append(submission.cases, opened)
	sort.Slice(submission.cases, func(i, j int) bool {
		return submission.cases[i].value.Revision < submission.cases[j].value.Revision
	})
	b.casesByID[opened.value.CaseID] = opened
	return opened.value, nil
}

// ClaimCase moves a pending case into review for one reviewer.
func (b *FileModerationBinding) ClaimCase(caseID, reviewerID string) (ModerationCase, error) {
	if strings.TrimSpace(reviewerID) == "" {
		return ModerationCase{}, ErrInvalidReviewerID
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	moderationCase := b.casesByID[caseID]
	if moderationCase == nil {
		return ModerationCase{}, ErrCaseNotFound
	}
	if moderationCase.value.State != CaseStatePending {
		return ModerationCase{}, ErrCaseState
	}

	moderationCase.value.State = CaseStateInReview
	moderationCase.value.ReviewerID = reviewerID
	moderationCase.value.ClaimedAt = b.now
	return moderationCase.value, nil
}

// SubmitDecision records the decision of the case reviewer.
//
// A case and its revision must still be current at the submission point. If a
// newer revision arrived after the claim, the stale decision is rejected and
// only the superseded case's existing audit fields are retained.
func (b *FileModerationBinding) SubmitDecision(caseID, reviewerID, decision, reason string) (DecisionReceipt, error) {
	if decision != DecisionApprove && decision != DecisionReject {
		return DecisionReceipt{}, ErrInvalidDecision
	}
	if strings.TrimSpace(reviewerID) == "" {
		return DecisionReceipt{}, ErrInvalidReviewerID
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	moderationCase := b.casesByID[caseID]
	if moderationCase == nil {
		return DecisionReceipt{}, ErrCaseNotFound
	}
	if moderationCase.value.State == CaseStateSuperseded {
		return DecisionReceipt{}, ErrCaseSuperseded
	}
	if moderationCase.value.State != CaseStateInReview {
		return DecisionReceipt{}, ErrCaseState
	}
	if moderationCase.value.ReviewerID != reviewerID {
		return DecisionReceipt{}, ErrNotCaseReviewer
	}

	submission := b.submissions[moderationCase.value.SubmissionID]
	if submission == nil || len(submission.revisions) == 0 {
		return DecisionReceipt{}, ErrRevisionNotFound
	}
	latest := submission.revisions[len(submission.revisions)-1]
	if latest.Revision != moderationCase.value.Revision || latest.State == RevisionStateSuperseded {
		return DecisionReceipt{}, ErrCaseSuperseded
	}
	revision := submission.revisions[moderationCase.value.Revision-1]
	if revision.Revision != moderationCase.value.Revision || revision.State == RevisionStateSuperseded {
		return DecisionReceipt{}, ErrCaseSuperseded
	}

	now := b.now
	moderationCase.value.Decision = decision
	moderationCase.value.Reason = reason
	moderationCase.value.DecidedAt = now
	if decision == DecisionApprove {
		moderationCase.value.State = CaseStateApproved
		revision.State = RevisionStateApproved
	} else {
		moderationCase.value.State = CaseStateRejected
		revision.State = RevisionStateRejected
	}

	return DecisionReceipt{
		CaseID:       moderationCase.value.CaseID,
		SubmissionID: moderationCase.value.SubmissionID,
		Revision:     moderationCase.value.Revision,
		Decision:     decision,
		Visible:      decision == DecisionApprove,
		DecidedAt:    now,
	}, nil
}

// CaseState returns a copy of one moderation case.
func (b *FileModerationBinding) CaseState(caseID string) (ModerationCase, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	moderationCase := b.casesByID[caseID]
	if moderationCase == nil {
		return ModerationCase{}, false
	}
	return moderationCase.value, true
}

// Visibility returns the content visibility derived from the latest revision.
func (b *FileModerationBinding) Visibility(submissionID string) (Visibility, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	submission := b.submissions[submissionID]
	if submission == nil || len(submission.revisions) == 0 {
		return Visibility{}, ErrSubmissionNotFound
	}
	latest := submission.revisions[len(submission.revisions)-1]
	visibility := Visibility{
		SubmissionID: submissionID,
		Revision:     latest.Revision,
	}
	latestCase := findCaseLocked(submission, latest.Revision)
	if latestCase != nil {
		visibility.CaseID = latestCase.value.CaseID
	}

	switch latest.State {
	case RevisionStateApproved:
		if latestCase != nil && latestCase.value.State == CaseStateApproved && latestCase.value.Decision == DecisionApprove {
			visibility.Visible = true
			visibility.Reason = "latest revision approved"
		} else {
			visibility.Reason = "latest revision has no valid approval"
		}
	case RevisionStateRejected:
		visibility.Reason = "latest revision rejected"
		if latestCase != nil && latestCase.value.Reason != "" {
			visibility.Reason += ": " + latestCase.value.Reason
		}
	default:
		if latestCase != nil && latestCase.value.State == CaseStateInReview {
			visibility.Reason = "latest revision is in review"
		} else {
			visibility.Reason = "latest revision is pending review"
		}
	}
	return visibility, nil
}

// Revisions returns the revision history of one submission in ascending order.
func (b *FileModerationBinding) Revisions(submissionID string) []Revision {
	b.mu.Lock()
	defer b.mu.Unlock()

	submission := b.submissions[submissionID]
	if submission == nil {
		return nil
	}
	revisions := make([]Revision, len(submission.revisions))
	for i, revision := range submission.revisions {
		revisions[i] = *revision
	}
	return revisions
}

// Cases returns the cases of one submission in revision order.
func (b *FileModerationBinding) Cases(submissionID string) []ModerationCase {
	b.mu.Lock()
	defer b.mu.Unlock()

	submission := b.submissions[submissionID]
	if submission == nil {
		return nil
	}
	cases := make([]ModerationCase, len(submission.cases))
	for i, moderationCase := range submission.cases {
		cases[i] = moderationCase.value
	}
	sort.Slice(cases, func(i, j int) bool {
		return cases[i].Revision < cases[j].Revision
	})
	return cases
}

// PendingCases counts cases that are still pending or in review.
func (b *FileModerationBinding) PendingCases() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pendingCaseCountLocked()
}

// Snapshot serialises the moderation service for recovery.
func (b *FileModerationBinding) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	submissionIDs := make([]string, 0, len(b.submissions))
	for submissionID := range b.submissions {
		submissionIDs = append(submissionIDs, submissionID)
	}
	sort.Strings(submissionIDs)

	snapshot := moderationSnapshot{
		Version:          snapshotVersion,
		NextCaseSequence: b.nextCaseSequence,
		Revisions:        make([]Revision, 0),
		Cases:            make([]ModerationCase, 0),
	}
	for _, submissionID := range submissionIDs {
		submission := b.submissions[submissionID]
		for _, revision := range submission.revisions {
			snapshot.Revisions = append(snapshot.Revisions, *revision)
		}
		cases := make([]ModerationCase, len(submission.cases))
		for i, moderationCase := range submission.cases {
			cases[i] = moderationCase.value
		}
		sort.Slice(cases, func(i, j int) bool {
			return cases[i].Revision < cases[j].Revision
		})
		snapshot.Cases = append(snapshot.Cases, cases...)
	}
	return json.Marshal(snapshot)
}

// Restore replaces the moderation content with a snapshot payload.
func (b *FileModerationBinding) Restore(data []byte) error {
	if strings.TrimSpace(string(data)) == "" {
		return ErrBadSnapshot
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return ErrBadSnapshot
	}
	for _, field := range []string{"version", "next_case_sequence", "revisions", "cases"} {
		if _, exists := fields[field]; !exists {
			return ErrBadSnapshot
		}
	}
	var snapshot moderationSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	submissions, casesByID, authorRevisions, err := restoreState(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.submissions = submissions
	b.casesByID = casesByID
	b.authorRevisions = authorRevisions
	b.nextCaseSequence = snapshot.NextCaseSequence
	return nil
}

func (b *FileModerationBinding) nextCaseIDLocked() string {
	for {
		b.nextCaseSequence++
		caseID := fmt.Sprintf("case-%d", b.nextCaseSequence)
		if _, exists := b.casesByID[caseID]; !exists {
			return caseID
		}
	}
}

func (b *FileModerationBinding) pendingCaseCountLocked() int {
	count := 0
	for _, moderationCase := range b.casesByID {
		if caseIsOutstanding(moderationCase.value.State) {
			count++
		}
	}
	return count
}

func findCaseLocked(submission *submissionRecord, revision int) *caseRecord {
	for _, moderationCase := range submission.cases {
		if moderationCase.value.Revision == revision {
			return moderationCase
		}
	}
	return nil
}

func caseIsOutstanding(state string) bool {
	return state == CaseStatePending || state == CaseStateInReview
}

func restoreState(snapshot moderationSnapshot) (map[string]*submissionRecord, map[string]*caseRecord, map[string]int, error) {
	revisionsBySubmission := make(map[string][]*Revision)
	for _, snapshotRevision := range snapshot.Revisions {
		if !validIdentifier(snapshotRevision.SubmissionID) ||
			!validIdentifier(snapshotRevision.AuthorID) ||
			!validIdentifier(snapshotRevision.ContentDigest) ||
			!validRevisionState(snapshotRevision.State) {
			return nil, nil, nil, ErrBadSnapshot
		}
		revision := snapshotRevision
		revisionsBySubmission[revision.SubmissionID] = append(revisionsBySubmission[revision.SubmissionID], &revision)
	}

	submissions := make(map[string]*submissionRecord, len(revisionsBySubmission))
	submissionIDs := make([]string, 0, len(revisionsBySubmission))
	for submissionID := range revisionsBySubmission {
		submissionIDs = append(submissionIDs, submissionID)
	}
	sort.Strings(submissionIDs)

	authorRevisions := make(map[string]int)
	for _, submissionID := range submissionIDs {
		revisions := revisionsBySubmission[submissionID]
		sort.Slice(revisions, func(i, j int) bool {
			return revisions[i].Revision < revisions[j].Revision
		})
		authorID := revisions[0].AuthorID
		for i, revision := range revisions {
			if revision.Revision != i+1 || revision.AuthorID != authorID {
				return nil, nil, nil, ErrBadSnapshot
			}
			if i < len(revisions)-1 {
				if revision.State != RevisionStateSuperseded {
					return nil, nil, nil, ErrBadSnapshot
				}
			} else if revision.State == RevisionStateSuperseded {
				return nil, nil, nil, ErrBadSnapshot
			}
		}
		submissions[submissionID] = &submissionRecord{
			id:        submissionID,
			authorID:  authorID,
			revisions: revisions,
		}
		authorRevisions[authorID] += len(revisions)
	}

	casesByID := make(map[string]*caseRecord, len(snapshot.Cases))
	for _, snapshotCase := range snapshot.Cases {
		if !validIdentifier(snapshotCase.CaseID) || !validCaseState(snapshotCase.State) {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := casesByID[snapshotCase.CaseID]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		submission := submissions[snapshotCase.SubmissionID]
		if submission == nil || snapshotCase.Revision < 1 || snapshotCase.Revision > len(submission.revisions) {
			return nil, nil, nil, ErrBadSnapshot
		}
		revision := submission.revisions[snapshotCase.Revision-1]
		if revision.Revision != snapshotCase.Revision || !restoredCaseMatchesRevision(snapshotCase, revision.State) {
			return nil, nil, nil, ErrBadSnapshot
		}
		moderationCase := &caseRecord{value: snapshotCase}
		submission.cases = append(submission.cases, moderationCase)
		casesByID[snapshotCase.CaseID] = moderationCase
	}

	for _, submission := range submissions {
		sort.Slice(submission.cases, func(i, j int) bool {
			return submission.cases[i].value.Revision < submission.cases[j].value.Revision
		})
		if len(submission.cases) != len(submission.revisions) {
			return nil, nil, nil, ErrBadSnapshot
		}
		for i, moderationCase := range submission.cases {
			if moderationCase.value.Revision != submission.revisions[i].Revision {
				return nil, nil, nil, ErrBadSnapshot
			}
		}
	}

	return submissions, casesByID, authorRevisions, nil
}

func restoredCaseMatchesRevision(snapshotCase ModerationCase, revisionState string) bool {
	switch snapshotCase.State {
	case CaseStatePending:
		return revisionState == RevisionStatePending && snapshotCase.ReviewerID == "" && snapshotCase.Decision == ""
	case CaseStateInReview:
		return revisionState == RevisionStatePending && snapshotCase.ReviewerID != "" && snapshotCase.Decision == ""
	case CaseStateApproved:
		return revisionState == RevisionStateApproved && snapshotCase.ReviewerID != "" && snapshotCase.Decision == DecisionApprove
	case CaseStateRejected:
		return revisionState == RevisionStateRejected && snapshotCase.ReviewerID != "" && snapshotCase.Decision == DecisionReject
	case CaseStateSuperseded:
		return revisionState == RevisionStateSuperseded &&
			(snapshotCase.Decision == "" || snapshotCase.Decision == DecisionApprove || snapshotCase.Decision == DecisionReject)
	default:
		return false
	}
}

func validIdentifier(value string) bool {
	return strings.TrimSpace(value) != ""
}

func validRevisionState(state string) bool {
	switch state {
	case RevisionStatePending, RevisionStateApproved, RevisionStateRejected, RevisionStateSuperseded:
		return true
	default:
		return false
	}
}

func validCaseState(state string) bool {
	switch state {
	case CaseStatePending, CaseStateInReview, CaseStateApproved, CaseStateRejected, CaseStateSuperseded:
		return true
	default:
		return false
	}
}
