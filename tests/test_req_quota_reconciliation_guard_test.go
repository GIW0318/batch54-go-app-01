package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-req-04"
)

var quotaBaseTime = time.Date(2026, 9, 9, 8, 0, 0, 0, time.UTC)

func newReconciliationGuard() *impl.ReqQuotaReconciliationGuard {
	return impl.NewReqQuotaReconciliationGuard(impl.ReconciliationConfig{
		OveruseThreshold:    2,
		UnderuseThreshold:   5,
		MaxSnapshotsPerNode: 5,
	})
}

func newCappedGuard(maxSnapshots int) *impl.ReqQuotaReconciliationGuard {
	return impl.NewReqQuotaReconciliationGuard(impl.ReconciliationConfig{
		OveruseThreshold:    2,
		UnderuseThreshold:   5,
		MaxSnapshotsPerNode: maxSnapshots,
	})
}

func mustIssueSnapshot(t *testing.T, guard *impl.ReqQuotaReconciliationGuard, nodeID string, limit int64, version int) impl.QuotaSnapshot {
	t.Helper()
	snapshot, err := guard.IssueSnapshot(nodeID, limit, version)
	if err != nil {
		t.Fatalf("IssueSnapshot(%q,%d,%d) failed: %v", nodeID, limit, version, err)
	}
	return snapshot
}

func mustDeductLocal(t *testing.T, guard *impl.ReqQuotaReconciliationGuard, nodeID string, amount int64) impl.NodeUsage {
	t.Helper()
	usage, err := guard.DeductLocal(nodeID, amount)
	if err != nil {
		t.Fatalf("DeductLocal(%q,%d) failed: %v", nodeID, amount, err)
	}
	return usage
}

func mustReportUsage(t *testing.T, guard *impl.ReqQuotaReconciliationGuard, nodeID string, version int, used int64) impl.UsageReport {
	t.Helper()
	report, err := guard.ReportUsage(nodeID, version, used)
	if err != nil {
		t.Fatalf("ReportUsage(%q,%d,%d) failed: %v", nodeID, version, used, err)
	}
	return report
}

func mustReconcile(t *testing.T, guard *impl.ReqQuotaReconciliationGuard, nodeID string) impl.Reconciliation {
	t.Helper()
	result, err := guard.Reconcile(nodeID)
	if err != nil {
		t.Fatalf("Reconcile(%q) failed: %v", nodeID, err)
	}
	return result
}

func orderByID(t *testing.T, guard *impl.ReqQuotaReconciliationGuard, nodeID, orderID string) impl.CorrectionOrder {
	t.Helper()
	for _, order := range guard.Corrections(nodeID) {
		if order.OrderID == orderID {
			return order
		}
	}
	t.Fatalf("correction %q not present for node %q", orderID, nodeID)
	return impl.CorrectionOrder{}
}

func TestIssueSnapshotCreatesNode(t *testing.T) {
	guard := newReconciliationGuard()
	guard.SetNow(quotaBaseTime)

	snapshot := mustIssueSnapshot(t, guard, "node-a", 10, 1)
	if snapshot.NodeID != "node-a" || snapshot.Limit != 10 || snapshot.Version != 1 {
		t.Fatalf("snapshot = %+v, want node-a limit 10 version 1", snapshot)
	}
	if snapshot.State != impl.SnapshotStateIssued {
		t.Fatalf("snapshot state = %q, want issued", snapshot.State)
	}
	if !snapshot.IssuedAt.Equal(quotaBaseTime) {
		t.Fatalf("issued at = %v, want %v", snapshot.IssuedAt, quotaBaseTime)
	}
	state, err := guard.NodeState("node-a")
	if err != nil || state.State != impl.NodeStateActive {
		t.Fatalf("node state = %+v/%v, want active", state, err)
	}
	if _, err := guard.IssueSnapshot("node-a", 10, 1); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("duplicate version error = %v, want ErrStaleVersion", err)
	}
	if _, err := guard.IssueSnapshot("node-a", 10, 0); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("zero version error = %v, want ErrInvalidVersion", err)
	}
	if _, err := guard.IssueSnapshot("  ", 10, 1); !errors.Is(err, impl.ErrInvalidNodeID) {
		t.Fatalf("blank node error = %v, want ErrInvalidNodeID", err)
	}
	if _, err := guard.IssueSnapshot("node-b", 0, 1); !errors.Is(err, impl.ErrInvalidLimit) {
		t.Fatalf("zero limit error = %v, want ErrInvalidLimit", err)
	}
}

