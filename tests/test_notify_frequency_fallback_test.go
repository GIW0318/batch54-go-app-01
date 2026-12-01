package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-notify-07"
)

const notifyWindowSeconds = 60

var notifyBaseTime = time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)

func notifyWindow(offset int) int {
	return int(notifyBaseTime.Unix()/int64(notifyWindowSeconds)) + offset
}

func notifyConfig() impl.NotifyConfig {
	return impl.NotifyConfig{
		WindowSeconds:   notifyWindowSeconds,
		CategoryLimits:  map[string]int{"marketing": 2, "critical": 5},
		FallbackChains:  map[string][]string{"marketing": {"email"}},
		DigestEnabled:   false,
		DigestCapacity:  2,
		MaxDeferWindows: 2,
		ChannelBudget:   map[string]int{"sms": 4},
		PreemptRatio:    0.5,
	}
}

func newNotifyRouter(cfg impl.NotifyConfig) *impl.NotifyFrequencyFallback {
	return impl.NewNotifyFrequencyFallback(cfg)
}

func notifyRequest(id, category, channel, priority string) impl.NotifyRequest {
	return impl.NotifyRequest{
		NotifyID:    id,
		RecipientID: "user-1",
		Category:    category,
		Channel:     channel,
		Priority:    priority,
	}
}

func evaluateNotify(t *testing.T, n *impl.NotifyFrequencyFallback, req impl.NotifyRequest) impl.FallbackDecision {
	t.Helper()
	decision, err := n.Evaluate(req)
	if err != nil {
		t.Fatalf("Evaluate(%q) failed: %v", req.NotifyID, err)
	}
	return decision
}

func TestEvaluateSendsUnderLimit(t *testing.T) {
	n := newNotifyRouter(notifyConfig())
	n.SetNow(notifyBaseTime)

	first := evaluateNotify(t, n, notifyRequest("n-1", "marketing", "sms", impl.PriorityNormal))
	if first.Action != impl.ActionSend {
		t.Fatalf("first action = %q, want send", first.Action)
	}
	if first.Channel != "sms" {
		t.Fatalf("first channel = %q, want sms", first.Channel)
	}
	if first.Window != notifyWindow(0) {
		t.Fatalf("first window = %d, want %d", first.Window, notifyWindow(0))
	}
	if got := n.Usage("user-1", "marketing", notifyWindow(0)); got != 1 {
		t.Fatalf("usage after first send = %d, want 1", got)
	}
	second := evaluateNotify(t, n, notifyRequest("n-2", "marketing", "sms", impl.PriorityNormal))
	if second.Action != impl.ActionSend {
		t.Fatalf("second action = %q, want send", second.Action)
	}
	if got := n.Usage("user-1", "marketing", notifyWindow(0)); got != 2 {
		t.Fatalf("usage after second send = %d, want 2", got)
	}
}

func TestEvaluateFallsBackWhenLimitReached(t *testing.T) {
	n := newNotifyRouter(notifyConfig())
	n.SetNow(notifyBaseTime)

	evaluateNotify(t, n, notifyRequest("n-1", "marketing", "sms", impl.PriorityNormal))
	evaluateNotify(t, n, notifyRequest("n-2", "marketing", "sms", impl.PriorityNormal))
	third := evaluateNotify(t, n, notifyRequest("n-3", "marketing", "sms", impl.PriorityNormal))

	if third.Action != impl.ActionFallback {
		t.Fatalf("over-limit action = %q, want fallback", third.Action)
	}
	if third.Channel != "email" {
		t.Fatalf("fallback channel = %q, want email", third.Channel)
	}
	if third.Reason == "" {
		t.Fatal("fallback decision has empty reason")
	}
	if got := n.Usage("user-1", "marketing", notifyWindow(0)); got != 2 {
		t.Fatalf("usage after fallback = %d, want 2", got)
	}
	stored, ok := n.GetDecision("n-3")
	if !ok || stored.Action != impl.ActionFallback || stored.Channel != "email" {
		t.Fatalf("stored decision = %+v, ok=%v; want fallback email", stored, ok)
	}
}

func TestEvaluateIsIdempotentPerWindow(t *testing.T) {
	n := newNotifyRouter(notifyConfig())
	n.SetNow(notifyBaseTime)

	first := evaluateNotify(t, n, notifyRequest("n-1", "marketing", "sms", impl.PriorityNormal))
	second := evaluateNotify(t, n, notifyRequest("n-1", "marketing", "sms", impl.PriorityNormal))
	if second.Action != first.Action || second.Channel != first.Channel {
		t.Fatalf("repeat decision = %+v, want %+v", second, first)
	}
	if got := n.Usage("user-1", "marketing", notifyWindow(0)); got != 1 {
		t.Fatalf("usage after repeat = %d, want 1", got)
	}
}

