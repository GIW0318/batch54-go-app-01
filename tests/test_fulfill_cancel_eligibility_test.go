package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-fulfill-04"
)

var eligibilityBaseTime = time.Date(2026, 7, 20, 16, 0, 0, 0, time.UTC)

func newEligibility() *impl.FulfillCancelEligibility {
	return impl.NewFulfillCancelEligibility(impl.EligibilityConfig{
		InterceptWindow:   2 * time.Hour,
		MaxLinesPerOrder:  10,
		MaxVerdictHistory: 8,
	})
}

func newCappedEligibility(maxLines, maxHistory int) *impl.FulfillCancelEligibility {
	return impl.NewFulfillCancelEligibility(impl.EligibilityConfig{
		InterceptWindow:   2 * time.Hour,
		MaxLinesPerOrder:  maxLines,
		MaxVerdictHistory: maxHistory,
	})
}

func mustRegisterOrder(t *testing.T, ledger *impl.FulfillCancelEligibility, orderID string) impl.OrderRecord {
	t.Helper()
	order, err := ledger.RegisterOrder(orderID)
	if err != nil {
		t.Fatalf("RegisterOrder(%q) failed: %v", orderID, err)
	}
	return order
}

func mustRegisterLine(t *testing.T, ledger *impl.FulfillCancelEligibility, orderID, lineID, carrierID string) impl.OrderLine {
	t.Helper()
	line, err := ledger.RegisterLine(orderID, lineID, carrierID)
	if err != nil {
		t.Fatalf("RegisterLine(%q,%q,%q) failed: %v", orderID, lineID, carrierID, err)
	}
	return line
}

func mustEvaluateOrder(t *testing.T, ledger *impl.FulfillCancelEligibility, orderID string) impl.OrderVerdict {
	t.Helper()
	verdict, err := ledger.EvaluateOrder(orderID)
	if err != nil {
		t.Fatalf("EvaluateOrder(%q) failed: %v", orderID, err)
	}
	return verdict
}

func mustAdvanceWatermark(t *testing.T, ledger *impl.FulfillCancelEligibility, orderID string, seq int) impl.Watermark {
	t.Helper()
	watermark, err := ledger.AdvanceWatermark(orderID, seq)
	if err != nil {
		t.Fatalf("AdvanceWatermark(%q,%d) failed: %v", orderID, seq, err)
	}
	return watermark
}

func lineVerdictByID(t *testing.T, verdict impl.OrderVerdict, lineID string) impl.LineVerdict {
	t.Helper()
	for _, line := range verdict.Lines {
		if line.LineID == lineID {
			return line
		}
	}
	t.Fatalf("line %q not present in verdict %+v", lineID, verdict.Lines)
	return impl.LineVerdict{}
}

func TestRegisterOrderStartsAtWatermarkZero(t *testing.T) {
	ledger := newEligibility()
	ledger.SetNow(eligibilityBaseTime)

	order := mustRegisterOrder(t, ledger, "order-1")
	if order.Watermark != 0 || order.LineCount != 0 || order.HasVerdict {
		t.Fatalf("order = %+v, want watermark 0 no lines no verdict", order)
	}
	if !order.PaidAt.Equal(eligibilityBaseTime) {
		t.Fatalf("paid at = %v, want %v", order.PaidAt, eligibilityBaseTime)
	}
	if _, err := ledger.EvaluateOrder("order-1"); !errors.Is(err, impl.ErrNoLines) {
		t.Fatalf("empty order evaluate error = %v, want ErrNoLines", err)
	}
	if _, err := ledger.RegisterOrder("order-1"); !errors.Is(err, impl.ErrOrderExists) {
		t.Fatalf("duplicate order error = %v, want ErrOrderExists", err)
	}
	if _, err := ledger.RegisterOrder("  "); !errors.Is(err, impl.ErrInvalidOrderID) {
		t.Fatalf("blank order error = %v, want ErrInvalidOrderID", err)
	}
}

