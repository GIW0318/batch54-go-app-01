package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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
	cfg AnchorConfig
}

// NewCollabAnchorRelocator builds an empty relocator.
func NewCollabAnchorRelocator(cfg AnchorConfig) *CollabAnchorRelocator {
	return &CollabAnchorRelocator{cfg: cfg}
}

// Config returns the limits the relocator was built with.
func (g *CollabAnchorRelocator) Config() AnchorConfig {
	return g.cfg
}

// SetNow moves the relocator clock.
func (g *CollabAnchorRelocator) SetNow(now time.Time) {
}

// CommitVersion stores a new document version and relocates its anchors.
func (g *CollabAnchorRelocator) CommitVersion(docID string, version int, content string) (VersionCommit, error) {
	return VersionCommit{}, errNotImplemented
}

// CurrentVersion reports the latest committed version of a document.
func (g *CollabAnchorRelocator) CurrentVersion(docID string) (int, error) {
	return 0, errNotImplemented
}

// AttachAnchor registers a comment anchor at a verified range.
func (g *CollabAnchorRelocator) AttachAnchor(spec AnchorSpec) (Anchor, error) {
	return Anchor{}, errNotImplemented
}

// Relocate re-resolves one active anchor against the current version.
func (g *CollabAnchorRelocator) Relocate(anchorID string) (Anchor, error) {
	return Anchor{}, errNotImplemented
}

// MarkOrphan forces an active anchor into the orphan state.
func (g *CollabAnchorRelocator) MarkOrphan(anchorID, reason string) (Anchor, error) {
	return Anchor{}, errNotImplemented
}

// Restore places an orphan anchor on a human supplied range.
func (g *CollabAnchorRelocator) Restore(anchorID string, start, end int) (Anchor, error) {
	return Anchor{}, errNotImplemented
}

// Detach removes an anchor from relocation and occupancy checks.
func (g *CollabAnchorRelocator) Detach(anchorID string) (Anchor, error) {
	return Anchor{}, errNotImplemented
}

// GetAnchor returns a copy of one anchor.
func (g *CollabAnchorRelocator) GetAnchor(anchorID string) (Anchor, bool) {
	return Anchor{}, false
}

// ListOrphans lists the orphan anchors of a document by identifier.
func (g *CollabAnchorRelocator) ListOrphans(docID string) []Anchor {
	return nil
}

// AnchorsForComment lists the anchors attached by one comment in a document.
func (g *CollabAnchorRelocator) AnchorsForComment(docID, commentID string) []Anchor {
	return nil
}

// AnchorAtVersion returns the anchor as it stood at a committed version.
func (g *CollabAnchorRelocator) AnchorAtVersion(anchorID string, version int) (Anchor, bool) {
	return Anchor{}, false
}

// Snapshot serialises documents, versions and anchors.
func (g *CollabAnchorRelocator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// RestoreState replaces the relocator content with a snapshot payload.
func (g *CollabAnchorRelocator) RestoreState(data []byte) error {
	return errNotImplemented
}
