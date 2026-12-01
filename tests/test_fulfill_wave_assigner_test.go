package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-fulfill-02"
)

var waveBaseTime = time.Date(2026, 6, 3, 7, 30, 0, 0, time.UTC)

func newWaveAssigner(cfg impl.WaveConfig) *impl.FulfillWaveAssigner {
	assigner := impl.NewFulfillWaveAssigner(cfg)
	assigner.SetNow(waveBaseTime)
	return assigner
}

func standardAssigner() *impl.FulfillWaveAssigner {
	return newWaveAssigner(impl.WaveConfig{
		MaxOrdersPerWave: 5,
		MaxWaves:         4,
		SlotsPerWave:     20,
		MinPickOrders:    2,
	})
}

func mustOpenWave(t *testing.T, assigner *impl.FulfillWaveAssigner, waveID, zoneID string, cutoff time.Time) impl.Wave {
	t.Helper()

	wave, err := assigner.OpenWave(waveID, zoneID, cutoff)
	if err != nil {
		t.Fatalf("OpenWave(%q, %q) failed: %v", waveID, zoneID, err)
	}
	return wave
}

func mustJoin(t *testing.T, assigner *impl.FulfillWaveAssigner, waveID string, order impl.OrderRef) impl.WaveAssignment {
	t.Helper()

	assignment, err := assigner.JoinOrder(waveID, order)
	if err != nil {
		t.Fatalf("JoinOrder(%q, %q) failed: %v", waveID, order.ID, err)
	}
	return assignment
}

func mustSeal(t *testing.T, assigner *impl.FulfillWaveAssigner, waveID string) impl.Wave {
	t.Helper()

	wave, err := assigner.SealWave(waveID)
	if err != nil {
		t.Fatalf("SealWave(%q) failed: %v", waveID, err)
	}
	return wave
}

func mustWaveState(t *testing.T, assigner *impl.FulfillWaveAssigner, waveID string) impl.Wave {
	t.Helper()

	wave, ok := assigner.WaveState(waveID)
	if !ok {
		t.Fatalf("WaveState(%q) not found", waveID)
	}
	return wave
}

func waveOrder(orderID, zone string, lines, slots int) impl.OrderRef {
	return impl.OrderRef{ID: orderID, Zone: zone, Lines: lines, Slots: slots}
}

func TestOpenWaveValidationAndLimit(t *testing.T) {
	assigner := newWaveAssigner(impl.WaveConfig{MaxOrdersPerWave: 4, MaxWaves: 2, SlotsPerWave: 10, MinPickOrders: 1})

	if _, err := assigner.OpenWave("  ", "zone-a", waveBaseTime.Add(time.Hour)); !errors.Is(err, impl.ErrInvalidWave) {
		t.Fatalf("blank wave id error = %v, want ErrInvalidWave", err)
	}
	if _, err := assigner.OpenWave("w1", " ", waveBaseTime.Add(time.Hour)); !errors.Is(err, impl.ErrInvalidWave) {
		t.Fatalf("blank zone error = %v, want ErrInvalidWave", err)
	}

	wave := mustOpenWave(t, assigner, "w1", "zone-a", waveBaseTime.Add(time.Hour))
	if wave.State != impl.WaveStateOpen {
		t.Fatalf("new wave state = %q, want %q", wave.State, impl.WaveStateOpen)
	}
	if wave.SlotLimit != 10 || wave.SlotsUsed != 0 || len(wave.Members) != 0 {
		t.Fatalf("new wave = %+v, want empty with slot limit 10", wave)
	}
	if _, err := assigner.OpenWave("w1", "zone-a", waveBaseTime.Add(time.Hour)); !errors.Is(err, impl.ErrWaveExists) {
		t.Fatalf("duplicate wave error = %v, want ErrWaveExists", err)
	}
	mustOpenWave(t, assigner, "w2", "zone-b", waveBaseTime.Add(time.Hour))
	if _, err := assigner.OpenWave("w3", "zone-c", waveBaseTime.Add(time.Hour)); !errors.Is(err, impl.ErrWaveLimit) {
		t.Fatalf("wave limit error = %v, want ErrWaveLimit", err)
	}
}