func TestRegisterLineDefaultsAndValidation(t *testing.T) {
	ledger := newEligibility()
	ledger.SetNow(eligibilityBaseTime)
	mustRegisterOrder(t, ledger, "order-1")

	line := mustRegisterLine(t, ledger, "order-1", "line-1", "carrier-1")
	if line.Status != impl.LineNotHanded || line.Watermark != 0 {
		t.Fatalf("line = %+v, want not_handed watermark 0", line)
	}
	if !line.HandoverAt.IsZero() {
		t.Fatalf("handover at = %v, want zero", line.HandoverAt)
	}
	if _, err := ledger.RegisterLine("order-1", "line-1", "carrier-1"); !errors.Is(err, impl.ErrLineExists) {
		t.Fatalf("duplicate line error = %v, want ErrLineExists", err)
	}
	if _, err := ledger.RegisterLine("order-1", "  ", "carrier-1"); !errors.Is(err, impl.ErrInvalidLineID) {
		t.Fatalf("blank line error = %v, want ErrInvalidLineID", err)
	}
	if _, err := ledger.RegisterLine("order-1", "line-2", "  "); !errors.Is(err, impl.ErrInvalidCarrierID) {
		t.Fatalf("blank carrier error = %v, want ErrInvalidCarrierID", err)
	}
	if _, err := ledger.RegisterLine("missing", "line-2", "carrier-1"); !errors.Is(err, impl.ErrOrderNotFound) {
		t.Fatalf("unknown order error = %v, want ErrOrderNotFound", err)
	}
	order, ok := ledger.GetOrder("order-1")
	if !ok || order.LineCount != 1 {
		t.Fatalf("order after register = %+v/%v, want line count 1", order, ok)
	}
}

func TestLineLimitEnforced(t *testing.T) {
	ledger := newCappedEligibility(2, 8)
	ledger.SetNow(eligibilityBaseTime)
	mustRegisterOrder(t, ledger, "order-1")
	mustRegisterLine(t, ledger, "order-1", "line-1", "carrier-1")
	mustRegisterLine(t, ledger, "order-1", "line-2", "carrier-1")

	if _, err := ledger.RegisterLine("order-1", "line-3", "carrier-1"); !errors.Is(err, impl.ErrLineLimit) {
		t.Fatalf("third line error = %v, want ErrLineLimit", err)
	}
	if got := len(ledger.ListLines("order-1")); got != 2 {
		t.Fatalf("line count = %d, want 2", got)
	}
}

func TestEvaluateLineBeforeHandoverUsesWindow(t *testing.T) {
	ledger := newEligibility()
	ledger.SetNow(eligibilityBaseTime)
	mustRegisterOrder(t, ledger, "order-1")
	mustRegisterLine(t, ledger, "order-1", "line-1", "carrier-1")

	ledger.SetNow(eligibilityBaseTime.Add(10 * time.Minute))
	within, err := ledger.EvaluateLine("order-1", "line-1")
	if err != nil {
		t.Fatalf("EvaluateLine within window failed: %v", err)
	}
	if within.Result != impl.VerdictCancellable || !within.Valid || within.Watermark != 0 {
		t.Fatalf("line verdict within window = %+v, want cancellable valid watermark 0", within)
	}

	mustRegisterOrder(t, ledger, "order-2")
	ledger.SetNow(eligibilityBaseTime.Add(3 * time.Hour))
	mustRegisterLine(t, ledger, "order-2", "line-1", "carrier-1")
	late, err := ledger.EvaluateLine("order-2", "line-1")
	if err != nil {
		t.Fatalf("EvaluateLine after window failed: %v", err)
	}
	if late.Result != impl.VerdictIntercept {
		t.Fatalf("line verdict after window = %q, want intercept", late.Result)
	}
}

func TestEvaluateLineHandoverStatuses(t *testing.T) {
	ledger := newEligibility()
	ledger.SetNow(eligibilityBaseTime)
	mustRegisterOrder(t, ledger, "order-1")
	mustRegisterLine(t, ledger, "order-1", "line-handed", "carrier-1")
	mustRegisterLine(t, ledger, "order-1", "line-picked", "carrier-1")
	mustRegisterLine(t, ledger, "order-1", "line-delivered", "carrier-1")

	if _, err := ledger.UpdateHandover("order-1", "line-handed", impl.LineHandedNotPicked, eligibilityBaseTime); err != nil {
		t.Fatalf("UpdateHandover failed: %v", err)
	}
	if _, err := ledger.UpdateHandover("order-1", "line-picked", impl.LinePicked, eligibilityBaseTime); err != nil {
		t.Fatalf("UpdateHandover failed: %v", err)
	}
	if _, err := ledger.UpdateHandover("order-1", "line-delivered", impl.LineDelivered, eligibilityBaseTime); err != nil {
		t.Fatalf("UpdateHandover failed: %v", err)
	}

	handed, err := ledger.EvaluateLine("order-1", "line-handed")
	if err != nil || handed.Result != impl.VerdictIntercept {
		t.Fatalf("handed verdict = %+v/%v, want intercept", handed, err)
	}
	picked, err := ledger.EvaluateLine("order-1", "line-picked")
	if err != nil || picked.Result != impl.VerdictReturn {
		t.Fatalf("picked verdict = %+v/%v, want return", picked, err)
	}
	delivered, err := ledger.EvaluateLine("order-1", "line-delivered")
	if err != nil || delivered.Result != impl.VerdictReturn {
		t.Fatalf("delivered verdict = %+v/%v, want return", delivered, err)
	}
}

