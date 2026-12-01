package task

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-req-06"
)

var shedBaseTime = time.Date(2026, 4, 6, 10, 0, 0, 0, time.UTC)

func newShedTable() *impl.ReqShedLevelTable {
	return impl.NewReqShedLevelTable(impl.ShedConfig{
		Levels: []impl.ShedLevel{
			{Level: impl.LevelCritical, AdmitRatio: 10, MaxInFlight: 2},
			{Level: impl.LevelNormal, AdmitRatio: 100, MaxInFlight: 3},
			{Level: impl.LevelSevere, AdmitRatio: 50, MaxInFlight: 10},
			{Level: impl.LevelWatch, AdmitRatio: 80, MaxInFlight: 12},
		},
		MaxSignals: 32,
	})
}

func applyShedSignal(t *testing.T, tbl *impl.ReqShedLevelTable, generation uint64, level string) impl.SignalAck {
	t.Helper()
	ack, err := tbl.ApplySignal(impl.LevelSignal{
		Generation: generation,
		Level:      level,
		Source:     "capacity-console",
		IssuedAt:   shedBaseTime,
	})
	if err != nil {
		t.Fatalf("ApplySignal(%d,%s) failed: %v", generation, level, err)
	}
	return ack
}

func admitShedRequest(t *testing.T, tbl *impl.ReqShedLevelTable, reqID string) impl.Admission {
	t.Helper()
	decision, err := tbl.Admit(reqID)
	if err != nil {
		t.Fatalf("Admit(%q) failed: %v", reqID, err)
	}
	return decision
}

func TestTableOrderedBySeverity(t *testing.T) {
	tbl := newShedTable()
	rows := tbl.Table()
	if len(rows) != 4 {
		t.Fatalf("Table length = %d, want 4", len(rows))
	}
	want := []string{impl.LevelNormal, impl.LevelWatch, impl.LevelSevere, impl.LevelCritical}
	for i, level := range want {
		if rows[i].Level != level {
			t.Fatalf("Table[%d].Level = %q, want %q", i, rows[i].Level, level)
		}
	}
	rows[0].MaxInFlight = 999
	if again := tbl.Table(); again[0].MaxInFlight == 999 {
		t.Fatal("Table returned an alias of internal state")
	}
}

func TestApplySignalSwitchesLevel(t *testing.T) {
	tbl := newShedTable()
	tbl.SetNow(shedBaseTime)
	ack := applyShedSignal(t, tbl, 1, impl.LevelWatch)
	if !ack.Applied {
		t.Fatalf("first signal applied = false, reason %q", ack.Reason)
	}
	if got := tbl.CurrentLevel(); got != impl.LevelWatch {
		t.Fatalf("CurrentLevel = %q, want %q", got, impl.LevelWatch)
	}
	if got := tbl.Generation(); got != 1 {
		t.Fatalf("Generation = %d, want 1", got)
	}
	applyShedSignal(t, tbl, 2, impl.LevelCritical)
	if got := tbl.CurrentLevel(); got != impl.LevelCritical {
		t.Fatalf("CurrentLevel = %q, want %q", got, impl.LevelCritical)
	}
	if got := tbl.Generation(); got != 2 {
		t.Fatalf("Generation = %d, want 2", got)
	}
}

func TestStaleGenerationOnlyAudited(t *testing.T) {
	tbl := newShedTable()
	tbl.SetNow(shedBaseTime)
	applyShedSignal(t, tbl, 5, impl.LevelCritical)

	ack := applyShedSignal(t, tbl, 3, impl.LevelSevere)
	if ack.Applied {
		t.Fatal("stale signal applied = true, want false")
	}
	if ack.Reason != "stale_generation" {
		t.Fatalf("stale reason = %q, want stale_generation", ack.Reason)
	}
	if got := tbl.CurrentLevel(); got != impl.LevelCritical {
		t.Fatalf("CurrentLevel after stale signal = %q, want %q", got, impl.LevelCritical)
	}
	if got := tbl.Generation(); got != 5 {
		t.Fatalf("Generation after stale signal = %d, want 5", got)
	}
	signals := tbl.Signals()
	if len(signals) != 2 {
		t.Fatalf("Signal audit length = %d, want 2", len(signals))
	}
	if signals[1].Generation != 3 || signals[1].Level != impl.LevelSevere {
		t.Fatalf("audited stale signal = %+v, want generation 3 severe", signals[1])
	}
}

