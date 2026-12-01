package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidNodeID      = errors.New("invalid node id")
	ErrInvalidLimit       = errors.New("invalid quota limit")
	ErrInvalidVersion     = errors.New("invalid snapshot version")
	ErrStaleVersion       = errors.New("snapshot version did not advance")
	ErrSnapshotLimit      = errors.New("snapshot history limit reached")
	ErrNoSnapshot         = errors.New("node has no quota snapshot")
	ErrSnapshotNotFound   = errors.New("quota snapshot not found")
	ErrInvalidAmount      = errors.New("invalid deduction amount")
	ErrInvalidUsage       = errors.New("invalid reported usage")
	ErrUsageRegression    = errors.New("reported usage moved backwards")
	ErrNodeNotFound       = errors.New("node not found")
	ErrNodeFrozen         = errors.New("node frozen by reconciliation")
	ErrNoUsageReport      = errors.New("node has no usage report")
	ErrNoDeviation        = errors.New("node has no deviation to correct")
	ErrCorrectionNotFound = errors.New("correction order not found")
	ErrCorrectionState    = errors.New("correction order state conflict")
	ErrCorrectionOpen     = errors.New("node still has open corrections")
	ErrBadSnapshot        = errors.New("malformed quota ledger snapshot")
)

// Node states.
const (
	NodeStateActive = "active"
	NodeStateFrozen = "frozen"
)

// Snapshot states.
const (
	SnapshotStateIssued     = "issued"
	SnapshotStateReconciled = "reconciled"
	SnapshotStateSuperseded = "superseded"
)

// Reconciliation kinds.
const (
	ReconcileAligned      = "aligned"
	ReconcileOveruse      = "over_use"
	ReconcileUnderuse     = "under_use"
	ReconcileVersionDrift = "version_drift"
)

// Correction order states.
const (
	CorrectionGenerated = "generated"
	CorrectionConfirmed = "confirmed"
	CorrectionClosed    = "closed"
)

// ReconciliationConfig carries the deviation thresholds.
type ReconciliationConfig struct {
	OveruseThreshold    int64
	UnderuseThreshold   int64
	MaxSnapshotsPerNode int
}

// QuotaSnapshot is one quota grant pushed from the centre to a node.
type QuotaSnapshot struct {
	NodeID       string
	Limit        int64
	Version      int
	State        string
	IssuedAt     time.Time
	ReconciledAt time.Time
}

// NodeUsage is the node-local ledger of the current snapshot.
type NodeUsage struct {
	NodeID   string
	Version  int
	Limit    int64
	Deducted int64
	Reported int64
	Frozen   bool
}

// UsageReport is the centre-side view of one reported cumulative usage.
type UsageReport struct {
	NodeID    string
	Version   int
	Limit     int64
	Reported  int64
	Deviation int64
	Kind      string
	Duplicate bool
}

// Reconciliation is the single verdict of one node against its current snapshot.
type Reconciliation struct {
	NodeID       string
	Version      int
	Limit        int64
	Reported     int64
	Deviation    int64
	Kind         string
	Frozen       bool
	OrderID      string
	ReconciledAt time.Time
	Duplicate    bool
}

// NodeState describes whether a node may keep spending quota.
type NodeState struct {
	NodeID       string
	State        string
	FrozenAt     time.Time
	CorrectionID string
}

// CorrectionOrder is the bookkeeping task opened for a frozen node.
type CorrectionOrder struct {
	OrderID     string
	NodeID      string
	Version     int
	Deviation   int64
	Kind        string
	State       string
	CreatedAt   time.Time
	ConfirmedAt time.Time
	ClosedAt    time.Time
}

// ReqQuotaReconciliationGuard reconciles centre quota snapshots with node usage.
type ReqQuotaReconciliationGuard struct {
	cfg ReconciliationConfig
}

// NewReqQuotaReconciliationGuard builds an empty reconciliation ledger.
func NewReqQuotaReconciliationGuard(cfg ReconciliationConfig) *ReqQuotaReconciliationGuard {
	return &ReqQuotaReconciliationGuard{cfg: cfg}
}

// Config returns the thresholds the guard was built with.
func (r *ReqQuotaReconciliationGuard) Config() ReconciliationConfig {
	return r.cfg
}

// SetNow moves the clock used for freeze and correction timestamps.
func (r *ReqQuotaReconciliationGuard) SetNow(now time.Time) {
}

// IssueSnapshot pushes a newer quota snapshot to a node.
func (r *ReqQuotaReconciliationGuard) IssueSnapshot(nodeID string, limit int64, version int) (QuotaSnapshot, error) {
	return QuotaSnapshot{}, errNotImplemented
}

// DeductLocal records a local quota deduction on a node.
func (r *ReqQuotaReconciliationGuard) DeductLocal(nodeID string, amount int64) (NodeUsage, error) {
	return NodeUsage{}, errNotImplemented
}

// ReportUsage reports cumulative usage under one snapshot version.
func (r *ReqQuotaReconciliationGuard) ReportUsage(nodeID string, version int, used int64) (UsageReport, error) {
	return UsageReport{}, errNotImplemented
}

// Reconcile compares the latest report with the current snapshot.
func (r *ReqQuotaReconciliationGuard) Reconcile(nodeID string) (Reconciliation, error) {
	return Reconciliation{}, errNotImplemented
}

// FreezeNode stops a node from spending quota.
func (r *ReqQuotaReconciliationGuard) FreezeNode(nodeID string) (NodeState, error) {
	return NodeState{}, errNotImplemented
}

// UnfreezeNode restores a node once all corrections are closed.
func (r *ReqQuotaReconciliationGuard) UnfreezeNode(nodeID string) (NodeState, error) {
	return NodeState{}, errNotImplemented
}

// GenerateCorrection opens or returns the correction order of a frozen node.
func (r *ReqQuotaReconciliationGuard) GenerateCorrection(nodeID string) (CorrectionOrder, error) {
	return CorrectionOrder{}, errNotImplemented
}

// ConfirmCorrection acknowledges a generated correction order.
func (r *ReqQuotaReconciliationGuard) ConfirmCorrection(orderID string) (CorrectionOrder, error) {
	return CorrectionOrder{}, errNotImplemented
}

// CloseCorrection closes a confirmed correction order.
func (r *ReqQuotaReconciliationGuard) CloseCorrection(orderID string) (CorrectionOrder, error) {
	return CorrectionOrder{}, errNotImplemented
}

// NodeState returns the current state of a node.
func (r *ReqQuotaReconciliationGuard) NodeState(nodeID string) (NodeState, error) {
	return NodeState{}, errNotImplemented
}

// SnapshotHistory lists all quota snapshots of a node in issue order.
func (r *ReqQuotaReconciliationGuard) SnapshotHistory(nodeID string) []QuotaSnapshot {
	return nil
}

// Corrections lists the correction orders of a node in creation order.
func (r *ReqQuotaReconciliationGuard) Corrections(nodeID string) []CorrectionOrder {
	return nil
}

// ExportLedger serializes nodes, snapshots, usage, reconciliations and corrections.
func (r *ReqQuotaReconciliationGuard) ExportLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// RestoreLedger replaces the ledger with a previously exported snapshot.
func (r *ReqQuotaReconciliationGuard) RestoreLedger(data []byte) error {
	return errNotImplemented
}
