package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-fulfill-09"
)

var remedyBaseTime = time.Date(2026, 8, 3, 11, 20, 0, 0, time.UTC)

func newRemedyTestFile(cfg impl.RemedyConfig) *impl.FulfillRemedyCasefile {
	if cfg.CaseQuotaLimit == 0 {
		cfg.CaseQuotaLimit = 10000
	}
	if cfg.OrderAnnualLimit == 0 {
		cfg.OrderAnnualLimit = 20000
	}
	if cfg.MaxLinesPerCase == 0 {
		cfg.MaxLinesPerCase = 5
	}
	file := impl.NewFulfillRemedyCasefile(cfg)
	file.SetNow(remedyBaseTime)
	return file
}

func openRemedyCase(t *testing.T, file *impl.FulfillRemedyCasefile, orderID, lineID, anomaly, node string, lines []string) impl.RemedyCase {
	t.Helper()
	remedyCase, created, err := file.OpenCase(impl.OpenCaseRequest{
		OrderID: orderID,
		Key:     impl.CaseKey{OrderLineID: lineID, AnomalyType: anomaly, Node: node},
		Lines:   lines,
	})
	if err != nil {
		t.Fatalf("OpenCase(%q,%q) failed: %v", orderID, lineID, err)
	}
	if !created {
		t.Fatalf("OpenCase(%q,%q) created = false, want true", orderID, lineID)
	}
	return remedyCase
}

func mustTriage(t *testing.T, file *impl.FulfillRemedyCasefile, caseID, severity string) impl.RemedyCase {
	t.Helper()
	remedyCase, err := file.Triage(caseID, severity)
	if err != nil {
		t.Fatalf("Triage(%q) failed: %v", caseID, err)
	}
	return remedyCase
}

func remedyLine(lineID, remedyType string, quantity int, unitCost int64) impl.RemedyLine {
	return impl.RemedyLine{LineID: lineID, RemedyType: remedyType, Quantity: quantity, UnitCost: unitCost}
}

func mustPropose(t *testing.T, file *impl.FulfillRemedyCasefile, caseID string, lines []impl.RemedyLine) impl.RemedyCase {
	t.Helper()
	remedyCase, err := file.ProposeRemedy(caseID, lines)
	if err != nil {
		t.Fatalf("ProposeRemedy(%q) failed: %v", caseID, err)
	}
	return remedyCase
}

func mustApprove(t *testing.T, file *impl.FulfillRemedyCasefile, caseID, approver string) impl.RemedyCase {
	t.Helper()
	remedyCase, err := file.Approve(caseID, approver)
	if err != nil {
		t.Fatalf("Approve(%q) failed: %v", caseID, err)
	}
	return remedyCase
}

func mustCaseState(t *testing.T, file *impl.FulfillRemedyCasefile, caseID string) impl.RemedyCase {
	t.Helper()
	remedyCase, ok := file.CaseState(caseID)
	if !ok {
		t.Fatalf("CaseState(%q) not found", caseID)
	}
	return remedyCase
}