func TestUnknownSignalRejected(t *testing.T) {
	tbl := newShedTable()
	if _, err := tbl.ApplySignal(impl.LevelSignal{Generation: 1, Level: "brownout"}); !errors.Is(err, impl.ErrUnknownLevel) {
		t.Fatalf("unknown level signal error = %v, want ErrUnknownLevel", err)
	}
	if got := tbl.CurrentLevel(); got != impl.LevelNormal {
		t.Fatalf("CurrentLevel after unknown signal = %q, want %q", got, impl.LevelNormal)
	}
	if got := len(tbl.Signals()); got != 0 {
		t.Fatalf("Signal audit length = %d, want 0", got)
	}
}

func TestAdmitRatioHalf(t *testing.T) {
	tbl := newShedTable()
	tbl.SetNow(shedBaseTime)
	applyShedSignal(t, tbl, 1, impl.LevelSevere)

	want := []bool{false, true, false, true, false, true}
	admitted := 0
	for i, expect := range want {
		decision := admitShedRequest(t, tbl, "req-"+string(rune('a'+i)))
		if decision.Level != impl.LevelSevere {
			t.Fatalf("decision %d level = %q, want %q", i, decision.Level, impl.LevelSevere)
		}
		if decision.Admitted != expect {
			t.Fatalf("decision %d admitted = %v, want %v (ratio)", i, decision.Admitted, expect)
		}
		if decision.Admitted {
			admitted++
			continue
		}
		if decision.LimitItem != impl.LimitRatio {
			t.Fatalf("decision %d limit item = %q, want %q", i, decision.LimitItem, impl.LimitRatio)
		}
	}
	if got := tbl.InFlight(); got != admitted {
		t.Fatalf("InFlight = %d, want %d", got, admitted)
	}
}

func TestInFlightLimitDecision(t *testing.T) {
	tbl := newShedTable()
	tbl.SetNow(shedBaseTime)
	admitShedRequest(t, tbl, "a")
	admitShedRequest(t, tbl, "b")
	admitShedRequest(t, tbl, "c")

	decision := admitShedRequest(t, tbl, "d")
	if decision.Admitted {
		t.Fatal("fourth admit = true, want false at in-flight cap")
	}
	if decision.Level != impl.LevelNormal {
		t.Fatalf("reject level = %q, want %q", decision.Level, impl.LevelNormal)
	}
	if decision.LimitItem != impl.LimitInFlight {
		t.Fatalf("reject limit item = %q, want %q", decision.LimitItem, impl.LimitInFlight)
	}
	if !strings.Contains(decision.Reason, impl.LevelNormal) || !strings.Contains(decision.Reason, impl.LimitInFlight) {
		t.Fatalf("reject reason = %q, want level and limit item", decision.Reason)
	}
	if got := tbl.InFlight(); got != 3 {
		t.Fatalf("InFlight = %d, want 3", got)
	}
	if !decision.DecidedAt.Equal(shedBaseTime) {
		t.Fatalf("reject decided at %v, want %v", decision.DecidedAt, shedBaseTime)
	}
}