func TestEvaluateOrderAggregatesLines(t *testing.T) {
	ledger := newEligibility()
	ledger.SetNow(eligibilityBaseTime)
	mustRegisterOrder(t, ledger, "order-1")
	mustRegisterLine(t, ledger, "order-1", "line-open", "carrier-1")
	mustRegisterLine(t, ledger, "order-1", "line-handed", "carrier-1")
	mustRegisterLine(t, ledger, "order-1", "line-delivered", "carrier-1")
	if _, err := ledger.UpdateHandover("order-1", "line-handed", impl.LineHandedNotPicked, eligibilityBaseTime); err != nil {
		t.Fatalf("UpdateHandover failed: %v", err)
	}
	if _, err := ledger.UpdateHandover("order-1", "line-delivered", impl.LineDelivered, eligibilityBaseTime); err != nil {
		t.Fatalf("UpdateHandover failed: %v", err)
	}

	verdict := mustEvaluateOrder(t, ledger, "order-1")
	if verdict.Watermark != 0 || verdict.VerdictVersion != 1 || verdict.State != impl.VerdictStateActive {
		t.Fatalf("verdict header = %+v, want watermark 0 version 1 active", verdict)
	}
	if verdict.Cancellable != 1 || verdict.Intercept != 1 || verdict.Return != 1 {
		t.Fatalf("verdict counts = %d/%d/%d, want 1/1/1", verdict.Cancellable, verdict.Intercept, verdict.Return)
	}
	if verdict.WholeCancellable {
		t.Fatal("three mixed lines reported whole-order cancellable")
	}
	if len(verdict.Lines) != 3 {
		t.Fatalf("verdict line count = %d, want 3", len(verdict.Lines))
	}
	if got := lineVerdictByID(t, verdict, "line-open").Result; got != impl.VerdictCancellable {
		t.Fatalf("line-open result = %q, want cancellable", got)
	}
	if got := lineVerdictByID(t, verdict, "line-handed").Result; got != impl.VerdictIntercept {
		t.Fatalf("line-handed result = %q, want intercept", got)
	}
	if got := lineVerdictByID(t, verdict, "line-delivered").Result; got != impl.VerdictReturn {
		t.Fatalf("line-delivered result = %q, want return", got)
	}
	again := mustEvaluateOrder(t, ledger, "order-1")
	if again.VerdictVersion != 1 {
		t.Fatalf("repeat evaluate version = %d, want 1", again.VerdictVersion)
	}
	if !again.CreatedAt.Equal(verdict.CreatedAt) {
		t.Fatalf("repeat evaluate created at = %v, want %v", again.CreatedAt, verdict.CreatedAt)
	}
}

func TestEvaluateOrderAllCancellable(t *testing.T) {
	ledger := newEligibility()
	ledger.SetNow(eligibilityBaseTime)
	mustRegisterOrder(t, ledger, "order-1")
	mustRegisterLine(t, ledger, "order-1", "line-1", "carrier-1")
	mustRegisterLine(t, ledger, "order-1", "line-2", "carrier-1")

	verdict := mustEvaluateOrder(t, ledger, "order-1")
	if !verdict.WholeCancellable {
		t.Fatal("all-open order reported not cancellable")
	}
	if verdict.Cancellable != 2 || verdict.Intercept != 0 || verdict.Return != 0 {
		t.Fatalf("verdict counts = %d/%d/%d, want 2/0/0", verdict.Cancellable, verdict.Intercept, verdict.Return)
	}
}