func TestChooseFallbackStableWithinWindow(t *testing.T) {
	cfg := notifyConfig()
	cfg.CategoryLimits["marketing"] = 1
	cfg.FallbackChains["marketing"] = []string{"email", "inapp"}
	n := newNotifyRouter(cfg)
	n.SetNow(notifyBaseTime)

	evaluateNotify(t, n, notifyRequest("n-1", "marketing", "sms", impl.PriorityNormal))
	evaluateNotify(t, n, notifyRequest("n-2", "marketing", "sms", impl.PriorityNormal))
	chosen, err := n.ChooseFallback(notifyRequest("n-2", "marketing", "sms", impl.PriorityNormal))
	if err != nil {
		t.Fatalf("ChooseFallback failed: %v", err)
	}
	if chosen.Action != impl.ActionFallback || chosen.Channel != "email" {
		t.Fatalf("chosen decision = %+v, want fallback email", chosen)
	}
	again, err := n.ChooseFallback(notifyRequest("n-2", "marketing", "sms", impl.PriorityNormal))
	if err != nil {
		t.Fatalf("second ChooseFallback failed: %v", err)
	}
	if again.Channel != "email" || again.Action != impl.ActionFallback {
		t.Fatalf("second decision = %+v, want same fallback email", again)
	}
	if got := n.Usage("user-1", "marketing", notifyWindow(0)); got != 1 {
		t.Fatalf("usage after fallback choice = %d, want 1", got)
	}
}

func TestChooseFallbackSkipsOriginalChannel(t *testing.T) {
	cfg := notifyConfig()
	cfg.CategoryLimits["marketing"] = 1
	cfg.FallbackChains["marketing"] = []string{"sms", "email"}
	n := newNotifyRouter(cfg)
	n.SetNow(notifyBaseTime)

	evaluateNotify(t, n, notifyRequest("n-1", "marketing", "sms", impl.PriorityNormal))
	second := evaluateNotify(t, n, notifyRequest("n-2", "marketing", "sms", impl.PriorityNormal))
	if second.Action != impl.ActionFallback {
		t.Fatalf("action = %q, want fallback", second.Action)
	}
	if second.Channel != "email" {
		t.Fatalf("fallback channel = %q, want email after skipping original sms", second.Channel)
	}
}

func TestFallbackChainExhaustedGoesToDigest(t *testing.T) {
	cfg := notifyConfig()
	cfg.CategoryLimits["marketing"] = 1
	cfg.FallbackChains["marketing"] = nil
	cfg.DigestEnabled = true
	cfg.DigestCapacity = 4
	n := newNotifyRouter(cfg)
	n.SetNow(notifyBaseTime)

	evaluateNotify(t, n, notifyRequest("n-1", "marketing", "sms", impl.PriorityNormal))
	second := evaluateNotify(t, n, notifyRequest("n-2", "marketing", "sms", impl.PriorityNormal))
	if second.Action != impl.ActionDigest {
		t.Fatalf("action = %q, want digest", second.Action)
	}
	entry, err := n.MergeIntoDigest("n-2")
	if err != nil {
		t.Fatalf("MergeIntoDigest failed: %v", err)
	}
	if len(entry.Items) != 1 || entry.Items[0] != "n-2" {
		t.Fatalf("digest items = %v, want [n-2]", entry.Items)
	}
	if got := n.Digest("user-1", notifyWindow(0)); len(got.Items) != 1 {
		t.Fatalf("stored digest items = %v, want one item", got.Items)
	}
}

func TestDigestMergesMultipleNotifications(t *testing.T) {
	cfg := notifyConfig()
	cfg.CategoryLimits["marketing"] = 1
	cfg.FallbackChains["marketing"] = nil
	cfg.DigestEnabled = true
	cfg.DigestCapacity = 2
	n := newNotifyRouter(cfg)
	n.SetNow(notifyBaseTime)

	evaluateNotify(t, n, notifyRequest("n-0", "marketing", "sms", impl.PriorityNormal))
	evaluateNotify(t, n, notifyRequest("n-1", "marketing", "sms", impl.PriorityNormal))
	evaluateNotify(t, n, notifyRequest("n-2", "marketing", "sms", impl.PriorityNormal))
	if _, err := n.MergeIntoDigest("n-1"); err != nil {
		t.Fatalf("MergeIntoDigest(n-1) failed: %v", err)
	}
	entry, err := n.MergeIntoDigest("n-2")
	if err != nil {
		t.Fatalf("MergeIntoDigest(n-2) failed: %v", err)
	}
	if len(entry.Items) != 2 || entry.Items[0] != "n-1" || entry.Items[1] != "n-2" {
		t.Fatalf("digest items = %v, want [n-1 n-2]", entry.Items)
	}
	third := evaluateNotify(t, n, notifyRequest("n-3", "marketing", "sms", impl.PriorityNormal))
	if third.Action != impl.ActionDefer {
		t.Fatalf("action with full digest = %q, want defer", third.Action)
	}
}