func TestJoinOrderRecordsAssignment(t *testing.T) {
	assigner := standardAssigner()
	mustOpenWave(t, assigner, "w1", "zone-a", waveBaseTime.Add(time.Hour))

	assignment := mustJoin(t, assigner, "w1", waveOrder("o1", "zone-a", 3, 2))
	if assignment.WaveID != "w1" || assignment.OrderID != "o1" {
		t.Fatalf("assignment = %+v, want w1/o1", assignment)
	}
	if !assignment.JoinedAt.Equal(waveBaseTime) {
		t.Fatalf("join time = %v, want %v", assignment.JoinedAt, waveBaseTime)
	}
	wave := mustWaveState(t, assigner, "w1")
	if len(wave.Members) != 1 || wave.Members[0] != "o1" {
		t.Fatalf("wave members = %v, want [o1]", wave.Members)
	}
	if wave.SlotsUsed != 2 || wave.TotalLines != 3 {
		t.Fatalf("wave after join = %+v, want 2 slots and 3 lines", wave)
	}
	if stored, ok := assigner.OrderAssignment("o1"); !ok || stored.WaveID != "w1" {
		t.Fatalf("OrderAssignment(o1) = %+v, %v", stored, ok)
	}

	if _, err := assigner.JoinOrder("w1", waveOrder("o1", "zone-a", 3, 2)); !errors.Is(err, impl.ErrOrderAssigned) {
		t.Fatalf("duplicate join error = %v, want ErrOrderAssigned", err)
	}
	if got := len(mustWaveState(t, assigner, "w1").Members); got != 1 {
		t.Fatalf("members after duplicate join = %d, want 1", got)
	}
	if _, err := assigner.JoinOrder("missing", waveOrder("o2", "zone-a", 1, 1)); !errors.Is(err, impl.ErrWaveNotFound) {
		t.Fatalf("unknown wave join error = %v, want ErrWaveNotFound", err)
	}
}

func TestJoinOrderRejectsZoneCutoffBudgetAndFull(t *testing.T) {
	assigner := newWaveAssigner(impl.WaveConfig{MaxOrdersPerWave: 2, MaxWaves: 4, SlotsPerWave: 4, MinPickOrders: 2})
	mustOpenWave(t, assigner, "w1", "zone-a", waveBaseTime.Add(time.Hour))

	if _, err := assigner.JoinOrder("w1", waveOrder("o1", "zone-b", 1, 1)); !errors.Is(err, impl.ErrZoneMismatch) {
		t.Fatalf("zone mismatch error = %v, want ErrZoneMismatch", err)
	}
	mustJoin(t, assigner, "w1", waveOrder("o1", "zone-a", 2, 3))
	if _, err := assigner.JoinOrder("w1", waveOrder("o2", "zone-a", 1, 2)); !errors.Is(err, impl.ErrSlotBudget) {
		t.Fatalf("slot budget error = %v, want ErrSlotBudget", err)
	}
	mustJoin(t, assigner, "w1", waveOrder("o2", "zone-a", 1, 1))
	if _, err := assigner.JoinOrder("w1", waveOrder("o3", "zone-a", 1, 1)); !errors.Is(err, impl.ErrWaveFull) {
		t.Fatalf("wave full error = %v, want ErrWaveFull", err)
	}

	assigner.SetNow(waveBaseTime.Add(time.Hour))
	if _, err := assigner.JoinOrder("w1", waveOrder("o4", "zone-a", 1, 1)); !errors.Is(err, impl.ErrCutoffPassed) {
		t.Fatalf("cutoff error = %v, want ErrCutoffPassed", err)
	}
	wave := mustWaveState(t, assigner, "w1")
	if len(wave.Members) != 2 || wave.SlotsUsed != 4 {
		t.Fatalf("wave after rejected joins = %+v, want two members and four slots", wave)
	}
}

