package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-notify-02"
)

var (
	shanghai = mustZone("Asia/Shanghai")
	newYork  = mustZone("America/New_York")
	london   = mustZone("Europe/London")
)

func mustZone(name string) *time.Location {
	zone, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return zone
}

func newGate() *impl.NotifyQuietWindow {
	return impl.NewNotifyQuietWindow(impl.NotifyConfig{MaxHeldPerRecipient: 8, MaxNotices: 32})
}

func setRecipient(t *testing.T, gate *impl.NotifyQuietWindow, id, zone string, startMinute, endMinute int) impl.Recipient {
	t.Helper()
	recipient, err := gate.SetRecipient(id, zone, startMinute, endMinute)
	if err != nil {
		t.Fatalf("SetRecipient(%q, %q) failed: %v", id, zone, err)
	}
	return recipient
}

func schedule(t *testing.T, gate *impl.NotifyQuietWindow, noticeID, recipientID string, at time.Time, urgency string) impl.NoticeState {
	t.Helper()
	state, err := gate.Schedule(noticeID, recipientID, at, urgency)
	if err != nil {
		t.Fatalf("Schedule(%q) failed: %v", noticeID, err)
	}
	return state
}

func releaseNotice(t *testing.T, gate *impl.NotifyQuietWindow, noticeID string, at time.Time) impl.NoticeState {
	t.Helper()
	state, err := gate.Release(noticeID, at)
	if err != nil {
		t.Fatalf("Release(%q) failed: %v", noticeID, err)
	}
	return state
}

func TestSetRecipientValidation(t *testing.T) {
	gate := newGate()

	recipient := setRecipient(t, gate, "user-1", "Asia/Shanghai", 22*60, 8*60)
	if recipient.TimeZone != "Asia/Shanghai" || recipient.StartMinute != 22*60 || recipient.EndMinute != 8*60 {
		t.Fatalf("recipient = %+v, want 22:00-08:00 in Asia/Shanghai", recipient)
	}
	if _, err := gate.SetRecipient("user-2", "Mars/Olympus", 22*60, 8*60); !errors.Is(err, impl.ErrInvalidTimeZone) {
		t.Fatalf("bad zone error = %v, want ErrInvalidTimeZone", err)
	}
	if _, err := gate.SetRecipient("user-2", "Asia/Shanghai", -1, 8*60); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("negative start error = %v, want ErrInvalidWindow", err)
	}
	if _, err := gate.SetRecipient("user-2", "Asia/Shanghai", 22*60, 1441); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("end beyond day error = %v, want ErrInvalidWindow", err)
	}
	if _, err := gate.SetRecipient("user-2", "Asia/Shanghai", 8*60, 8*60); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("empty window error = %v, want ErrInvalidWindow", err)
	}
}

func TestScheduleValidation(t *testing.T) {
	gate := newGate()
	setRecipient(t, gate, "user-1", "Asia/Shanghai", 22*60, 8*60)

	if _, err := gate.Schedule("notice-1", "user-missing", time.Now(), impl.UrgencyNormal); !errors.Is(err, impl.ErrRecipientNotFound) {
		t.Fatalf("unknown recipient error = %v, want ErrRecipientNotFound", err)
	}
	if _, err := gate.Schedule(" ", "user-1", time.Now(), impl.UrgencyNormal); !errors.Is(err, impl.ErrInvalidNotice) {
		t.Fatalf("blank notice error = %v, want ErrInvalidNotice", err)
	}
	if _, err := gate.Schedule("notice-1", "user-1", time.Now(), "someday"); !errors.Is(err, impl.ErrInvalidUrgency) {
		t.Fatalf("bad urgency error = %v, want ErrInvalidUrgency", err)
	}
	schedule(t, gate, "notice-1", "user-1", time.Date(2026, 6, 1, 12, 0, 0, 0, shanghai), impl.UrgencyNormal)
	if _, err := gate.Schedule("notice-1", "user-1", time.Date(2026, 6, 1, 13, 0, 0, 0, shanghai), impl.UrgencyNormal); !errors.Is(err, impl.ErrNoticeExists) {
		t.Fatalf("duplicate notice error = %v, want ErrNoticeExists", err)
	}
}

func TestScheduleInQuietHoursHolds(t *testing.T) {
	gate := newGate()
	setRecipient(t, gate, "user-1", "Asia/Shanghai", 22*60, 8*60)

	at := time.Date(2026, 6, 1, 23, 0, 0, 0, shanghai)
	state := schedule(t, gate, "notice-1", "user-1", at, impl.UrgencyNormal)
	if state.State != impl.NoticeHeld {
		t.Fatalf("state = %q, want %q", state.State, impl.NoticeHeld)
	}
	wantRelease := time.Date(2026, 6, 2, 8, 0, 0, 0, shanghai)
	if !state.ReleaseAt.Equal(wantRelease) {
		t.Fatalf("release at = %v, want %v", state.ReleaseAt, wantRelease)
	}
	if state.Deliveries != 0 {
		t.Fatalf("deliveries = %d, want 0 while held", state.Deliveries)
	}
	if held := gate.ListHeld("user-1"); len(held) != 1 || held[0].NoticeID != "notice-1" {
		t.Fatalf("held list = %+v, want notice-1", held)
	}
}

