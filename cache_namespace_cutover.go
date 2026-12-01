package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidCutover    = errors.New("invalid cutover")
	ErrInvalidNamespace  = errors.New("invalid namespace")
	ErrNamespaceConflict = errors.New("old and new namespace are identical")
	ErrCutoverExists     = errors.New("cutover already exists")
	ErrCutoverNotFound   = errors.New("cutover not found")
	ErrTenantLimit       = errors.New("tenant limit reached")
	ErrInvalidPercent    = errors.New("gray percent not allowed")
	ErrStateConflict     = errors.New("cutover state conflict")
	ErrDualWriteFailed   = errors.New("dual write failed on one side")
	ErrDualWritePending  = errors.New("dual write not confirmed")
	ErrRollbackWindow    = errors.New("rollback window closed")
	ErrRollbackUsed      = errors.New("rollback already used")
	ErrNamespaceFull     = errors.New("namespace key limit reached")
	ErrCutoverRolledBack = errors.New("cutover already rolled back")
	ErrBadSnapshot       = errors.New("malformed cutover snapshot")
)

// Cutover phases.
const (
	PhaseShadowRead = "shadow_read"
	PhaseGrayRead   = "gray_read"
	PhaseFullRead   = "full_read"
	PhaseCutOver    = "cut_over"
	PhaseRolledBack = "rolled_back"
)

// Write modes.
const (
	WriteModeDual      = "dual"
	WriteModeSingleOld = "single_old"
	WriteModeSingleNew = "single_new"
)

// CutoverConfig carries the hard limits of the module.
type CutoverConfig struct {
	GraySteps           []int
	MaxTenants          int
	MaxKeysPerNamespace int
	RollbackWindow      time.Duration
}

// CutoverSpec is the creation payload of one tenant namespace switch.
type CutoverSpec struct {
	TenantID     string
	OldNamespace string
	NewNamespace string
}

// CutoverState is the phase record of one tenant namespace switch.
type CutoverState struct {
	CutoverID        string
	TenantID         string
	OldNamespace     string
	NewNamespace     string
	Phase            string
	WriteMode        string
	GrayPercent      int
	RollbackDeadline time.Time
	RolledBack       bool
	Reason           string
}

// ReadResult reports which single namespace served one key lookup.
type ReadResult struct {
	TenantID  string
	Key       string
	Namespace string
	Value     string
	Hit       bool
	Phase     string
}

// WriteResult reports which namespaces accepted one key write.
type WriteResult struct {
	TenantID   string
	Key        string
	Mode       string
	OldWritten bool
	NewWritten bool
}

// DualWriteStatus is the confirmation bookkeeping of dual writes.
type DualWriteStatus struct {
	Mode           string
	DualWrites     int
	LastOldWritten bool
	LastNewWritten bool
	Confirmed      bool
	FailedSide     string
}

// NamespaceStatus is one namespace and its key count.
type NamespaceStatus struct {
	Namespace string
	Available bool
	Keys      int
}

// CacheNamespaceCutover owns tenant cutover phases and namespace contents.
type CacheNamespaceCutover struct {
	cfg CutoverConfig
	now time.Time
}

// NewCacheNamespaceCutover builds an empty module with the given limits.
func NewCacheNamespaceCutover(cfg CutoverConfig) *CacheNamespaceCutover {
	return &CacheNamespaceCutover{cfg: cfg}
}

// Config returns the limits the module was built with.
func (c *CacheNamespaceCutover) Config() CutoverConfig {
	return c.cfg
}

// SetNow moves the module clock used for the rollback window.
func (c *CacheNamespaceCutover) SetNow(now time.Time) {
	c.now = now
}

// CreateCutover registers a tenant switch in the shadow read phase.
func (c *CacheNamespaceCutover) CreateCutover(spec CutoverSpec) (CutoverState, error) {
	return CutoverState{}, errNotImplemented
}

// SetGrayPercent selects the share of sessions reading the new namespace.
func (c *CacheNamespaceCutover) SetGrayPercent(tenantID string, percent int) (CutoverState, error) {
	return CutoverState{}, errNotImplemented
}

// AdvancePhase moves shadow read to gray read and gray read to full read.
func (c *CacheNamespaceCutover) AdvancePhase(tenantID string) (CutoverState, error) {
	return CutoverState{}, errNotImplemented
}

// ConfirmDualWrite records the two-sided confirmation of dual writes.
func (c *CacheNamespaceCutover) ConfirmDualWrite(tenantID string, oldConfirmed, newConfirmed bool) (DualWriteStatus, error) {
	return DualWriteStatus{}, errNotImplemented
}

// CompleteCutover moves full read to the final phase with new-only writes.
func (c *CacheNamespaceCutover) CompleteCutover(tenantID string) (CutoverState, error) {
	return CutoverState{}, errNotImplemented
}

// Rollback returns every read and write to the old namespace.
func (c *CacheNamespaceCutover) Rollback(tenantID, reason string) (CutoverState, error) {
	return CutoverState{}, errNotImplemented
}

// WriteKey writes one key according to the tenant phase.
func (c *CacheNamespaceCutover) WriteKey(tenantID, key, value string) (WriteResult, error) {
	return WriteResult{}, errNotImplemented
}

// ReadKey reads one key from exactly one namespace of the tenant phase.
func (c *CacheNamespaceCutover) ReadKey(tenantID, sessionID, key string) (ReadResult, error) {
	return ReadResult{}, errNotImplemented
}

// QueryPhase returns one tenant cutover record.
func (c *CacheNamespaceCutover) QueryPhase(tenantID string) (CutoverState, bool) {
	return CutoverState{}, false
}

// QueryDualWrite returns the dual write bookkeeping of one tenant.
func (c *CacheNamespaceCutover) QueryDualWrite(tenantID string) (DualWriteStatus, bool) {
	return DualWriteStatus{}, false
}

// SetNamespaceStatus marks one namespace available or unavailable.
func (c *CacheNamespaceCutover) SetNamespaceStatus(namespace string, available bool) error {
	return errNotImplemented
}

// SeedNamespace preloads one key into a namespace without a tenant write.
func (c *CacheNamespaceCutover) SeedNamespace(namespace, key, value string) (NamespaceStatus, error) {
	return NamespaceStatus{}, errNotImplemented
}

// NamespaceKeys returns the keys of one namespace in ascending order.
func (c *CacheNamespaceCutover) NamespaceKeys(namespace string) []string {
	return nil
}

// SessionBucket returns the stable bucket between 0 and 99 that gray routing
// uses for one tenant and session pair. The same pair always maps to the same
// bucket, so a gray percent can be reproduced before and after a write.
func (c *CacheNamespaceCutover) SessionBucket(tenantID, sessionID string) int {
	return 0
}

// Snapshot serialises phases, namespaces and confirmations for recovery.
func (c *CacheNamespaceCutover) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the module content with a snapshot payload.
func (c *CacheNamespaceCutover) Restore(data []byte) error {
	return errNotImplemented
}
