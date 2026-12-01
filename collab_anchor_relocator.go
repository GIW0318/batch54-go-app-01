package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidAnchor   = errors.New("invalid anchor")
	ErrAnchorExists    = errors.New("anchor already exists")
	ErrAnchorNotFound  = errors.New("anchor not found")
	ErrAnchorState     = errors.New("anchor state conflict")
	ErrVersionMismatch = errors.New("anchor version mismatch")
	ErrInvalidRange    = errors.New("invalid anchor range")
	ErrQuoteMismatch   = errors.New("quote does not match the target range")
	ErrRangeOccupied   = errors.New("anchor range is occupied by another comment")
	ErrContentTooLarge = errors.New("document content too large")
	ErrAnchorLimit     = errors.New("anchor limit reached for document")
	ErrBadSnapshot     = errors.New("malformed anchor snapshot")
)

// Anchor states.
const (
	AnchorStateActive   = "active"
	AnchorStateOrphan   = "orphan"
	AnchorStateDetached = "detached"
)

// Orphan reasons.
const (
	OrphanReasonMultipleMatches = "multiple_matches"
	OrphanReasonNoMatch         = "no_match"
	OrphanReasonBelowThreshold  = "below_threshold"
	OrphanReasonManual          = "manual"
)

const snapshotFormatVersion = 1

// AnchorConfig carries the limits of the relocator.
type AnchorConfig struct {
	FuzzyThreshold   float64
	MaxAnchorsPerDoc int
	MaxContentBytes  int
}

// AnchorSpec is the attach payload of one comment anchor.
type AnchorSpec struct {
	ID        string
	DocID     string
	CommentID string
	Quote     string
	Prefix    string
	Suffix    string
	Start     int
	End       int
	Version   int
}