func TestReleaseFreesSlot(t *testing.T) {
	tbl := newShedTable()
	tbl.SetNow(shedBaseTime)
	admitShedRequest(t, tbl, "a")
	admitShedRequest(t, tbl, "b")
	if err := tbl.Release("a"); err != nil {
		t.Fatalf("Release(a) failed: %v", err)
	}
	if got := tbl.InFlight(); got != 1 {
		t.Fatalf("InFlight after release = %d, want 1", got)
	}
	if err := tbl.Release("a"); !errors.Is(err, impl.ErrNotAdmitted) {
		t.Fatalf("second Release(a) error = %v, want ErrNotAdmitted", err)
	}
	if err := tbl.Release("never"); !errors.Is(err, impl.ErrNotAdmitted) {
		t.Fatalf("Release(never) error = %v, want ErrNotAdmitted", err)
	}
	if got := tbl.InFlight(); got != 1 {
		t.Fatalf("InFlight after bad releases = %d, want 1", got)
	}
}

func TestLevelCutKeepsAdmittedInFlight(t *testing.T) {
	tbl := newShedTable()
	tbl.SetNow(shedBaseTime)
	admitShedRequest(t, tbl, "a")
	admitShedRequest(t, tbl, "b")
	admitShedRequest(t, tbl, "c")

	applyShedSignal(t, tbl, 9, impl.LevelCritical)
	if got := tbl.InFlight(); got != 3 {
		t.Fatalf("InFlight after level cut = %d, want 3", got)
	}
	decision := admitShedRequest(t, tbl, "d")
	if decision.Admitted {
		t.Fatal("admit after cut = true, want false")
	}
	if decision.Level != impl.LevelCritical || decision.LimitItem != impl.LimitInFlight {
		t.Fatalf("post-cut decision = %+v, want critical in-flight rejection", decision)
	}
	for _, id := range []string{"a", "b", "c"} {
		if err := tbl.Release(id); err != nil {
			t.Fatalf("Release(%s) after level cut failed: %v", id, err)
		}
	}
	if got := tbl.InFlight(); got != 0 {
		t.Fatalf("InFlight after releasing admitted = %d, want 0", got)
	}
}

func TestRatioZeroRejectsAll(t *testing.T) {
	tbl := impl.NewReqShedLevelTable(impl.ShedConfig{
		Levels: []impl.ShedLevel{
			{Level: impl.LevelNormal, AdmitRatio: 0, MaxInFlight: 5},
			{Level: impl.LevelWatch, AdmitRatio: 0, MaxInFlight: 5},
			{Level: impl.LevelSevere, AdmitRatio: 0, MaxInFlight: 5},
			{Level: impl.LevelCritical, AdmitRatio: 0, MaxInFlight: 5},
		},
		MaxSignals: 8,
	})
	tbl.SetNow(shedBaseTime)
	for _, id := range []string{"a", "b", "c"} {
		decision := admitShedRequest(t, tbl, id)
		if decision.Admitted {
			t.Fatalf("Admit(%s) = true with zero ratio", id)
		}
		if decision.LimitItem != impl.LimitRatio {
			t.Fatalf("Admit(%s) limit item = %q, want %q", id, decision.LimitItem, impl.LimitRatio)
		}
	}
	if got := tbl.InFlight(); got != 0 {
		t.Fatalf("InFlight = %d, want 0", got)
	}
}

func TestBlankRequestRejected(t *testing.T) {
	tbl := newShedTable()
	if _, err := tbl.Admit("   "); !errors.Is(err, impl.ErrInvalidRequestID) {
		t.Fatalf("Admit(blank) error = %v, want ErrInvalidRequestID", err)
	}
	if _, err := tbl.Admit(""); !errors.Is(err, impl.ErrInvalidRequestID) {
		t.Fatalf("Admit(empty) error = %v, want ErrInvalidRequestID", err)
	}
	if got := tbl.InFlight(); got != 0 {
		t.Fatalf("InFlight after rejected ids = %d, want 0", got)
	}
}