func TestDeferWhenDigestUnavailable(t *testing.T) {
	cfg := notifyConfig()
	cfg.CategoryLimits["marketing"] = 1
	cfg.FallbackChains["marketing"] = nil
	cfg.DigestEnabled = false
	n := newNotifyRouter(cfg)
	n.SetNow(notifyBaseTime)

	sent := evaluateNotify(t, n, notifyRequest("n-1", "marketing", "sms", impl.PriorityNormal))
	deferred := evaluateNotify(t, n, notifyRequest("n-2", "marketing", "sms", impl.PriorityNormal))
	if deferred.Action != impl.ActionDefer {
		t.Fatalf("action = %q, want defer", deferred.Action)
	}
	entry, err := n.Defer("n-2")
	if err != nil {
		t.Fatalf("Defer failed: %v", err)
	}
	if entry.NotifyID != "n-2" || entry.Reason == "" {
		t.Fatalf("defer entry = %+v, want n-2 with reason", entry)
	}
	queued := n.Deferred(notifyWindow(0))
	if len(queued) != 1 || queued[0].NotifyID != "n-2" {
		t.Fatalf("deferred queue = %+v, want [n-2]", queued)
	}
	if _, err := n.Defer("n-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("Defer(send decision) error = %v, want ErrStateConflict", err)
	}
	if sent.Action != impl.ActionSend {
		t.Fatalf("first action = %q, want send", sent.Action)
	}
}

func TestPreemptWithinRatioLimit(t *testing.T) {
	cfg := notifyConfig()
	cfg.CategoryLimits["marketing"] = 5
	n := newNotifyRouter(cfg)
	n.SetNow(notifyBaseTime)

	evaluateNotify(t, n, notifyRequest("n-1", "marketing", "sms", impl.PriorityNormal))
	evaluateNotify(t, n, notifyRequest("n-2", "marketing", "sms", impl.PriorityNormal))
	evaluateNotify(t, n, notifyRequest("h-1", "critical", "sms", impl.PriorityHigh))

	victims, err := n.Preempt("h-1")
	if err != nil {
		t.Fatalf("Preempt failed: %v", err)
	}
	if len(victims) != 1 {
		t.Fatalf("victim count = %d, want 1", len(victims))
	}
	if victims[0].NotifyID != "n-1" && victims[0].NotifyID != "n-2" {
		t.Fatalf("victim = %+v, want one normal sms notification", victims[0])
	}
	victimDecision, ok := n.GetDecision(victims[0].NotifyID)
	if !ok || victimDecision.Action != impl.ActionDefer {
		t.Fatalf("victim decision = %+v, ok=%v; want defer", victimDecision, ok)
	}
	if got := len(n.Deferred(notifyWindow(0))); got != 1 {
		t.Fatalf("deferred count after preempt = %d, want 1", got)
	}
	if _, err := n.Preempt("n-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("Preempt(normal) error = %v, want ErrStateConflict", err)
	}
}

func TestPreemptBeyondRatioRejected(t *testing.T) {
	cfg := notifyConfig()
	cfg.CategoryLimits["marketing"] = 5
	n := newNotifyRouter(cfg)
	n.SetNow(notifyBaseTime)

	evaluateNotify(t, n, notifyRequest("n-1", "marketing", "sms", impl.PriorityNormal))
	evaluateNotify(t, n, notifyRequest("n-2", "marketing", "sms", impl.PriorityNormal))
	evaluateNotify(t, n, notifyRequest("h-1", "critical", "sms", impl.PriorityHigh))
	evaluateNotify(t, n, notifyRequest("h-2", "critical", "sms", impl.PriorityHigh))
	evaluateNotify(t, n, notifyRequest("h-3", "critical", "sms", impl.PriorityHigh))

	if _, err := n.Preempt("h-1"); err != nil {
		t.Fatalf("first Preempt failed: %v", err)
	}
	if _, err := n.Preempt("h-2"); err != nil {
		t.Fatalf("second Preempt failed: %v", err)
	}
	if _, err := n.Preempt("h-3"); !errors.Is(err, impl.ErrPreemptLimit) {
		t.Fatalf("third Preempt error = %v, want ErrPreemptLimit", err)
	}
	decision, ok := n.GetDecision("h-3")
	if !ok || decision.Action != impl.ActionSend {
		t.Fatalf("rejected preemptor decision = %+v, ok=%v; want send", decision, ok)
	}
}