func TestAdvanceWatermarkInvalidatesVerdict(t *testing.T) {
	ledger := newEligibility()
	ledger.SetNow(eligibilityBaseTime)
	mustRegisterOrder(t, ledger, "order-1")
	mustRegisterLine(t, ledger, "order-1", "line-1", "carrier-1")
	first := mustEvaluateOrder(t, ledger, "order-1")

	advancedAt := eligibilityBaseTime.Add(20 * time.Minute)
	ledger.SetNow(advancedAt)
	watermark := mustAdvanceWatermark(t, ledger, "order-1", 5)
	if watermark.Seq != 5 || watermark.Previous != 0 || !watermark.Invalidated {
		t.Fatalf("watermark = %+v, want 5 previous 0 invalidated", watermark)
	}
	if !watermark.AdvancedAt.Equal(advancedAt) {
		t.Fatalf("advanced at = %v, want %v", watermark.AdvancedAt, advancedAt)
	}
	stale, ok := ledger.GetVerdict("order-1")
	if !ok || stale.State != impl.VerdictStateInvalid || stale.VerdictVersion != first.VerdictVersion {
		t.Fatalf("stale verdict = %+v/%v, want invalidated version %d", stale, ok, first.VerdictVersion)
	}
	if _, err := ledger.AdvanceWatermark("order-1", 3); !errors.Is(err, impl.ErrWatermarkBackwards) {
		t.Fatalf("backwards watermark error = %v, want ErrWatermarkBackwards", err)
	}
	if _, err := ledger.AdvanceWatermark("order-1", 5); !errors.Is(err, impl.ErrWatermarkBackwards) {
		t.Fatalf("equal watermark error = %v, want ErrWatermarkBackwards", err)
	}
	second := mustEvaluateOrder(t, ledger, "order-1")
	if second.VerdictVersion != 2 || second.Watermark != 5 || second.State != impl.VerdictStateActive {
		t.Fatalf("new verdict = %+v, want version 2 watermark 5 active", second)
	}
}

func TestWatermarkAdvanceRecalculates(t *testing.T) {
	ledger := newEligibility()
	ledger.SetNow(eligibilityBaseTime)
	mustRegisterOrder(t, ledger, "order-1")
	mustRegisterLine(t, ledger, "order-1", "line-1", "carrier-1")
	first := mustEvaluateOrder(t, ledger, "order-1")
	if first.Cancellable != 1 {
		t.Fatalf("first verdict cancellable = %d, want 1", first.Cancellable)
	}
	if _, err := ledger.UpdateHandover("order-1", "line-1", impl.LinePicked, eligibilityBaseTime); err != nil {
		t.Fatalf("UpdateHandover failed: %v", err)
	}
	watermark := mustAdvanceWatermark(t, ledger, "order-1", 1)
	if !watermark.Invalidated {
		t.Fatal("watermark advance did not invalidate the old verdict")
	}
	old, _ := ledger.GetVerdict("order-1")
	if old.State != impl.VerdictStateInvalid {
		t.Fatalf("old verdict state = %q, want invalidated", old.State)
	}
	second := mustEvaluateOrder(t, ledger, "order-1")
	if second.VerdictVersion != 2 || second.Return != 1 || second.Cancellable != 0 {
		t.Fatalf("second verdict = %+v, want version 2 return 1", second)
	}
	if history := ledger.VerdictHistory("order-1"); len(history) != 2 {
		t.Fatalf("history length = %d, want 2", len(history))
	}
}

func TestExpireVerdictRequiresVerdict(t *testing.T) {
	ledger := newEligibility()
	ledger.SetNow(eligibilityBaseTime)
	mustRegisterOrder(t, ledger, "order-1")
	mustRegisterLine(t, ledger, "order-1", "line-1", "carrier-1")

	if _, err := ledger.ExpireVerdict("order-1"); !errors.Is(err, impl.ErrNoVerdict) {
		t.Fatalf("expire without verdict error = %v, want ErrNoVerdict", err)
	}
	first := mustEvaluateOrder(t, ledger, "order-1")
	expired, err := ledger.ExpireVerdict("order-1")
	if err != nil {
		t.Fatalf("ExpireVerdict failed: %v", err)
	}
	if expired.State != impl.VerdictStateExpired || expired.VerdictVersion != first.VerdictVersion {
		t.Fatalf("expired verdict = %+v, want expired version %d", expired, first.VerdictVersion)
	}
	stored, _ := ledger.GetVerdict("order-1")
	if stored.State != impl.VerdictStateExpired {
		t.Fatalf("stored state after expire = %q, want expired", stored.State)
	}
	second := mustEvaluateOrder(t, ledger, "order-1")
	if second.VerdictVersion != 2 || second.State != impl.VerdictStateActive {
		t.Fatalf("verdict after expire = %+v, want version 2 active", second)
	}
}