func TestOpenCaseValidatesAndCreates(t *testing.T) {
	file := newRemedyTestFile(impl.RemedyConfig{})

	remedyCase := openRemedyCase(t, file, "order-1", "line-1", impl.AnomalyDamaged, impl.NodeTransit, []string{"line-1", "line-2"})
	if remedyCase.State != impl.CaseStateOpened {
		t.Fatalf("new case state = %q, want %q", remedyCase.State, impl.CaseStateOpened)
	}
	if remedyCase.CaseID == "" || remedyCase.Watermark != 0 || remedyCase.TotalCost != 0 {
		t.Fatalf("new case = %+v, want id, watermark 0 and cost 0", remedyCase)
	}
	found, ok := file.FindByKey(impl.CaseKey{OrderLineID: "line-1", AnomalyType: impl.AnomalyDamaged, Node: impl.NodeTransit})
	if !ok || found.CaseID != remedyCase.CaseID {
		t.Fatalf("FindByKey = %+v,%v want case %q", found, ok, remedyCase.CaseID)
	}
	if _, _, err := file.OpenCase(impl.OpenCaseRequest{OrderID: "  ", Key: impl.CaseKey{OrderLineID: "line-1", AnomalyType: impl.AnomalyDamaged, Node: impl.NodeTransit}, Lines: []string{"line-1"}}); !errors.Is(err, impl.ErrInvalidCase) {
		t.Fatalf("blank order error = %v, want ErrInvalidCase", err)
	}
	if _, _, err := file.OpenCase(impl.OpenCaseRequest{OrderID: "order-1", Key: impl.CaseKey{OrderLineID: "line-1", AnomalyType: "melted", Node: impl.NodeTransit}, Lines: []string{"line-1"}}); !errors.Is(err, impl.ErrInvalidAnomaly) {
		t.Fatalf("invalid anomaly error = %v, want ErrInvalidAnomaly", err)
	}
	if _, _, err := file.OpenCase(impl.OpenCaseRequest{OrderID: "order-1", Key: impl.CaseKey{OrderLineID: "line-1", AnomalyType: impl.AnomalyDamaged, Node: impl.NodeTransit}, Lines: nil}); !errors.Is(err, impl.ErrInvalidCase) {
		t.Fatalf("empty lines error = %v, want ErrInvalidCase", err)
	}
}

func TestOpenCaseDedupReturnsOriginal(t *testing.T) {
	file := newRemedyTestFile(impl.RemedyConfig{})
	first := openRemedyCase(t, file, "order-1", "line-1", impl.AnomalyDamaged, impl.NodeTransit, []string{"line-1"})

	again, created, err := file.OpenCase(impl.OpenCaseRequest{
		OrderID: "order-1",
		Key:     impl.CaseKey{OrderLineID: "line-1", AnomalyType: impl.AnomalyDamaged, Node: impl.NodeTransit},
		Lines:   []string{"line-1", "line-2"},
	})
	if err != nil {
		t.Fatalf("duplicate OpenCase failed: %v", err)
	}
	if created {
		t.Fatal("duplicate OpenCase created = true, want false")
	}
	if again.CaseID != first.CaseID {
		t.Fatalf("duplicate case id = %q, want %q", again.CaseID, first.CaseID)
	}
	if len(again.Lines) != 1 {
		t.Fatalf("duplicate case lines = %v, want original single line", again.Lines)
	}
	if got := len(file.Cases("order-1")); got != 1 {
		t.Fatalf("case count = %d, want 1", got)
	}

	other := openRemedyCase(t, file, "order-1", "line-1", impl.AnomalyDamaged, impl.NodeDelivery, []string{"line-1"})
	if other.CaseID == first.CaseID {
		t.Fatalf("different node case id = %q, want a new case", other.CaseID)
	}
}

func TestTriageSetsSeverity(t *testing.T) {
	file := newRemedyTestFile(impl.RemedyConfig{})
	remedyCase := openRemedyCase(t, file, "order-1", "line-1", impl.AnomalyShortage, impl.NodePack, []string{"line-1"})

	if _, err := file.Triage(remedyCase.CaseID, "urgent"); !errors.Is(err, impl.ErrInvalidSeverity) {
		t.Fatalf("invalid severity error = %v, want ErrInvalidSeverity", err)
	}
	triaged := mustTriage(t, file, remedyCase.CaseID, impl.SeverityHigh)
	if triaged.State != impl.CaseStateTriaged || triaged.Severity != impl.SeverityHigh {
		t.Fatalf("triaged case = %+v, want triaged high", triaged)
	}
	if _, err := file.Triage(remedyCase.CaseID, impl.SeverityLow); !errors.Is(err, impl.ErrCaseState) {
		t.Fatalf("second triage error = %v, want ErrCaseState", err)
	}
	if _, err := file.Triage("case-missing", impl.SeverityLow); !errors.Is(err, impl.ErrCaseNotFound) {
		t.Fatalf("unknown case triage error = %v, want ErrCaseNotFound", err)
	}
}