func TestConcurrentAdmitRespectsInFlightCap(t *testing.T) {
	tbl := newShedTable()
	tbl.SetNow(shedBaseTime)

	var mu sync.Mutex
	admitted := 0
	rejected := 0
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			decision, err := tbl.Admit("req-" + string(rune('A'+n%26)) + string(rune('0'+n/26)))
			if err != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if decision.Admitted {
				admitted++
			} else {
				rejected++
			}
		}(i)
	}
	wg.Wait()
	if admitted != 3 {
		t.Fatalf("admitted = %d, want 3", admitted)
	}
	if rejected != 37 {
		t.Fatalf("rejected = %d, want 37", rejected)
	}
	if got := tbl.InFlight(); got != 3 {
		t.Fatalf("InFlight = %d, want 3", got)
	}
}

func TestSnapshotRestoreKeepsLevelAndInFlight(t *testing.T) {
	tbl := newShedTable()
	tbl.SetNow(shedBaseTime)
	applyShedSignal(t, tbl, 4, impl.LevelSevere)
	for _, id := range []string{"r1", "r2", "r3", "r4"} {
		admitShedRequest(t, tbl, id)
	}
	data, err := tbl.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newShedTable()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.CurrentLevel(); got != impl.LevelSevere {
		t.Fatalf("restored CurrentLevel = %q, want %q", got, impl.LevelSevere)
	}
	if got := restored.Generation(); got != 4 {
		t.Fatalf("restored Generation = %d, want 4", got)
	}
	if got := restored.InFlight(); got != 2 {
		t.Fatalf("restored InFlight = %d, want 2", got)
	}
	if got := len(restored.Signals()); got != 1 {
		t.Fatalf("restored signal audit length = %d, want 1", got)
	}
	if err := restored.Release("r2"); err != nil {
		t.Fatalf("Release(r2) after restore failed: %v", err)
	}
	if got := restored.InFlight(); got != 1 {
		t.Fatalf("InFlight after restored release = %d, want 1", got)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	tbl := newShedTable()
	tbl.SetNow(shedBaseTime)
	applyShedSignal(t, tbl, 1, impl.LevelWatch)
	if err := tbl.Restore([]byte(`{"level":"severe"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	if got := tbl.CurrentLevel(); got != impl.LevelWatch {
		t.Fatalf("CurrentLevel after malformed restore = %q, want %q", got, impl.LevelWatch)
	}
}

func TestSignalAuditBudgetDropsOldest(t *testing.T) {
	tbl := impl.NewReqShedLevelTable(impl.ShedConfig{
		Levels:     newShedTable().Config().Levels,
		MaxSignals: 2,
	})
	tbl.SetNow(shedBaseTime)
	applyShedSignal(t, tbl, 1, impl.LevelWatch)
	applyShedSignal(t, tbl, 2, impl.LevelSevere)
	applyShedSignal(t, tbl, 3, impl.LevelCritical)
	signals := tbl.Signals()
	if len(signals) != 2 {
		t.Fatalf("signal audit length = %d, want 2", len(signals))
	}
	if signals[0].Generation != 2 || signals[1].Generation != 3 {
		t.Fatalf("audited generations = %d,%d, want 2,3", signals[0].Generation, signals[1].Generation)
	}
}

func TestSignalAckUsesCurrentClock(t *testing.T) {
	tbl := newShedTable()
	tbl.SetNow(shedBaseTime)
	ack := applyShedSignal(t, tbl, 7, impl.LevelWatch)
	if !ack.EffectiveAt.Equal(shedBaseTime) {
		t.Fatalf("signal effective at %v, want %v", ack.EffectiveAt, shedBaseTime)
	}
	signals := tbl.Signals()
	if len(signals) != 1 {
		t.Fatalf("signal audit length = %d, want 1", len(signals))
	}
	if signals[0].Source != "capacity-console" {
		t.Fatalf("audited source = %q, want capacity-console", signals[0].Source)
	}
	if !signals[0].IssuedAt.Equal(shedBaseTime) {
		t.Fatalf("audited issued at = %v, want %v", signals[0].IssuedAt, shedBaseTime)
	}
}
