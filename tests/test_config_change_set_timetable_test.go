package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-config-02"
)

var timetableBaseTime = time.Date(2026, 7, 6, 8, 0, 0, 0, time.UTC)

func newTimetable(cfg impl.TimetableConfig) *impl.ConfigChangeSetTimetable {
	timetable := impl.NewConfigChangeSetTimetable(cfg)
	timetable.SetNow(timetableBaseTime)
	return timetable
}

func standardTimetable() *impl.ConfigChangeSetTimetable {
	return newTimetable(impl.TimetableConfig{
		MaxKeysPerSet:  8,
		MaxPendingSets: 8,
		MaxHorizon:     90 * 24 * time.Hour,
		LateGrace:      5 * time.Minute,
	})
}

func mustBuildSet(t *testing.T, timetable *impl.ConfigChangeSetTimetable, setID string, targets map[string]string) impl.ConfigChangeSet {
	t.Helper()

	set, err := timetable.BuildSet(setID, targets)
	if err != nil {
		t.Fatalf("BuildSet(%q) failed: %v", setID, err)
	}
	return set
}

func mustSchedule(t *testing.T, timetable *impl.ConfigChangeSetTimetable, setID string, effectiveAt time.Time, version int) impl.ConfigChangeSet {
	t.Helper()

	set, err := timetable.Schedule(setID, effectiveAt, version)
	if err != nil {
		t.Fatalf("Schedule(%q) failed: %v", setID, err)
	}
	return set
}

func mustValue(t *testing.T, timetable *impl.ConfigChangeSetTimetable, key string) string {
	t.Helper()

	value, ok := timetable.Value(key)
	if !ok {
		t.Fatalf("Value(%q) missing", key)
	}
	return value
}

func TestBuildSetValidatesShape(t *testing.T) {
	timetable := newTimetable(impl.TimetableConfig{MaxKeysPerSet: 2, MaxPendingSets: 4, MaxHorizon: 30 * 24 * time.Hour, LateGrace: time.Minute})

	set := mustBuildSet(t, timetable, "s1", map[string]string{"b": "2", "a": "1"})
	if set.State != impl.ChangeSetStateDraft {
		t.Fatalf("new set state = %q, want %q", set.State, impl.ChangeSetStateDraft)
	}
	if set.Version != 0 {
		t.Fatalf("new set version = %d, want 0", set.Version)
	}
	if len(set.Keys) != 2 || set.Keys[0] != "a" || set.Keys[1] != "b" {
		t.Fatalf("new set keys = %v, want sorted [a b]", set.Keys)
	}
	if got := timetable.PendingSets(); len(got) != 0 {
		t.Fatalf("pending sets after build = %d, want 0", len(got))
	}

	if _, err := timetable.BuildSet("s1", map[string]string{"a": "1"}); !errors.Is(err, impl.ErrSetExists) {
		t.Fatalf("duplicate set error = %v, want ErrSetExists", err)
	}
	if _, err := timetable.BuildSet("  ", map[string]string{"a": "1"}); !errors.Is(err, impl.ErrInvalidSet) {
		t.Fatalf("blank set error = %v, want ErrInvalidSet", err)
	}
	if _, err := timetable.BuildSet("s2", map[string]string{}); !errors.Is(err, impl.ErrEmptySet) {
		t.Fatalf("empty set error = %v, want ErrEmptySet", err)
	}
	if _, err := timetable.BuildSet("s3", map[string]string{"a": "1", "b": "2", "c": "3"}); !errors.Is(err, impl.ErrSetTooLarge) {
		t.Fatalf("oversized set error = %v, want ErrSetTooLarge", err)
	}
	if _, err := timetable.BuildSet("s4", map[string]string{" ": "1"}); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank key error = %v, want ErrInvalidKey", err)
	}
	if _, err := timetable.BuildSet("s5", map[string]string{"a": " "}); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank value error = %v, want ErrInvalidKey", err)
	}
}

