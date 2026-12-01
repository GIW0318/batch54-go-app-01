package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidSource   = errors.New("invalid source")
	ErrEmptySource     = errors.New("empty source")
	ErrSourceNotFound  = errors.New("source not found")
	ErrInvalidMapping  = errors.New("invalid mapping")
	ErrMappingExists   = errors.New("mapping version already registered")
	ErrMappingNotFound = errors.New("mapping version not found")
	ErrPlanNotFound    = errors.New("plan not found")
	ErrPlanLimit       = errors.New("open plan limit reached")
	ErrTooManyRows     = errors.New("row limit reached")
	ErrPlanExpired     = errors.New("plan expired")
	ErrPlanInvalidated = errors.New("plan invalidated")
	ErrStateConflict   = errors.New("plan state conflict")
	ErrBadSnapshot     = errors.New("malformed import snapshot")
)

// Plan states.
const (
	PlanStateReady       = "ready"
	PlanStateCommitted   = "committed"
	PlanStateCanceled    = "canceled"
	PlanStateInvalidated = "invalidated"
	PlanStateExpired     = "expired"
)

// Row actions frozen into a plan.
const (
	RowActionInsert = "insert"
	RowActionUpdate = "update"
	RowActionReject = "reject"
)

// Reject reasons recorded for rejected rows.
const (
	RejectReasonFieldCount  = "field_count"
	RejectReasonEmptyID     = "empty_id"
	RejectReasonBadAmount   = "bad_amount"
	RejectReasonDuplicateID = "duplicate_id"
)

// ImportConfig carries the hard limits of the module.
type ImportConfig struct {
	MaxRows  int
	PlanTTL  time.Duration
	MaxPlans int
}

// SourceRef is one uploaded source file and its content fingerprint.
type SourceRef struct {
	SourceID    string
	Name        string
	Fingerprint string
	Bytes       int
	Revision    int
}

// MappingSpec is one registered column mapping version.
type MappingSpec struct {
	Version int
	Fields  []string
}

// RowDecision is the frozen conclusion for one source line.
type RowDecision struct {
	Line     int
	Action   string
	TargetID string
	Reason   string
}

// ImportPlan is the frozen preview result of one source and mapping pair.
type ImportPlan struct {
	PlanID         string
	SourceID       string
	Fingerprint    string
	MappingVersion int
	State          string
	CreatedAt      time.Time
	ExpiresAt      time.Time
	Rows           []RowDecision
	InsertCount    int
	UpdateCount    int
	RejectCount    int
}

// TargetRow is one row of the target table.
type TargetRow struct {
	ID     string
	Name   string
	Amount int
}

// RejectedRow is one rejected line kept in the plan ledger.
type RejectedRow struct {
	Line     int
	TargetID string
	Reason   string
}

// CommitResult is the outcome of one plan commit.
type CommitResult struct {
	PlanID   string
	Inserted int
	Updated  int
	Rejected int
	State    string
}

// ImportExportPlanPreview owns sources, mappings, plans and the target table.
type ImportExportPlanPreview struct {
	cfg ImportConfig
	now time.Time
}

// NewImportExportPlanPreview builds an empty module with the given limits.
func NewImportExportPlanPreview(cfg ImportConfig) *ImportExportPlanPreview {
	return &ImportExportPlanPreview{cfg: cfg}
}

// Config returns the limits the module was built with.
func (p *ImportExportPlanPreview) Config() ImportConfig {
	return p.cfg
}

// SetNow moves the module clock used for plan validity.
func (p *ImportExportPlanPreview) SetNow(now time.Time) {
	p.now = now
}

// UploadSource registers one source file and fingerprints its content.
func (p *ImportExportPlanPreview) UploadSource(name string, content []byte) (SourceRef, error) {
	return SourceRef{}, errNotImplemented
}

// ReplaceSource replaces one source content and bumps its revision.
func (p *ImportExportPlanPreview) ReplaceSource(sourceID string, content []byte) (SourceRef, error) {
	return SourceRef{}, errNotImplemented
}

// RegisterMapping adds one column mapping version.
func (p *ImportExportPlanPreview) RegisterMapping(version int, fields []string) (MappingSpec, error) {
	return MappingSpec{}, errNotImplemented
}

// CurrentMapping returns the highest registered mapping version.
func (p *ImportExportPlanPreview) CurrentMapping() (MappingSpec, bool) {
	return MappingSpec{}, false
}

// Preview freezes per-row conclusions into a ready plan.
func (p *ImportExportPlanPreview) Preview(sourceID string, mappingVersion int) (ImportPlan, error) {
	return ImportPlan{}, errNotImplemented
}

// GetPlan returns one plan record.
func (p *ImportExportPlanPreview) GetPlan(planID string) (ImportPlan, bool) {
	return ImportPlan{}, false
}

// CommitPlan applies exactly the frozen plan rows after rechecking bindings.
func (p *ImportExportPlanPreview) CommitPlan(planID string) (CommitResult, error) {
	return CommitResult{}, errNotImplemented
}

// CancelPlan voids a ready plan without touching the target table.
func (p *ImportExportPlanPreview) CancelPlan(planID string) (ImportPlan, error) {
	return ImportPlan{}, errNotImplemented
}

// RebuildPlan creates a fresh plan from the current source and mapping.
func (p *ImportExportPlanPreview) RebuildPlan(planID string) (ImportPlan, error) {
	return ImportPlan{}, errNotImplemented
}

// RejectedRows returns the reject ledger of one plan by original line.
func (p *ImportExportPlanPreview) RejectedRows(planID string) ([]RejectedRow, error) {
	return nil, errNotImplemented
}

// TargetRows returns the target table ordered by row identifier.
func (p *ImportExportPlanPreview) TargetRows() []TargetRow {
	return nil
}

// Snapshot serialises sources, mappings, plans and the target table.
func (p *ImportExportPlanPreview) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the module content with a snapshot payload.
func (p *ImportExportPlanPreview) Restore(data []byte) error {
	return errNotImplemented
}