func TestSealSnapshotsMembersAndSlots(t *testing.T) {
	assigner := standardAssigner()
	mustOpenWave(t, assigner, "w1", "zone-a", waveBaseTime.Add(time.Hour))
	mustJoin(t, assigner, "w1", waveOrder("o1", "zone-a", 2, 2))
	mustJoin(t, assigner, "w1", waveOrder("o2", "zone-a", 1, 2))

	assigner.SetNow(waveBaseTime.Add(2 * time.Minute))
	wave := mustSeal(t, assigner, "w1")
	if wave.State != impl.WaveStateSealed {
		t.Fatalf("sealed wave state = %q, want %q", wave.State, impl.WaveStateSealed)
	}
	if !wave.SealedAt.Equal(waveBaseTime.Add(2 * time.Minute)) {
		t.Fatalf("sealed at = %v, want seal moment", wave.SealedAt)
	}
	if len(wave.SnapshotMembers) != 2 || wave.SnapshotMembers[0] != "o1" || wave.SnapshotMembers[1] != "o2" {
		t.Fatalf("snapshot members = %v, want [o1 o2]", wave.SnapshotMembers)
	}
	if wave.SnapshotSlots != 4 || wave.SlotsUsed != 4 {
		t.Fatalf("snapshot slots = %d used = %d, want 4/4", wave.SnapshotSlots, wave.SlotsUsed)
	}

	if _, err := assigner.JoinOrder("w1", waveOrder("o3", "zone-a", 1, 1)); !errors.Is(err, impl.ErrWaveNotOpen) {
		t.Fatalf("join after seal error = %v, want ErrWaveNotOpen", err)
	}
	after := mustWaveState(t, assigner, "w1")
	if len(after.Members) != 2 || after.SlotsUsed != 4 {
		t.Fatalf("wave after rejected join = %+v, want members and slots unchanged", after)
	}
}

func TestSealBelowMinPickRejected(t *testing.T) {
	assigner := standardAssigner()
	mustOpenWave(t, assigner, "w1", "zone-a", waveBaseTime.Add(time.Hour))
	mustJoin(t, assigner, "w1", waveOrder("o1", "zone-a", 1, 1))

	if _, err := assigner.SealWave("w1"); !errors.Is(err, impl.ErrBelowMinPick) {
		t.Fatalf("below minimum seal error = %v, want ErrBelowMinPick", err)
	}
	if state := mustWaveState(t, assigner, "w1").State; state != impl.WaveStateOpen {
		t.Fatalf("wave state after rejected seal = %q, want open", state)
	}
	mustJoin(t, assigner, "w1", waveOrder("o2", "zone-a", 1, 1))
	if wave := mustSeal(t, assigner, "w1"); wave.State != impl.WaveStateSealed {
		t.Fatalf("wave state after second seal = %q, want sealed", wave.State)
	}
}