func TestScheduleValidatesVersionAndTime(t *testing.T) {
	timetable := standardTimetable()
	mustBuildSet(t, timetable, "s1", map[string]string{"a": "1"})

	if _, err := timetable.Schedule("s1", timetableBaseTime.Add(time.Hour), 0); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("zero version error = %v, want ErrInvalidVersion", err)
	}
	if _, err := timetable.Schedule("s1", timetableBaseTime, 1); !errors.Is(err, impl.ErrInvalidScheduleTime) {
		t.Fatalf("past effective time error = %v, want ErrInvalidScheduleTime", err)
	}
	if _, err := timetable.Schedule("s1", timetableBaseTime.Add(91*24*time.Hour), 1); !errors.Is(err, impl.ErrInvalidScheduleTime) {
		t.Fatalf("beyond horizon error = %v, want ErrInvalidScheduleTime", err)
	}

	effective := timetableBaseTime.Add(time.Hour)
	set := mustSchedule(t, timetable, "s1", effective, 1)
	if set.State != impl.ChangeSetStateScheduled {
		t.Fatalf("scheduled set state = %q, want %q", set.State, impl.ChangeSetStateScheduled)
	}
	if set.Version != 1 || !set.EffectiveAt.Equal(effective) {
		t.Fatalf("scheduled set = %+v, want version 1 at the requested time", set)
	}
	if _, err := timetable.Schedule("s1", effective.Add(time.Hour), 2); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("reschedule error = %v, want ErrStateConflict", err)
	}
	if pending := timetable.PendingSets(); len(pending) != 1 || pending[0].ID != "s1" {
		t.Fatalf("pending sets = %+v, want [s1]", pending)
	}
}

func TestScheduleRejectsKeyConflict(t *testing.T) {
	timetable := standardTimetable()
	mustBuildSet(t, timetable, "s1", map[string]string{"a": "1", "b": "2"})
	mustBuildSet(t, timetable, "s2", map[string]string{"b": "3", "c": "4"})
	mustSchedule(t, timetable, "s1", timetableBaseTime.Add(time.Hour), 1)

	if _, err := timetable.Schedule("s2", timetableBaseTime.Add(2*time.Hour), 1); !errors.Is(err, impl.ErrKeyConflict) {
		t.Fatalf("conflicting schedule error = %v, want ErrKeyConflict", err)
	}
	if state, ok := timetable.SetState("s2"); !ok || state.State != impl.ChangeSetStateDraft {
		t.Fatalf("conflicting set = %+v, want still draft", state)
	}
	if owner, ok := timetable.KeyOwner("b"); !ok || owner != "s1" {
		t.Fatalf("KeyOwner(b) = %q, %v, want s1", owner, ok)
	}
	if _, err := timetable.CancelSet("s1"); err != nil {
		t.Fatalf("CancelSet(s1) failed: %v", err)
	}
	if _, ok := timetable.KeyOwner("b"); ok {
		t.Fatal("KeyOwner(b) still occupied after cancel")
	}
	if _, err := timetable.Schedule("s2", timetableBaseTime.Add(2*time.Hour), 1); err != nil {
		t.Fatalf("schedule after release failed: %v", err)
	}
}

func TestCancelSetReleasesKeys(t *testing.T) {
	timetable := standardTimetable()
	mustBuildSet(t, timetable, "s1", map[string]string{"a": "new-a", "b": "new-b"})
	mustSchedule(t, timetable, "s1", timetableBaseTime.Add(time.Hour), 1)

	canceled, err := timetable.CancelSet("s1")
	if err != nil {
		t.Fatalf("CancelSet failed: %v", err)
	}
	if canceled.State != impl.ChangeSetStateCanceled {
		t.Fatalf("canceled state = %q, want %q", canceled.State, impl.ChangeSetStateCanceled)
	}
	if _, ok := timetable.KeyOwner("a"); ok {
		t.Fatal("KeyOwner(a) still occupied after cancel")
	}
	report, err := timetable.Advance(timetableBaseTime.Add(2 * time.Hour))
	if err != nil {
		t.Fatalf("Advance after cancel failed: %v", err)
	}
	if len(report.Applied) != 0 {
		t.Fatalf("applied after cancel = %v, want none", report.Applied)
	}
	if _, ok := timetable.Value("a"); ok {
		t.Fatal("canceled set wrote a value")
	}
	if _, err := timetable.CancelSet("s1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second cancel error = %v, want ErrStateConflict", err)
	}

	mustBuildSet(t, timetable, "s2", map[string]string{"c": "new-c"})
	mustSchedule(t, timetable, "s2", timetableBaseTime.Add(time.Hour), 1)
	if _, err := timetable.Advance(timetableBaseTime.Add(time.Hour)); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if _, err := timetable.CancelSet("s2"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("cancel applied set error = %v, want ErrStateConflict", err)
	}
}