func TestProposeComputesCost(t *testing.T) {
	file := newRemedyTestFile(impl.RemedyConfig{})
	remedyCase := openRemedyCase(t, file, "order-1", "line-1", impl.AnomalyLost, impl.NodeTransit, []string{"line-1"})
	mustTriage(t, file, remedyCase.CaseID, impl.SeverityMedium)

	proposed := mustPropose(t, file, remedyCase.CaseID, []impl.RemedyLine{
		remedyLine("r1", impl.RemedyReship, 2, 300),
		remedyLine("r2", impl.RemedyRefund, 1, 100),
	})
	if proposed.State != impl.CaseStateProposed {
		t.Fatalf("proposed state = %q, want %q", proposed.State, impl.CaseStateProposed)
	}
	if proposed.TotalCost != 700 {
		t.Fatalf("total cost = %d, want 700", proposed.TotalCost)
	}
	if len(proposed.Plan) != 2 || proposed.Plan[0].Cost != 600 || proposed.Plan[1].Cost != 100 {
		t.Fatalf("plan = %+v, want costs 600 and 100", proposed.Plan)
	}
	if proposed.PlanLocked {
		t.Fatal("proposed plan locked = true, want false")
	}
	if _, err := file.ReviseRemedy(remedyCase.CaseID, nil); !errors.Is(err, impl.ErrInvalidCase) {
		t.Fatalf("empty plan error = %v, want ErrInvalidCase", err)
	}
	if _, err := file.ReviseRemedy(remedyCase.CaseID, []impl.RemedyLine{remedyLine("r1", "exchange", 1, 10)}); !errors.Is(err, impl.ErrInvalidRemedyType) {
		t.Fatalf("invalid remedy type error = %v, want ErrInvalidRemedyType", err)
	}
	if _, err := file.ReviseRemedy(remedyCase.CaseID, []impl.RemedyLine{remedyLine("r1", impl.RemedyRefund, 0, 10)}); !errors.Is(err, impl.ErrInvalidCase) {
		t.Fatalf("zero quantity error = %v, want ErrInvalidCase", err)
	}
}

func TestProposeQuotaExceededGoesManual(t *testing.T) {
	file := newRemedyTestFile(impl.RemedyConfig{CaseQuotaLimit: 500})
	remedyCase := openRemedyCase(t, file, "order-1", "line-1", impl.AnomalyDamaged, impl.NodeDelivery, []string{"line-1"})
	mustTriage(t, file, remedyCase.CaseID, impl.SeverityHigh)

	_, err := file.ProposeRemedy(remedyCase.CaseID, []impl.RemedyLine{remedyLine("r1", impl.RemedyRefund, 7, 100)})
	if !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("over quota error = %v, want ErrQuotaExceeded", err)
	}
	manual := mustCaseState(t, file, remedyCase.CaseID)
	if manual.State != impl.CaseStateManualReview || !manual.ManualReview {
		t.Fatalf("manual case = %+v, want manual_review", manual)
	}
	if manual.TotalCost != 700 {
		t.Fatalf("manual case cost = %d, want requested 700", manual.TotalCost)
	}
	if _, err := file.Approve(remedyCase.CaseID, "manager"); !errors.Is(err, impl.ErrCaseState) {
		t.Fatalf("approve manual case error = %v, want ErrCaseState", err)
	}
	revised, err := file.ReviseRemedy(remedyCase.CaseID, []impl.RemedyLine{remedyLine("r1", impl.RemedyRefund, 4, 100)})
	if err != nil {
		t.Fatalf("ReviseRemedy failed: %v", err)
	}
	if revised.State != impl.CaseStateProposed || revised.ManualReview || revised.TotalCost != 400 {
		t.Fatalf("revised case = %+v, want proposed cost 400", revised)
	}
	if _, err := file.Approve(remedyCase.CaseID, "manager"); err != nil {
		t.Fatalf("Approve after revision failed: %v", err)
	}
}