func TestRecordPickTransitionsAndOverflow(t *testing.T) {
	assigner := standardAssigner()
	mustOpenWave(t, assigner, "w1", "zone-a", waveBaseTime.Add(time.Hour))
	mustJoin(t, assigner, "w1", waveOrder("o1", "zone-a", 3, 2))
	mustJoin(t, assigner, "w1", waveOrder("o2", "zone-a", 2, 2))
	mustSeal(t, assigner, "w1")

	wave, err := assigner.RecordPick("w1", "o1", 2)
	if err != nil {
		t.Fatalf("RecordPick failed: %v", err)
	}
	if wave.State != impl.WaveStatePicking || wave.PickedLines != 2 {
		t.Fatalf("wave after first pick = %+v, want picking with 2 lines", wave)
	}
	if _, err := assigner.RecordPick("w1", "o9", 1); !errors.Is(err, impl.ErrOrderNotMember) {
		t.Fatalf("non-member pick error = %v, want ErrOrderNotMember", err)
	}
	if _, err := assigner.RecordPick("w1", "o1", 0); !errors.Is(err, impl.ErrInvalidPick) {
		t.Fatalf("zero line pick error = %v, want ErrInvalidPick", err)
	}
	if _, err := assigner.RecordPick("w1", "o1", 2); !errors.Is(err, impl.ErrPickOverflow) {
		t.Fatalf("overflow pick error = %v, want ErrPickOverflow", err)
	}
	if got := mustWaveState(t, assigner, "w1").PickedLines; got != 2 {
		t.Fatalf("picked lines after rejected picks = %d, want 2", got)
	}
	if _, err := assigner.RecordPick("w1", "o1", 1); err != nil {
		t.Fatalf("completing o1 failed: %v", err)
	}
	wave, err = assigner.RecordPick("w1", "o2", 2)
	if err != nil {
		t.Fatalf("completing o2 failed: %v", err)
	}
	if wave.State != impl.WaveStateReviewing {
		t.Fatalf("wave state after all picks = %q, want %q", wave.State, impl.WaveStateReviewing)
	}
	if wave.PickedLines != 5 {
		t.Fatalf("picked lines = %d, want 5", wave.PickedLines)
	}
}

func reviewableWave(t *testing.T, assigner *impl.FulfillWaveAssigner) {
	t.Helper()

	mustOpenWave(t, assigner, "w1", "zone-a", waveBaseTime.Add(time.Hour))
	mustJoin(t, assigner, "w1", waveOrder("o1", "zone-a", 2, 2))
	mustJoin(t, assigner, "w1", waveOrder("o2", "zone-a", 1, 2))
	mustSeal(t, assigner, "w1")
	if _, err := assigner.RecordPick("w1", "o1", 2); err != nil {
		t.Fatalf("pick o1 failed: %v", err)
	}
	if _, err := assigner.RecordPick("w1", "o2", 1); err != nil {
		t.Fatalf("pick o2 failed: %v", err)
	}
}

func TestRecordPickCompletesAndClose(t *testing.T) {
	assigner := standardAssigner()
	reviewableWave(t, assigner)

	wave := mustWaveState(t, assigner, "w1")
	if wave.State != impl.WaveStateReviewing {
		t.Fatalf("wave state before close = %q, want %q", wave.State, impl.WaveStateReviewing)
	}
	closed, err := assigner.CloseWave("w1")
	if err != nil {
		t.Fatalf("CloseWave failed: %v", err)
	}
	if closed.State != impl.WaveStateHandedOver {
		t.Fatalf("closed wave state = %q, want %q", closed.State, impl.WaveStateHandedOver)
	}
	if _, err := assigner.CloseWave("w1"); !errors.Is(err, impl.ErrWaveState) {
		t.Fatalf("second close error = %v, want ErrWaveState", err)
	}

	mustOpenWave(t, assigner, "w2", "zone-a", waveBaseTime.Add(time.Hour))
	if _, err := assigner.CloseWave("w2"); !errors.Is(err, impl.ErrWaveState) {
		t.Fatalf("close open wave error = %v, want ErrWaveState", err)
	}
}