func TestAdvanceAppliesGroupAtomically(t *testing.T) {
	timetable := standardTimetable()
	for _, key := range []string{"a", "b", "c"} {
		if _, err := timetable.ReviseKey(key, "old-"+key); err != nil {
			t.Fatalf("seed ReviseKey(%q) failed: %v", key, err)
		}
	}
	mustBuildSet(t, timetable, "s1", map[string]string{"a": "new-a", "b": "new-b", "c": "new-c"})
	mustSchedule(t, timetable, "s1", timetableBaseTime.Add(time.Minute), 1)

	early, err := timetable.Advance(timetableBaseTime.Add(30 * time.Second))
	if err != nil {
		t.Fatalf("early Advance failed: %v", err)
	}
	if len(early.Applied) != 0 {
		t.Fatalf("early applied = %v, want none", early.Applied)
	}
	if got := mustValue(t, timetable, "a"); got != "old-a" {
		t.Fatalf("value before effective time = %q, want old-a", got)
	}

	due, err := timetable.Advance(timetableBaseTime.Add(time.Minute))
	if err != nil {
		t.Fatalf("due Advance failed: %v", err)
	}
	if len(due.Applied) != 1 || due.Applied[0] != "s1" {
		t.Fatalf("due applied = %v, want [s1]", due.Applied)
	}
	for _, key := range []string{"a", "b", "c"} {
		if got := mustValue(t, timetable, key); got != "new-"+key {
			t.Fatalf("value of %q = %q, want new-%s", key, got, key)
		}
	}
	applied, ok := timetable.SetState("s1")
	if !ok || applied.State != impl.ChangeSetStateApplied || applied.Late {
		t.Fatalf("applied set = %+v, want applied and not late", applied)
	}
	if !applied.AppliedAt.Equal(timetableBaseTime.Add(time.Minute)) {
		t.Fatalf("applied at = %v, want the advance time", applied.AppliedAt)
	}

	again, err := timetable.Advance(timetableBaseTime.Add(2 * time.Minute))
	if err != nil {
		t.Fatalf("second Advance failed: %v", err)
	}
	if len(again.Applied) != 0 {
		t.Fatalf("second advance applied = %v, want none", again.Applied)
	}
}

func TestAdvanceOnlyAppliesDueSets(t *testing.T) {
	timetable := standardTimetable()
	if _, err := timetable.ReviseKey("a", "old-a"); err != nil {
		t.Fatalf("seed failed: %v", err)
	}
	if _, err := timetable.ReviseKey("b", "old-b"); err != nil {
		t.Fatalf("seed failed: %v", err)
	}
	mustBuildSet(t, timetable, "s1", map[string]string{"a": "new-a"})
	mustBuildSet(t, timetable, "s2", map[string]string{"b": "new-b"})
	mustSchedule(t, timetable, "s1", timetableBaseTime.Add(time.Hour), 1)
	mustSchedule(t, timetable, "s2", timetableBaseTime.Add(2*time.Hour), 1)

	first, err := timetable.Advance(timetableBaseTime.Add(time.Hour))
	if err != nil {
		t.Fatalf("first Advance failed: %v", err)
	}
	if len(first.Applied) != 1 || first.Applied[0] != "s1" {
		t.Fatalf("first applied = %v, want [s1]", first.Applied)
	}
	if got := mustValue(t, timetable, "a"); got != "new-a" {
		t.Fatalf("a = %q, want new-a", got)
	}
	if got := mustValue(t, timetable, "b"); got != "old-b" {
		t.Fatalf("b = %q, want old-b before its effective time", got)
	}
	if state, ok := timetable.SetState("s2"); !ok || state.State != impl.ChangeSetStateScheduled {
		t.Fatalf("s2 = %+v, want still scheduled", state)
	}

	second, err := timetable.Advance(timetableBaseTime.Add(2 * time.Hour))
	if err != nil {
		t.Fatalf("second Advance failed: %v", err)
	}
	if len(second.Applied) != 1 || second.Applied[0] != "s2" {
		t.Fatalf("second applied = %v, want [s2]", second.Applied)
	}
	if got := mustValue(t, timetable, "b"); got != "new-b" {
		t.Fatalf("b = %q, want new-b", got)
	}
}

