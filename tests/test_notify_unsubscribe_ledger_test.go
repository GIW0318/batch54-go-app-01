package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-notify-08"
)

func newNotifyLedger() *impl.NotifyUnsubscribeLedger {
	return impl.NewNotifyUnsubscribeLedger(impl.NotifyConfig{MaxOpenRequestsPerUser: 10})
}

func notifyClock(hour, minute int) time.Time {
	return time.Date(2026, 5, 11, hour, minute, 0, 0, time.UTC)
}

func seedPreferences(t *testing.T, l *impl.NotifyUnsubscribeLedger, userID string) {
	t.Helper()
	cells := []struct {
		category string
		channel  string
		on       bool
	}{
		{"promo", "email", true},
		{"promo", "sms", true},
		{"alert", "email", true},
		{"alert", "sms", false},
	}
	for _, cell := range cells {
		if err := l.SetPreference(userID, cell.category, cell.channel, cell.on); err != nil {
			t.Fatalf("SetPreference failed: %v", err)
		}
	}
}

func preference(t *testing.T, l *impl.NotifyUnsubscribeLedger, userID, category, channel string) bool {
	t.Helper()
	for _, cell := range l.Preferences(userID) {
		if cell.Category == category && cell.Channel == channel {
			return cell.Subscribed
		}
	}
	t.Fatalf("preference %s/%s missing for %s", category, channel, userID)
	return false
}

func submitUnsubscribe(t *testing.T, l *impl.NotifyUnsubscribeLedger, userID string, scope impl.Scope) impl.UnsubscribeRequest {
	t.Helper()
	request, err := l.SubmitUnsubscribe(userID, scope)
	if err != nil {
		t.Fatalf("SubmitUnsubscribe(%s) failed: %v", scope.Level, err)
	}
	return request
}

func applyUnsubscribe(t *testing.T, l *impl.NotifyUnsubscribeLedger, requestID string) []impl.PrefCell {
	t.Helper()
	snapshot, err := l.ApplyToPreference(requestID)
	if err != nil {
		t.Fatalf("ApplyToPreference(%q) failed: %v", requestID, err)
	}
	return snapshot
}

func requestByID(t *testing.T, requests []impl.UnsubscribeRequest, id string) impl.UnsubscribeRequest {
	t.Helper()
	for _, request := range requests {
		if request.ID == id {
			return request
		}
	}
	t.Fatalf("request %q not present in %+v", id, requests)
	return impl.UnsubscribeRequest{}
}

func TestSetPreferenceAndMatrix(t *testing.T) {
	l := newNotifyLedger()
	l.SetNow(notifyClock(9, 0))
	seedPreferences(t, l, "user-1")

	cells := l.Preferences("user-1")
	if len(cells) != 4 {
		t.Fatalf("preference cell count = %d, want 4", len(cells))
	}
	want := []struct {
		category string
		channel  string
		on       bool
	}{
		{"alert", "email", true},
		{"alert", "sms", false},
		{"promo", "email", true},
		{"promo", "sms", true},
	}
	for index, cell := range want {
		if cells[index].Category != cell.category || cells[index].Channel != cell.channel || cells[index].Subscribed != cell.on {
			t.Fatalf("cell %d = %+v, want %s/%s=%t", index, cells[index], cell.category, cell.channel, cell.on)
		}
	}
	if err := l.SetPreference(" ", "promo", "email", true); !errors.Is(err, impl.ErrInvalidUser) {
		t.Fatalf("blank user error = %v, want ErrInvalidUser", err)
	}
	if err := l.SetPreference("user-1", "", "email", true); !errors.Is(err, impl.ErrInvalidScope) {
		t.Fatalf("blank category error = %v, want ErrInvalidScope", err)
	}
}