func TestIssueNewSnapshotSupersedesOld(t *testing.T) {
	guard := newReconciliationGuard()
	guard.SetNow(quotaBaseTime)
	mustIssueSnapshot(t, guard, "node-a", 10, 1)
	mustDeductLocal(t, guard, "node-a", 3)
	mustReportUsage(t, guard, "node-a", 1, 3)

	guard.SetNow(quotaBaseTime.Add(5 * time.Minute))
	mustIssueSnapshot(t, guard, "node-a", 8, 2)
	history := guard.SnapshotHistory("node-a")
	if len(history) != 2 {
		t.Fatalf("snapshot history length = %d, want 2", len(history))
	}
	if history[0].Version != 1 || history[0].State != impl.SnapshotStateSuperseded {
		t.Fatalf("history[0] = %+v, want version 1 superseded", history[0])
	}
	if history[1].Version != 2 || history[1].State != impl.SnapshotStateIssued || history[1].Limit != 8 {
		t.Fatalf("history[1] = %+v, want version 2 issued limit 8", history[1])
	}
	usage := mustDeductLocal(t, guard, "node-a", 2)
	if usage.Version != 2 || usage.Deducted != 2 || usage.Limit != 8 {
		t.Fatalf("usage after new snapshot = %+v, want version 2 deducted 2 limit 8", usage)
	}
	state, _ := guard.NodeState("node-a")
	if state.State != impl.NodeStateActive {
		t.Fatalf("node state after new snapshot = %q, want active", state.State)
	}
}

func TestDeductLocalRequiresSnapshotAndPositiveAmount(t *testing.T) {
	guard := newReconciliationGuard()
	guard.SetNow(quotaBaseTime)

	if _, err := guard.DeductLocal("node-a", 1); !errors.Is(err, impl.ErrNoSnapshot) {
		t.Fatalf("deduct without snapshot error = %v, want ErrNoSnapshot", err)
	}
	mustIssueSnapshot(t, guard, "node-a", 10, 1)
	if _, err := guard.DeductLocal("node-a", 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero deduct error = %v, want ErrInvalidAmount", err)
	}
	if _, err := guard.DeductLocal("node-a", -1); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("negative deduct error = %v, want ErrInvalidAmount", err)
	}
	usage := mustDeductLocal(t, guard, "node-a", 4)
	if usage.Deducted != 4 || usage.Reported != 0 || usage.Frozen {
		t.Fatalf("usage = %+v, want deducted 4 reported 0 active", usage)
	}
}

func TestDeductLocalBeyondLimitAllowed(t *testing.T) {
	guard := newReconciliationGuard()
	guard.SetNow(quotaBaseTime)
	mustIssueSnapshot(t, guard, "node-a", 10, 1)

	usage := mustDeductLocal(t, guard, "node-a", 12)
	if usage.Deducted != 12 || usage.Limit != 10 {
		t.Fatalf("usage = %+v, want local deduction 12 against limit 10", usage)
	}
	if usage.Frozen {
		t.Fatal("local overrun froze the node before reconciliation")
	}
	report := mustReportUsage(t, guard, "node-a", 1, 12)
	if report.Deviation != 2 || report.Kind != impl.ReconcileOveruse {
		t.Fatalf("report = %+v, want deviation 2 over_use", report)
	}
}