func TestApproveLocksPlanAndReservesQuota(t *testing.T) {
	file := newRemedyTestFile(impl.RemedyConfig{})
	remedyCase := openRemedyCase(t, file, "order-1", "line-1", impl.AnomalyDamaged, impl.NodeTransit, []string{"line-1"})
	mustTriage(t, file, remedyCase.CaseID, impl.SeverityHigh)
	mustPropose(t, file, remedyCase.CaseID, []impl.RemedyLine{remedyLine("r1", impl.RemedyReship, 2, 350)})

	approved := mustApprove(t, file, remedyCase.CaseID, "manager")
	if approved.State != impl.CaseStateApproved || !approved.PlanLocked {
		t.Fatalf("approved case = %+v, want approved and locked", approved)
	}
	if approved.ApprovedBy != "manager" {
		t.Fatalf("approver = %q, want manager", approved.ApprovedBy)
	}
	if !approved.ApprovedAt.Equal(remedyBaseTime) {
		t.Fatalf("approved at = %v, want %v", approved.ApprovedAt, remedyBaseTime)
	}
	quota := file.Quota("order-1")
	if quota.Limit != 20000 || quota.Used != 700 || quota.Remaining != 19300 {
		t.Fatalf("quota = %+v, want used 700 remaining 19300", quota)
	}
	if _, err := file.Approve(remedyCase.CaseID, "manager"); !errors.Is(err, impl.ErrCaseState) {
		t.Fatalf("second approve error = %v, want ErrCaseState", err)
	}
	if quota := file.Quota("order-2"); quota.Used != 0 || quota.Remaining != 20000 {
		t.Fatalf("other order quota = %+v, want untouched", quota)
	}
}

func TestSecondCaseHitsOrderAnnualQuota(t *testing.T) {
	file := newRemedyTestFile(impl.RemedyConfig{CaseQuotaLimit: 1000, OrderAnnualLimit: 700})
	first := openRemedyCase(t, file, "order-1", "line-1", impl.AnomalyDamaged, impl.NodeTransit, []string{"line-1"})
	mustTriage(t, file, first.CaseID, impl.SeverityHigh)
	mustPropose(t, file, first.CaseID, []impl.RemedyLine{remedyLine("r1", impl.RemedyRefund, 5, 100)})
	mustApprove(t, file, first.CaseID, "manager")

	second := openRemedyCase(t, file, "order-1", "line-2", impl.AnomalyShortage, impl.NodePack, []string{"line-2"})
	mustTriage(t, file, second.CaseID, impl.SeverityMedium)
	_, err := file.ProposeRemedy(second.CaseID, []impl.RemedyLine{remedyLine("r1", impl.RemedyReship, 3, 100)})
	if !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("second case over annual quota error = %v, want ErrQuotaExceeded", err)
	}
	manual := mustCaseState(t, file, second.CaseID)
	if manual.State != impl.CaseStateManualReview {
		t.Fatalf("second case state = %q, want manual_review", manual.State)
	}
	if quota := file.Quota("order-1"); quota.Used != 500 {
		t.Fatalf("order quota used = %d, want 500", quota.Used)
	}
}