func TestSubmitUnsubscribeValidates(t *testing.T) {
	l := newNotifyLedger()
	l.SetNow(notifyClock(9, 0))

	if _, err := l.SubmitUnsubscribe("", impl.Scope{Level: impl.ScopeLevelGlobal}); !errors.Is(err, impl.ErrInvalidUser) {
		t.Fatalf("blank user error = %v, want ErrInvalidUser", err)
	}
	if _, err := l.SubmitUnsubscribe("user-1", impl.Scope{Level: impl.ScopeLevelGlobal, Category: "promo"}); !errors.Is(err, impl.ErrInvalidScope) {
		t.Fatalf("global with category error = %v, want ErrInvalidScope", err)
	}
	if _, err := l.SubmitUnsubscribe("user-1", impl.Scope{Level: impl.ScopeLevelCategory}); !errors.Is(err, impl.ErrInvalidScope) {
		t.Fatalf("category without category error = %v, want ErrInvalidScope", err)
	}
	if _, err := l.SubmitUnsubscribe("user-1", impl.Scope{Level: impl.ScopeLevelChannel}); !errors.Is(err, impl.ErrInvalidScope) {
		t.Fatalf("channel without channel error = %v, want ErrInvalidScope", err)
	}
	if _, err := l.SubmitUnsubscribe("user-1", impl.Scope{Level: "unknown"}); !errors.Is(err, impl.ErrInvalidScope) {
		t.Fatalf("unknown level error = %v, want ErrInvalidScope", err)
	}

	request := submitUnsubscribe(t, l, "user-1", impl.Scope{Level: impl.ScopeLevelCategory, Category: "promo"})
	if request.State != impl.RequestStateSubmitted || request.Scope.Category != "promo" {
		t.Fatalf("request = %+v", request)
	}
}

func TestDuplicateSubmitReturnsOriginal(t *testing.T) {
	l := newNotifyLedger()
	l.SetNow(notifyClock(9, 0))
	scope := impl.Scope{Level: impl.ScopeLevelCategory, Category: "promo"}

	first := submitUnsubscribe(t, l, "user-1", scope)
	second := submitUnsubscribe(t, l, "user-1", scope)
	if second.ID != first.ID {
		t.Fatalf("duplicate request id = %q, want %q", second.ID, first.ID)
	}
	if got := len(l.Requests("user-1")); got != 1 {
		t.Fatalf("request count = %d, want 1", got)
	}

	global := submitUnsubscribe(t, l, "user-1", impl.Scope{Level: impl.ScopeLevelGlobal})
	repeat := submitUnsubscribe(t, l, "user-1", impl.Scope{Level: impl.ScopeLevelGlobal})
	if repeat.ID != global.ID {
		t.Fatalf("duplicate global id = %q, want %q", repeat.ID, global.ID)
	}
	covered := submitUnsubscribe(t, l, "user-1", scope)
	if covered.ID != global.ID {
		t.Fatalf("category under global id = %q, want global %q", covered.ID, global.ID)
	}
}

func TestGlobalScopeAbsorbsEarlierCategory(t *testing.T) {
	l := newNotifyLedger()
	l.SetNow(notifyClock(9, 0))
	seedPreferences(t, l, "user-1")

	category := submitUnsubscribe(t, l, "user-1", impl.Scope{Level: impl.ScopeLevelCategory, Category: "promo"})
	applyUnsubscribe(t, l, category.ID)
	global := submitUnsubscribe(t, l, "user-1", impl.Scope{Level: impl.ScopeLevelGlobal})
	applyUnsubscribe(t, l, global.ID)

	merged := requestByID(t, l.Requests("user-1"), category.ID)
	if merged.State != impl.RequestStateMerged {
		t.Fatalf("earlier category state = %q, want merged", merged.State)
	}
	effective, err := l.GetEffectiveScope("user-1")
	if err != nil {
		t.Fatalf("GetEffectiveScope failed: %v", err)
	}
	if !effective.Global {
		t.Fatalf("effective scope = %+v, want global", effective)
	}
	if len(effective.OpenRequestIDs) != 1 || effective.OpenRequestIDs[0] != global.ID {
		t.Fatalf("open request ids = %v, want [%s]", effective.OpenRequestIDs, global.ID)
	}
	if preference(t, l, "user-1", "promo", "email") || preference(t, l, "user-1", "alert", "email") || preference(t, l, "user-1", "alert", "sms") {
		t.Fatal("preferences after global unsubscribe are still on")
	}
}