func TestReportUsageValidates(t *testing.T) {
	guard := newReconciliationGuard()
	guard.SetNow(quotaBaseTime)
	mustIssueSnapshot(t, guard, "node-a", 10, 1)

	if _, err := guard.ReportUsage("node-a", 2, 5); !errors.Is(err, impl.ErrSnapshotNotFound) {
		t.Fatalf("unknown version report error = %v, want ErrSnapshotNotFound", err)
	}
	if _, err := guard.ReportUsage("node-a", 1, -1); !errors.Is(err, impl.ErrInvalidUsage) {
		t.Fatalf("negative usage error = %v, want ErrInvalidUsage", err)
	}
	report := mustReportUsage(t, guard, "node-a", 1, 5)
	if report.Reported != 5 || report.Deviation != -5 || report.Kind != impl.ReconcileUnderuse {
		t.Fatalf("report = %+v, want reported 5 deviation -5 under_use", report)
	}
	if report.Duplicate {
		t.Fatal("first report marked duplicate")
	}
	if _, err := guard.ReportUsage("node-a", 1, 3); !errors.Is(err, impl.ErrUsageRegression) {
		t.Fatalf("regression error = %v, want ErrUsageRegression", err)
	}
	again := mustReportUsage(t, guard, "node-a", 1, 5)
	if !again.Duplicate || again.Deviation != -5 {
		t.Fatalf("duplicate report = %+v, want duplicate deviation -5", again)
	}
}

func TestReconcileAlignedWithinThreshold(t *testing.T) {
	guard := newReconciliationGuard()
	guard.SetNow(quotaBaseTime)
	mustIssueSnapshot(t, guard, "node-a", 10, 1)
	mustDeductLocal(t, guard, "node-a", 9)
	mustReportUsage(t, guard, "node-a", 1, 9)

	result := mustReconcile(t, guard, "node-a")
	if result.Kind != impl.ReconcileAligned || result.Frozen || result.OrderID != "" {
		t.Fatalf("reconciliation = %+v, want aligned unfrozen without order", result)
	}
	if result.Version != 1 || result.Reported != 9 || result.Limit != 10 || result.Deviation != -1 {
		t.Fatalf("reconciliation numbers = %+v, want version 1 reported 9 limit 10 deviation -1", result)
	}
	if !result.ReconciledAt.Equal(quotaBaseTime) {
		t.Fatalf("reconciled at = %v, want %v", result.ReconciledAt, quotaBaseTime)
	}
	state, _ := guard.NodeState("node-a")
	if state.State != impl.NodeStateActive {
		t.Fatalf("node state = %q, want active", state.State)
	}
	if orders := guard.Corrections("node-a"); len(orders) != 0 {
		t.Fatalf("corrections = %+v, want none", orders)
	}
	again := mustReconcile(t, guard, "node-a")
	if !again.Duplicate || again.Kind != impl.ReconcileAligned {
		t.Fatalf("repeat reconciliation = %+v, want duplicate aligned", again)
	}
}

func TestReconcileOveruseFreezesAndCorrects(t *testing.T) {
	guard := newReconciliationGuard()
	guard.SetNow(quotaBaseTime)
	mustIssueSnapshot(t, guard, "node-a", 10, 1)
	mustDeductLocal(t, guard, "node-a", 13)
	mustReportUsage(t, guard, "node-a", 1, 13)

	result := mustReconcile(t, guard, "node-a")
	if result.Kind != impl.ReconcileOveruse || !result.Frozen || result.OrderID == "" {
		t.Fatalf("reconciliation = %+v, want over_use frozen with order", result)
	}
	if result.Deviation != 3 {
		t.Fatalf("deviation = %d, want 3", result.Deviation)
	}
	state, _ := guard.NodeState("node-a")
	if state.State != impl.NodeStateFrozen || state.CorrectionID != result.OrderID {
		t.Fatalf("node state = %+v, want frozen with correction %q", state, result.OrderID)
	}
	if !state.FrozenAt.Equal(quotaBaseTime) {
		t.Fatalf("frozen at = %v, want %v", state.FrozenAt, quotaBaseTime)
	}
	if _, err := guard.DeductLocal("node-a", 1); !errors.Is(err, impl.ErrNodeFrozen) {
		t.Fatalf("deduct while frozen error = %v, want ErrNodeFrozen", err)
	}
	again := mustReconcile(t, guard, "node-a")
	if again.OrderID != result.OrderID || !again.Duplicate {
		t.Fatalf("repeat reconciliation = %+v, want same order %q duplicate", again, result.OrderID)
	}
	orders := guard.Corrections("node-a")
	if len(orders) != 1 {
		t.Fatalf("correction count = %d, want 1", len(orders))
	}
	if orders[0].State != impl.CorrectionGenerated || orders[0].Deviation != 3 || orders[0].Kind != impl.ReconcileOveruse {
		t.Fatalf("correction = %+v, want generated deviation 3 over_use", orders[0])
	}
}

