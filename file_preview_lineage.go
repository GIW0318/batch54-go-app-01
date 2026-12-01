package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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

// FilePreviewLineage owns revisions, their artifacts and read resolution.
type FilePreviewLineage struct {
	cfg PreviewConfig
}

// NewFilePreviewLineage builds an empty lineage with the given budget.
func NewFilePreviewLineage(cfg PreviewConfig) *FilePreviewLineage {
	return &FilePreviewLineage{cfg: cfg}
}

// Config returns the budget the lineage was built with.
func (l *FilePreviewLineage) Config() PreviewConfig {
	return l.cfg
}

// SetNow moves the lineage clock.
func (l *FilePreviewLineage) SetNow(now time.Time) {
}

// SubmitRevision adds one content revision under an existing parent.
func (l *FilePreviewLineage) SubmitRevision(docID, revisionID, parentRevision string) (Revision, error) {
	return Revision{}, errNotImplemented
}

// CurrentRevision returns the document's current tip.
func (l *FilePreviewLineage) CurrentRevision(docID string) (Revision, bool) {
	return Revision{}, false
}

// RevisionState returns a copy of one revision.
func (l *FilePreviewLineage) RevisionState(docID, revisionID string) (Revision, bool) {
	return Revision{}, false
}

// BeginArtifact starts conversion for one revision's preview.
func (l *FilePreviewLineage) BeginArtifact(docID, revisionID, artifactID string) (PreviewArtifact, error) {
	return PreviewArtifact{}, errNotImplemented
}

// CompleteArtifact publishes the converted preview of one revision.
func (l *FilePreviewLineage) CompleteArtifact(docID, revisionID string, size int64) (PreviewArtifact, error) {
	return PreviewArtifact{}, errNotImplemented
}

// ArtifactState returns a copy of one revision's artifact.
func (l *FilePreviewLineage) ArtifactState(docID, revisionID string) (PreviewArtifact, bool) {
	return PreviewArtifact{}, false
}

// ResolvePreview answers which artifact may be served for a revision.
func (l *FilePreviewLineage) ResolvePreview(docID, revisionID string) (PreviewResolution, error) {
	return PreviewResolution{}, errNotImplemented
}

// AbandonBranch abandons one revision and every descendant below it.
func (l *FilePreviewLineage) AbandonBranch(docID, revisionID string) (int, error) {
	return 0, errNotImplemented
}

// PurgeInvalidated removes invalidated artifacts of one document.
func (l *FilePreviewLineage) PurgeInvalidated(docID string) (int, error) {
	return 0, errNotImplemented
}

// ArtifactChain lists the document's artifacts in creation order.
func (l *FilePreviewLineage) ArtifactChain(docID string) []PreviewArtifact {
	return nil
}

// Export serialises the lineage for recovery.
func (l *FilePreviewLineage) Export() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the lineage content with an exported payload.
func (l *FilePreviewLineage) Restore(data []byte) error {
	return errNotImplemented
}
