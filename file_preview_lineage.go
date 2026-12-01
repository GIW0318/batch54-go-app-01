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
	ErrInvalidRevision     = errors.New("invalid revision")
	ErrRevisionExists      = errors.New("revision already exists")
	ErrRevisionNotFound    = errors.New("revision not found")
	ErrParentNotFound      = errors.New("parent revision not found")
	ErrRevisionAbandoned   = errors.New("revision branch abandoned")
	ErrInvalidArtifact     = errors.New("invalid preview artifact")
	ErrArtifactNotFound    = errors.New("preview artifact not found")
	ErrArtifactLimit       = errors.New("per-document artifact limit reached")
	ErrArtifactTooLarge    = errors.New("preview artifact exceeds the size limit")
	ErrArtifactInvalidated = errors.New("preview artifact invalidated")
	ErrNotReady            = errors.New("preview not ready")
	ErrBadSnapshot         = errors.New("malformed preview lineage snapshot")
)

// Revision states. A revision becomes superseded when a child is submitted.
const (
	RevisionStateCurrent    = "current"
	RevisionStateSuperseded = "superseded"
	RevisionStateAbandoned  = "abandoned"
)

// Artifact states of one revision's preview product.
const (
	ArtifactStateConverting  = "converting"
	ArtifactStateAvailable   = "available"
	ArtifactStateInvalidated = "invalidated"
)

// Resolution kinds returned by a preview read.
const (
	ResolutionExact               = "exact"
	ResolutionAncestorApproximate = "ancestor_approximate"
)

const snapshotVersion = 1

// PreviewConfig carries the per-document artifact budget.
type PreviewConfig struct {
	MaxArtifactsPerDoc int
	MaxArtifactBytes   int64
}

// Revision is one content revision in a document's lineage.
type Revision struct {
	DocID       string
	RevisionID  string
	ParentID    string
	State       string
	Depth       int
	SubmittedAt time.Time
}

// PreviewArtifact is the preview product produced for one revision.
type PreviewArtifact struct {
	DocID        string
	RevisionID   string
	ArtifactID   string
	State        string
	Size         int64
	LineageDepth int
	CreatedAt    time.Time
	CompletedAt  time.Time
}

// PreviewResolution is the answer of one preview read.
type PreviewResolution struct {
	DocID             string
	RequestedRevision string
	ResolvedRevision  string
	ArtifactID        string
	Approximate       bool
	Resolution        string
}

// documentState holds the mutable lineage of one document.
//
// Revisions are keyed by RevisionID and linked through ParentID. Artifacts are
// keyed by RevisionID so that every revision owns at most one preview product;
// the *_order slices preserve insertion order for chain listing and snapshots.
type documentState struct {
	revisions map[string]*Revision
	revOrder  []string
	current   string
	artifacts map[string]*PreviewArtifact
	artOrder  []string
}

func newDocumentState() *documentState {
	return &documentState{
		revisions: make(map[string]*Revision),
		artifacts: make(map[string]*PreviewArtifact),
	}
}

// snapshotEnvelope is the on-disk/exported payload of the whole lineage.
type snapshotEnvelope struct {
	Version int           `json:"version"`
	Docs    []docSnapshot `json:"docs"`
}

type docSnapshot struct {
	DocID     string            `json:"doc_id"`
	Current   string            `json:"current"`
	Revisions []Revision        `json:"revisions"`
	Artifacts []PreviewArtifact `json:"artifacts"`
}

// FilePreviewLineage owns revisions, their artifacts and read resolution.
//
// All state transitions run under mu so that submission, completion, branch
// abandonment, purge, export and restore observe a single consistent critical
// section.
type FilePreviewLineage struct {
	mu   sync.Mutex
	cfg  PreviewConfig
	now  time.Time
	docs map[string]*documentState
}

// NewFilePreviewLineage builds an empty lineage with the given budget.
func NewFilePreviewLineage(cfg PreviewConfig) *FilePreviewLineage {
	return &FilePreviewLineage{
		cfg:  cfg,
		docs: make(map[string]*documentState),
	}
}

// Config returns the budget the lineage was built with.
func (l *FilePreviewLineage) Config() PreviewConfig {
	return l.cfg
}