func TestReconcileUnderuseFreezes(t *testing.T) {
	guard := newReconciliationGuard()
	guard.SetNow(quotaBaseTime)
	mustIssueSnapshot(t, guard, "node-a", 10, 1)
	mustReportUsage(t, guard, "node-a", 1, 4)

	result := mustReconcile(t, guard, "node-a")
	if result.Kind != impl.ReconcileUnderuse || !result.Frozen || result.OrderID == "" {
		t.Fatalf("reconciliation = %+v, want under_use frozen with order", result)
	}
	if result.Deviation != -6 {
		t.Fatalf("deviation = %d, want -6", result.Deviation)
	}
	state, _ := guard.NodeState("node-a")
	if state.State != impl.NodeStateFrozen {
		t.Fatalf("node state = %q, want frozen", state.State)
	}
}

func TestReconcileVersionDrift(t *testing.T) {
	guard := newReconciliationGuard()
	guard.SetNow(quotaBaseTime)
	mustIssueSnapshot(t, guard, "node-a", 10, 1)
	mustDeductLocal(t, guard, "node-a", 5)
	mustReportUsage(t, guard, "node-a", 1, 5)
	mustIssueSnapshot(t, guard, "node-a", 10, 2)

	result := mustReconcile(t, guard, "node-a")
	if result.Kind != impl.ReconcileVersionDrift || !result.Frozen || result.OrderID == "" {
		t.Fatalf("reconciliation = %+v, want version_drift frozen with order", result)
	}
	if result.Version != 2 {
		t.Fatalf("reconciliation version = %d, want current version 2", result.Version)
	}
	history := guard.SnapshotHistory("node-a")
	if len(history) != 2 || history[0].State != impl.SnapshotStateSuperseded || history[1].State != impl.SnapshotStateReconciled {
		t.Fatalf("snapshot history = %+v, want superseded then reconciled", history)
	}
	state, _ := guard.NodeState("node-a")
	if state.State != impl.NodeStateFrozen {
		t.Fatalf("node state = %q, want frozen", state.State)
	}
}

func TestReconcileRequiresReport(t *testing.T) {
	guard := newReconciliationGuard()
	guard.SetNow(quotaBaseTime)
	mustIssueSnapshot(t, guard, "node-a", 10, 1)

	if _, err := guard.Reconcile("node-a"); !errors.Is(err, impl.ErrNoUsageReport) {
		t.Fatalf("reconcile without report error = %v, want ErrNoUsageReport", err)
	}
	mustReportUsage(t, guard, "node-a", 1, 5)
	result := mustReconcile(t, guard, "node-a")
	if result.Kind != impl.ReconcileAligned {
		t.Fatalf("reconciliation kind = %q, want aligned", result.Kind)
	}
}

func TestFreezeNodeAndUnfreezeRequiresClosedCorrection(t *testing.T) {
	guard := newReconciliationGuard()
	guard.SetNow(quotaBaseTime)
	mustIssueSnapshot(t, guard, "node-a", 10, 1)
	frozen, err := guard.FreezeNode("node-a")
	if err != nil {
		t.Fatalf("FreezeNode failed: %v", err)
	}
	if frozen.State != impl.NodeStateFrozen {
		t.Fatalf("frozen state = %q, want frozen", frozen.State)
	}
	active, err := guard.UnfreezeNode("node-a")
	if err != nil {
		t.Fatalf("UnfreezeNode without corrections failed: %v", err)
	}
	if active.State != impl.NodeStateActive {
		t.Fatalf("unfrozen state = %q, want active", active.State)
	}

	mustIssueSnapshot(t, guard, "node-b", 10, 1)
	mustReportUsage(t, guard, "node-b", 1, 13)
	result := mustReconcile(t, guard, "node-b")
	if _, err := guard.UnfreezeNode("node-b"); !errors.Is(err, impl.ErrCorrectionOpen) {
		t.Fatalf("unfreeze with generated correction error = %v, want ErrCorrectionOpen", err)
	}
	if _, err := guard.ConfirmCorrection(result.OrderID); err != nil {
		t.Fatalf("ConfirmCorrection failed: %v", err)
	}
	if _, err := guard.UnfreezeNode("node-b"); !errors.Is(err, impl.ErrCorrectionOpen) {
		t.Fatalf("unfreeze with confirmed correction error = %v, want ErrCorrectionOpen", err)
	}
	if _, err := guard.CloseCorrection(result.OrderID); err != nil {
		t.Fatalf("CloseCorrection failed: %v", err)
	}
	recovered, err := guard.UnfreezeNode("node-b")
	if err != nil {
		t.Fatalf("UnfreezeNode after close failed: %v", err)
	}
	if recovered.State != impl.NodeStateActive {
		t.Fatalf("recovered state = %q, want active", recovered.State)
	}
}