func TestUpdateHandoverValidatesAndRecords(t *testing.T) {
	ledger := newEligibility()
	ledger.SetNow(eligibilityBaseTime)
	mustRegisterOrder(t, ledger, "order-1")
	mustRegisterLine(t, ledger, "order-1", "line-1", "carrier-1")

	if _, err := ledger.UpdateHandover("missing", "line-1", impl.LinePicked, eligibilityBaseTime); !errors.Is(err, impl.ErrOrderNotFound) {
		t.Fatalf("unknown order error = %v, want ErrOrderNotFound", err)
	}
	if _, err := ledger.UpdateHandover("order-1", "missing", impl.LinePicked, eligibilityBaseTime); !errors.Is(err, impl.ErrLineNotFound) {
		t.Fatalf("unknown line error = %v, want ErrLineNotFound", err)
	}
	if _, err := ledger.UpdateHandover("order-1", "line-1", "lost", eligibilityBaseTime); !errors.Is(err, impl.ErrInvalidHandoverStatus) {
		t.Fatalf("invalid status error = %v, want ErrInvalidHandoverStatus", err)
	}
	handoverAt := eligibilityBaseTime.Add(15 * time.Minute)
	updated, err := ledger.UpdateHandover("order-1", "line-1", impl.LineHandedNotPicked, handoverAt)
	if err != nil {
		t.Fatalf("UpdateHandover failed: %v", err)
	}
	if updated.Status != impl.LineHandedNotPicked || updated.Watermark != 0 {
		t.Fatalf("updated line = %+v, want handed_not_picked watermark 0", updated)
	}
	if !updated.HandoverAt.Equal(handoverAt) {
		t.Fatalf("handover at = %v, want %v", updated.HandoverAt, handoverAt)
	}
	mustAdvanceWatermark(t, ledger, "order-1", 4)
	next, err := ledger.UpdateHandover("order-1", "line-1", impl.LinePicked, handoverAt)
	if err != nil {
		t.Fatalf("UpdateHandover after advance failed: %v", err)
	}
	if next.Watermark != 4 || next.Status != impl.LinePicked {
		t.Fatalf("line after advance = %+v, want picked watermark 4", next)
	}
}

func TestEvaluateDoesNotChangeFulfillmentState(t *testing.T) {
	ledger := newEligibility()
	ledger.SetNow(eligibilityBaseTime)
	mustRegisterOrder(t, ledger, "order-1")
	mustRegisterLine(t, ledger, "order-1", "line-1", "carrier-1")
	mustRegisterLine(t, ledger, "order-1", "line-2", "carrier-1")
	if _, err := ledger.UpdateHandover("order-1", "line-2", impl.LineDelivered, eligibilityBaseTime); err != nil {
		t.Fatalf("UpdateHandover failed: %v", err)
	}

	before := ledger.ListLines("order-1")
	mustEvaluateOrder(t, ledger, "order-1")
	after := ledger.ListLines("order-1")
	if len(before) != len(after) {
		t.Fatalf("line count changed from %d to %d", len(before), len(after))
	}
	for i := range before {
		if before[i].Status != after[i].Status || before[i].Watermark != after[i].Watermark {
			t.Fatalf("line %q changed by evaluation: %+v -> %+v", before[i].LineID, before[i], after[i])
		}
	}
	order, ok := ledger.GetOrder("order-1")
	if !ok || order.Watermark != 0 {
		t.Fatalf("order after evaluation = %+v/%v, want watermark 0", order, ok)
	}
}