// SetNow moves the lineage clock.
func (l *FilePreviewLineage) SetNow(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now = now
}

// clock returns the effective clock; the caller must hold l.mu.
func (l *FilePreviewLineage) clock() time.Time {
	if l.now.IsZero() {
		return time.Now()
	}
	return l.now
}

// conflictError reports that a write lost the race against branch abandonment:
// both the revision branch and its artifact are dead, so either sentinel may
// apply to the caller's assertion.
func conflictError() error {
	return errors.Join(ErrRevisionAbandoned, ErrArtifactInvalidated)
}

// SubmitRevision adds one content revision under an existing parent.
func (l *FilePreviewLineage) SubmitRevision(docID, revisionID, parentRevision string) (Revision, error) {
	if strings.TrimSpace(docID) == "" || strings.TrimSpace(revisionID) == "" {
		return Revision{}, ErrInvalidRevision
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	doc := l.docs[docID]
	if doc != nil {
		if _, exists := doc.revisions[revisionID]; exists {
			return Revision{}, ErrRevisionExists
		}

		if parentRevision == "" {
			if len(doc.revisions) != 0 {
				return Revision{}, ErrParentNotFound
			}
		} else if _, ok := doc.revisions[parentRevision]; !ok {
			return Revision{}, ErrParentNotFound
		}
	} else if parentRevision != "" {
		// A brand-new document can only start with a root revision.
		return Revision{}, ErrParentNotFound
	}

	if doc == nil {
		doc = newDocumentState()
		l.docs[docID] = doc
	}

	revision := &Revision{
		DocID:       docID,
		RevisionID:  revisionID,
		ParentID:    parentRevision,
		State:       RevisionStateCurrent,
		Depth:       0,
		SubmittedAt: l.clock(),
	}
	if parentRevision != "" {
		parent := doc.revisions[parentRevision]
		revision.Depth = parent.Depth + 1
		if parent.State == RevisionStateCurrent {
			parent.State = RevisionStateSuperseded
		}
	}

	doc.revisions[revisionID] = revision
	doc.revOrder = append(doc.revOrder, revisionID)
	doc.current = revisionID

	return *revision, nil
}

// CurrentRevision returns the document's current tip. A tip inside an
// abandoned branch is no longer reported as current.
func (l *FilePreviewLineage) CurrentRevision(docID string) (Revision, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	doc := l.docs[docID]
	if doc == nil || doc.current == "" {
		return Revision{}, false
	}
	current, ok := doc.revisions[doc.current]
	if !ok || current.State == RevisionStateAbandoned {
		return Revision{}, false
	}
	return *current, true
}

// RevisionState returns a copy of one revision.
func (l *FilePreviewLineage) RevisionState(docID, revisionID string) (Revision, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	doc := l.docs[docID]
	if doc == nil {
		return Revision{}, false
	}
	revision, ok := doc.revisions[revisionID]
	if !ok {
		return Revision{}, false
	}
	return *revision, true
}

// BeginArtifact starts conversion for one revision's preview.
func (l *FilePreviewLineage) BeginArtifact(docID, revisionID, artifactID string) (PreviewArtifact, error) {
	if strings.TrimSpace(artifactID) == "" {
		return PreviewArtifact{}, ErrInvalidArtifact
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	doc := l.docs[docID]
	if doc == nil {
		return PreviewArtifact{}, ErrRevisionNotFound
	}
	revision, ok := doc.revisions[revisionID]
	if !ok {
		return PreviewArtifact{}, ErrRevisionNotFound
	}
	if revision.State == RevisionStateAbandoned {
		return PreviewArtifact{}, conflictError()
	}

	// Idempotent registration: a revision keeps its single first artifact.
	if existing, ok := doc.artifacts[revisionID]; ok {
		return *existing, nil
	}

	if l.cfg.MaxArtifactsPerDoc > 0 && len(doc.artifacts) >= l.cfg.MaxArtifactsPerDoc {
		return PreviewArtifact{}, ErrArtifactLimit
	}

	artifact := &PreviewArtifact{
		DocID:        docID,
		RevisionID:   revisionID,
		ArtifactID:   artifactID,
		State:        ArtifactStateConverting,
		LineageDepth: revision.Depth,
		CreatedAt:    l.clock(),
	}
	doc.artifacts[revisionID] = artifact
	doc.artOrder = append(doc.artOrder, revisionID)

	return *artifact, nil
}

// CompleteArtifact publishes the converted preview of one revision.
func (l *FilePreviewLineage) CompleteArtifact(docID, revisionID string, size int64) (PreviewArtifact, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	doc := l.docs[docID]
	if doc == nil {
		return PreviewArtifact{}, ErrArtifactNotFound
	}
	artifact, ok := doc.artifacts[revisionID]
	if !ok {
		return PreviewArtifact{}, ErrArtifactNotFound
	}

	// Repeated completion of an already published product is idempotent and
	// returns the first result without re-validating the new payload.
	if artifact.State == ArtifactStateAvailable {
		return *artifact, nil
	}

	// Abandonment was written first: the branch and its product are dead.
	if revision, exists := doc.revisions[revisionID]; exists && revision.State == RevisionStateAbandoned {
		artifact.State = ArtifactStateInvalidated
		return PreviewArtifact{}, conflictError()
	}
	if artifact.State == ArtifactStateInvalidated {
		return PreviewArtifact{}, ErrArtifactInvalidated
	}

	// The artifact is still converting: validate the completion payload.
	if size <= 0 {
		return PreviewArtifact{}, ErrInvalidArtifact
	}
	if l.cfg.MaxArtifactBytes > 0 && size > l.cfg.MaxArtifactBytes {
		// Hard cap exceeded: keep the artifact converting so a later valid
		// completion (or the owning flow) can still resolve it.
		return PreviewArtifact{}, ErrArtifactTooLarge
	}

	artifact.State = ArtifactStateAvailable
	artifact.Size = size
	artifact.CompletedAt = l.clock()

	return *artifact, nil
}

// ArtifactState returns a copy of one revision's artifact.
func (l *FilePreviewLineage) ArtifactState(docID, revisionID string) (PreviewArtifact, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	doc := l.docs[docID]
	if doc == nil {
		return PreviewArtifact{}, false
	}
	artifact, ok := doc.artifacts[revisionID]
	if !ok {
		return PreviewArtifact{}, false
	}
	return *artifact, true
}

// ResolvePreview answers which artifact may be served for a revision.
//
// Resolution never looks at children or sibling branches: it inspects the
// requested revision's own product first and, only when that product is
// missing, walks the parent chain to the nearest available ancestor.
func (l *FilePreviewLineage) ResolvePreview(docID, revisionID string) (PreviewResolution, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	doc := l.docs[docID]
	if doc == nil {
		return PreviewResolution{}, ErrRevisionNotFound
	}
	requested, ok := doc.revisions[revisionID]
	if !ok {
		return PreviewResolution{}, ErrRevisionNotFound
	}
	if requested.State == RevisionStateAbandoned {
		return PreviewResolution{}, ErrRevisionAbandoned
	}

	resolution := PreviewResolution{
		DocID:             docID,
		RequestedRevision: revisionID,
	}

	if own, exists := doc.artifacts[revisionID]; exists {
		switch own.State {
		case ArtifactStateAvailable:
			resolution.ResolvedRevision = revisionID
			resolution.ArtifactID = own.ArtifactID
			resolution.Approximate = false
			resolution.Resolution = ResolutionExact
			return resolution, nil
		case ArtifactStateConverting:
			// A product still in conversion is not readable; do not fall back
			// to ancestors for the requested revision itself.
			return PreviewResolution{}, ErrNotReady
		}
		// An invalidated own product is not usable; fall through to ancestors.
	}

	parentID := requested.ParentID
	for parentID != "" {
		ancestor, ok := doc.revisions[parentID]
		if !ok {
			break
		}
		if ancestor.State != RevisionStateAbandoned {
			if ancestorArtifact, exists := doc.artifacts[parentID]; exists &&
				ancestorArtifact.State == ArtifactStateAvailable {
				resolution.ResolvedRevision = parentID
				resolution.ArtifactID = ancestorArtifact.ArtifactID
				resolution.Approximate = true
				resolution.Resolution = ResolutionAncestorApproximate
				return resolution, nil
			}
		}
		parentID = ancestor.ParentID
	}

	return PreviewResolution{}, ErrNotReady
}

// AbandonBranch abandons one revision and every descendant below it. The
// whole branch's artifacts are invalidated; ancestors and other branches are
// untouched. It returns the number of revisions newly abandoned.
func (l *FilePreviewLineage) AbandonBranch(docID, revisionID string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	doc := l.docs[docID]
	if doc == nil {
		return 0, ErrRevisionNotFound
	}
	if _, ok := doc.revisions[revisionID]; !ok {
		return 0, ErrRevisionNotFound
	}

	// Collect the rooted subtree by following ParentID links. revOrder keeps
	// traversal deterministic; the tree is small by construction.
	subtree := make([]*Revision, 0)
	queued := map[string]bool{revisionID: true}
	queue := []string{revisionID}
	for len(queue) > 0 {
		currentID := queue[0]
		queue = queue[1:]
		current := doc.revisions[currentID]
		subtree = append(subtree, current)

		for _, childID := range doc.revOrder {
			child := doc.revisions[childID]
			if child.ParentID == currentID && !queued[childID] {
				queued[childID] = true
				queue = append(queue, childID)
			}
		}
	}

	abandoned := 0
	for _, revision := range subtree {
		if revision.State != RevisionStateAbandoned {
			revision.State = RevisionStateAbandoned
			abandoned++
		}
		if artifact, exists := doc.artifacts[revision.RevisionID]; exists {
			artifact.State = ArtifactStateInvalidated
		}
	}

	// A current tip inside the dead branch must no longer be served as current.
	if doc.current != "" {
		if current, exists := doc.revisions[doc.current]; exists &&
			current.State == RevisionStateAbandoned {
			doc.current = ""
		}
	}

	return abandoned, nil
}

// PurgeInvalidated removes invalidated artifacts of one document and reclaims
// their per-document artifact slots. Converting and available products are
// never removed.
func (l *FilePreviewLineage) PurgeInvalidated(docID string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	doc := l.docs[docID]
	if doc == nil {
		return 0, nil
	}

	purged := 0
	keptOrder := make([]string, 0, len(doc.artOrder))
	for _, revisionID := range doc.artOrder {
		artifact, exists := doc.artifacts[revisionID]
		if exists && artifact.State == ArtifactStateInvalidated {
			delete(doc.artifacts, revisionID)
			purged++
			continue
		}
		keptOrder = append(keptOrder, revisionID)
	}
	doc.artOrder = keptOrder

	return purged, nil
}

// ArtifactChain lists the document's artifacts in creation order.
func (l *FilePreviewLineage) ArtifactChain(docID string) []PreviewArtifact {
	l.mu.Lock()
	defer l.mu.Unlock()

	doc := l.docs[docID]
	if doc == nil {
		return nil
	}
	chain := make([]PreviewArtifact, 0, len(doc.artOrder))
	for _, revisionID := range doc.artOrder {
		if artifact, exists := doc.artifacts[revisionID]; exists {
			chain = append(chain, *artifact)
		}
	}
	return chain
}

// Export serialises the lineage for recovery.
func (l *FilePreviewLineage) Export() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	docIDs := make([]string, 0, len(l.docs))
	for docID := range l.docs {
		docIDs = append(docIDs, docID)
	}
	sort.Strings(docIDs)

	snapshot := snapshotEnvelope{Version: snapshotVersion, Docs: make([]docSnapshot, 0, len(docIDs))}
	for _, docID := range docIDs {
		doc := l.docs[docID]
		exported := docSnapshot{
			DocID:   docID,
			Current: doc.current,
		}
		for _, revisionID := range doc.revOrder {
			exported.Revisions = append(exported.Revisions, *doc.revisions[revisionID])
		}
		for _, revisionID := range doc.artOrder {
			if artifact, exists := doc.artifacts[revisionID]; exists {
				exported.Artifacts = append(exported.Artifacts, *artifact)
			}
		}
		snapshot.Docs = append(snapshot.Docs, exported)
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("export preview lineage: %w", err)
	}
	return data, nil
}

// Restore replaces the lineage content with an exported payload. The payload
// is fully parsed and validated before the live state is swapped, so a
// malformed snapshot returns ErrBadSnapshot and leaves existing content intact.
func (l *FilePreviewLineage) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	var snapshot snapshotEnvelope
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	built := make(map[string]*documentState, len(snapshot.Docs))
	for _, exportedDoc := range snapshot.Docs {
		docID := exportedDoc.DocID
		if strings.TrimSpace(docID) == "" {
			return fmt.Errorf("%w: empty document id", ErrBadSnapshot)
		}
		if _, duplicate := built[docID]; duplicate {
			return fmt.Errorf("%w: duplicate document %q", ErrBadSnapshot, docID)
		}

		doc := newDocumentState()
		for _, exportedRevision := range exportedDoc.Revisions {
			revisionID := exportedRevision.RevisionID
			if strings.TrimSpace(revisionID) == "" {
				return fmt.Errorf("%w: empty revision id", ErrBadSnapshot)
			}
			if _, duplicate := doc.revisions[revisionID]; duplicate {
				return fmt.Errorf("%w: duplicate revision %q", ErrBadSnapshot, revisionID)
			}
			if !validRevisionState(exportedRevision.State) {
				return fmt.Errorf("%w: unknown revision state %q", ErrBadSnapshot, exportedRevision.State)
			}
			revision := exportedRevision
			if revision.DocID == "" {
				revision.DocID = docID
			}
			doc.revisions[revisionID] = &revision
			doc.revOrder = append(doc.revOrder, revisionID)
		}

		for _, revision := range doc.revisions {
			if revision.ParentID != "" {
				if _, ok := doc.revisions[revision.ParentID]; !ok {
					return fmt.Errorf("%w: revision %q references missing parent %q",
						ErrBadSnapshot, revision.RevisionID, revision.ParentID)
				}
			}
		}

		if exportedDoc.Current != "" {
			current, ok := doc.revisions[exportedDoc.Current]
			if !ok {
				return fmt.Errorf("%w: current revision %q missing", ErrBadSnapshot, exportedDoc.Current)
			}
			if current.State == RevisionStateAbandoned {
				return fmt.Errorf("%w: current revision %q is abandoned", ErrBadSnapshot, exportedDoc.Current)
			}
			doc.current = exportedDoc.Current
		}

		for _, exportedArtifact := range exportedDoc.Artifacts {
			revisionID := exportedArtifact.RevisionID
			if strings.TrimSpace(revisionID) == "" || strings.TrimSpace(exportedArtifact.ArtifactID) == "" {
				return fmt.Errorf("%w: artifact missing ids", ErrBadSnapshot)
			}
			revision, ok := doc.revisions[revisionID]
			if !ok {
				return fmt.Errorf("%w: artifact references unknown revision %q", ErrBadSnapshot, revisionID)
			}
			if _, duplicate := doc.artifacts[revisionID]; duplicate {
				return fmt.Errorf("%w: multiple artifacts for revision %q", ErrBadSnapshot, revisionID)
			}
			if !validArtifactState(exportedArtifact.State) {
				return fmt.Errorf("%w: unknown artifact state %q", ErrBadSnapshot, exportedArtifact.State)
			}
			if exportedArtifact.LineageDepth != revision.Depth {
				return fmt.Errorf("%w: artifact depth for revision %q is inconsistent", ErrBadSnapshot, revisionID)
			}
			artifact := exportedArtifact
			if artifact.DocID == "" {
				artifact.DocID = docID
			}
			doc.artifacts[revisionID] = &artifact
			doc.artOrder = append(doc.artOrder, revisionID)
		}

		built[docID] = doc
	}

	// All-or-nothing swap: validation completed without touching live state.
	l.docs = built
	return nil
}

func validRevisionState(state string) bool {
	switch state {
	case RevisionStateCurrent, RevisionStateSuperseded, RevisionStateAbandoned:
		return true
	default:
		return false
	}
}

func validArtifactState(state string) bool {
	switch state {
	case ArtifactStateConverting, ArtifactStateAvailable, ArtifactStateInvalidated:
		return true
	default:
		return false
	}
}