func TestPreemptedNotificationMovesToDefer(t *testing.T) {
	cfg := notifyConfig()
	cfg.CategoryLimits["marketing"] = 5
	n := newNotifyRouter(cfg)
	n.SetNow(notifyBaseTime)

	evaluateNotify(t, n, notifyRequest("n-1", "marketing", "sms", impl.PriorityNormal))
	evaluateNotify(t, n, notifyRequest("h-1", "critical", "sms", impl.PriorityHigh))

	victims, err := n.Preempt("h-1")
	if err != nil {
		t.Fatalf("Preempt failed: %v", err)
	}
	if len(victims) != 1 || victims[0].NotifyID != "n-1" {
		t.Fatalf("victims = %+v, want [n-1]", victims)
	}
	if victims[0].Channel != "sms" {
		t.Fatalf("victim channel = %q, want sms", victims[0].Channel)
	}
	decision, ok := n.GetDecision("n-1")
	if !ok {
		t.Fatal("victim decision missing after preempt")
	}
	if decision.Action != impl.ActionDefer || decision.Reason != "preempted" {
		t.Fatalf("victim decision = %+v, want defer with reason preempted", decision)
	}
	queued := n.Deferred(notifyWindow(0))
	if len(queued) != 1 || queued[0].NotifyID != "n-1" {
		t.Fatalf("deferred queue = %+v, want [n-1]", queued)
	}
}

func TestReevaluateDeferredSendsInNextWindow(t *testing.T) {
	cfg := notifyConfig()
	cfg.CategoryLimits["marketing"] = 1
	cfg.FallbackChains["marketing"] = nil
	n := newNotifyRouter(cfg)
	n.SetNow(notifyBaseTime)

	evaluateNotify(t, n, notifyRequest("n-1", "marketing", "sms", impl.PriorityNormal))
	evaluateNotify(t, n, notifyRequest("n-2", "marketing", "sms", impl.PriorityNormal))
	if _, err := n.Defer("n-2"); err != nil {
		t.Fatalf("Defer failed: %v", err)
	}
	if got := len(n.Deferred(notifyWindow(0))); got != 1 {
		t.Fatalf("deferred count = %d, want 1", got)
	}

	n.SetNow(notifyBaseTime.Add(time.Duration(notifyWindowSeconds) * time.Second))
	decisions, err := n.ReevaluateDeferred(notifyWindow(1))
	if err != nil {
		t.Fatalf("ReevaluateDeferred failed: %v", err)
	}
	if len(decisions) != 1 || decisions[0].NotifyID != "n-2" {
		t.Fatalf("reevaluated decisions = %+v, want [n-2]", decisions)
	}
	if decisions[0].Action != impl.ActionSend || decisions[0].Channel != "sms" {
		t.Fatalf("reevaluated decision = %+v, want send on sms", decisions[0])
	}
	if got := n.Usage("user-1", "marketing", notifyWindow(1)); got != 1 {
		t.Fatalf("usage in next window = %d, want 1", got)
	}
	if got := len(n.Deferred(notifyWindow(0))); got != 0 {
		t.Fatalf("old deferred queue size = %d, want 0", got)
	}
	stored, ok := n.GetDecision("n-2")
	if !ok || stored.Window != notifyWindow(1) || stored.Action != impl.ActionSend {
		t.Fatalf("decision after reevaluate = %+v, ok=%v; want send in next window", stored, ok)
	}
}

func TestDeferredPastMaxWindowsAbandons(t *testing.T) {
	cfg := notifyConfig()
	cfg.CategoryLimits["marketing"] = 1
	cfg.FallbackChains["marketing"] = nil
	cfg.DigestEnabled = true
	cfg.DigestCapacity = 4
	cfg.MaxDeferWindows = 1
	n := newNotifyRouter(cfg)
	n.SetNow(notifyBaseTime)

	evaluateNotify(t, n, notifyRequest("n-1", "marketing", "sms", impl.PriorityNormal))
	evaluateNotify(t, n, notifyRequest("n-2", "marketing", "sms", impl.PriorityNormal))
	if _, err := n.Defer("n-2"); err != nil {
		t.Fatalf("Defer failed: %v", err)
	}

	n.SetNow(notifyBaseTime.Add(2 * time.Duration(notifyWindowSeconds) * time.Second))
	decisions, err := n.ReevaluateDeferred(notifyWindow(2))
	if err != nil {
		t.Fatalf("ReevaluateDeferred failed: %v", err)
	}
	if len(decisions) != 1 || decisions[0].NotifyID != "n-2" {
		t.Fatalf("expired decisions = %+v, want [n-2]", decisions)
	}
	if decisions[0].Action != impl.ActionDigest {
		t.Fatalf("expired action = %q, want digest", decisions[0].Action)
	}
	if got := n.Digest("user-1", notifyWindow(2)); len(got.Items) != 1 || got.Items[0] != "n-2" {
		t.Fatalf("expired digest = %+v, want [n-2]", got)
	}
}