func TestLeaveOrderWholeOrderReturnsSlots(t *testing.T) {
	assigner := standardAssigner()
	mustOpenWave(t, assigner, "w1", "zone-a", waveBaseTime.Add(time.Hour))
	mustJoin(t, assigner, "w1", waveOrder("o1", "zone-a", 3, 2))
	mustJoin(t, assigner, "w1", waveOrder("o2", "zone-a", 2, 3))
	mustSeal(t, assigner, "w1")
	if _, err := assigner.RecordPick("w1", "o1", 1); err != nil {
		t.Fatalf("RecordPick failed: %v", err)
	}

	wave, err := assigner.LeaveOrder("w1", "o1", "out_of_stock")
	if err != nil {
		t.Fatalf("LeaveOrder failed: %v", err)
	}
	if len(wave.Members) != 1 || wave.Members[0] != "o2" {
		t.Fatalf("members after leave = %v, want [o2]", wave.Members)
	}
	if wave.SlotsUsed != 3 {
		t.Fatalf("slots used after leave = %d, want 3", wave.SlotsUsed)
	}
	if wave.PickedLines != 1 {
		t.Fatalf("picked lines after leave = %d, want the historical 1 unchanged", wave.PickedLines)
	}
	if wave.TotalLines != 2 {
		t.Fatalf("total lines after leave = %d, want 2", wave.TotalLines)
	}
	if _, ok := assigner.OrderAssignment("o1"); ok {
		t.Fatal("order o1 still assigned after leaving the wave")
	}

	mustOpenWave(t, assigner, "w2", "zone-a", waveBaseTime.Add(time.Hour))
	if assignment := mustJoin(t, assigner, "w2", waveOrder("o1", "zone-a", 3, 2)); assignment.WaveID != "w2" {
		t.Fatalf("reassigned order = %+v, want w2", assignment)
	}
	if state := mustWaveState(t, assigner, "w1").State; state == impl.WaveStateOpen {
		t.Fatalf("wave dissolved after dropping below the minimum: %q", state)
	}
}

func TestLeaveOrderRejectsInvalidState(t *testing.T) {
	assigner := standardAssigner()
	mustOpenWave(t, assigner, "w1", "zone-a", waveBaseTime.Add(time.Hour))
	mustJoin(t, assigner, "w1", waveOrder("o1", "zone-a", 1, 1))
	if _, err := assigner.LeaveOrder("w1", "o1", "out_of_stock"); !errors.Is(err, impl.ErrWaveState) {
		t.Fatalf("leave on open wave error = %v, want ErrWaveState", err)
	}
	mustJoin(t, assigner, "w1", waveOrder("o2", "zone-a", 1, 1))
	mustSeal(t, assigner, "w1")
	if _, err := assigner.LeaveOrder("w1", "o9", "out_of_stock"); !errors.Is(err, impl.ErrOrderNotMember) {
		t.Fatalf("leave unknown order error = %v, want ErrOrderNotMember", err)
	}

	handed := standardAssigner()
	reviewableWave(t, handed)
	if _, err := handed.CloseWave("w1"); err != nil {
		t.Fatalf("CloseWave failed: %v", err)
	}
	if _, err := handed.LeaveOrder("w1", "o1", "out_of_stock"); !errors.Is(err, impl.ErrWaveState) {
		t.Fatalf("leave on handed-over wave error = %v, want ErrWaveState", err)
	}
}

func TestReopenWaveFromReviewing(t *testing.T) {
	assigner := standardAssigner()
	reviewableWave(t, assigner)

	wave, err := assigner.ReopenWave("w1")
	if err != nil {
		t.Fatalf("ReopenWave failed: %v", err)
	}
	if wave.State != impl.WaveStatePicking {
		t.Fatalf("reopened wave state = %q, want %q", wave.State, impl.WaveStatePicking)
	}
	if len(wave.Members) != 2 || wave.SlotsUsed != 4 {
		t.Fatalf("reopened wave = %+v, want members and slots unchanged", wave)
	}
	if _, err := assigner.JoinOrder("w1", waveOrder("o3", "zone-a", 1, 1)); !errors.Is(err, impl.ErrWaveNotOpen) {
		t.Fatalf("join after reopen error = %v, want ErrWaveNotOpen", err)
	}
	if _, err := assigner.RecordPick("w1", "o1", 1); !errors.Is(err, impl.ErrPickOverflow) {
		t.Fatalf("pick beyond lines after reopen error = %v, want ErrPickOverflow", err)
	}

	other := standardAssigner()
	mustOpenWave(t, other, "w1", "zone-a", waveBaseTime.Add(time.Hour))
	mustJoin(t, other, "w1", waveOrder("o1", "zone-a", 1, 1))
	mustJoin(t, other, "w1", waveOrder("o2", "zone-a", 1, 1))
	mustSeal(t, other, "w1")
	if _, err := other.ReopenWave("w1"); !errors.Is(err, impl.ErrWaveState) {
		t.Fatalf("reopen sealed wave error = %v, want ErrWaveState", err)
	}
}

