package task

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-config-02"
)

func TestExtraDeleteInvalidatesPendingGroup(t *testing.T) {
	tt := standardTimetable()
	tt.ReviseKey("a", "old-a")
	tt.ReviseKey("b", "old-b")
	mustBuildSet(t, tt, "s1", map[string]string{"a": "new-a", "b": "new-b"})
	mustSchedule(t, tt, "s1", timetableBaseTime.Add(time.Hour), 1)

	if err := tt.DeleteKey("a"); !errors.Is(err, impl.ErrChangeSetInvalidated) {
		t.Fatalf("DeleteKey error = %v", err)
	}
	if _, ok := tt.Value("a"); ok {
		t.Fatal("deleted key still present")
	}
	if got := mustValue(t, tt, "b"); got != "old-b" {
		t.Fatalf("b = %q", got)
	}
	if state, _ := tt.SetState("s1"); state.State != impl.ChangeSetStateInvalidated {
		t.Fatalf("state = %q", state.State)
	}
	report, _ := tt.Advance(timetableBaseTime.Add(2 * time.Hour))
	if len(report.Applied) != 0 {
		t.Fatalf("applied = %v", report.Applied)
	}
}

func TestExtraLateGraceBoundary(t *testing.T) {
	tt := newTimetable(impl.TimetableConfig{MaxKeysPerSet: 8, MaxPendingSets: 8, MaxHorizon: time.Hour, LateGrace: time.Minute})
	mustBuildSet(t, tt, "s1", map[string]string{"a": "1"})
	mustSchedule(t, tt, "s1", timetableBaseTime.Add(time.Minute), 1)
	report, _ := tt.Advance(timetableBaseTime.Add(2 * time.Minute))
	if len(report.Late) != 0 {
		t.Fatalf("exact grace marked late: %v", report.Late)
	}

	mustBuildSet(t, tt, "s2", map[string]string{"b": "2"})
	mustSchedule(t, tt, "s2", timetableBaseTime.Add(2*time.Minute), 1)
	report, _ = tt.Advance(timetableBaseTime.Add(3*time.Minute + time.Nanosecond))
	if len(report.Late) != 1 || report.Late[0] != "s2" {
		t.Fatalf("past grace late = %v", report.Late)
	}
}

func TestExtraSameEffectiveOrderBySubmission(t *testing.T) {
	tt := standardTimetable()
	mustBuildSet(t, tt, "s1", map[string]string{"a": "1"})
	mustBuildSet(t, tt, "s2", map[string]string{"b": "2"})
	at := timetableBaseTime.Add(time.Minute)
	mustSchedule(t, tt, "s1", at, 1)
	mustSchedule(t, tt, "s2", at, 1)
	report, _ := tt.Advance(at)
	if len(report.Applied) != 2 || report.Applied[0] != "s1" || report.Applied[1] != "s2" {
		t.Fatalf("applied = %v", report.Applied)
	}
}

func TestExtraSameMillisecondRevisionConflict(t *testing.T) {
	tt := standardTimetable()
	tt.ReviseKey("a", "old")
	mustBuildSet(t, tt, "s1", map[string]string{"a": "new"})
	at := timetableBaseTime.Add(time.Minute)
	mustSchedule(t, tt, "s1", at, 1)
	tt.SetNow(at)

	if _, err := tt.ReviseKey("a", "manual"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("revision error = %v", err)
	}
	if got := mustValue(t, tt, "a"); got != "old" {
		t.Fatalf("a = %q", got)
	}
	if state, _ := tt.SetState("s1"); state.State != impl.ChangeSetStateScheduled {
		t.Fatalf("state = %q", state.State)
	}
	report, _ := tt.Advance(at)
	if len(report.Applied) != 1 || mustValue(t, tt, "a") != "new" {
		t.Fatalf("advance = %+v", report)
	}
}

func TestExtraSameMillisecondRevisionAfterApplyConflict(t *testing.T) {
	tt := standardTimetable()
	tt.ReviseKey("a", "old")
	mustBuildSet(t, tt, "s1", map[string]string{"a": "new"})
	at := timetableBaseTime.Add(time.Minute)
	mustSchedule(t, tt, "s1", at, 1)
	tt.SetNow(at)
	tt.Advance(at)

	if _, err := tt.ReviseKey("a", "manual"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("revision error = %v", err)
	}
	if got := mustValue(t, tt, "a"); got != "new" {
		t.Fatalf("a = %q", got)
	}
	tt.SetNow(at.Add(time.Millisecond))
	if revision, err := tt.ReviseKey("a", "manual"); err != nil || revision.Value != "manual" {
		t.Fatalf("next-millisecond revision = %+v, %v", revision, err)
	}
}

func TestExtraRestoreCannotRollbackAppliedSet(t *testing.T) {
	tt := standardTimetable()
	mustBuildSet(t, tt, "s1", map[string]string{"a": "new"})
	mustSchedule(t, tt, "s1", timetableBaseTime.Add(time.Minute), 1)
	before, _ := tt.Export()
	tt.Advance(timetableBaseTime.Add(time.Minute))

	if err := tt.Restore(before); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("rollback restore error = %v", err)
	}
	if state, _ := tt.SetState("s1"); state.State != impl.ChangeSetStateApplied {
		t.Fatalf("state after rejected restore = %q", state.State)
	}
}

func TestExtraRestoreBadOwnerIsAtomic(t *testing.T) {
	tt := standardTimetable()
	mustBuildSet(t, tt, "s1", map[string]string{"a": "new"})
	mustSchedule(t, tt, "s1", timetableBaseTime.Add(time.Minute), 1)
	data, _ := tt.Export()
	var snap map[string]any
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	snap["owners"] = map[string]any{"a": "other"}
	bad, _ := json.Marshal(snap)
	if err := tt.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad owner restore error = %v", err)
	}
	if owner, ok := tt.KeyOwner("a"); !ok || owner != "s1" {
		t.Fatalf("owner after rejected restore = %q %v", owner, ok)
	}
}