func TestMergeScopePrecedence(t *testing.T) {
	l := newNotifyLedger()
	channel := impl.Scope{Level: impl.ScopeLevelChannel, Channel: "email"}
	category := impl.Scope{Level: impl.ScopeLevelCategory, Category: "promo"}
	global := impl.Scope{Level: impl.ScopeLevelGlobal}

	merged, err := l.MergeScope(channel, category)
	if err != nil {
		t.Fatalf("MergeScope(channel, category) failed: %v", err)
	}
	if merged.Level != impl.ScopeLevelCategory || merged.Category != "promo" {
		t.Fatalf("merged scope = %+v, want category promo", merged)
	}
	merged, err = l.MergeScope(category, global)
	if err != nil {
		t.Fatalf("MergeScope(category, global) failed: %v", err)
	}
	if merged.Level != impl.ScopeLevelGlobal {
		t.Fatalf("merged scope = %+v, want global", merged)
	}
	merged, err = l.MergeScope(category, category)
	if err != nil {
		t.Fatalf("MergeScope(category, category) failed: %v", err)
	}
	if merged.Level != impl.ScopeLevelCategory || merged.Category != "promo" {
		t.Fatalf("merged scope = %+v, want category promo", merged)
	}
	if _, err := l.MergeScope(category, impl.Scope{Level: impl.ScopeLevelCategory, Category: "alert"}); !errors.Is(err, impl.ErrScopeConflict) {
		t.Fatalf("incomparable scopes error = %v, want ErrScopeConflict", err)
	}
}

func TestApplyWritesPreferenceAndSnapshot(t *testing.T) {
	l := newNotifyLedger()
	l.SetNow(notifyClock(9, 0))
	seedPreferences(t, l, "user-1")
	request := submitUnsubscribe(t, l, "user-1", impl.Scope{Level: impl.ScopeLevelCategory, Category: "promo"})

	snapshot := applyUnsubscribe(t, l, request.ID)
	if len(snapshot) != 2 {
		t.Fatalf("snapshot cells = %+v, want 2 promo cells", snapshot)
	}
	for _, cell := range snapshot {
		if cell.Category != "promo" || !cell.Subscribed {
			t.Fatalf("snapshot cell = %+v, want subscribed promo cell", cell)
		}
	}
	if preference(t, l, "user-1", "promo", "email") || preference(t, l, "user-1", "promo", "sms") {
		t.Fatal("promo cells are still subscribed after apply")
	}
	if !preference(t, l, "user-1", "alert", "email") {
		t.Fatal("alert/email was changed by a promo unsubscribe")
	}
	saved := requestByID(t, l.Requests("user-1"), request.ID)
	if saved.State != impl.RequestStateEffective {
		t.Fatalf("request state = %q, want effective", saved.State)
	}
	again := applyUnsubscribe(t, l, request.ID)
	if len(again) != 2 {
		t.Fatalf("second apply snapshot = %+v, want 2 cells", again)
	}
	if preference(t, l, "user-1", "promo", "email") {
		t.Fatal("promo/email came back after idempotent apply")
	}
}

func TestApplyGlobalDisablesAllCells(t *testing.T) {
	l := newNotifyLedger()
	l.SetNow(notifyClock(9, 0))
	seedPreferences(t, l, "user-1")
	request := submitUnsubscribe(t, l, "user-1", impl.Scope{Level: impl.ScopeLevelGlobal})

	snapshot := applyUnsubscribe(t, l, request.ID)
	if len(snapshot) != 4 {
		t.Fatalf("global snapshot cells = %+v, want 4", snapshot)
	}
	for _, category := range []string{"promo", "alert"} {
		for _, channel := range []string{"email", "sms"} {
			if preference(t, l, "user-1", category, channel) {
				t.Fatalf("%s/%s is still subscribed after global unsubscribe", category, channel)
			}
		}
	}
}

func TestMarkPendingDoesNotRollback(t *testing.T) {
	l := newNotifyLedger()
	l.SetNow(notifyClock(9, 0))
	seedPreferences(t, l, "user-1")
	request := submitUnsubscribe(t, l, "user-1", impl.Scope{Level: impl.ScopeLevelChannel, Channel: "email"})
	applyUnsubscribe(t, l, request.ID)

	updated, err := l.MarkPending(request.ID, "email", "relay timeout")
	if err != nil {
		t.Fatalf("MarkPending failed: %v", err)
	}
	if updated.State != impl.RequestStateEffective {
		t.Fatalf("request state after pending = %q, want effective", updated.State)
	}
	if len(updated.PendingChannels) != 1 || updated.PendingChannels[0] != "email" {
		t.Fatalf("pending channels = %v, want [email]", updated.PendingChannels)
	}
	if preference(t, l, "user-1", "promo", "email") || preference(t, l, "user-1", "alert", "email") {
		t.Fatal("email cells were rolled back by a propagation failure")
	}
	pending := l.PendingPropagations("user-1")
	if len(pending) != 1 || pending[0].Channel != "email" || pending[0].Reason != "relay timeout" {
		t.Fatalf("pending propagations = %+v", pending)
	}
}