func TestGenerateCorrectionIdempotent(t *testing.T) {
	guard := newReconciliationGuard()
	guard.SetNow(quotaBaseTime)
	mustIssueSnapshot(t, guard, "node-a", 10, 1)
	mustReportUsage(t, guard, "node-a", 1, 9)
	mustReconcile(t, guard, "node-a")

	if _, err := guard.GenerateCorrection("node-a"); !errors.Is(err, impl.ErrNoDeviation) {
		t.Fatalf("aligned correction error = %v, want ErrNoDeviation", err)
	}
	if _, err := guard.GenerateCorrection("missing"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown node correction error = %v, want ErrNodeNotFound", err)
	}

	mustIssueSnapshot(t, guard, "node-b", 10, 1)
	mustReportUsage(t, guard, "node-b", 1, 13)
	result := mustReconcile(t, guard, "node-b")
	order, err := guard.GenerateCorrection("node-b")
	if err != nil {
		t.Fatalf("GenerateCorrection failed: %v", err)
	}
	if order.OrderID != result.OrderID {
		t.Fatalf("generated order = %q, want existing %q", order.OrderID, result.OrderID)
	}
	if orders := guard.Corrections("node-b"); len(orders) != 1 {
		t.Fatalf("correction count = %d, want 1", len(orders))
	}
}

func TestCorrectionLifecycle(t *testing.T) {
	guard := newReconciliationGuard()
	guard.SetNow(quotaBaseTime)
	mustIssueSnapshot(t, guard, "node-a", 10, 1)
	mustReportUsage(t, guard, "node-a", 1, 13)
	result := mustReconcile(t, guard, "node-a")

	confirmedAt := quotaBaseTime.Add(20 * time.Minute)
	guard.SetNow(confirmedAt)
	confirmed, err := guard.ConfirmCorrection(result.OrderID)
	if err != nil {
		t.Fatalf("ConfirmCorrection failed: %v", err)
	}
	if confirmed.State != impl.CorrectionConfirmed || !confirmed.ConfirmedAt.Equal(confirmedAt) {
		t.Fatalf("confirmed order = %+v, want confirmed at %v", confirmed, confirmedAt)
	}
	if _, err := guard.ConfirmCorrection(result.OrderID); !errors.Is(err, impl.ErrCorrectionState) {
		t.Fatalf("duplicate confirm error = %v, want ErrCorrectionState", err)
	}
	closedAt := quotaBaseTime.Add(40 * time.Minute)
	guard.SetNow(closedAt)
	closed, err := guard.CloseCorrection(result.OrderID)
	if err != nil {
		t.Fatalf("CloseCorrection failed: %v", err)
	}
	if closed.State != impl.CorrectionClosed || !closed.ClosedAt.Equal(closedAt) {
		t.Fatalf("closed order = %+v, want closed at %v", closed, closedAt)
	}
	if _, err := guard.CloseCorrection(result.OrderID); !errors.Is(err, impl.ErrCorrectionState) {
		t.Fatalf("duplicate close error = %v, want ErrCorrectionState", err)
	}
	if _, err := guard.ConfirmCorrection("missing"); !errors.Is(err, impl.ErrCorrectionNotFound) {
		t.Fatalf("unknown confirm error = %v, want ErrCorrectionNotFound", err)
	}

	mustIssueSnapshot(t, guard, "node-b", 10, 1)
	mustReportUsage(t, guard, "node-b", 1, 13)
	pending := mustReconcile(t, guard, "node-b")
	if _, err := guard.CloseCorrection(pending.OrderID); !errors.Is(err, impl.ErrCorrectionState) {
		t.Fatalf("close generated error = %v, want ErrCorrectionState", err)
	}
	order := orderByID(t, guard, "node-b", pending.OrderID)
	if order.State != impl.CorrectionGenerated {
		t.Fatalf("order after rejected close = %q, want generated", order.State)
	}
}