func TestLateCatchUpMarksLate(t *testing.T) {
	timetable := standardTimetable()
	mustBuildSet(t, timetable, "s1", map[string]string{"a": "new-a"})
	mustBuildSet(t, timetable, "s2", map[string]string{"b": "new-b"})
	mustSchedule(t, timetable, "s1", timetableBaseTime.Add(time.Minute), 1)
	mustSchedule(t, timetable, "s2", timetableBaseTime.Add(9*time.Minute), 1)

	report, err := timetable.Advance(timetableBaseTime.Add(10 * time.Minute))
	if err != nil {
		t.Fatalf("catch-up Advance failed: %v", err)
	}
	if len(report.Applied) != 2 || report.Applied[0] != "s1" || report.Applied[1] != "s2" {
		t.Fatalf("applied = %v, want [s1 s2]", report.Applied)
	}
	if len(report.Late) != 1 || report.Late[0] != "s1" {
		t.Fatalf("late = %v, want only [s1]", report.Late)
	}
	first, ok := timetable.SetState("s1")
	if !ok || !first.Late {
		t.Fatalf("s1 = %+v, want late", first)
	}
	second, ok := timetable.SetState("s2")
	if !ok || second.Late {
		t.Fatalf("s2 = %+v, want not late", second)
	}
}

func TestReviseKeyInvalidatesPendingGroup(t *testing.T) {
	timetable := standardTimetable()
	for _, key := range []string{"k1", "k2", "k3"} {
		if _, err := timetable.ReviseKey(key, "old-"+key); err != nil {
			t.Fatalf("seed failed: %v", err)
		}
	}
	mustBuildSet(t, timetable, "s1", map[string]string{"k1": "new-k1", "k2": "new-k2", "k3": "new-k3"})
	mustSchedule(t, timetable, "s1", timetableBaseTime.Add(time.Hour), 1)

	revision, err := timetable.ReviseKey("k2", "manual-k2")
	if !errors.Is(err, impl.ErrChangeSetInvalidated) {
		t.Fatalf("in-group revision error = %v, want ErrChangeSetInvalidated", err)
	}
	if revision.Value != "manual-k2" {
		t.Fatalf("revision = %+v, want the requested value", revision)
	}
	if got := mustValue(t, timetable, "k2"); got != "manual-k2" {
		t.Fatalf("k2 = %q, want the single-key revision applied", got)
	}
	if got := mustValue(t, timetable, "k1"); got != "old-k1" {
		t.Fatalf("k1 = %q, want old value", got)
	}
	if _, ok := timetable.KeyOwner("k1"); ok {
		t.Fatal("k1 still owned after invalidation")
	}
	invalidated, ok := timetable.SetState("s1")
	if !ok || invalidated.State != impl.ChangeSetStateInvalidated {
		t.Fatalf("invalidated set = %+v", invalidated)
	}

	report, err := timetable.Advance(timetableBaseTime.Add(2 * time.Hour))
	if err != nil {
		t.Fatalf("Advance after invalidation failed: %v", err)
	}
	if len(report.Applied) != 0 {
		t.Fatalf("applied after invalidation = %v, want none", report.Applied)
	}
	if got := mustValue(t, timetable, "k3"); got != "old-k3" {
		t.Fatalf("k3 = %q, want old value", got)
	}

	mustBuildSet(t, timetable, "s2", map[string]string{"k1": "regroup-k1"})
	if _, err := timetable.Schedule("s2", timetableBaseTime.Add(3*time.Hour), 1); err != nil {
		t.Fatalf("schedule after invalidation failed: %v", err)
	}
}