func TestPropagateSuccess(t *testing.T) {
	l := newNotifyLedger()
	l.SetNow(notifyClock(9, 0))
	seedPreferences(t, l, "user-1")
	request := submitUnsubscribe(t, l, "user-1", impl.Scope{Level: impl.ScopeLevelChannel, Channel: "email"})

	if _, err := l.Propagate(request.ID, "email"); !errors.Is(err, impl.ErrNotEffective) {
		t.Fatalf("propagate before apply error = %v, want ErrNotEffective", err)
	}
	applyUnsubscribe(t, l, request.ID)
	if _, err := l.MarkPending(request.ID, "email", "relay timeout"); err != nil {
		t.Fatalf("MarkPending failed: %v", err)
	}
	updated, err := l.Propagate(request.ID, "email")
	if err != nil {
		t.Fatalf("Propagate failed: %v", err)
	}
	if len(updated.DeliveredChannels) != 1 || updated.DeliveredChannels[0] != "email" {
		t.Fatalf("delivered channels = %v, want [email]", updated.DeliveredChannels)
	}
	if len(updated.PendingChannels) != 0 {
		t.Fatalf("pending channels after success = %v, want empty", updated.PendingChannels)
	}
	if got := len(l.PendingPropagations("user-1")); got != 0 {
		t.Fatalf("pending propagation count = %d, want 0", got)
	}
}

func TestResubscribeRestoresCoveredCells(t *testing.T) {
	l := newNotifyLedger()
	l.SetNow(notifyClock(9, 0))
	seedPreferences(t, l, "user-1")
	request := submitUnsubscribe(t, l, "user-1", impl.Scope{Level: impl.ScopeLevelChannel, Channel: "email"})
	applyUnsubscribe(t, l, request.ID)

	result, err := l.Resubscribe("user-1", request.ID)
	if err != nil {
		t.Fatalf("Resubscribe failed: %v", err)
	}
	if result.Request.State != impl.RequestStateRevoked {
		t.Fatalf("request state = %q, want revoked", result.Request.State)
	}
	if len(result.Restored) != 2 {
		t.Fatalf("restored cells = %+v, want 2 email cells", result.Restored)
	}
	if !preference(t, l, "user-1", "promo", "email") || !preference(t, l, "user-1", "alert", "email") {
		t.Fatal("email cells were not restored")
	}
	if !preference(t, l, "user-1", "promo", "sms") {
		t.Fatal("unrelated sms preference was changed")
	}
	if len(result.Effective.Channels) != 0 || result.Effective.Global {
		t.Fatalf("effective scope after resubscribe = %+v, want empty", result.Effective)
	}
}

func TestResubscribeKeepsEarlierGlobal(t *testing.T) {
	l := newNotifyLedger()
	l.SetNow(notifyClock(9, 0))
	seedPreferences(t, l, "user-1")
	global := submitUnsubscribe(t, l, "user-1", impl.Scope{Level: impl.ScopeLevelGlobal})
	applyUnsubscribe(t, l, global.ID)
	category := submitUnsubscribe(t, l, "user-1", impl.Scope{Level: impl.ScopeLevelCategory, Category: "promo"})
	applyUnsubscribe(t, l, category.ID)

	result, err := l.Resubscribe("user-1", category.ID)
	if err != nil {
		t.Fatalf("Resubscribe failed: %v", err)
	}
	if len(result.Restored) != 0 {
		t.Fatalf("restored cells = %+v, want none under an earlier global unsubscribe", result.Restored)
	}
	if !result.Effective.Global {
		t.Fatalf("effective scope = %+v, want global to remain", result.Effective)
	}
	if preference(t, l, "user-1", "promo", "email") || preference(t, l, "user-1", "alert", "email") {
		t.Fatal("resubscribe re-enabled a cell still covered by the global unsubscribe")
	}
}

