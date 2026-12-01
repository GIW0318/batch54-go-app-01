package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-fulfill-03"
)

var zzBaseTime = time.Date(2026, 7, 8, 8, 0, 0, 0, time.UTC)

func zzEdgeLedger(t *testing.T, history, mappings, quarantine int) *impl.FulfillTraceLedger {
	t.Helper()
	return impl.NewFulfillTraceLedger(impl.LedgerConfig{
		MaxHistoryPerShipment:    history,
		MaxMappingsPerCarrier:    mappings,
		MaxQuarantinePerShipment: quarantine,
	})
}

func zzTime(minutes int) time.Time {
	return zzBaseTime.Add(time.Duration(minutes) * time.Minute)
}

func TestZZEdgeDuplicateWaybillAndMappingCap(t *testing.T) {
	f := zzEdgeLedger(t, 32, 2, 4)
	if _, err := f.RegisterShipment("s1", "WB1"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.RegisterShipment("s2", "WB1"); !errors.Is(err, impl.ErrShipmentExists) {
		t.Fatalf("duplicate waybill err=%v", err)
	}
	if _, err := f.MapNodeCode("c", "a", impl.NodeCreated); err != nil {
		t.Fatal(err)
	}
	if _, err := f.MapNodeCode("c", "b", impl.NodePickedUp); err != nil {
		t.Fatal(err)
	}
	if _, err := f.MapNodeCode("c", "c", impl.NodeInTransit); !errors.Is(err, impl.ErrMappingLimit) {
		t.Fatalf("mapping cap err=%v", err)
	}
	if _, err := f.MapNodeCode("c", "a", impl.NodeDelivered); err != nil {
		t.Fatalf("overwrite existing mapping should not consume cap: %v", err)
	}
	if _, err := f.MapNodeCode("c", "d", "bad"); !errors.Is(err, impl.ErrInvalidNode) {
		t.Fatalf("invalid node err=%v", err)
	}
}

func TestZZEdgeSameSeqFirstMappingWins(t *testing.T) {
	f := zzEdgeLedger(t, 32, 8, 4)
	if _, err := f.RegisterShipment("s", "WB"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.MapNodeCode("a", "A", impl.NodePickedUp); err != nil {
		t.Fatal(err)
	}
	if _, err := f.MapNodeCode("b", "B", impl.NodeInTransit); err != nil {
		t.Fatal(err)
	}
	first, err := f.ApplyScan("s", impl.ScanEvent{Carrier: "a", Code: "A", NodeSeq: 7, OccurredAt: zzTime(0)})
	if err != nil || !first.Advanced || first.State != impl.NodePickedUp {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	second, err := f.ApplyScan("s", impl.ScanEvent{Carrier: "b", Code: "B", NodeSeq: 7, OccurredAt: zzTime(1)})
	if err != nil || !second.Ignored || second.Advanced || second.State != impl.NodePickedUp {
		t.Fatalf("conflicting second=%+v err=%v", second, err)
	}
	history, err := f.ListHistory("s")
	if err != nil || len(history) != 2 || !history[1].Ignored || history[1].Node != impl.NodeInTransit {
		t.Fatalf("history=%+v err=%v", history, err)
	}
}

func TestZZEdgeDedupKeyIsSeqAndTimeOnly(t *testing.T) {
	f := zzEdgeLedger(t, 32, 8, 4)
	if _, err := f.RegisterShipment("s", "WB"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.MapNodeCode("a", "A", impl.NodePickedUp); err != nil {
		t.Fatal(err)
	}
	if _, err := f.MapNodeCode("b", "B", impl.NodeInTransit); err != nil {
		t.Fatal(err)
	}
	at := zzTime(2)
	first, err := f.ApplyScan("s", impl.ScanEvent{Carrier: "a", Code: "A", NodeSeq: 3, OccurredAt: at})
	if err != nil || !first.Advanced {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	second, err := f.ApplyScan("s", impl.ScanEvent{Carrier: "b", Code: "B", NodeSeq: 3, OccurredAt: at})
	if err != nil || !second.Duplicate || second.Advanced {
		t.Fatalf("second=%+v err=%v", second, err)
	}
	history, _ := f.ListHistory("s")
	if len(history) != 1 {
		t.Fatalf("history len=%d", len(history))
	}
}

func TestZZEdgeQuarantineCapAndMixedReapply(t *testing.T) {
	f := zzEdgeLedger(t, 32, 8, 2)
	f.SetNow(zzBaseTime)
	if _, err := f.RegisterShipment("s", "WB"); err != nil {
		t.Fatal(err)
	}
	firstPending, err := f.ApplyScan("s", impl.ScanEvent{Carrier: "c", Code: "u1", NodeSeq: 1, OccurredAt: zzTime(1)})
	if err != nil || !firstPending.PendingMapping {
		t.Fatalf("quarantine u1 result=%+v err=%v", firstPending, err)
	}
	secondPending, err := f.ApplyScan("s", impl.ScanEvent{Carrier: "c", Code: "u2", NodeSeq: 2, OccurredAt: zzTime(2)})
	if err != nil || !secondPending.PendingMapping {
		t.Fatalf("quarantine u2 result=%+v err=%v", secondPending, err)
	}
	_, err = f.ApplyScan("s", impl.ScanEvent{Carrier: "c", Code: "u3", NodeSeq: 3, OccurredAt: zzTime(3)})
	if !errors.Is(err, impl.ErrQuarantineLimit) {
		t.Fatalf("quarantine cap err=%v", err)
	}
	pending := f.PendingScans("s")
	if len(pending) != 2 || pending[0].Code != "u1" || pending[1].Code != "u2" {
		t.Fatalf("pending=%+v", pending)
	}
	if _, err := f.MapNodeCode("c", "u1", impl.NodePickedUp); err != nil {
		t.Fatal(err)
	}
	applied, err := f.ReapplyQuarantined("s")
	if err != nil || applied != 1 {
		t.Fatalf("reapply applied=%d err=%v", applied, err)
	}
	if state, _ := f.GetState("s"); state != impl.NodePickedUp {
		t.Fatalf("state=%s", state)
	}
	if len(f.PendingScans("s")) != 1 || f.PendingScans("s")[0].Code != "u2" {
		t.Fatalf("remaining pending=%+v", f.PendingScans("s"))
	}
	appliedAgain, err := f.ReapplyQuarantined("s")
	if err != nil || appliedAgain != 0 {
		t.Fatalf("unmapped reapply=%d err=%v", appliedAgain, err)
	}
	if _, err := f.MapNodeCode("c", "u2", impl.NodeInTransit); err != nil {
		t.Fatal(err)
	}
	applied, err = f.ReapplyQuarantined("s")
	if err != nil || applied != 1 {
		t.Fatalf("second reapply=%d err=%v", applied, err)
	}
	if state, _ := f.GetState("s"); state != impl.NodeInTransit {
		t.Fatalf("second state=%s", state)
	}
	if applied, err := f.ReapplyQuarantined("s"); err != nil || applied != 0 {
		t.Fatalf("repeat reapply=%d err=%v", applied, err)
	}
}

func TestZZEdgeExceptionQuarantineHistoryAndTransfer(t *testing.T) {
	f := zzEdgeLedger(t, 32, 8, 3)
	f.SetNow(zzBaseTime)
	if _, err := f.RegisterShipment("s", "WB-OLD"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.MapNodeCode("a", "IT", impl.NodeInTransit); err != nil {
		t.Fatal(err)
	}
	if _, err := f.MapNodeCode("a", "OFD", impl.NodeOutForDelivery); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ApplyScan("s", impl.ScanEvent{Carrier: "a", Code: "IT", Waybill: "WB-OLD", NodeSeq: 3, OccurredAt: zzTime(0)}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.TransferWaybill("s", "WB-NEW"); err != nil {
		t.Fatal(err)
	}
	oldResult, err := f.ApplyScan("s", impl.ScanEvent{Carrier: "a", Code: "OFD", Waybill: "WB-OLD", NodeSeq: 4, OccurredAt: zzTime(4)})
	if err != nil || !oldResult.Ignored || oldResult.Advanced || oldResult.State != impl.NodeInTransit {
		t.Fatalf("old waybill result=%+v err=%v", oldResult, err)
	}
	if _, err := f.AddException("s", "x1", "hold"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ApplyScan("s", impl.ScanEvent{Carrier: "a", Code: "QQ", NodeSeq: 5, OccurredAt: zzTime(5)}); !errors.Is(err, nil) {
		t.Fatal(err)
	}
	if len(f.PendingScans("s")) != 1 {
		t.Fatalf("pending should only contain unknown scan")
	}
	if _, err := f.ResolveException("s", "x1", "ok"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ResolveException("s", "x1", "again"); !errors.Is(err, impl.ErrExceptionClosed) {
		t.Fatalf("repeat resolve err=%v", err)
	}
	history, err := f.ListHistory("s")
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, entry := range history {
		kinds[entry.Kind]++
	}
	if kinds[impl.HistoryKindException] != 1 {
		t.Fatalf("exception history=%+v kinds=%v", history, kinds)
	}
	if history[0].NodeSeq != 3 || history[len(history)-1].NodeSeq != 4 {
		t.Fatalf("order endpoints=%+v", history)
	}
}

func TestZZEdgeSnapshotAtomicAndConcurrentDuplicates(t *testing.T) {
	f := zzEdgeLedger(t, 64, 16, 8)
	f.SetNow(zzBaseTime)
	if _, err := f.RegisterShipment("s", "WB"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.MapNodeCode("a", "IT", impl.NodeInTransit); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ApplyScan("s", impl.ScanEvent{Carrier: "a", Code: "IT", NodeSeq: 1, OccurredAt: zzTime(0)}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.AddException("s", "x1", "reason"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ResolveException("s", "x1", "note"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ApplyScan("s", impl.ScanEvent{Carrier: "b", Code: "Q", NodeSeq: 2, OccurredAt: zzTime(2)}); err != nil {
		t.Fatal(err)
	}
	data, err := f.ExportLedger()
	if err != nil {
		t.Fatal(err)
	}
	restored := zzEdgeLedger(t, 64, 16, 8)
	if err := restored.RestoreLedger(data); err != nil {
		t.Fatal(err)
	}
	if state, _ := restored.GetState("s"); state != impl.NodeInTransit {
		t.Fatalf("restored state=%s", state)
	}
	if len(restored.PendingScans("s")) != 1 {
		t.Fatalf("restored pending=%+v", restored.PendingScans("s"))
	}
	if err := restored.RestoreLedger([]byte(`{"version":1,"shipments":[{`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore err=%v", err)
	}
	if state, _ := restored.GetState("s"); state != impl.NodeInTransit {
		t.Fatalf("state changed after bad restore: %s", state)
	}

	concurrent := zzEdgeLedger(t, 128, 8, 8)
	if _, err := concurrent.RegisterShipment("c", "WB-C"); err != nil {
		t.Fatal(err)
	}
	if _, err := concurrent.MapNodeCode("a", "PU", impl.NodePickedUp); err != nil {
		t.Fatal(err)
	}
	scan := impl.ScanEvent{Carrier: "a", Code: "PU", NodeSeq: 9, OccurredAt: zzTime(9)}
	var wg sync.WaitGroup
	results := make(chan impl.ScanResult, 32)
	errs := make(chan error, 32)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := concurrent.ApplyScan("c", scan)
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	advanced, duplicates := 0, 0
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	for result := range results {
		if result.Advanced {
			advanced++
		}
		if result.Duplicate {
			duplicates++
		}
	}
	if advanced != 1 || duplicates != 31 {
		t.Fatalf("concurrent duplicate advanced=%d duplicate=%d", advanced, duplicates)
	}
	history, _ := concurrent.ListHistory("c")
	if len(history) != 1 {
		t.Fatalf("concurrent history=%d", len(history))
	}
}
