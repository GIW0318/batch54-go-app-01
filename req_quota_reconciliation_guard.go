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

const (
	ledgerFormatID      = "gsb/batch54-go-app-req-04/quota-reconciliation-ledger"
	ledgerSchemaVersion = 1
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

// reportEntry is one accepted cumulative usage report for one snapshot version.
type reportEntry struct {
	Used int64     `json:"used"`
	At   time.Time `json:"at"`
}

// reportRef points at the most recent non-duplicate report across all versions.
type reportRef struct {
	Version int       `json:"version"`
	Used    int64     `json:"used"`
	At      time.Time `json:"at"`
}

// nodeLedger is the mutable per-node account. Every field is touched only
// while the guard mutex is held.
type nodeLedger struct {
	ID            string                  `json:"id"`
	State         string                  `json:"state"`
	FrozenAt      time.Time               `json:"frozen_at"`
	FreezeOrderID string                  `json:"freeze_order_id"`
	CurrentVer    int                     `json:"current_version"`
	Snapshots     []*QuotaSnapshot        `json:"snapshots"`
	Deductions    map[int]int64           `json:"deductions"`
	Reports       map[int][]*reportEntry  `json:"reports"`
	Latest        *reportRef              `json:"latest"`
	Recons        map[int]*Reconciliation `json:"reconciliations"`
	OrderIDs      []string                `json:"order_ids"`
}

// ledgerFile is the portable export/restore envelope.
type ledgerFile struct {
	Format        string                      `json:"format"`
	SchemaVersion int                         `json:"schema_version"`
	ExportedAt    time.Time                   `json:"exported_at"`
	OrderSeq      int                         `json:"order_seq"`
	Nodes         []*nodeLedger               `json:"nodes"`
	Orders        map[string]*CorrectionOrder `json:"orders"`
}

// ReqQuotaReconciliationGuard reconciles centre quota snapshots with node usage.
type ReqQuotaReconciliationGuard struct {
	cfg      ReconciliationConfig
	mu       sync.Mutex
	now      time.Time
	nodes    map[string]*nodeLedger
	orders   map[string]*CorrectionOrder
	orderSeq int
}

// NewReqQuotaReconciliationGuard builds an empty reconciliation ledger.
func NewReqQuotaReconciliationGuard(cfg ReconciliationConfig) *ReqQuotaReconciliationGuard {
	return &ReqQuotaReconciliationGuard{
		cfg:    cfg,
		nodes:  make(map[string]*nodeLedger),
		orders: make(map[string]*CorrectionOrder),
	}
}

// Config returns the thresholds the guard was built with.
func (r *ReqQuotaReconciliationGuard) Config() ReconciliationConfig {
	return r.cfg
}

// SetNow moves the clock used for freeze and correction timestamps.
func (r *ReqQuotaReconciliationGuard) SetNow(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
}

// clock returns the injected clock or the wall clock when none was set.
// Callers must hold r.mu.
func (r *ReqQuotaReconciliationGuard) clock() time.Time {
	if !r.now.IsZero() {
		return r.now
	}
	return time.Now()
}

// currentSnapshot returns the newest (current) snapshot of a node.
// Callers must hold r.mu.
func (n *nodeLedger) currentSnapshot() *QuotaSnapshot {
	if len(n.Snapshots) == 0 {
		return nil
	}
	return n.Snapshots[len(n.Snapshots)-1]
}

// snapshotByVersion finds a retained snapshot of the given version.
// Callers must hold r.mu.
func (n *nodeLedger) snapshotByVersion(version int) *QuotaSnapshot {
	for _, snapshot := range n.Snapshots {
		if snapshot.Version == version {
			return snapshot
		}
	}
	return nil
}

// lastReport returns the latest accepted report entry for one version.
// Callers must hold r.mu.
func (n *nodeLedger) lastReport(version int) *reportEntry {
	entries := n.Reports[version]
	if len(entries) == 0 {
		return nil
	}
	return entries[len(entries)-1]
}

// classifyReceipt labels a report receipt with inclusive boundaries: a
// deviation exactly on a threshold already carries the over_use/under_use
// label so the centre can see the edge condition.
// Callers must hold r.mu.
func (r *ReqQuotaReconciliationGuard) classifyReceipt(limit, reported int64) (int64, string) {
	deviation := reported - limit
	switch {
	case deviation >= r.cfg.OveruseThreshold:
		return deviation, ReconcileOveruse
	case deviation <= -r.cfg.UnderuseThreshold:
		return deviation, ReconcileUnderuse
	default:
		return deviation, ReconcileAligned
	}
}

// classifyReconciliation applies the governance boundary strictly: only a
// deviation that exceeds a threshold freezes a node and opens a correction;
// a deviation sitting exactly on a threshold stays within range and aligned.
// Callers must hold r.mu.
func (r *ReqQuotaReconciliationGuard) classifyReconciliation(limit, reported int64) (int64, string) {
	deviation := reported - limit
	switch {
	case deviation > r.cfg.OveruseThreshold:
		return deviation, ReconcileOveruse
	case deviation < -r.cfg.UnderuseThreshold:
		return deviation, ReconcileUnderuse
	default:
		return deviation, ReconcileAligned
	}
}

// newOrderLocked allocates and registers a correction order.
// Callers must hold r.mu and the node must exist.
func (r *ReqQuotaReconciliationGuard) newOrderLocked(node *nodeLedger, version int, deviation int64, kind string, at time.Time) *CorrectionOrder {
	r.orderSeq++
	order := &CorrectionOrder{
		OrderID:   fmt.Sprintf("COR-%06d", r.orderSeq),
		NodeID:    node.ID,
		Version:   version,
		Deviation: deviation,
		Kind:      kind,
		State:     CorrectionGenerated,
		CreatedAt: at,
	}
	r.orders[order.OrderID] = order
	node.OrderIDs = append(node.OrderIDs, order.OrderID)
	return order
}

// hasOpenCorrectionLocked reports whether the node has a non-closed order.
// Callers must hold r.mu.
func (r *ReqQuotaReconciliationGuard) hasOpenCorrectionLocked(node *nodeLedger) bool {
	for _, orderID := range node.OrderIDs {
		if order := r.orders[orderID]; order != nil && order.State != CorrectionClosed {
			return true
		}
	}
	return false
}

// latestReconciliationLocked returns the conclusion with the highest version.
// Callers must hold r.mu.
func (n *nodeLedger) latestReconciliationLocked() *Reconciliation {
	var latest *Reconciliation
	for _, reconciliation := range n.Recons {
		if latest == nil || reconciliation.Version > latest.Version {
			latest = reconciliation
		}
	}
	return latest
}

// nodeStateLocked builds the public NodeState value.
// Callers must hold r.mu.
func (r *ReqQuotaReconciliationGuard) nodeStateLocked(node *nodeLedger) NodeState {
	return NodeState{
		NodeID:       node.ID,
		State:        node.State,
		FrozenAt:     node.FrozenAt,
		CorrectionID: node.FreezeOrderID,
	}
}

// IssueSnapshot pushes a newer quota snapshot to a node.
func (r *ReqQuotaReconciliationGuard) IssueSnapshot(nodeID string, limit int64, version int) (QuotaSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if strings.TrimSpace(nodeID) == "" {
		return QuotaSnapshot{}, ErrInvalidNodeID
	}
	if limit <= 0 {
		return QuotaSnapshot{}, ErrInvalidLimit
	}
	if version <= 0 {
		return QuotaSnapshot{}, ErrInvalidVersion
	}

	node := r.nodes[nodeID]
	if node != nil {
		if current := node.currentSnapshot(); current != nil && version <= current.Version {
			return QuotaSnapshot{}, ErrStaleVersion
		}
		if r.cfg.MaxSnapshotsPerNode > 0 && len(node.Snapshots) >= r.cfg.MaxSnapshotsPerNode {
			return QuotaSnapshot{}, ErrSnapshotLimit
		}
		for _, snapshot := range node.Snapshots {
			snapshot.State = SnapshotStateSuperseded
		}
	} else {
		node = &nodeLedger{
			ID:         nodeID,
			State:      NodeStateActive,
			Snapshots:  make([]*QuotaSnapshot, 0),
			Deductions: make(map[int]int64),
			Reports:    make(map[int][]*reportEntry),
			Recons:     make(map[int]*Reconciliation),
			OrderIDs:   make([]string, 0),
		}
		r.nodes[nodeID] = node
	}

	snapshot := &QuotaSnapshot{
		NodeID:   nodeID,
		Limit:    limit,
		Version:  version,
		State:    SnapshotStateIssued,
		IssuedAt: r.clock(),
	}
	node.Snapshots = append(node.Snapshots, snapshot)
	node.CurrentVer = version

	return *snapshot, nil
}

// DeductLocal records a local quota deduction on a node.
func (r *ReqQuotaReconciliationGuard) DeductLocal(nodeID string, amount int64) (NodeUsage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	node := r.nodes[nodeID]
	current := (*QuotaSnapshot)(nil)
	if node != nil {
		current = node.currentSnapshot()
	}
	if current == nil {
		return NodeUsage{}, ErrNoSnapshot
	}
	if amount <= 0 {
		return NodeUsage{}, ErrInvalidAmount
	}
	if node.State == NodeStateFrozen {
		return NodeUsage{}, ErrNodeFrozen
	}

	node.Deductions[current.Version] += amount

	var reported int64
	if last := node.lastReport(current.Version); last != nil {
		reported = last.Used
	}

	return NodeUsage{
		NodeID:   nodeID,
		Version:  current.Version,
		Limit:    current.Limit,
		Deducted: node.Deductions[current.Version],
		Reported: reported,
		Frozen:   node.State == NodeStateFrozen,
	}, nil
}

// ReportUsage reports cumulative usage under one snapshot version.
func (r *ReqQuotaReconciliationGuard) ReportUsage(nodeID string, version int, used int64) (UsageReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	node := r.nodes[nodeID]
	var snapshot *QuotaSnapshot
	if node != nil {
		snapshot = node.snapshotByVersion(version)
	}
	if snapshot == nil {
		return UsageReport{}, ErrSnapshotNotFound
	}
	if used < 0 {
		return UsageReport{}, ErrInvalidUsage
	}

	last := node.lastReport(version)
	if last != nil && used < last.Used {
		return UsageReport{}, ErrUsageRegression
	}

	deviation, kind := r.classifyReceipt(snapshot.Limit, used)
	receipt := UsageReport{
		NodeID:    nodeID,
		Version:   version,
		Limit:     snapshot.Limit,
		Reported:  used,
		Deviation: deviation,
		Kind:      kind,
	}

	if last != nil && used == last.Used {
		// Idempotent re-delivery of the same cumulative value.
		receipt.Duplicate = true
		return receipt, nil
	}

	entry := &reportEntry{Used: used, At: r.clock()}
	node.Reports[version] = append(node.Reports[version], entry)
	node.Latest = &reportRef{Version: version, Used: used, At: entry.At}

	return receipt, nil
}

// Reconcile compares the latest report with the current snapshot.
func (r *ReqQuotaReconciliationGuard) Reconcile(nodeID string) (Reconciliation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	node := r.nodes[nodeID]
	current := (*QuotaSnapshot)(nil)
	if node != nil {
		current = node.currentSnapshot()
	}
	if node == nil || current == nil {
		return Reconciliation{}, ErrNodeNotFound
	}
	if node.Latest == nil {
		return Reconciliation{}, ErrNoUsageReport
	}

	// One verdict per node and current snapshot version; repeats are idempotent.
	if existing, ok := node.Recons[current.Version]; ok {
		duplicate := *existing
		duplicate.Duplicate = true
		return duplicate, nil
	}

	reconciledAt := r.clock()
	deviation := node.Latest.Used - current.Limit

	kind := ReconcileAligned
	if node.Latest.Version != current.Version {
		// Version drift dominates the numeric comparison: a stale-version
		// report is never folded into the current snapshot's accounting.
		kind = ReconcileVersionDrift
	} else {
		_, kind = r.classifyReconciliation(current.Limit, node.Latest.Used)
	}

	reconciliation := Reconciliation{
		NodeID:       nodeID,
		Version:      current.Version,
		Limit:        current.Limit,
		Reported:     node.Latest.Used,
		Deviation:    deviation,
		Kind:         kind,
		ReconciledAt: reconciledAt,
	}

	current.State = SnapshotStateReconciled
	current.ReconciledAt = reconciledAt

	if kind == ReconcileAligned {
		node.Recons[current.Version] = &reconciliation
		return reconciliation, nil
	}

	// Verdict, freeze and correction order are committed in the same critical
	// section so per-node reconciliation and order creation cannot interleave.
	order := r.newOrderLocked(node, current.Version, deviation, kind, reconciledAt)
	reconciliation.Frozen = true
	reconciliation.OrderID = order.OrderID

	if node.State != NodeStateFrozen {
		node.State = NodeStateFrozen
		node.FrozenAt = reconciledAt
	}
	node.FreezeOrderID = order.OrderID

	node.Recons[current.Version] = &reconciliation
	return reconciliation, nil
}

// FreezeNode stops a node from spending quota.
func (r *ReqQuotaReconciliationGuard) FreezeNode(nodeID string) (NodeState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	node := r.nodes[nodeID]
	if node == nil {
		return NodeState{}, ErrNodeNotFound
	}
	if node.State != NodeStateFrozen {
		node.State = NodeStateFrozen
		node.FrozenAt = r.clock()
		// An explicit freeze carries no reconciliation correction.
		node.FreezeOrderID = ""
	}
	return r.nodeStateLocked(node), nil
}

// UnfreezeNode restores a node once all corrections are closed.
func (r *ReqQuotaReconciliationGuard) UnfreezeNode(nodeID string) (NodeState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	node := r.nodes[nodeID]
	if node == nil {
		return NodeState{}, ErrNodeNotFound
	}
	if r.hasOpenCorrectionLocked(node) {
		return NodeState{}, ErrCorrectionOpen
	}

	node.State = NodeStateActive
	node.FrozenAt = time.Time{}
	node.FreezeOrderID = ""
	return r.nodeStateLocked(node), nil
}

// GenerateCorrection opens or returns the correction order of a frozen node.
func (r *ReqQuotaReconciliationGuard) GenerateCorrection(nodeID string) (CorrectionOrder, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	node := r.nodes[nodeID]
	if node == nil {
		return CorrectionOrder{}, ErrNodeNotFound
	}

	// The reconciliation path already creates the order; this call returns it
	// idempotently. A closed order for the same verdict must not be reopened.
	if latest := node.latestReconciliationLocked(); latest != nil && latest.OrderID != "" {
		if order := r.orders[latest.OrderID]; order != nil && order.State != CorrectionClosed {
			return *order, nil
		}
	}

	// Fallback for any other in-flight order of the node.
	for i := len(node.OrderIDs) - 1; i >= 0; i-- {
		if order := r.orders[node.OrderIDs[i]]; order != nil && order.State != CorrectionClosed {
			return *order, nil
		}
	}

	// A frozen node with an actionable verdict but no order yet gets one.
	if latest := node.latestReconciliationLocked(); latest != nil &&
		latest.Kind != ReconcileAligned && latest.OrderID == "" &&
		node.State == NodeStateFrozen {
		order := r.newOrderLocked(node, latest.Version, latest.Deviation, latest.Kind, r.clock())
		latest.OrderID = order.OrderID
		latest.Frozen = true
		node.FreezeOrderID = order.OrderID
		return *order, nil
	}

	return CorrectionOrder{}, ErrNoDeviation
}

// ConfirmCorrection acknowledges a generated correction order.
func (r *ReqQuotaReconciliationGuard) ConfirmCorrection(orderID string) (CorrectionOrder, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	order := r.orders[orderID]
	if order == nil {
		return CorrectionOrder{}, ErrCorrectionNotFound
	}
	if order.State != CorrectionGenerated {
		return CorrectionOrder{}, ErrCorrectionState
	}

	order.State = CorrectionConfirmed
	order.ConfirmedAt = r.clock()
	return *order, nil
}

// CloseCorrection closes a confirmed correction order.
func (r *ReqQuotaReconciliationGuard) CloseCorrection(orderID string) (CorrectionOrder, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	order := r.orders[orderID]
	if order == nil {
		return CorrectionOrder{}, ErrCorrectionNotFound
	}
	if order.State != CorrectionConfirmed {
		return CorrectionOrder{}, ErrCorrectionState
	}

	order.State = CorrectionClosed
	order.ClosedAt = r.clock()
	return *order, nil
}

// NodeState returns the current state of a node.
func (r *ReqQuotaReconciliationGuard) NodeState(nodeID string) (NodeState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	node := r.nodes[nodeID]
	if node == nil {
		return NodeState{}, ErrNodeNotFound
	}
	return r.nodeStateLocked(node), nil
}

// SnapshotHistory lists all quota snapshots of a node in issue order.
func (r *ReqQuotaReconciliationGuard) SnapshotHistory(nodeID string) []QuotaSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()

	node := r.nodes[nodeID]
	if node == nil {
		return nil
	}
	history := make([]QuotaSnapshot, 0, len(node.Snapshots))
	for _, snapshot := range node.Snapshots {
		history = append(history, *snapshot)
	}
	return history
}