func TestExecuteLineAdvancesWatermark(t *testing.T) {
	file := newRemedyTestFile(impl.RemedyConfig{})
	remedyCase := openRemedyCase(t, file, "order-1", "line-1", impl.AnomalyLost, impl.NodeTransit, []string{"line-1", "line-2", "line-3"})
	mustTriage(t, file, remedyCase.CaseID, impl.SeverityHigh)
	approved := mustPropose(t, file, remedyCase.CaseID, []impl.RemedyLine{
		remedyLine("r1", impl.RemedyReship, 1, 100),
		remedyLine("r2", impl.RemedyRefund, 2, 100),
		remedyLine("r3", impl.RemedyReship, 1, 300),
	})
	if _, err := file.Approve(remedyCase.CaseID, "manager"); err != nil {
		t.Fatalf("Approve failed: %v", err)
	}
	if len(approved.Plan) != 3 {
		t.Fatalf("plan length = %d, want 3", len(approved.Plan))
	}

	if _, err := file.ExecuteLine(remedyCase.CaseID, "r2", "receipt-r2"); !errors.Is(err, impl.ErrLineOrder) {
		t.Fatalf("out of order execution error = %v, want ErrLineOrder", err)
	}
	executing, err := file.ExecuteLine(remedyCase.CaseID, "r1", "receipt-r1")
	if err != nil {
		t.Fatalf("ExecuteLine(r1) failed: %v", err)
	}
	if executing.State != impl.CaseStateExecuting || executing.Watermark != 1 {
		t.Fatalf("executing case = %+v, want executing watermark 1", executing)
	}
	if _, err := file.ExecuteLine(remedyCase.CaseID, "r1", "receipt-again"); !errors.Is(err, impl.ErrLineExecuted) {
		t.Fatalf("re-execute error = %v, want ErrLineExecuted", err)
	}
	if _, err := file.ExecuteLine(remedyCase.CaseID, "r2", "receipt-r2"); err != nil {
		t.Fatalf("ExecuteLine(r2) failed: %v", err)
	}
	done, err := file.ExecuteLine(remedyCase.CaseID, "r3", "receipt-r3")
	if err != nil {
		t.Fatalf("ExecuteLine(r3) failed: %v", err)
	}
	if done.State != impl.CaseStateExecuted || done.Watermark != 3 {
		t.Fatalf("executed case = %+v, want executed watermark 3", done)
	}
	if _, err := file.ExecuteLine(remedyCase.CaseID, "r3", "receipt-x"); !errors.Is(err, impl.ErrCaseState) {
		t.Fatalf("execute after completion error = %v, want ErrCaseState", err)
	}
	if done.Plan[0].Receipt != "receipt-r1" || !done.Plan[0].Executed {
		t.Fatalf("first line = %+v, want executed with receipt", done.Plan[0])
	}
}

func TestReviseLockedAfterApprove(t *testing.T) {
	file := newRemedyTestFile(impl.RemedyConfig{})
	remedyCase := openRemedyCase(t, file, "order-1", "line-1", impl.AnomalyDamaged, impl.NodeTransit, []string{"line-1"})
	mustTriage(t, file, remedyCase.CaseID, impl.SeverityHigh)
	mustPropose(t, file, remedyCase.CaseID, []impl.RemedyLine{remedyLine("r1", impl.RemedyReship, 1, 300)})
	mustApprove(t, file, remedyCase.CaseID, "manager")

	_, err := file.ReviseRemedy(remedyCase.CaseID, []impl.RemedyLine{remedyLine("r1", impl.RemedyRefund, 1, 100)})
	if !errors.Is(err, impl.ErrPlanLocked) {
		t.Fatalf("revise after approval error = %v, want ErrPlanLocked", err)
	}
	current := mustCaseState(t, file, remedyCase.CaseID)
	if current.TotalCost != 300 || len(current.Plan) != 1 || current.Plan[0].RemedyType != impl.RemedyReship {
		t.Fatalf("case after refused revision = %+v, want original reship plan", current)
	}
}

func TestReviseBeforeApproveReplacesPlan(t *testing.T) {
	file := newRemedyTestFile(impl.RemedyConfig{})
	remedyCase := openRemedyCase(t, file, "order-1", "line-1", impl.AnomalyLost, impl.NodePack, []string{"line-1"})
	mustTriage(t, file, remedyCase.CaseID, impl.SeverityMedium)
	mustPropose(t, file, remedyCase.CaseID, []impl.RemedyLine{remedyLine("r1", impl.RemedyRefund, 1, 300)})

	revised, err := file.ReviseRemedy(remedyCase.CaseID, []impl.RemedyLine{
		remedyLine("r1", impl.RemedyRefund, 1, 200),
		remedyLine("r2", impl.RemedyReship, 1, 300),
	})
	if err != nil {
		t.Fatalf("ReviseRemedy failed: %v", err)
	}
	if revised.State != impl.CaseStateProposed || revised.TotalCost != 500 || len(revised.Plan) != 2 {
		t.Fatalf("revised case = %+v, want proposed cost 500 with two lines", revised)
	}
	if _, err := file.ReviseRemedy("case-missing", []impl.RemedyLine{remedyLine("r1", impl.RemedyRefund, 1, 100)}); !errors.Is(err, impl.ErrCaseNotFound) {
		t.Fatalf("revise unknown case error = %v, want ErrCaseNotFound", err)
	}
}