func TestReviseKeyOutsideGroupAppliesImmediately(t *testing.T) {
	timetable := standardTimetable()

	first, err := timetable.ReviseKey("k1", "v1")
	if err != nil {
		t.Fatalf("first ReviseKey failed: %v", err)
	}
	if first.Revision != 1 || first.Value != "v1" {
		t.Fatalf("first revision = %+v, want revision 1 value v1", first)
	}
	if got := mustValue(t, timetable, "k1"); got != "v1" {
		t.Fatalf("k1 = %q, want v1", got)
	}
	second, err := timetable.ReviseKey("k1", "v2")
	if err != nil {
		t.Fatalf("second ReviseKey failed: %v", err)
	}
	if second.Revision != 2 {
		t.Fatalf("second revision = %d, want 2", second.Revision)
	}
	if got := mustValue(t, timetable, "k1"); got != "v2" {
		t.Fatalf("k1 = %q, want v2", got)
	}
	if values := timetable.Values(); len(values) != 1 || values["k1"] != "v2" {
		t.Fatalf("values = %v, want only k1=v2", values)
	}
	if _, err := timetable.ReviseKey(" ", "x"); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank key revision error = %v, want ErrInvalidKey", err)
	}
}

func TestAppliedSetIsImmutable(t *testing.T) {
	timetable := standardTimetable()
	mustBuildSet(t, timetable, "s1", map[string]string{"a": "new-a", "b": "new-b"})
	mustSchedule(t, timetable, "s1", timetableBaseTime.Add(time.Hour), 1)
	if _, err := timetable.Advance(timetableBaseTime.Add(time.Hour)); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}

	if _, err := timetable.Schedule("s1", timetableBaseTime.Add(2*time.Hour), 2); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("reschedule applied set error = %v, want ErrStateConflict", err)
	}
	if _, err := timetable.CancelSet("s1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("cancel applied set error = %v, want ErrStateConflict", err)
	}
	if _, err := timetable.Advance(timetableBaseTime.Add(3 * time.Hour)); err != nil {
		t.Fatalf("second Advance failed: %v", err)
	}
	if got := mustValue(t, timetable, "a"); got != "new-a" {
		t.Fatalf("a after applied set = %q, want new-a", got)
	}

	mustBuildSet(t, timetable, "s2", map[string]string{"a": "next-a"})
	mustSchedule(t, timetable, "s2", timetableBaseTime.Add(4*time.Hour), 1)
	if _, err := timetable.Advance(timetableBaseTime.Add(4 * time.Hour)); err != nil {
		t.Fatalf("advance next group failed: %v", err)
	}
	if got := mustValue(t, timetable, "a"); got != "next-a" {
		t.Fatalf("a after next group = %q, want next-a", got)
	}
	if _, err := timetable.ReviseKey("a", "single-a"); err != nil {
		t.Fatalf("revision after apply failed: %v", err)
	}
	if got := mustValue(t, timetable, "a"); got != "single-a" {
		t.Fatalf("a after revision = %q, want single-a", got)
	}
}

func TestRestoreRebuildsIndexAndCatchesUp(t *testing.T) {
	timetable := standardTimetable()
	if _, err := timetable.ReviseKey("a", "old-a"); err != nil {
		t.Fatalf("seed failed: %v", err)
	}
	mustBuildSet(t, timetable, "s1", map[string]string{"a": "new-a"})
	mustSchedule(t, timetable, "s1", timetableBaseTime.Add(time.Minute), 1)

	data, err := timetable.Export()
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	restored := standardTimetable()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if err := restored.RebuildIndex(); err != nil {
		t.Fatalf("RebuildIndex failed: %v", err)
	}
	state, ok := restored.SetState("s1")
	if !ok || state.State != impl.ChangeSetStateScheduled || state.Version != 1 {
		t.Fatalf("restored set = %+v, want scheduled version 1", state)
	}
	if owner, ok := restored.KeyOwner("a"); !ok || owner != "s1" {
		t.Fatalf("restored KeyOwner(a) = %q, %v, want s1", owner, ok)
	}

	report, err := restored.Advance(timetableBaseTime.Add(10 * time.Minute))
	if err != nil {
		t.Fatalf("restored Advance failed: %v", err)
	}
	if len(report.Applied) != 1 || len(report.Late) != 1 {
		t.Fatalf("restored catch-up report = %+v, want one late application", report)
	}
	if got := mustValue(t, restored, "a"); got != "new-a" {
		t.Fatalf("restored a = %q, want new-a", got)
	}
	again, err := restored.Advance(timetableBaseTime.Add(11 * time.Minute))
	if err != nil {
		t.Fatalf("second restored Advance failed: %v", err)
	}
	if len(again.Applied) != 0 {
		t.Fatalf("catch-up replayed = %v, want none", again.Applied)
	}
}