// Corrections lists the correction orders of a node in creation order.
func (r *ReqQuotaReconciliationGuard) Corrections(nodeID string) []CorrectionOrder {
	r.mu.Lock()
	defer r.mu.Unlock()

	node := r.nodes[nodeID]
	if node == nil {
		return nil
	}
	orders := make([]CorrectionOrder, 0, len(node.OrderIDs))
	for _, orderID := range node.OrderIDs {
		if order := r.orders[orderID]; order != nil {
			orders = append(orders, *order)
		}
	}
	return orders
}

// ExportLedger serializes nodes, snapshots, usage, reconciliations and corrections.
func (r *ReqQuotaReconciliationGuard) ExportLedger() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	payload := &ledgerFile{
		Format:        ledgerFormatID,
		SchemaVersion: ledgerSchemaVersion,
		ExportedAt:    r.clock(),
		OrderSeq:      r.orderSeq,
		Nodes:         make([]*nodeLedger, 0, len(r.nodes)),
		Orders:        make(map[string]*CorrectionOrder, len(r.orders)),
	}

	nodeIDs := make([]string, 0, len(r.nodes))
	for nodeID := range r.nodes {
		nodeIDs = append(nodeIDs, nodeID)
	}
	sort.Strings(nodeIDs)
	for _, nodeID := range nodeIDs {
		payload.Nodes = append(payload.Nodes, r.nodes[nodeID])
	}
	for orderID, order := range r.orders {
		payload.Orders[orderID] = order
	}

	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// RestoreLedger replaces the ledger with a previously exported snapshot.