func TestCloseCaseThenReopen(t *testing.T) {
	file := newRemedyTestFile(impl.RemedyConfig{})
	remedyCase := openRemedyCase(t, file, "order-1", "line-1", impl.AnomalyShortage, impl.NodeTransit, []string{"line-1"})
	mustTriage(t, file, remedyCase.CaseID, impl.SeverityHigh)
	mustPropose(t, file, remedyCase.CaseID, []impl.RemedyLine{remedyLine("r1", impl.RemedyReship, 1, 400)})
	mustApprove(t, file, remedyCase.CaseID, "manager")
	if _, err := file.ExecuteLine(remedyCase.CaseID, "r1", "receipt-r1"); err != nil {
		t.Fatalf("ExecuteLine failed: %v", err)
	}

	closed, err := file.CloseCase(remedyCase.CaseID, "resolved")
	if err != nil {
		t.Fatalf("CloseCase failed: %v", err)
	}
	if closed.State != impl.CaseStateClosed || closed.Reason != "resolved" {
		t.Fatalf("closed case = %+v, want closed for resolved", closed)
	}
	if _, ok := file.FindByKey(remedyCase.Key); ok {
		t.Fatal("FindByKey after close found a case, want none")
	}
	if _, err := file.CloseCase(remedyCase.CaseID, "again"); !errors.Is(err, impl.ErrCaseState) {
		t.Fatalf("second close error = %v, want ErrCaseState", err)
	}

	reopened := openRemedyCase(t, file, "order-1", "line-1", impl.AnomalyShortage, impl.NodeTransit, []string{"line-1"})
	if reopened.CaseID == remedyCase.CaseID {
		t.Fatalf("reopened case id = %q, want a new case", reopened.CaseID)
	}
	if reopened.State != impl.CaseStateOpened {
		t.Fatalf("reopened state = %q, want opened", reopened.State)
	}
	if quota := file.Quota("order-1"); quota.Used != 400 {
		t.Fatalf("quota used after close and reopen = %d, want 400", quota.Used)
	}
}

func TestCloseManualReviewCase(t *testing.T) {
	file := newRemedyTestFile(impl.RemedyConfig{CaseQuotaLimit: 100})
	remedyCase := openRemedyCase(t, file, "order-1", "line-1", impl.AnomalyDamaged, impl.NodeTransit, []string{"line-1"})
	mustTriage(t, file, remedyCase.CaseID, impl.SeverityLow)
	if _, err := file.ProposeRemedy(remedyCase.CaseID, []impl.RemedyLine{remedyLine("r1", impl.RemedyRefund, 2, 100)}); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("over quota error = %v, want ErrQuotaExceeded", err)
	}
	closed, err := file.CloseCase(remedyCase.CaseID, "rejected-by-review")
	if err != nil {
		t.Fatalf("CloseCase failed: %v", err)
	}
	if closed.State != impl.CaseStateClosed || closed.Reason != "rejected-by-review" {
		t.Fatalf("closed manual case = %+v, want closed for rejected-by-review", closed)
	}
	if quota := file.Quota("order-1"); quota.Used != 0 {
		t.Fatalf("quota used after manual close = %d, want 0", quota.Used)
	}
	if _, err := file.CloseCase(remedyCase.CaseID, "  "); !errors.Is(err, impl.ErrInvalidCase) {
		t.Fatalf("blank close reason error = %v, want ErrInvalidCase", err)
	}
}