func TestResubscribeUnknownOrClosed(t *testing.T) {
	l := newNotifyLedger()
	l.SetNow(notifyClock(9, 0))
	seedPreferences(t, l, "user-1")

	if _, err := l.Resubscribe("user-1", "request-missing"); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("unknown resubscribe error = %v, want ErrRequestNotFound", err)
	}
	request := submitUnsubscribe(t, l, "user-1", impl.Scope{Level: impl.ScopeLevelGlobal})
	applyUnsubscribe(t, l, request.ID)
	if _, err := l.Resubscribe("user-1", request.ID); err != nil {
		t.Fatalf("Resubscribe failed: %v", err)
	}
	if _, err := l.Resubscribe("user-1", request.ID); !errors.Is(err, impl.ErrRequestClosed) {
		t.Fatalf("second resubscribe error = %v, want ErrRequestClosed", err)
	}
}

func TestEffectiveScopeFromRequests(t *testing.T) {
	l := newNotifyLedger()
	l.SetNow(notifyClock(9, 0))
	seedPreferences(t, l, "user-1")
	category := submitUnsubscribe(t, l, "user-1", impl.Scope{Level: impl.ScopeLevelCategory, Category: "promo"})
	applyUnsubscribe(t, l, category.ID)
	channel := submitUnsubscribe(t, l, "user-1", impl.Scope{Level: impl.ScopeLevelChannel, Channel: "email"})
	applyUnsubscribe(t, l, channel.ID)

	effective, err := l.GetEffectiveScope("user-1")
	if err != nil {
		t.Fatalf("GetEffectiveScope failed: %v", err)
	}
	if effective.Global {
		t.Fatalf("effective scope = %+v, want non-global", effective)
	}
	if len(effective.Categories) != 1 || effective.Categories[0] != "promo" {
		t.Fatalf("effective categories = %v, want [promo]", effective.Categories)
	}
	if len(effective.Channels) != 1 || effective.Channels[0] != "email" {
		t.Fatalf("effective channels = %v, want [email]", effective.Channels)
	}
	if len(effective.OpenRequestIDs) != 2 {
		t.Fatalf("open request ids = %v, want 2 entries", effective.OpenRequestIDs)
	}
}

func TestSnapshotRestorePendingSurvives(t *testing.T) {
	l := newNotifyLedger()
	l.SetNow(notifyClock(9, 0))
	seedPreferences(t, l, "user-1")
	request := submitUnsubscribe(t, l, "user-1", impl.Scope{Level: impl.ScopeLevelChannel, Channel: "email"})
	applyUnsubscribe(t, l, request.ID)
	if _, err := l.MarkPending(request.ID, "email", "relay timeout"); err != nil {
		t.Fatalf("MarkPending failed: %v", err)
	}

	payload, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newNotifyLedger()
	if err := restored.Restore(payload); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if preference(t, l, "user-1", "promo", "email") {
		t.Fatal("source ledger preference changed before restore check")
	}
	if preference(t, restored, "user-1", "promo", "email") || preference(t, restored, "user-1", "alert", "email") {
		t.Fatal("restored preference did not keep the email unsubscribe")
	}
	requests := restored.Requests("user-1")
	if len(requests) != 1 || requests[0].State != impl.RequestStateEffective {
		t.Fatalf("restored requests = %+v", requests)
	}
	pending := restored.PendingPropagations("user-1")
	if len(pending) != 1 || pending[0].Channel != "email" {
		t.Fatalf("restored pending propagations = %+v", pending)
	}
}

func TestMalformedSnapshotKeepsState(t *testing.T) {
	l := newNotifyLedger()
	l.SetNow(notifyClock(9, 0))
	seedPreferences(t, l, "user-1")
	request := submitUnsubscribe(t, l, "user-1", impl.Scope{Level: impl.ScopeLevelGlobal})
	applyUnsubscribe(t, l, request.ID)

	if err := l.Restore([]byte(`{"requests":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if preference(t, l, "user-1", "promo", "email") {
		t.Fatal("preference was restored by a malformed payload")
	}
	if got := len(l.Requests("user-1")); got != 1 {
		t.Fatalf("request count after malformed restore = %d, want 1", got)
	}
}