func TestMalformedSnapshotKeepsContent(t *testing.T) {
	timetable := standardTimetable()
	if _, err := timetable.ReviseKey("a", "old-a"); err != nil {
		t.Fatalf("seed failed: %v", err)
	}
	mustBuildSet(t, timetable, "s1", map[string]string{"a": "new-a"})
	mustSchedule(t, timetable, "s1", timetableBaseTime.Add(time.Hour), 1)

	if err := timetable.Restore([]byte(`{"sets":[{"id":"s1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if state, ok := timetable.SetState("s1"); !ok || state.State != impl.ChangeSetStateScheduled {
		t.Fatalf("set after malformed restore = %+v, want still scheduled", state)
	}
	if got := mustValue(t, timetable, "a"); got != "old-a" {
		t.Fatalf("value after malformed restore = %q, want old-a", got)
	}
	if _, err := timetable.Advance(timetableBaseTime.Add(time.Hour)); err != nil {
		t.Fatalf("Advance after malformed restore failed: %v", err)
	}
	if got := mustValue(t, timetable, "a"); got != "new-a" {
		t.Fatalf("value after advance = %q, want new-a", got)
	}
}

func TestLimitsPendingSetsAndKeys(t *testing.T) {
	timetable := newTimetable(impl.TimetableConfig{MaxKeysPerSet: 2, MaxPendingSets: 1, MaxHorizon: 24 * time.Hour, LateGrace: time.Minute})
	if _, err := timetable.BuildSet("big", map[string]string{"a": "1", "b": "2", "c": "3"}); !errors.Is(err, impl.ErrSetTooLarge) {
		t.Fatalf("oversized set error = %v, want ErrSetTooLarge", err)
	}
	mustBuildSet(t, timetable, "s1", map[string]string{"a": "1"})
	mustBuildSet(t, timetable, "s2", map[string]string{"b": "2"})
	mustSchedule(t, timetable, "s1", timetableBaseTime.Add(time.Hour), 1)
	if _, err := timetable.Schedule("s2", timetableBaseTime.Add(2*time.Hour), 1); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("pending limit error = %v, want ErrPendingLimit", err)
	}
}

func TestAdvanceOrdersSetsByEffectiveTime(t *testing.T) {
	timetable := standardTimetable()
	mustBuildSet(t, timetable, "late", map[string]string{"b": "new-b"})
	mustBuildSet(t, timetable, "early", map[string]string{"a": "new-a"})
	mustSchedule(t, timetable, "late", timetableBaseTime.Add(2*time.Minute), 1)
	mustSchedule(t, timetable, "early", timetableBaseTime.Add(time.Minute), 1)

	report, err := timetable.Advance(timetableBaseTime.Add(3 * time.Minute))
	if err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if len(report.Applied) != 2 || report.Applied[0] != "early" || report.Applied[1] != "late" {
		t.Fatalf("applied order = %v, want [early late]", report.Applied)
	}
	if got := mustValue(t, timetable, "a"); got != "new-a" {
		t.Fatalf("a = %q, want new-a", got)
	}
	if got := mustValue(t, timetable, "b"); got != "new-b" {
		t.Fatalf("b = %q, want new-b", got)
	}
}

func TestConcurrentAdvanceAppliesOnce(t *testing.T) {
	timetable := standardTimetable()
	mustBuildSet(t, timetable, "s1", map[string]string{"a": "new-a", "b": "new-b"})
	mustSchedule(t, timetable, "s1", timetableBaseTime.Add(time.Minute), 1)
	at := timetableBaseTime.Add(time.Minute)

	start := make(chan struct{})
	reports := make(chan impl.AdvanceReport, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			report, err := timetable.Advance(at)
			if err != nil {
				t.Errorf("concurrent Advance failed: %v", err)
			}
			reports <- report
		}()
	}
	close(start)
	wg.Wait()
	close(reports)

	total := 0
	for report := range reports {
		total += len(report.Applied)
	}
	if total != 1 {
		t.Fatalf("total applications under concurrency = %d, want 1", total)
	}
	if got := mustValue(t, timetable, "a"); got != "new-a" {
		t.Fatalf("a after concurrent advance = %q, want new-a", got)
	}
	state, ok := timetable.SetState("s1")
	if !ok || state.State != impl.ChangeSetStateApplied {
		t.Fatalf("set after concurrent advance = %+v, want applied", state)
	}
}
