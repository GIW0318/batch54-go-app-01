package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidBlock      = errors.New("invalid content block")
	ErrBlockExists       = errors.New("content block already registered")
	ErrBlockNotFound     = errors.New("content block not found")
	ErrBlockLimit        = errors.New("content block limit reached")
	ErrInvalidReference  = errors.New("invalid reference")
	ErrReferenceLimit    = errors.New("reference limit reached")
	ErrReferenceNotFound = errors.New("reference not found")
	ErrPositionOccupied  = errors.New("target position already holds another reference")
	ErrCycle             = errors.New("reference would create a cycle")
	ErrReferencePending  = errors.New("reference has no bound source")
	ErrReferenceDetached = errors.New("reference is detached")
	ErrStateConflict     = errors.New("reference state conflict")
	ErrSourceUnavailable = errors.New("source block is unavailable")
	ErrBadSnapshot       = errors.New("malformed transclusion snapshot")
)

// Reference states.
const (
	ReferenceStatePending  = "pending"
	ReferenceStateLive     = "live"
	ReferenceStateSnapshot = "snapshot"
	ReferenceStateDetached = "detached"
)

// Reference modes returned by Resolve.
const (
	ModeLive     = "live"
	ModeSnapshot = "snapshot"
)

// LedgerConfig carries the hard limits of the ledger.
type LedgerConfig struct {
	MaxBlocks     int
	MaxReferences int
}

// Block is one addressable content block.
type Block struct {
	DocID      string
	BlockID    string
	Namespace  string
	Content    string
	Generation int
	Available  bool
}

// ReferenceRequest asks for a transclusion at a target position.
type ReferenceRequest struct {
	SourceDocID    string
	SourceBlockID  string
	TargetDocID    string
	TargetBlockID  string
	TargetPosition string
}

// ContentReference is one transclusion edge of the reference graph.
type ContentReference struct {
	ReferenceID    string
	SourceDocID    string
	SourceBlockID  string
	TargetDocID    string
	TargetBlockID  string
	TargetPosition string
	State          string
	Generation     int
	Content        string
	DetachReason   string
}

// ResolvedContent is what a reader sees for one reference.
type ResolvedContent struct {
	ReferenceID string
	Content     string
	Generation  int
	Mode        string
	ReadOnly    bool
}

// CycleCheck reports whether a proposed edge would close a cycle.
type CycleCheck struct {
	WouldCycle bool
	Path       []string
}

// CollabTransclusionLedger owns blocks, references and the reference graph.
type CollabTransclusionLedger struct {
	cfg LedgerConfig
}

// NewCollabTransclusionLedger builds an empty ledger with the given limits.
func NewCollabTransclusionLedger(cfg LedgerConfig) *CollabTransclusionLedger {
	return &CollabTransclusionLedger{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (l *CollabTransclusionLedger) Config() LedgerConfig {
	return l.cfg
}

// RegisterBlock adds one block to the ledger.
func (l *CollabTransclusionLedger) RegisterBlock(block Block) (Block, error) {
	return Block{}, errNotImplemented
}

// CreateReference creates a pending or live reference at a target position.
func (l *CollabTransclusionLedger) CreateReference(req ReferenceRequest) (ContentReference, error) {
	return ContentReference{}, errNotImplemented
}

// BindSource attaches a source block to a pending reference.
func (l *CollabTransclusionLedger) BindSource(referenceID, sourceDocID, sourceBlockID string) (ContentReference, error) {
	return ContentReference{}, errNotImplemented
}

// DetectCycle reports whether the proposed reference would close a cycle.
func (l *CollabTransclusionLedger) DetectCycle(req ReferenceRequest) (CycleCheck, error) {
	return CycleCheck{}, errNotImplemented
}

// PropagateUpdate advances the source generation and updates live references.
func (l *CollabTransclusionLedger) PropagateUpdate(sourceDocID, sourceBlockID, content string) (int, error) {
	return 0, errNotImplemented
}

// SnapshotReference freezes a live reference into a read-only snapshot.
func (l *CollabTransclusionLedger) SnapshotReference(referenceID string) (ContentReference, error) {
	return ContentReference{}, errNotImplemented
}

// Detach removes a reference from its target position.
func (l *CollabTransclusionLedger) Detach(referenceID, reason string) (ContentReference, error) {
	return ContentReference{}, errNotImplemented
}

// ListReferences returns the references of one target document by position.
func (l *CollabTransclusionLedger) ListReferences(targetDocID string) []ContentReference {
	return nil
}

// Resolve returns the content a reader should see for one reference.
func (l *CollabTransclusionLedger) Resolve(referenceID string) (ResolvedContent, error) {
	return ResolvedContent{}, errNotImplemented
}

// MarkSourceUnavailable degrades live references of one source to snapshots.
func (l *CollabTransclusionLedger) MarkSourceUnavailable(sourceDocID, sourceBlockID string) (int, error) {
	return 0, errNotImplemented
}

// Reference returns one reference by identifier.
func (l *CollabTransclusionLedger) Reference(referenceID string) (ContentReference, bool) {
	return ContentReference{}, false
}

// Snapshot serialises blocks, references and graph state.
func (l *CollabTransclusionLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the ledger content with a snapshot payload.
func (l *CollabTransclusionLedger) Restore(data []byte) error {
	return errNotImplemented
}
