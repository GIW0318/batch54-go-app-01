package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidPlan         = errors.New("invalid split plan")
	ErrPlanExists          = errors.New("split plan already exists")
	ErrPlanNotFound        = errors.New("split plan not found")
	ErrInvalidResource     = errors.New("invalid resource")
	ErrResourceExists      = errors.New("resource already registered")
	ErrResourceLimit       = errors.New("resource limit reached")
	ErrResourceNotFound    = errors.New("resource not registered")
	ErrInvalidSide         = errors.New("invalid split side")
	ErrResourceMapped      = errors.New("resource already owned by the other side")
	ErrSharedResource      = errors.New("shared resource cannot be owned by both sides")
	ErrStateConflict       = errors.New("plan state conflict")
	ErrSourceFrozen        = errors.New("source tenant is read-only")
	ErrBatchLimit          = errors.New("copy batch limit reached")
	ErrBatchConflict       = errors.New("copy batch already recorded with different resources")
	ErrDigestMismatch      = errors.New("copy digest mismatch")
	ErrResourceCopied      = errors.New("resource already copied by another batch")
	ErrVerificationPending = errors.New("copy verification incomplete")
	ErrCopyMismatch        = errors.New("copy count or digest mismatch")
	ErrBadSnapshot         = errors.New("malformed split snapshot")
)

// Split plan states.
const (
	PlanStateDraft     = "draft"
	PlanStateMapping   = "mapping"
	PlanStateFrozen    = "frozen"
	PlanStateCopying   = "copying"
	PlanStateVerifying = "verifying"
	PlanStateCutover   = "cutover"
	PlanStateSealed    = "source_sealed"
)

// Ownership sides.
const (
	SideLeft  = "left"
	SideRight = "right"
)

// Resource kinds that cannot be owned by both sides.
const (
	KindFile       = "file"
	KindCredential = "credential"
	KindDomain     = "domain"
	KindQuota      = "quota"
)

// SplitConfig carries the hard limits of the split.
type SplitConfig struct {
	MaxResources int
	MaxBatches   int
	MaxPerBatch  int
}

// SplitPlan is one offline tenant split.
type SplitPlan struct {
	PlanID         string
	SourceTenant   string
	LeftTenant     string
	RightTenant    string
	State          string
	ResourceCount  int
	AcceptedWrites int
	RejectedWrites int
	FrozenAt       time.Time
	SealedAt       time.Time
	Held           []string
}

// ResourceMapping is the exclusive ownership of one resource.
type ResourceMapping struct {
	PlanID     string
	ResourceID string
	Kind       string
	Side       string
}

// MappingReport describes which resources still lack an owner.
type MappingReport struct {
	PlanID          string
	Total           int
	Mapped          int
	Unowned         []string
	SharedConflicts []string
	Complete        bool
}

// BatchResult is the outcome of one idempotent copy batch.
type BatchResult struct {
	PlanID     string
	Side       string
	BatchIndex int
	Resources  []string
	Replayed   bool
	Copied     int
	Digest     string
}

// CopyVerification is the count and digest audit before sealing.
type CopyVerification struct {
	PlanID     string
	Total      int
	LeftCount  int
	RightCount int
	Matched    bool
	Missing    []string
	Conflicts  []string
}

// ArchiveItem is one resource visible in the sealed tenant archive.
type ArchiveItem struct {
	ResourceID string
	Kind       string
	Side       string
}

// TenantSplitOffline owns offline split plans, mappings and copy batches.
type TenantSplitOffline struct {
	cfg SplitConfig
}

// NewTenantSplitOffline builds an empty split service with the given limits.
func NewTenantSplitOffline(cfg SplitConfig) *TenantSplitOffline {
	return &TenantSplitOffline{cfg: cfg}
}

// Config returns the limits the service was built with.
func (s *TenantSplitOffline) Config() SplitConfig {
	return s.cfg
}

// SetNow sets the clock used for freeze and seal timestamps.
func (s *TenantSplitOffline) SetNow(now time.Time) {
}

// CreatePlan starts a split plan for a source tenant and two targets.
func (s *TenantSplitOffline) CreatePlan(planID, sourceTenant, leftTenant, rightTenant string) (SplitPlan, error) {
	return SplitPlan{}, errNotImplemented
}

// RegisterResource records one resource of the source tenant inventory.
func (s *TenantSplitOffline) RegisterResource(planID, resourceID, kind string) error {
	return errNotImplemented
}

// MapResource assigns one registered resource to a single side.
func (s *TenantSplitOffline) MapResource(planID, resourceID, side string) (ResourceMapping, error) {
	return ResourceMapping{}, errNotImplemented
}

// ValidateMapping reports unowned resources and advances the plan to mapping.
func (s *TenantSplitOffline) ValidateMapping(planID string) (MappingReport, error) {
	return MappingReport{}, errNotImplemented
}

// Freeze makes the source tenant read-only and freezes the ownership table.
func (s *TenantSplitOffline) Freeze(planID string) (SplitPlan, error) {
	return SplitPlan{}, errNotImplemented
}

// SourceWrite reports a write attempt against the source tenant.
func (s *TenantSplitOffline) SourceWrite(planID, resourceID string) error {
	return errNotImplemented
}

// BeginCopy moves a frozen plan into batch copying.
func (s *TenantSplitOffline) BeginCopy(planID string) (SplitPlan, error) {
	return SplitPlan{}, errNotImplemented
}

// CopyBatch records one idempotent copy batch for one side.
func (s *TenantSplitOffline) CopyBatch(planID, side string, batchIndex int, resources []string, digests map[string]string) (BatchResult, error) {
	return BatchResult{}, errNotImplemented
}

// VerifyCopies audits batch counts and digests before cutover.
func (s *TenantSplitOffline) VerifyCopies(planID string) (CopyVerification, error) {
	return CopyVerification{}, errNotImplemented
}

// Seal seals the source tenant and moves unowned resources to the held list.
func (s *TenantSplitOffline) Seal(planID string) (SplitPlan, error) {
	return SplitPlan{}, errNotImplemented
}

// AssignHeld assigns one held resource to one side after sealing.
func (s *TenantSplitOffline) AssignHeld(planID, resourceID, side string) (ResourceMapping, error) {
	return ResourceMapping{}, errNotImplemented
}

// ArchiveView returns the sealed archive of one side.
func (s *TenantSplitOffline) ArchiveView(planID, side string) ([]ArchiveItem, error) {
	return nil, errNotImplemented
}

// PlanState returns one plan by identifier.
func (s *TenantSplitOffline) PlanState(planID string) (SplitPlan, bool) {
	return SplitPlan{}, false
}

// HeldResources returns the held resources of one plan.
func (s *TenantSplitOffline) HeldResources(planID string) []string {
	return nil
}

// Snapshot serialises plans, mappings, batches and held resources.
func (s *TenantSplitOffline) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the service content with a snapshot payload.
func (s *TenantSplitOffline) Restore(data []byte) error {
	return errNotImplemented
}