// The payload is fully decoded and validated before the live ledger is
// touched, so a corrupt payload leaves the current accounts intact.
func (r *ReqQuotaReconciliationGuard) RestoreLedger(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	var payload ledgerFile
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Format != ledgerFormatID || payload.SchemaVersion != ledgerSchemaVersion {
		return ErrBadSnapshot
	}
	if err := validateLedgerPayload(&payload); err != nil {
		return ErrBadSnapshot
	}

	nodes := make(map[string]*nodeLedger, len(payload.Nodes))
	for _, node := range payload.Nodes {
		nodes[node.ID] = node
	}
	orders := payload.Orders
	if orders == nil {
		orders = make(map[string]*CorrectionOrder)
	}

	// Atomic swap: validation succeeded, so the replacement is complete.
	r.nodes = nodes
	r.orders = orders
	r.orderSeq = payload.OrderSeq
	return nil
}

// validateLedgerPayload checks the envelope's internal consistency. It never
// mutates the decoded payload.
func validateLedgerPayload(payload *ledgerFile) error {
	if payload == nil {
		return errors.New("nil ledger payload")
	}

	orderOwner := make(map[string]string)
	for _, node := range payload.Nodes {
		if node == nil || strings.TrimSpace(node.ID) == "" {
			return errors.New("node missing id")
		}
		switch node.State {
		case NodeStateActive, NodeStateFrozen:
		default:
			return errors.New("invalid node state")
		}

		if len(node.Snapshots) == 0 {
			return errors.New("node without snapshots")
		}

		previousVersion := 0
		for index, snapshot := range node.Snapshots {
			if snapshot == nil || snapshot.NodeID != node.ID {
				return errors.New("snapshot node mismatch")
			}
			if snapshot.Version <= 0 || snapshot.Limit <= 0 {
				return errors.New("invalid snapshot fields")
			}
			if snapshot.Version <= previousVersion {
				return errors.New("snapshot versions not strictly increasing")
			}
			previousVersion = snapshot.Version
			switch snapshot.State {
			case SnapshotStateIssued, SnapshotStateReconciled, SnapshotStateSuperseded:
			default:
				return errors.New("invalid snapshot state")
			}
			if index < len(node.Snapshots)-1 && snapshot.State != SnapshotStateSuperseded {
				return errors.New("older snapshot not superseded")
			}
		}

		current := node.Snapshots[len(node.Snapshots)-1]
		if node.CurrentVer != current.Version || current.State == SnapshotStateSuperseded {
			return errors.New("current snapshot mismatch")
		}

		lastReported := make(map[int]int64)
		for version, entries := range node.Reports {
			if node.snapshotByVersion(version) == nil {
				return errors.New("report for unknown snapshot version")
			}
			havePrevious := false
			var previousUsed int64
			for _, entry := range entries {
				if entry == nil || entry.Used < 0 {
					return errors.New("invalid report entry")
				}
				if havePrevious && entry.Used < previousUsed {
					return errors.New("report sequence regressed")
				}
				previousUsed = entry.Used
				havePrevious = true
			}
			if havePrevious {
				lastReported[version] = previousUsed
			}
		}

		if node.Latest != nil {
			if node.snapshotByVersion(node.Latest.Version) == nil {
				return errors.New("latest report references unknown version")
			}
			last, ok := lastReported[node.Latest.Version]
			if !ok || last != node.Latest.Used {
				return errors.New("latest report pointer inconsistent")
			}
		}

		for version, deducted := range node.Deductions {
			if node.snapshotByVersion(version) == nil || deducted < 0 {
				return errors.New("invalid deduction ledger")
			}
		}

		for version, reconciliation := range node.Recons {
			if reconciliation == nil || reconciliation.NodeID != node.ID || reconciliation.Version != version {
				return errors.New("reconciliation key mismatch")
			}
			if node.snapshotByVersion(version) == nil {
				return errors.New("reconciliation for unknown version")
			}
			switch reconciliation.Kind {
			case ReconcileAligned, ReconcileOveruse, ReconcileUnderuse, ReconcileVersionDrift:
			default:
				return errors.New("invalid reconciliation kind")
			}
			if reconciliation.Kind == ReconcileAligned {
				if reconciliation.Frozen || reconciliation.OrderID != "" {
					return errors.New("aligned reconciliation carries an order")
				}
			} else if !reconciliation.Frozen || reconciliation.OrderID == "" {
				return errors.New("actionable reconciliation missing freeze/order")
			}
		}

		openOrders := 0
		for _, orderID := range node.OrderIDs {
			order := payload.Orders[orderID]
			if order == nil || order.OrderID != orderID {
				return errors.New("node order list references missing order")
			}
			if order.NodeID != node.ID || node.snapshotByVersion(order.Version) == nil {
				return errors.New("order belongs to another node/version")
			}
			switch order.State {
			case CorrectionGenerated, CorrectionConfirmed, CorrectionClosed:
			default:
				return errors.New("invalid correction state")
			}
			switch order.State {
			case CorrectionGenerated:
				if !order.ConfirmedAt.IsZero() || !order.ClosedAt.IsZero() {
					return errors.New("generated order has lifecycle timestamps")
				}
			case CorrectionConfirmed:
				if order.ConfirmedAt.IsZero() || !order.ClosedAt.IsZero() {
					return errors.New("confirmed order lifecycle timestamps inconsistent")
				}
			case CorrectionClosed:
				if order.ConfirmedAt.IsZero() || order.ClosedAt.IsZero() || order.ClosedAt.Before(order.ConfirmedAt) {
					return errors.New("closed order lifecycle timestamps inconsistent")
				}
			}
			if order.State != CorrectionClosed {
				openOrders++
			}
			orderOwner[orderID] = node.ID
		}

		// Active nodes cannot carry in-flight corrections; frozen nodes keep
		// their freeze even when every order is already closed but not unfrozen.
		if node.State == NodeStateActive && openOrders > 0 {
			return errors.New("active node with open corrections")
		}
		if node.FreezeOrderID != "" {
			order := payload.Orders[node.FreezeOrderID]
			if order == nil || order.NodeID != node.ID || node.State != NodeStateFrozen {
				return errors.New("freeze order link inconsistent")
			}
		}
	}

	for orderID, order := range payload.Orders {
		if order == nil || order.OrderID != orderID {
			return errors.New("global order map key mismatch")
		}
		owner, listed := orderOwner[orderID]
		if !listed || order.NodeID != owner {
			return errors.New("order not listed by its node")
		}
	}
	if payload.OrderSeq < 0 {
		return errors.New("negative order sequence")
	}
	return nil
}