func TestExecuteRequiresApproval(t *testing.T) {
	file := newRemedyTestFile(impl.RemedyConfig{})
	remedyCase := openRemedyCase(t, file, "order-1", "line-1", impl.AnomalyLost, impl.NodeDelivery, []string{"line-1"})
	mustTriage(t, file, remedyCase.CaseID, impl.SeverityHigh)
	mustPropose(t, file, remedyCase.CaseID, []impl.RemedyLine{remedyLine("r1", impl.RemedyReship, 1, 200)})
	if _, err := file.ExecuteLine(remedyCase.CaseID, "r1", "receipt-r1"); !errors.Is(err, impl.ErrCaseState) {
		t.Fatalf("execute before approval error = %v, want ErrCaseState", err)
	}
	mustApprove(t, file, remedyCase.CaseID, "manager")
	if _, err := file.ExecuteLine(remedyCase.CaseID, "r1", "   "); !errors.Is(err, impl.ErrInvalidCase) {
		t.Fatalf("blank receipt error = %v, want ErrInvalidCase", err)
	}
	if _, err := file.ExecuteLine(remedyCase.CaseID, "r9", "receipt-r9"); !errors.Is(err, impl.ErrLineNotFound) {
		t.Fatalf("unknown line error = %v, want ErrLineNotFound", err)
	}
	if _, err := file.ExecuteLine("case-missing", "r1", "receipt-r1"); !errors.Is(err, impl.ErrCaseNotFound) {
		t.Fatalf("execute unknown case error = %v, want ErrCaseNotFound", err)
	}
}

func TestSnapshotRestoreKeepsCasesAndQuota(t *testing.T) {
	file := newRemedyTestFile(impl.RemedyConfig{})
	remedyCase := openRemedyCase(t, file, "order-1", "line-1", impl.AnomalyDamaged, impl.NodeTransit, []string{"line-1", "line-2"})
	mustTriage(t, file, remedyCase.CaseID, impl.SeverityHigh)
	mustPropose(t, file, remedyCase.CaseID, []impl.RemedyLine{
		remedyLine("r1", impl.RemedyReship, 1, 100),
		remedyLine("r2", impl.RemedyRefund, 1, 200),
	})
	mustApprove(t, file, remedyCase.CaseID, "manager")
	if _, err := file.ExecuteLine(remedyCase.CaseID, "r1", "receipt-r1"); err != nil {
		t.Fatalf("ExecuteLine failed: %v", err)
	}

	data, err := file.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRemedyTestFile(impl.RemedyConfig{})
	restored.SetNow(remedyBaseTime.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	current := mustCaseState(t, restored, remedyCase.CaseID)
	if current.State != impl.CaseStateExecuting || current.Watermark != 1 || !current.PlanLocked {
		t.Fatalf("restored case = %+v, want executing watermark 1 locked", current)
	}
	if quota := restored.Quota("order-1"); quota.Used != 300 {
		t.Fatalf("restored quota used = %d, want 300", quota.Used)
	}
	if _, ok := restored.FindByKey(remedyCase.Key); !ok {
		t.Fatal("FindByKey after restore not found")
	}
	if _, err := restored.ExecuteLine(remedyCase.CaseID, "r2", "receipt-r2"); err != nil {
		t.Fatalf("restored ExecuteLine failed: %v", err)
	}
	if _, err := restored.CloseCase(remedyCase.CaseID, "resolved"); err != nil {
		t.Fatalf("restored CloseCase failed: %v", err)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	file := newRemedyTestFile(impl.RemedyConfig{})
	remedyCase := openRemedyCase(t, file, "order-1", "line-1", impl.AnomalyShortage, impl.NodePack, []string{"line-1"})

	if err := file.Restore([]byte(`{"cases":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("restore malformed error = %v, want ErrBadSnapshot", err)
	}
	current := mustCaseState(t, file, remedyCase.CaseID)
	if current.State != impl.CaseStateOpened {
		t.Fatalf("state after malformed restore = %q, want opened", current.State)
	}
	again, created, err := file.OpenCase(impl.OpenCaseRequest{
		OrderID: "order-1",
		Key:     remedyCase.Key,
		Lines:   []string{"line-1"},
	})
	if err != nil || created || again.CaseID != remedyCase.CaseID {
		t.Fatalf("duplicate after malformed restore = %+v,%v,%v want original case", again, created, err)
	}
}