func TestScheduleOutsideWindowImmediate(t *testing.T) {
	gate := newGate()
	setRecipient(t, gate, "user-1", "Asia/Shanghai", 22*60, 8*60)

	at := time.Date(2026, 6, 1, 12, 0, 0, 0, shanghai)
	state := schedule(t, gate, "notice-1", "user-1", at, impl.UrgencyNormal)
	if state.State != impl.NoticeScheduled {
		t.Fatalf("state = %q, want %q", state.State, impl.NoticeScheduled)
	}
	if !state.ReleaseAt.Equal(at) {
		t.Fatalf("release at = %v, want %v", state.ReleaseAt, at)
	}
	if held := gate.ListHeld("user-1"); len(held) != 0 {
		t.Fatalf("held list = %+v, want empty outside the window", held)
	}
}

func TestEvaluateWindowUsesRecipientZone(t *testing.T) {
	gate := newGate()
	setRecipient(t, gate, "user-1", "America/New_York", 22*60, 8*60)

	at := time.Date(2026, 7, 1, 2, 0, 0, 0, time.UTC)
	verdict, err := gate.EvaluateWindow("user-1", at)
	if err != nil {
		t.Fatalf("EvaluateWindow failed: %v", err)
	}
	if !verdict.InWindow {
		t.Fatalf("02:00Z must fall in the 22:00 local window, local=%v", verdict.LocalTime)
	}
	if verdict.LocalTime.Hour() != 22 {
		t.Fatalf("local hour = %d, want 22", verdict.LocalTime.Hour())
	}
	wantEnd := time.Date(2026, 7, 1, 8, 0, 0, 0, newYork)
	if !verdict.WindowEnd.Equal(wantEnd) {
		t.Fatalf("window end = %v, want %v", verdict.WindowEnd, wantEnd)
	}

	daylight, err := gate.EvaluateWindow("user-1", time.Date(2026, 7, 1, 14, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("EvaluateWindow mid-day failed: %v", err)
	}
	if daylight.InWindow {
		t.Fatalf("14:00Z must be outside the local quiet window")
	}
}

func TestEvaluateWindowAcrossDST(t *testing.T) {
	gate := newGate()
	setRecipient(t, gate, "user-1", "America/New_York", 22*60, 8*60)

	early := time.Date(2026, 3, 8, 6, 0, 0, 0, newYork)
	verdict, err := gate.EvaluateWindow("user-1", early)
	if err != nil {
		t.Fatalf("EvaluateWindow(early) failed: %v", err)
	}
	if !verdict.InWindow {
		t.Fatalf("06:00 local on the switch day must still be in the window")
	}

	late := time.Date(2026, 3, 8, 9, 0, 0, 0, newYork)
	after, err := gate.EvaluateWindow("user-1", late)
	if err != nil {
		t.Fatalf("EvaluateWindow(late) failed: %v", err)
	}
	if after.InWindow {
		t.Fatalf("09:00 local on the switch day must be outside the window")
	}
}

func TestUrgentInWindowReleasesOnce(t *testing.T) {
	gate := newGate()
	setRecipient(t, gate, "user-1", "Asia/Shanghai", 22*60, 8*60)

	at := time.Date(2026, 6, 1, 23, 0, 0, 0, shanghai)
	state := schedule(t, gate, "notice-1", "user-1", at, impl.UrgencyUrgent)
	if state.State != impl.NoticeReleased {
		t.Fatalf("urgent state = %q, want %q", state.State, impl.NoticeReleased)
	}
	if state.Deliveries != 1 {
		t.Fatalf("urgent deliveries = %d, want 1", state.Deliveries)
	}
	if held := gate.ListHeld("user-1"); len(held) != 0 {
		t.Fatalf("held list = %+v, want empty after urgent release", held)
	}
}

func TestHoldTwiceRejected(t *testing.T) {
	gate := newGate()
	setRecipient(t, gate, "user-1", "Asia/Shanghai", 22*60, 8*60)
	at := time.Date(2026, 6, 1, 12, 0, 0, 0, shanghai)
	schedule(t, gate, "notice-1", "user-1", at, impl.UrgencyNormal)

	if _, err := gate.Hold("notice-1"); err != nil {
		t.Fatalf("Hold failed: %v", err)
	}
	if _, err := gate.Hold("notice-1"); !errors.Is(err, impl.ErrNoticeHeld) {
		t.Fatalf("second hold error = %v, want ErrNoticeHeld", err)
	}
	if _, err := gate.Release("notice-1", at); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if _, err := gate.Hold("notice-1"); !errors.Is(err, impl.ErrAlreadyReleased) {
		t.Fatalf("hold after release error = %v, want ErrAlreadyReleased", err)
	}
}

func TestHoldLimitMergesSummary(t *testing.T) {
	gate := impl.NewNotifyQuietWindow(impl.NotifyConfig{MaxHeldPerRecipient: 2, MaxNotices: 16})
	setRecipient(t, gate, "user-1", "Asia/Shanghai", 22*60, 8*60)
	at := time.Date(2026, 6, 1, 23, 0, 0, 0, shanghai)

	schedule(t, gate, "notice-1", "user-1", at, impl.UrgencyNormal)
	schedule(t, gate, "notice-2", "user-1", at.Add(time.Minute), impl.UrgencyNormal)
	third := schedule(t, gate, "notice-3", "user-1", at.Add(2*time.Minute), impl.UrgencyNormal)
	if third.NoticeID != impl.SummaryNoticePrefix+"user-1" {
		t.Fatalf("third hold notice id = %q, want the summary record", third.NoticeID)
	}
	if len(third.MergedIDs) == 0 || third.MergedIDs[0] != "notice-3" {
		t.Fatalf("summary merged ids = %v, want notice-3", third.MergedIDs)
	}
	if third.State != impl.NoticeHeld {
		t.Fatalf("summary state = %q, want held", third.State)
	}
	if held := gate.ListHeld("user-1"); len(held) != 3 {
		t.Fatalf("held count = %d, want 3 entries including the summary", len(held))
	}
}

func TestRescheduleHeldRecomputes(t *testing.T) {
	gate := newGate()
	setRecipient(t, gate, "user-1", "America/New_York", 22*60, 8*60)
	at := time.Date(2026, 6, 1, 23, 0, 0, 0, newYork)
	state := schedule(t, gate, "notice-1", "user-1", at, impl.UrgencyNormal)
	if state.State != impl.NoticeHeld {
		t.Fatalf("state = %q, want held", state.State)
	}
	original := state.ReleaseAt

	moved, err := gate.RescheduleHeld("notice-1", "Europe/London", 22*60, 8*60)
	if err != nil {
		t.Fatalf("RescheduleHeld failed: %v", err)
	}
	wantRelease := time.Date(2026, 6, 2, 8, 0, 0, 0, london)
	if !moved.ReleaseAt.Equal(wantRelease) {
		t.Fatalf("rescheduled release = %v, want %v", moved.ReleaseAt, wantRelease)
	}
	if moved.ReleaseAt.Equal(original) {
		t.Fatalf("reschedule must replace the old release instant")
	}
	if moved.State != impl.NoticeHeld {
		t.Fatalf("rescheduled state = %q, want held", moved.State)
	}
}

func TestReleaseIdempotent(t *testing.T) {
	gate := newGate()
	setRecipient(t, gate, "user-1", "Asia/Shanghai", 22*60, 8*60)
	at := time.Date(2026, 6, 1, 23, 0, 0, 0, shanghai)
	state := schedule(t, gate, "notice-1", "user-1", at, impl.UrgencyNormal)

	first := releaseNotice(t, gate, "notice-1", state.ReleaseAt)
	if first.State != impl.NoticeReleased || first.Deliveries != 1 {
		t.Fatalf("first release = %+v, want released with 1 delivery", first)
	}
	second := releaseNotice(t, gate, "notice-1", state.ReleaseAt.Add(time.Hour))
	if second.State != impl.NoticeReleased || second.Deliveries != 1 {
		t.Fatalf("second release = %+v, want still one delivery", second)
	}
	if held := gate.ListHeld("user-1"); len(held) != 0 {
		t.Fatalf("held list = %+v, want empty after release", held)
	}
}

func TestCancelLifecycle(t *testing.T) {
	gate := newGate()
	setRecipient(t, gate, "user-1", "Asia/Shanghai", 22*60, 8*60)
	night := time.Date(2026, 6, 1, 23, 0, 0, 0, shanghai)
	noon := time.Date(2026, 6, 2, 12, 0, 0, 0, shanghai)

	held := schedule(t, gate, "notice-held", "user-1", night, impl.UrgencyNormal)
	if held.State != impl.NoticeHeld {
		t.Fatalf("night notice state = %q, want held", held.State)
	}
	cancelled, err := gate.Cancel("notice-held")
	if err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if cancelled.State != impl.NoticeCancelled {
		t.Fatalf("cancelled state = %q, want %q", cancelled.State, impl.NoticeCancelled)
	}
	if _, err := gate.Release("notice-held", noon); !errors.Is(err, impl.ErrAlreadyCancelled) {
		t.Fatalf("release cancelled error = %v, want ErrAlreadyCancelled", err)
	}

	schedule(t, gate, "notice-noon", "user-1", noon, impl.UrgencyNormal)
	releaseNotice(t, gate, "notice-noon", noon)
	if _, err := gate.Cancel("notice-noon"); !errors.Is(err, impl.ErrAlreadyReleased) {
		t.Fatalf("cancel released error = %v, want ErrAlreadyReleased", err)
	}
}

func TestSetUrgencyReleasesOnlyOne(t *testing.T) {
	gate := newGate()
	setRecipient(t, gate, "user-1", "Asia/Shanghai", 22*60, 8*60)
	at := time.Date(2026, 6, 1, 23, 0, 0, 0, shanghai)
	schedule(t, gate, "notice-a", "user-1", at, impl.UrgencyNormal)
	schedule(t, gate, "notice-b", "user-1", at.Add(time.Minute), impl.UrgencyNormal)

	released, err := gate.SetUrgency("notice-a", impl.UrgencyUrgent)
	if err != nil {
		t.Fatalf("SetUrgency failed: %v", err)
	}
	if released.State != impl.NoticeReleased || released.Deliveries != 1 {
		t.Fatalf("pierced notice = %+v, want released once", released)
	}
	if released.Urgency != impl.UrgencyUrgent {
		t.Fatalf("pierced urgency = %q, want urgent", released.Urgency)
	}

	held := gate.ListHeld("user-1")
	if len(held) != 1 || held[0].NoticeID != "notice-b" {
		t.Fatalf("held after pierce = %+v, want only notice-b", held)
	}
	if stored, ok := gate.Notice("notice-b"); !ok || stored.State != impl.NoticeHeld {
		t.Fatalf("notice-b state = %+v ok=%v, want held", stored, ok)
	}
}

func TestListHeldOrdering(t *testing.T) {
	gate := newGate()
	setRecipient(t, gate, "user-1", "Asia/Shanghai", 22*60, 8*60)
	at := time.Date(2026, 6, 1, 23, 0, 0, 0, shanghai)
	schedule(t, gate, "notice-a", "user-1", at, impl.UrgencyNormal)
	schedule(t, gate, "notice-b", "user-1", at.Add(time.Minute), impl.UrgencyNormal)

	if _, err := gate.RescheduleHeld("notice-a", "Asia/Shanghai", 22*60, 9*60); err != nil {
		t.Fatalf("RescheduleHeld failed: %v", err)
	}

	held := gate.ListHeld("user-1")
	if len(held) != 2 {
		t.Fatalf("held count = %d, want 2", len(held))
	}
	if held[0].NoticeID != "notice-b" || held[1].NoticeID != "notice-a" {
		t.Fatalf("held order = %s, %s, want notice-b then notice-a", held[0].NoticeID, held[1].NoticeID)
	}
	if want := time.Date(2026, 6, 2, 8, 0, 0, 0, shanghai); !held[0].ReleaseAt.Equal(want) {
		t.Fatalf("notice-b release = %v, want %v", held[0].ReleaseAt, want)
	}
	if want := time.Date(2026, 6, 2, 9, 0, 0, 0, shanghai); !held[1].ReleaseAt.Equal(want) {
		t.Fatalf("notice-a release = %v, want %v", held[1].ReleaseAt, want)
	}
}

func TestSnapshotRestore(t *testing.T) {
	gate := newGate()
	setRecipient(t, gate, "user-1", "Asia/Shanghai", 22*60, 8*60)
	night := time.Date(2026, 6, 1, 23, 0, 0, 0, shanghai)
	noon := time.Date(2026, 6, 2, 12, 0, 0, 0, shanghai)
	held := schedule(t, gate, "notice-held", "user-1", night, impl.UrgencyNormal)
	schedule(t, gate, "notice-noon", "user-1", noon, impl.UrgencyNormal)
	releaseNotice(t, gate, "notice-noon", noon)

	data, err := gate.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGate()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stored, ok := restored.Notice("notice-held")
	if !ok || stored.State != impl.NoticeHeld {
		t.Fatalf("restored held notice = %+v ok=%v, want held", stored, ok)
	}
	if !stored.ReleaseAt.Equal(held.ReleaseAt) {
		t.Fatalf("restored release = %v, want %v", stored.ReleaseAt, held.ReleaseAt)
	}
	if list := restored.ListHeld("user-1"); len(list) != 1 || list[0].NoticeID != "notice-held" {
		t.Fatalf("restored held list = %+v, want notice-held", list)
	}
	if released, _ := restored.Notice("notice-noon"); released.Deliveries != 1 {
		t.Fatalf("restored released deliveries = %d, want 1", released.Deliveries)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
}