func TestListLinesRegistrationOrder(t *testing.T) {
	ledger := newEligibility()
	ledger.SetNow(eligibilityBaseTime)
	mustRegisterOrder(t, ledger, "order-1")
	mustRegisterLine(t, ledger, "order-1", "line-b", "carrier-1")
	mustRegisterLine(t, ledger, "order-1", "line-a", "carrier-1")
	mustRegisterLine(t, ledger, "order-1", "line-c", "carrier-1")

	lines := ledger.ListLines("order-1")
	if len(lines) != 3 {
		t.Fatalf("line count = %d, want 3", len(lines))
	}
	for i, want := range []string{"line-b", "line-a", "line-c"} {
		if lines[i].LineID != want {
			t.Fatalf("line %d = %q, want %q", i, lines[i].LineID, want)
		}
		if lines[i].CarrierID != "carrier-1" {
			t.Fatalf("line %d carrier = %q, want carrier-1", i, lines[i].CarrierID)
		}
	}
	if got := ledger.ListLines("missing"); len(got) != 0 {
		t.Fatalf("lines of unknown order = %+v, want empty", got)
	}
}

func TestVerdictHistoryRetainsInvalidatedVersions(t *testing.T) {
	ledger := newCappedEligibility(10, 2)
	ledger.SetNow(eligibilityBaseTime)
	mustRegisterOrder(t, ledger, "order-1")
	mustRegisterLine(t, ledger, "order-1", "line-1", "carrier-1")

	mustEvaluateOrder(t, ledger, "order-1")
	mustAdvanceWatermark(t, ledger, "order-1", 1)
	mustEvaluateOrder(t, ledger, "order-1")
	mustAdvanceWatermark(t, ledger, "order-1", 2)
	current := mustEvaluateOrder(t, ledger, "order-1")

	history := ledger.VerdictHistory("order-1")
	if len(history) != 2 {
		t.Fatalf("history length = %d, want capped 2", len(history))
	}
	if history[0].VerdictVersion != 2 || history[0].State != impl.VerdictStateInvalid {
		t.Fatalf("history[0] = %+v, want version 2 invalidated", history[0])
	}
	if history[1].VerdictVersion != current.VerdictVersion || history[1].State != impl.VerdictStateActive {
		t.Fatalf("history[1] = %+v, want current active", history[1])
	}
}

func TestSnapshotRestoreAndBadPayload(t *testing.T) {
	ledger := newEligibility()
	ledger.SetNow(eligibilityBaseTime)
	mustRegisterOrder(t, ledger, "order-1")
	mustRegisterLine(t, ledger, "order-1", "line-1", "carrier-1")
	mustRegisterLine(t, ledger, "order-1", "line-2", "carrier-1")
	if _, err := ledger.UpdateHandover("order-1", "line-2", impl.LineDelivered, eligibilityBaseTime); err != nil {
		t.Fatalf("UpdateHandover failed: %v", err)
	}
	mustEvaluateOrder(t, ledger, "order-1")
	mustAdvanceWatermark(t, ledger, "order-1", 2)
	if _, err := ledger.UpdateHandover("order-1", "line-1", impl.LineHandedNotPicked, eligibilityBaseTime); err != nil {
		t.Fatalf("UpdateHandover failed: %v", err)
	}
	current := mustEvaluateOrder(t, ledger, "order-1")

	payload, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newEligibility()
	restored.SetNow(eligibilityBaseTime)
	if err := restored.Restore(payload); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	order, ok := restored.GetOrder("order-1")
	if !ok || order.Watermark != 2 {
		t.Fatalf("restored order = %+v/%v, want watermark 2", order, ok)
	}
	stored, ok := restored.GetVerdict("order-1")
	if !ok || stored.VerdictVersion != current.VerdictVersion || stored.State != impl.VerdictStateActive {
		t.Fatalf("restored verdict = %+v/%v, want version %d active", stored, ok, current.VerdictVersion)
	}
	if stored.Cancellable != 0 || stored.Intercept != 1 || stored.Return != 1 {
		t.Fatalf("restored counts = %d/%d/%d, want 0/1/1", stored.Cancellable, stored.Intercept, stored.Return)
	}
	lines := restored.ListLines("order-1")
	if len(lines) != 2 || lines[0].Status != impl.LineHandedNotPicked || lines[1].Status != impl.LineDelivered {
		t.Fatalf("restored lines = %+v, want handover statuses kept", lines)
	}
	again := mustEvaluateOrder(t, restored, "order-1")
	if again.VerdictVersion != current.VerdictVersion {
		t.Fatalf("evaluate after restore version = %d, want %d", again.VerdictVersion, current.VerdictVersion)
	}
	if err := restored.Restore([]byte("junk")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if order, _ := restored.GetOrder("order-1"); order.Watermark != 2 {
		t.Fatalf("watermark after bad restore = %d, want 2", order.Watermark)
	}
}