func TestOrderBelongsToSingleWave(t *testing.T) {
	assigner := standardAssigner()
	mustOpenWave(t, assigner, "w1", "zone-a", waveBaseTime.Add(time.Hour))
	mustOpenWave(t, assigner, "w2", "zone-a", waveBaseTime.Add(time.Hour))

	mustJoin(t, assigner, "w1", waveOrder("o1", "zone-a", 1, 1))
	existing, err := assigner.JoinOrder("w2", waveOrder("o1", "zone-a", 1, 1))
	if !errors.Is(err, impl.ErrOrderAssigned) {
		t.Fatalf("cross-wave duplicate error = %v, want ErrOrderAssigned", err)
	}
	if existing.WaveID != "w1" {
		t.Fatalf("existing assignment = %+v, want w1", existing)
	}
	if got := len(mustWaveState(t, assigner, "w2").Members); got != 0 {
		t.Fatalf("second wave members after duplicate = %d, want 0", got)
	}

	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, waveID := range []string{"w1", "w2"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			<-start
			_, joinErr := assigner.JoinOrder(id, waveOrder("o2", "zone-a", 1, 1))
			results <- joinErr
		}(waveID)
	}
	close(start)
	wg.Wait()
	close(results)

	successes := 0
	for joinErr := range results {
		if joinErr == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent join successes = %d, want 1", successes)
	}
	assignment, ok := assigner.OrderAssignment("o2")
	if !ok {
		t.Fatal("o2 has no assignment after concurrent join")
	}
	memberships := 0
	for _, waveID := range []string{"w1", "w2"} {
		for _, member := range mustWaveState(t, assigner, waveID).Members {
			if member == "o2" {
				memberships++
			}
		}
	}
	if memberships != 1 || assignment.WaveID == "" {
		t.Fatalf("o2 memberships = %d assignment = %+v, want exactly one", memberships, assignment)
	}
}

func TestCutoffBoundary(t *testing.T) {
	assigner := standardAssigner()
	cutoff := waveBaseTime.Add(10 * time.Minute)
	mustOpenWave(t, assigner, "w1", "zone-a", cutoff)

	assigner.SetNow(cutoff.Add(-time.Nanosecond))
	if _, err := assigner.JoinOrder("w1", waveOrder("o1", "zone-a", 1, 1)); err != nil {
		t.Fatalf("join just before cutoff failed: %v", err)
	}
	assigner.SetNow(cutoff)
	if _, err := assigner.JoinOrder("w1", waveOrder("o2", "zone-a", 1, 1)); !errors.Is(err, impl.ErrCutoffPassed) {
		t.Fatalf("join at cutoff error = %v, want ErrCutoffPassed", err)
	}
	assigner.SetNow(cutoff.Add(time.Minute))
	if _, err := assigner.JoinOrder("w1", waveOrder("o3", "zone-a", 1, 1)); !errors.Is(err, impl.ErrCutoffPassed) {
		t.Fatalf("join after cutoff error = %v, want ErrCutoffPassed", err)
	}
}