func TestSnapshotLimitAndHistory(t *testing.T) {
	guard := newCappedGuard(2)
	guard.SetNow(quotaBaseTime)
	mustIssueSnapshot(t, guard, "node-a", 10, 1)
	mustIssueSnapshot(t, guard, "node-a", 9, 2)
	if _, err := guard.IssueSnapshot("node-a", 8, 3); !errors.Is(err, impl.ErrSnapshotLimit) {
		t.Fatalf("third snapshot error = %v, want ErrSnapshotLimit", err)
	}
	history := guard.SnapshotHistory("node-a")
	if len(history) != 2 || history[0].State != impl.SnapshotStateSuperseded || history[1].Version != 2 {
		t.Fatalf("history = %+v, want two snapshots with old superseded", history)
	}
	if got := guard.SnapshotHistory("missing"); len(got) != 0 {
		t.Fatalf("history of unknown node = %+v, want empty", got)
	}
	if got := guard.Corrections("missing"); len(got) != 0 {
		t.Fatalf("corrections of unknown node = %+v, want empty", got)
	}
}

func TestExportRestoreAndBadPayload(t *testing.T) {
	guard := newReconciliationGuard()
	guard.SetNow(quotaBaseTime)
	mustIssueSnapshot(t, guard, "node-a", 10, 1)
	mustReportUsage(t, guard, "node-a", 1, 13)
	result := mustReconcile(t, guard, "node-a")
	if _, err := guard.ConfirmCorrection(result.OrderID); err != nil {
		t.Fatalf("ConfirmCorrection failed: %v", err)
	}
	mustIssueSnapshot(t, guard, "node-a", 12, 2)

	payload, err := guard.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	restored := newReconciliationGuard()
	restored.SetNow(quotaBaseTime)
	if err := restored.RestoreLedger(payload); err != nil {
		t.Fatalf("RestoreLedger failed: %v", err)
	}
	state, err := restored.NodeState("node-a")
	if err != nil || state.State != impl.NodeStateFrozen || state.CorrectionID != result.OrderID {
		t.Fatalf("restored node state = %+v/%v, want frozen with correction %q", state, err, result.OrderID)
	}
	orders := restored.Corrections("node-a")
	if len(orders) != 1 || orders[0].State != impl.CorrectionConfirmed || orders[0].Deviation != 3 {
		t.Fatalf("restored corrections = %+v, want one confirmed deviation 3", orders)
	}
	history := restored.SnapshotHistory("node-a")
	if len(history) != 2 || history[0].State != impl.SnapshotStateSuperseded || history[1].Version != 2 {
		t.Fatalf("restored history = %+v, want v1 superseded and v2 current", history)
	}
	if _, err := restored.ReportUsage("node-a", 1, 12); !errors.Is(err, impl.ErrUsageRegression) {
		t.Fatalf("restored regression error = %v, want ErrUsageRegression", err)
	}
	if _, err := restored.UnfreezeNode("node-a"); !errors.Is(err, impl.ErrCorrectionOpen) {
		t.Fatalf("restored unfreeze error = %v, want ErrCorrectionOpen", err)
	}
	if _, err := restored.CloseCorrection(result.OrderID); err != nil {
		t.Fatalf("CloseCorrection after restore failed: %v", err)
	}
	recovered, err := restored.UnfreezeNode("node-a")
	if err != nil || recovered.State != impl.NodeStateActive {
		t.Fatalf("recovered after restore = %+v/%v, want active", recovered, err)
	}
	if err := restored.RestoreLedger([]byte("not-a-ledger")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad payload error = %v, want ErrBadSnapshot", err)
	}
	state, _ = restored.NodeState("node-a")
	if state.State != impl.NodeStateActive {
		t.Fatalf("state after bad restore = %q, want active", state.State)
	}
	if orders := restored.Corrections("node-a"); len(orders) != 1 || orders[0].State != impl.CorrectionClosed {
		t.Fatalf("corrections after bad restore = %+v, want one closed order", orders)
	}
}