func TestValidationAndDecisionStates(t *testing.T) {
	n := newNotifyRouter(notifyConfig())
	n.SetNow(notifyBaseTime)

	if _, err := n.Evaluate(impl.NotifyRequest{NotifyID: " ", RecipientID: "user-1", Category: "marketing", Channel: "sms"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank notify id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := n.Evaluate(notifyRequest("n-x", "unknown", "sms", impl.PriorityNormal)); !errors.Is(err, impl.ErrUnknownCategory) {
		t.Fatalf("unknown category error = %v, want ErrUnknownCategory", err)
	}
	if _, ok := n.GetDecision("n-missing"); ok {
		t.Fatal("GetDecision(unknown) returned ok")
	}
	if _, err := n.Deliver("n-missing"); !errors.Is(err, impl.ErrDecisionMissing) {
		t.Fatalf("Deliver(unknown) error = %v, want ErrDecisionMissing", err)
	}
	evaluateNotify(t, n, notifyRequest("n-1", "marketing", "sms", impl.PriorityNormal))
	if _, err := n.Defer("n-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("Defer(send) error = %v, want ErrStateConflict", err)
	}
	if _, err := n.MergeIntoDigest("n-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("MergeIntoDigest(send) error = %v, want ErrStateConflict", err)
	}
	delivered, err := n.Deliver("n-1")
	if err != nil {
		t.Fatalf("Deliver failed: %v", err)
	}
	if delivered.Status != impl.StatusDelivered {
		t.Fatalf("delivered status = %q, want delivered", delivered.Status)
	}
	if _, err := n.Deliver("n-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second Deliver error = %v, want ErrStateConflict", err)
	}
	if _, err := n.ReportDelivery("n-1", "late"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("ReportDelivery after deliver error = %v, want ErrStateConflict", err)
	}
	if _, err := n.Abandon("n-1", "operator"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("Abandon(send) error = %v, want ErrStateConflict", err)
	}
}

func TestSnapshotRestoreKeepsDecisionsAndDeferred(t *testing.T) {
	cfg := notifyConfig()
	cfg.CategoryLimits["marketing"] = 1
	cfg.FallbackChains["marketing"] = nil
	n := newNotifyRouter(cfg)
	n.SetNow(notifyBaseTime)

	evaluateNotify(t, n, notifyRequest("n-1", "marketing", "sms", impl.PriorityNormal))
	evaluateNotify(t, n, notifyRequest("n-2", "marketing", "sms", impl.PriorityNormal))
	if _, err := n.Defer("n-2"); err != nil {
		t.Fatalf("Defer failed: %v", err)
	}
	data, err := n.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newNotifyRouter(cfg)
	restored.SetNow(notifyBaseTime)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if decision, ok := restored.GetDecision("n-1"); !ok || decision.Action != impl.ActionSend {
		t.Fatalf("restored n-1 decision = %+v, ok=%v; want send", decision, ok)
	}
	if decision, ok := restored.GetDecision("n-2"); !ok || decision.Action != impl.ActionDefer {
		t.Fatalf("restored n-2 decision = %+v, ok=%v; want defer", decision, ok)
	}
	if got := len(restored.Deferred(notifyWindow(0))); got != 1 {
		t.Fatalf("restored deferred count = %d, want 1", got)
	}
	if got := restored.Usage("user-1", "marketing", notifyWindow(0)); got != 1 {
		t.Fatalf("restored usage = %d, want 1", got)
	}
	delivered, err := restored.Deliver("n-1")
	if err != nil {
		t.Fatalf("Deliver after restore failed: %v", err)
	}
	if delivered.Status != impl.StatusDelivered {
		t.Fatalf("restored delivery status = %q, want delivered", delivered.Status)
	}

	if err := restored.Restore([]byte(`{"decisions":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	if decision, ok := restored.GetDecision("n-1"); !ok || decision.Status != impl.StatusDelivered {
		t.Fatalf("decision after malformed restore = %+v, ok=%v; want delivered", decision, ok)
	}
}