func TestSlotBudgetAfterSealAndLeave(t *testing.T) {
	assigner := newWaveAssigner(impl.WaveConfig{MaxOrdersPerWave: 5, MaxWaves: 4, SlotsPerWave: 10, MinPickOrders: 2})
	mustOpenWave(t, assigner, "w1", "zone-a", waveBaseTime.Add(time.Hour))
	mustJoin(t, assigner, "w1", waveOrder("o1", "zone-a", 2, 3))
	mustJoin(t, assigner, "w1", waveOrder("o2", "zone-a", 2, 1))
	mustSeal(t, assigner, "w1")

	budget, err := assigner.SlotBudget("w1")
	if err != nil {
		t.Fatalf("SlotBudget failed: %v", err)
	}
	if budget.Limit != 10 || budget.Used != 4 || budget.Remaining != 6 {
		t.Fatalf("sealed slot budget = %+v, want 10/4/6", budget)
	}
	if _, err := assigner.LeaveOrder("w1", "o1", "out_of_stock"); err != nil {
		t.Fatalf("LeaveOrder failed: %v", err)
	}
	budget, err = assigner.SlotBudget("w1")
	if err != nil {
		t.Fatalf("SlotBudget after leave failed: %v", err)
	}
	if budget.Used != 1 || budget.Remaining != 9 {
		t.Fatalf("slot budget after leave = %+v, want used 1 and 9 remaining", budget)
	}
	if _, err := assigner.SlotBudget("missing"); !errors.Is(err, impl.ErrWaveNotFound) {
		t.Fatalf("unknown wave budget error = %v, want ErrWaveNotFound", err)
	}
}

func TestExportRestorePreservesWaves(t *testing.T) {
	assigner := standardAssigner()
	mustOpenWave(t, assigner, "w1", "zone-a", waveBaseTime.Add(time.Hour))
	mustJoin(t, assigner, "w1", waveOrder("o1", "zone-a", 2, 2))
	mustJoin(t, assigner, "w1", waveOrder("o2", "zone-a", 2, 2))
	mustSeal(t, assigner, "w1")
	if _, err := assigner.RecordPick("w1", "o1", 1); err != nil {
		t.Fatalf("RecordPick failed: %v", err)
	}
	mustOpenWave(t, assigner, "w2", "zone-b", waveBaseTime.Add(time.Hour))
	mustJoin(t, assigner, "w2", waveOrder("o3", "zone-b", 1, 1))

	data, err := assigner.Export()
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	restored := standardAssigner()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	w1 := mustWaveState(t, restored, "w1")
	if w1.State != impl.WaveStatePicking || len(w1.Members) != 2 || w1.PickedLines != 1 {
		t.Fatalf("restored w1 = %+v, want picking with two members and one picked line", w1)
	}
	w2 := mustWaveState(t, restored, "w2")
	if w2.State != impl.WaveStateOpen || len(w2.Members) != 1 {
		t.Fatalf("restored w2 = %+v, want open with one member", w2)
	}
	if assignment, ok := restored.OrderAssignment("o3"); !ok || assignment.WaveID != "w2" {
		t.Fatalf("restored assignment o3 = %+v, %v", assignment, ok)
	}
	if _, err := restored.RecordPick("w1", "o1", 1); err != nil {
		t.Fatalf("pick restored partial o1 failed: %v", err)
	}
	if _, err := restored.RecordPick("w1", "o2", 2); err != nil {
		t.Fatalf("pick on restored wave failed: %v", err)
	}
	if state := mustWaveState(t, restored, "w1").State; state != impl.WaveStateReviewing {
		t.Fatalf("restored wave state after completion = %q, want reviewing", state)
	}
	if _, err := restored.JoinOrder("w2", waveOrder("o4", "zone-b", 1, 1)); err != nil {
		t.Fatalf("join on restored open wave failed: %v", err)
	}
}

func TestMalformedSnapshotKeepsWaves(t *testing.T) {
	assigner := standardAssigner()
	mustOpenWave(t, assigner, "w1", "zone-a", waveBaseTime.Add(time.Hour))
	mustJoin(t, assigner, "w1", waveOrder("o1", "zone-a", 1, 2))

	if err := assigner.Restore([]byte(`{"waves":[{"id":"w1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	wave := mustWaveState(t, assigner, "w1")
	if len(wave.Members) != 1 || wave.Members[0] != "o1" {
		t.Fatalf("wave after malformed restore = %+v, want member o1", wave)
	}
	if assignment, ok := assigner.OrderAssignment("o1"); !ok || assignment.WaveID != "w1" {
		t.Fatalf("assignment after malformed restore = %+v, %v", assignment, ok)
	}
}