// Anchor is one comment reference bound to a document range and version.
type Anchor struct {
	ID           string
	DocID        string
	CommentID    string
	Quote        string
	Prefix       string
	Suffix       string
	Start        int
	End          int
	Version      int
	State        string
	OrphanReason string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// VersionCommit reports what happened to anchors during a version commit.
type VersionCommit struct {
	DocID     string
	Version   int
	Relocated []string
	Orphaned  []string
}

// CollabAnchorRelocator keeps comment anchors aligned with document versions.
type CollabAnchorRelocator struct {
	mu sync.Mutex

	cfg AnchorConfig
	now time.Time

	docs         map[string]*docRecord
	anchors      map[string]*AnchorRecord
	commentOwner map[string]string
}

type docRecord struct {
	currentVersion int
	versions       map[int]string
}

type anchorRevision struct {
	EffectiveVersion int    `json:"effective_version"`
	Snapshot         Anchor `json:"snapshot"`
}

type AnchorRecord struct {
	Current Anchor
	History []anchorRevision
}

type snapshotPayload struct {
	Format  int              `json:"format"`
	Docs    []docSnapshot    `json:"docs"`
	Anchors []anchorSnapshot `json:"anchors"`
}

type docSnapshot struct {
	DocID          string         `json:"doc_id"`
	CurrentVersion int            `json:"current_version"`
	Versions       map[int]string `json:"versions"`
}

type anchorSnapshot struct {
	ID      string           `json:"id"`
	Current Anchor           `json:"current"`
	History []anchorRevision `json:"history"`
}

type fuzzyBest struct {
	start    int
	score    float64
	tieCount int
}

// NewCollabAnchorRelocator builds an empty relocator.
func NewCollabAnchorRelocator(cfg AnchorConfig) *CollabAnchorRelocator {
	return &CollabAnchorRelocator{
		cfg:          cfg,
		docs:         make(map[string]*docRecord),
		anchors:      make(map[string]*AnchorRecord),
		commentOwner: make(map[string]string),
	}
}

// Config returns the limits the relocator was built with.
func (g *CollabAnchorRelocator) Config() AnchorConfig {
	return g.cfg
}

// SetNow moves the relocator clock.
func (g *CollabAnchorRelocator) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

func (g *CollabAnchorRelocator) clockTime() time.Time {
	if g.now.IsZero() {
		return time.Now()
	}
	return g.now
}

func commentOwnershipKey(docID, commentID string) string {
	return docID + "\x00" + commentID
}

// CommitVersion stores a new document version and relocates its anchors.
func (g *CollabAnchorRelocator) CommitVersion(docID string, version int, content string) (VersionCommit, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	previousVersion := 0
	if doc := g.docs[docID]; doc != nil {
		previousVersion = doc.currentVersion
	}
	if version <= previousVersion {
		return VersionCommit{}, ErrVersionMismatch
	}
	if content == "" {
		return VersionCommit{}, ErrInvalidAnchor
	}
	if g.cfg.MaxContentBytes > 0 && len(content) > g.cfg.MaxContentBytes {
		return VersionCommit{}, ErrContentTooLarge
	}

	doc := g.docs[docID]
	if doc == nil {
		doc = &docRecord{versions: make(map[int]string)}
		g.docs[docID] = doc
	}
	doc.versions[version] = content
	doc.currentVersion = version

	report := VersionCommit{DocID: docID, Version: version}
	anchorIDs := make([]string, 0)
	for id, record := range g.anchors {
		if record.Current.DocID == docID {
			anchorIDs = append(anchorIDs, id)
		}
	}
	sort.Strings(anchorIDs)

	for _, id := range anchorIDs {
		record := g.anchors[id]
		if record.Current.State != AnchorStateActive {
			continue
		}
		if g.relocateLocked(record, version, content) {
			report.Relocated = append(report.Relocated, id)
		} else {
			report.Orphaned = append(report.Orphaned, id)
		}
	}
	sort.Strings(report.Relocated)
	sort.Strings(report.Orphaned)
	return report, nil
}

// CurrentVersion reports the latest committed version of a document.
func (g *CollabAnchorRelocator) CurrentVersion(docID string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	doc := g.docs[docID]
	if doc == nil {
		return 0, nil
	}
	return doc.currentVersion, nil
}

// AttachAnchor registers a comment anchor at a verified range.
func (g *CollabAnchorRelocator) AttachAnchor(spec AnchorSpec) (Anchor, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if spec.ID == "" {
		return Anchor{}, ErrInvalidAnchor
	}
	if _, exists := g.anchors[spec.ID]; exists {
		return Anchor{}, ErrAnchorExists
	}
	ownershipKey := commentOwnershipKey(spec.DocID, spec.CommentID)
	if _, exists := g.commentOwner[ownershipKey]; exists {
		return Anchor{}, ErrAnchorExists
	}

	doc := g.docs[spec.DocID]
	if doc == nil || spec.Version != doc.currentVersion {
		return Anchor{}, ErrVersionMismatch
	}
	content := doc.versions[doc.currentVersion]
	if spec.Start < 0 || spec.End <= spec.Start || spec.End > len(content) {
		return Anchor{}, ErrInvalidRange
	}
	if content[spec.Start:spec.End] != spec.Quote {
		return Anchor{}, ErrQuoteMismatch
	}

	if g.cfg.MaxAnchorsPerDoc > 0 {
		anchorCount := 0
		for _, record := range g.anchors {
			if record.Current.DocID == spec.DocID {
				anchorCount++
			}
		}
		if anchorCount >= g.cfg.MaxAnchorsPerDoc {
			return Anchor{}, ErrAnchorLimit
		}
	}

	now := g.clockTime()
	anchor := Anchor{
		ID:        spec.ID,
		DocID:     spec.DocID,
		CommentID: spec.CommentID,
		Quote:     spec.Quote,
		Prefix:    spec.Prefix,
		Suffix:    spec.Suffix,
		Start:     spec.Start,
		End:       spec.End,
		Version:   spec.Version,
		State:     AnchorStateActive,
		CreatedAt: now,
		UpdatedAt: now,
	}
	record := &AnchorRecord{
		Current: anchor,
		History: []anchorRevision{{EffectiveVersion: spec.Version, Snapshot: anchor}},
	}
	g.anchors[spec.ID] = record
	g.commentOwner[ownershipKey] = spec.ID
	return anchor, nil
}

// Relocate re-resolves one active anchor against the current version.
func (g *CollabAnchorRelocator) Relocate(anchorID string) (Anchor, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, exists := g.anchors[anchorID]
	if !exists {
		return Anchor{}, ErrAnchorNotFound
	}
	if record.Current.State != AnchorStateActive {
		return Anchor{}, ErrAnchorState
	}
	doc := g.docs[record.Current.DocID]
	if doc == nil {
		return Anchor{}, ErrVersionMismatch
	}
	content := doc.versions[doc.currentVersion]
	g.relocateLocked(record, doc.currentVersion, content)
	return record.Current, nil
}

// MarkOrphan forces an active anchor into the orphan state.
func (g *CollabAnchorRelocator) MarkOrphan(anchorID, reason string) (Anchor, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, exists := g.anchors[anchorID]
	if !exists {
		return Anchor{}, ErrAnchorNotFound
	}
	if record.Current.State != AnchorStateActive {
		return Anchor{}, ErrAnchorState
	}

	effectiveVersion := 0
	if doc := g.docs[record.Current.DocID]; doc != nil {
		effectiveVersion = doc.currentVersion
	}
	anchor := record.Current
	anchor.State = AnchorStateOrphan
	anchor.OrphanReason = reason
	anchor.UpdatedAt = g.clockTime()
	record.Current = anchor
	record.History = append(record.History, anchorRevision{
		EffectiveVersion: effectiveVersion,
		Snapshot:         anchor,
	})
	return anchor, nil
}

// Restore places an orphan anchor on a human supplied range.
func (g *CollabAnchorRelocator) Restore(anchorID string, start, end int) (Anchor, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, exists := g.anchors[anchorID]
	if !exists {
		return Anchor{}, ErrAnchorNotFound
	}
	if record.Current.State != AnchorStateOrphan {
		return Anchor{}, ErrAnchorState
	}

	doc := g.docs[record.Current.DocID]
	if doc == nil {
		return Anchor{}, ErrVersionMismatch
	}
	version := doc.currentVersion
	content := doc.versions[version]
	if start < 0 || end <= start || end > len(content) {
		return Anchor{}, ErrInvalidRange
	}
	if strings.ContainsAny(content[start:end], "\r\n") {
		return Anchor{}, ErrInvalidRange
	}

	for _, other := range g.anchors {
		if other.Current.ID == anchorID || other.Current.DocID != record.Current.DocID {
			continue
		}
		if other.Current.State != AnchorStateActive {
			continue
		}
		if start < other.Current.End && other.Current.Start < end {
			return Anchor{}, ErrRangeOccupied
		}
	}

	anchor := record.Current
	anchor.Start = start
	anchor.End = end
	anchor.Version = version
	anchor.State = AnchorStateActive
	anchor.OrphanReason = ""
	anchor.UpdatedAt = g.clockTime()
	record.Current = anchor
	record.History = append(record.History, anchorRevision{
		EffectiveVersion: version,
		Snapshot:         anchor,
	})
	return anchor, nil
}

// Detach removes an anchor from relocation and occupancy checks.
func (g *CollabAnchorRelocator) Detach(anchorID string) (Anchor, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, exists := g.anchors[anchorID]
	if !exists {
		return Anchor{}, ErrAnchorNotFound
	}
	if record.Current.State == AnchorStateDetached {
		return Anchor{}, ErrAnchorState
	}

	effectiveVersion := 0
	if doc := g.docs[record.Current.DocID]; doc != nil {
		effectiveVersion = doc.currentVersion
	}
	anchor := record.Current
	anchor.State = AnchorStateDetached
	anchor.UpdatedAt = g.clockTime()
	record.Current = anchor
	record.History = append(record.History, anchorRevision{
		EffectiveVersion: effectiveVersion,
		Snapshot:         anchor,
	})
	return anchor, nil
}

// GetAnchor returns a copy of one anchor.
func (g *CollabAnchorRelocator) GetAnchor(anchorID string) (Anchor, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, exists := g.anchors[anchorID]
	if !exists {
		return Anchor{}, false
	}
	return record.Current, true
}

// ListOrphans lists the orphan anchors of a document by identifier.
func (g *CollabAnchorRelocator) ListOrphans(docID string) []Anchor {
	g.mu.Lock()
	defer g.mu.Unlock()

	orphans := make([]Anchor, 0)
	for _, record := range g.anchors {
		anchor := record.Current
		if anchor.DocID == docID && anchor.State == AnchorStateOrphan {
			orphans = append(orphans, anchor)
		}
	}
	sort.Slice(orphans, func(i, j int) bool {
		return orphans[i].ID < orphans[j].ID
	})
	return orphans
}

// AnchorsForComment lists the anchors attached by one comment in a document.
func (g *CollabAnchorRelocator) AnchorsForComment(docID, commentID string) []Anchor {
	g.mu.Lock()
	defer g.mu.Unlock()

	anchors := make([]Anchor, 0)
	for _, record := range g.anchors {
		anchor := record.Current
		if anchor.DocID == docID && anchor.CommentID == commentID {
			anchors = append(anchors, anchor)
		}
	}
	sort.Slice(anchors, func(i, j int) bool {
		return anchors[i].ID < anchors[j].ID
	})
	return anchors
}

// AnchorAtVersion returns the anchor as it stood at a committed version.
func (g *CollabAnchorRelocator) AnchorAtVersion(anchorID string, version int) (Anchor, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, exists := g.anchors[anchorID]
	if !exists {
		return Anchor{}, false
	}
	doc := g.docs[record.Current.DocID]
	if doc == nil {
		return Anchor{}, false
	}
	if _, committed := doc.versions[version]; !committed {
		return Anchor{}, false
	}
	for index := len(record.History) - 1; index >= 0; index-- {
		revision := record.History[index]
		if revision.EffectiveVersion <= version {
			return revision.Snapshot, true
		}
	}
	return Anchor{}, false
}

// Snapshot serialises documents, versions and anchors.
func (g *CollabAnchorRelocator) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	payload := snapshotPayload{Format: snapshotFormatVersion}

	docIDs := make([]string, 0, len(g.docs))
	for docID := range g.docs {
		docIDs = append(docIDs, docID)
	}
	sort.Strings(docIDs)
	for _, docID := range docIDs {
		doc := g.docs[docID]
		document := docSnapshot{
			DocID:          docID,
			CurrentVersion: doc.currentVersion,
			Versions:       make(map[int]string, len(doc.versions)),
		}
		for version, content := range doc.versions {
			document.Versions[version] = content
		}
		payload.Docs = append(payload.Docs, document)
	}

	anchorIDs := make([]string, 0, len(g.anchors))
	for anchorID := range g.anchors {
		anchorIDs = append(anchorIDs, anchorID)
	}
	sort.Strings(anchorIDs)
	for _, anchorID := range anchorIDs {
		record := g.anchors[anchorID]
		history := make([]anchorRevision, len(record.History))
		copy(history, record.History)
		payload.Anchors = append(payload.Anchors, anchorSnapshot{
			ID:      anchorID,
			Current: record.Current,
			History: history,
		})
	}

	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// RestoreState replaces the relocator content with a snapshot payload.
func (g *CollabAnchorRelocator) RestoreState(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Format != snapshotFormatVersion {
		return ErrBadSnapshot
	}

	documents := make(map[string]*docRecord, len(payload.Docs))
	for _, document := range payload.Docs {
		if document.DocID == "" || document.CurrentVersion <= 0 || len(document.Versions) == 0 {
			return ErrBadSnapshot
		}
		if _, ok := document.Versions[document.CurrentVersion]; !ok {
			return ErrBadSnapshot
		}
		versions := make(map[int]string, len(document.Versions))
		for version, content := range document.Versions {
			if version <= 0 {
				return ErrBadSnapshot
			}
			versions[version] = content
		}
		if _, exists := documents[document.DocID]; exists {
			return ErrBadSnapshot
		}
		documents[document.DocID] = &docRecord{
			currentVersion: document.CurrentVersion,
			versions:       versions,
		}
	}

	records := make(map[string]*AnchorRecord, len(payload.Anchors))
	owners := make(map[string]string)
	for _, snapshot := range payload.Anchors {
		anchor := snapshot.Current
		if snapshot.ID == "" || anchor.ID != snapshot.ID {
			return ErrBadSnapshot
		}
		if _, exists := records[snapshot.ID]; exists {
			return ErrBadSnapshot
		}
		document, ok := documents[anchor.DocID]
		if !ok {
			return ErrBadSnapshot
		}
		switch anchor.State {
		case AnchorStateActive, AnchorStateOrphan, AnchorStateDetached:
		default:
			return ErrBadSnapshot
		}
		versionContent, ok := document.versions[anchor.Version]
		if !ok {
			return ErrBadSnapshot
		}
		if anchor.Start < 0 || anchor.End <= anchor.Start || anchor.End > len(versionContent) {
			return ErrBadSnapshot
		}
		if len(snapshot.History) == 0 {
			return ErrBadSnapshot
		}
		for _, revision := range snapshot.History {
			if revision.EffectiveVersion <= 0 || revision.Snapshot.ID != anchor.ID {
				return ErrBadSnapshot
			}
			revisionContent, ok := document.versions[revision.Snapshot.Version]
			if !ok {
				return ErrBadSnapshot
			}
			revisionAnchor := revision.Snapshot
			if revisionAnchor.Start < 0 || revisionAnchor.End <= revisionAnchor.Start || revisionAnchor.End > len(revisionContent) {
				return ErrBadSnapshot
			}
		}
		ownershipKey := commentOwnershipKey(anchor.DocID, anchor.CommentID)
		if previous, exists := owners[ownershipKey]; exists && previous != anchor.ID {
			return ErrBadSnapshot
		}
		owners[ownershipKey] = anchor.ID

		history := make([]anchorRevision, len(snapshot.History))
		copy(history, snapshot.History)
		records[anchor.ID] = &AnchorRecord{Current: anchor, History: history}
	}

	g.mu.Lock()
	g.docs = documents
	g.anchors = records
	g.commentOwner = owners
	g.mu.Unlock()
	return nil
}

// relocateLocked resolves one active anchor against the given content and
// records the resulting state in the anchor history. It reports whether the
// anchor remained active.
func (g *CollabAnchorRelocator) relocateLocked(record *AnchorRecord, effectiveVersion int, content string) bool {
	anchor := record.Current
	now := g.clockTime()

	positions := findExactPositions(anchor.Quote, content)
	if len(positions) == 1 {
		anchor.Start = positions[0]
		anchor.End = positions[0] + len(anchor.Quote)
		anchor.Version = effectiveVersion
		anchor.State = AnchorStateActive
		anchor.OrphanReason = ""
		anchor.UpdatedAt = now
		record.Current = anchor
		record.History = append(record.History, anchorRevision{
			EffectiveVersion: effectiveVersion,
			Snapshot:         anchor,
		})
		return true
	}
	if len(positions) > 1 {
		anchor.State = AnchorStateOrphan
		anchor.OrphanReason = OrphanReasonMultipleMatches
		anchor.UpdatedAt = now
		record.Current = anchor
		record.History = append(record.History, anchorRevision{
			EffectiveVersion: effectiveVersion,
			Snapshot:         anchor,
		})
		return false
	}

	best := bestFuzzyWindow(anchor.Quote, content)
	threshold := g.cfg.FuzzyThreshold
	if best.tieCount == 1 && best.score > threshold {
		anchor.Start = best.start
		anchor.End = best.start + len(anchor.Quote)
		anchor.Version = effectiveVersion
		anchor.State = AnchorStateActive
		anchor.OrphanReason = ""
		anchor.UpdatedAt = now
		record.Current = anchor
		record.History = append(record.History, anchorRevision{
			EffectiveVersion: effectiveVersion,
			Snapshot:         anchor,
		})
		return true
	}

	reason := OrphanReasonNoMatch
	switch {
	case best.tieCount > 1 && best.score > threshold:
		reason = OrphanReasonMultipleMatches
	case best.tieCount == 1 && best.score > 0 && best.score <= threshold:
		reason = OrphanReasonBelowThreshold
	}
	anchor.State = AnchorStateOrphan
	anchor.OrphanReason = reason
	anchor.UpdatedAt = now
	record.Current = anchor
	record.History = append(record.History, anchorRevision{
		EffectiveVersion: effectiveVersion,
		Snapshot:         anchor,
	})
	return false
}

func findExactPositions(quote, content string) []int {
	positions := make([]int, 0)
	if quote == "" {
		return positions
	}
	searchStart := 0
	for searchStart < len(content) {
		relative := strings.Index(content[searchStart:], quote)
		if relative < 0 {
			break
		}
		position := searchStart + relative
		positions = append(positions, position)
		searchStart = position + 1
	}
	return positions
}

func bestFuzzyWindow(quote, content string) fuzzyBest {
	quoteLength := len(quote)
	best := fuzzyBest{start: -1, score: -1}
	if quoteLength == 0 || len(content) < quoteLength {
		return best
	}
	for start := 0; start+quoteLength <= len(content); start++ {
		candidate := content[start : start+quoteLength]
		score := levenshteinRatio(quote, candidate)
		switch {
		case best.start == -1 || score > best.score:
			best.start = start
			best.score = score
			best.tieCount = 1
		case score == best.score:
			best.tieCount++
		}
	}
	return best
}

func levenshteinRatio(a, b string) float64 {
	runesA := []rune(a)
	runesB := []rune(b)
	if len(runesA) == 0 || len(runesB) == 0 {
		return 0
	}
	distance := levenshteinRunes(runesA, runesB)
	longest := len(runesA)
	if len(runesB) > longest {
		longest = len(runesB)
	}
	return 1 - float64(distance)/float64(longest)
}

func levenshteinRunes(a, b []rune) int {
	if len(a) == 0 {
		return len(b)
	}
	if len(b) == 0 {
		return len(a)
	}
	previous := make([]int, len(b)+1)
	current := make([]int, len(b)+1)
	for index := range previous {
		previous[index] = index
	}
	for i := 1; i <= len(a); i++ {
		current[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			current[j] = min(previous[j]+1, current[j-1]+1, previous[j-1]+cost)
		}
		previous, current = current, previous
	}
	return previous[len(b)]
}
