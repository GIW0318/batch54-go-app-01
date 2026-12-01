package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-fulfill-03"
)

var ledgerBaseTime = time.Date(2026, 7, 8, 8, 0, 0, 0, time.UTC)

func newTraceLedger() *impl.FulfillTraceLedger {
	return impl.NewFulfillTraceLedger(impl.LedgerConfig{
		MaxHistoryPerShipment:    16,
		MaxMappingsPerCarrier:    64,
		MaxQuarantinePerShipment: 8,
	})
}

func registerTraceShipment(t *testing.T, f *impl.FulfillTraceLedger, shipmentID, waybill string) {
	t.Helper()
	shipment, err := f.RegisterShipment(shipmentID, waybill)
	if err != nil {
		t.Fatalf("RegisterShipment(%q,%q) failed: %v", shipmentID, waybill, err)
	}
	if shipment.ID != shipmentID || shipment.Waybill != waybill || shipment.State != impl.NodeCreated {
		t.Fatalf("registered shipment = %+v, want created record for %q", shipment, shipmentID)
	}
}

func mapTraceCode(t *testing.T, f *impl.FulfillTraceLedger, carrier, code, node string) {
	t.Helper()
	mapping, err := f.MapNodeCode(carrier, code, node)
	if err != nil {
		t.Fatalf("MapNodeCode(%q,%q,%q) failed: %v", carrier, code, node, err)
	}
	if mapping.Node != node {
		t.Fatalf("mapping node = %q, want %q", mapping.Node, node)
	}
}

func applyTraceScan(t *testing.T, f *impl.FulfillTraceLedger, shipmentID string, scan impl.ScanEvent) impl.ScanResult {
	t.Helper()
	result, err := f.ApplyScan(shipmentID, scan)
	if err != nil {
		t.Fatalf("ApplyScan(%q,%+v) failed: %v", shipmentID, scan, err)
	}
	return result
}

func requireTraceState(t *testing.T, f *impl.FulfillTraceLedger, shipmentID, want string) {
	t.Helper()
	state, err := f.GetState(shipmentID)
	if err != nil {
		t.Fatalf("GetState(%q) failed: %v", shipmentID, err)
	}
	if state != want {
		t.Fatalf("GetState(%q) = %q, want %q", shipmentID, state, want)
	}
}

func TestRegisterShipmentCreated(t *testing.T) {
	f := newTraceLedger()
	f.SetNow(ledgerBaseTime)

	shipment, err := f.RegisterShipment("s-1", "WB-1001")
	if err != nil {
		t.Fatalf("RegisterShipment(s-1) failed: %v", err)
	}
	if shipment.State != impl.NodeCreated || shipment.HistoryCount != 0 || shipment.PendingCount != 0 {
		t.Fatalf("new shipment = %+v, want created with empty history and quarantine", shipment)
	}
	if _, err := f.RegisterShipment("s-1", "WB-1002"); !errors.Is(err, impl.ErrShipmentExists) {
		t.Fatalf("duplicate shipment error = %v, want ErrShipmentExists", err)
	}
	if _, err := f.RegisterShipment("   ", "WB-1003"); !errors.Is(err, impl.ErrInvalidShipmentID) {
		t.Fatalf("blank shipment id error = %v, want ErrInvalidShipmentID", err)
	}
	if _, err := f.RegisterShipment("s-2", "  "); !errors.Is(err, impl.ErrInvalidWaybill) {
		t.Fatalf("blank waybill error = %v, want ErrInvalidWaybill", err)
	}
}

func TestMapNodeCodeValidation(t *testing.T) {
	f := newTraceLedger()
	f.SetNow(ledgerBaseTime)

	mapping, err := f.MapNodeCode("carrier-a", "PU", impl.NodePickedUp)
	if err != nil {
		t.Fatalf("MapNodeCode failed: %v", err)
	}
	if mapping.Carrier != "carrier-a" || mapping.Code != "PU" || mapping.Node != impl.NodePickedUp {
		t.Fatalf("mapping = %+v, want carrier-a PU to picked_up", mapping)
	}
	if _, err := f.MapNodeCode("carrier-a", "BAD", "teleported"); !errors.Is(err, impl.ErrInvalidNode) {
		t.Fatalf("invalid node error = %v, want ErrInvalidNode", err)
	}
	if _, err := f.MapNodeCode("  ", "PU", impl.NodePickedUp); !errors.Is(err, impl.ErrInvalidCarrier) {
		t.Fatalf("blank carrier error = %v, want ErrInvalidCarrier", err)
	}
	if _, err := f.GetState("ghost"); !errors.Is(err, impl.ErrShipmentNotFound) {
		t.Fatalf("state of unknown shipment error = %v, want ErrShipmentNotFound", err)
	}
}

func TestApplyScanAdvancesState(t *testing.T) {
	f := newTraceLedger()
	f.SetNow(ledgerBaseTime)
	registerTraceShipment(t, f, "s-1", "WB-1001")
	mapTraceCode(t, f, "carrier-a", "PU", impl.NodePickedUp)

	result := applyTraceScan(t, f, "s-1", impl.ScanEvent{
		Carrier: "carrier-a", Code: "PU", Waybill: "WB-1001",
		NodeSeq: 1, OccurredAt: ledgerBaseTime,
	})
	if !result.Advanced || result.Ignored || result.State != impl.NodePickedUp {
		t.Fatalf("scan result = %+v, want advanced to picked_up", result)
	}
	requireTraceState(t, f, "s-1", impl.NodePickedUp)
	history, err := f.ListHistory("s-1")
	if err != nil {
		t.Fatalf("ListHistory(s-1) failed: %v", err)
	}
	if len(history) != 1 || history[0].NodeSeq != 1 || history[0].Node != impl.NodePickedUp {
		t.Fatalf("history = %+v, want one picked_up record at seq 1", history)
	}
}

func TestDeliveredIsTerminal(t *testing.T) {
	f := newTraceLedger()
	f.SetNow(ledgerBaseTime)
	registerTraceShipment(t, f, "s-1", "WB-1001")
	mapTraceCode(t, f, "carrier-a", "DL", impl.NodeDelivered)
	mapTraceCode(t, f, "carrier-a", "PU", impl.NodePickedUp)

	applyTraceScan(t, f, "s-1", impl.ScanEvent{
		Carrier: "carrier-a", Code: "DL", Waybill: "WB-1001",
		NodeSeq: 5, OccurredAt: ledgerBaseTime.Add(50 * time.Minute),
	})
	requireTraceState(t, f, "s-1", impl.NodeDelivered)

	late := applyTraceScan(t, f, "s-1", impl.ScanEvent{
		Carrier: "carrier-a", Code: "PU", Waybill: "WB-1001",
		NodeSeq: 6, OccurredAt: ledgerBaseTime.Add(60 * time.Minute),
	})
	if !late.Ignored || late.Advanced || late.State != impl.NodeDelivered {
		t.Fatalf("scan after delivery = %+v, want ignored and delivered", late)
	}
	history, err := f.ListHistory("s-1")
	if err != nil {
		t.Fatalf("ListHistory(s-1) failed: %v", err)
	}
	if len(history) != 2 {
		t.Fatalf("history length = %d, want 2", len(history))
	}
	if !history[1].Ignored {
		t.Fatalf("late record = %+v, want marked ignored", history[1])
	}
}

func TestLateScanBackfillsHistoryOnly(t *testing.T) {
	f := newTraceLedger()
	f.SetNow(ledgerBaseTime)
	registerTraceShipment(t, f, "s-1", "WB-1001")
	mapTraceCode(t, f, "carrier-a", "DL", impl.NodeDelivered)
	mapTraceCode(t, f, "carrier-a", "OFD", impl.NodeOutForDelivery)

	applyTraceScan(t, f, "s-1", impl.ScanEvent{
		Carrier: "carrier-a", Code: "DL", Waybill: "WB-1001",
		NodeSeq: 5, OccurredAt: ledgerBaseTime.Add(2 * time.Hour),
	})
	late := applyTraceScan(t, f, "s-1", impl.ScanEvent{
		Carrier: "carrier-a", Code: "OFD", Waybill: "WB-1001",
		NodeSeq: 4, OccurredAt: ledgerBaseTime.Add(90 * time.Minute),
	})
	if !late.Ignored || late.Advanced {
		t.Fatalf("late scan result = %+v, want ignored without advance", late)
	}
	requireTraceState(t, f, "s-1", impl.NodeDelivered)
	history, err := f.ListHistory("s-1")
	if err != nil {
		t.Fatalf("ListHistory(s-1) failed: %v", err)
	}
	if len(history) != 2 || history[0].NodeSeq != 4 || history[1].NodeSeq != 5 {
		t.Fatalf("history order = %+v, want seq 4 then seq 5", history)
	}
}

func TestDuplicateScanRecordedOnce(t *testing.T) {
	f := newTraceLedger()
	f.SetNow(ledgerBaseTime)
	registerTraceShipment(t, f, "s-1", "WB-1001")
	mapTraceCode(t, f, "carrier-a", "PU", impl.NodePickedUp)

	scan := impl.ScanEvent{
		Carrier: "carrier-a", Code: "PU", Waybill: "WB-1001",
		NodeSeq: 1, OccurredAt: ledgerBaseTime,
	}
	applyTraceScan(t, f, "s-1", scan)
	again := applyTraceScan(t, f, "s-1", scan)
	if !again.Duplicate {
		t.Fatalf("duplicate scan result = %+v, want duplicate flag", again)
	}
	history, err := f.ListHistory("s-1")
	if err != nil {
		t.Fatalf("ListHistory(s-1) failed: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("history length after duplicate = %d, want 1", len(history))
	}
}

func TestUnknownCodeQuarantined(t *testing.T) {
	f := newTraceLedger()
	f.SetNow(ledgerBaseTime)
	registerTraceShipment(t, f, "s-1", "WB-1001")

	result := applyTraceScan(t, f, "s-1", impl.ScanEvent{
		Carrier: "carrier-a", Code: "ZZ", Waybill: "WB-1001",
		NodeSeq: 1, OccurredAt: ledgerBaseTime,
	})
	if !result.PendingMapping || result.Advanced {
		t.Fatalf("unknown code result = %+v, want pending mapping without advance", result)
	}
	requireTraceState(t, f, "s-1", impl.NodeCreated)
	if got := len(f.PendingScans("s-1")); got != 1 {
		t.Fatalf("pending scans = %d, want 1", got)
	}
	history, err := f.ListHistory("s-1")
	if err != nil {
		t.Fatalf("ListHistory(s-1) failed: %v", err)
	}
	if len(history) != 0 {
		t.Fatalf("history after unknown code = %v, want empty", history)
	}
}

func TestReapplyAfterMapping(t *testing.T) {
	f := newTraceLedger()
	f.SetNow(ledgerBaseTime)
	registerTraceShipment(t, f, "s-1", "WB-1001")
	applyTraceScan(t, f, "s-1", impl.ScanEvent{
		Carrier: "carrier-a", Code: "NEW", Waybill: "WB-1001",
		NodeSeq: 2, OccurredAt: ledgerBaseTime,
	})

	mapTraceCode(t, f, "carrier-a", "NEW", impl.NodePickedUp)
	applied, err := f.ReapplyQuarantined("s-1")
	if err != nil {
		t.Fatalf("ReapplyQuarantined(s-1) failed: %v", err)
	}
	if applied != 1 {
		t.Fatalf("reapplied count = %d, want 1", applied)
	}
	requireTraceState(t, f, "s-1", impl.NodePickedUp)
	if got := len(f.PendingScans("s-1")); got != 0 {
		t.Fatalf("pending scans after reapply = %d, want 0", got)
	}
	history, err := f.ListHistory("s-1")
	if err != nil {
		t.Fatalf("ListHistory(s-1) failed: %v", err)
	}
	if len(history) != 1 || history[0].NodeSeq != 2 {
		t.Fatalf("history after reapply = %+v, want one record at seq 2", history)
	}
}

func TestMappingOverwriteAffectsNewScans(t *testing.T) {
	f := newTraceLedger()
	f.SetNow(ledgerBaseTime)
	registerTraceShipment(t, f, "s-1", "WB-1001")
	mapTraceCode(t, f, "carrier-a", "X1", impl.NodePickedUp)
	applyTraceScan(t, f, "s-1", impl.ScanEvent{
		Carrier: "carrier-a", Code: "X1", Waybill: "WB-1001",
		NodeSeq: 1, OccurredAt: ledgerBaseTime,
	})
	requireTraceState(t, f, "s-1", impl.NodePickedUp)

	mapTraceCode(t, f, "carrier-a", "X1", impl.NodeInTransit)
	result := applyTraceScan(t, f, "s-1", impl.ScanEvent{
		Carrier: "carrier-a", Code: "X1", Waybill: "WB-1001",
		NodeSeq: 2, OccurredAt: ledgerBaseTime.Add(10 * time.Minute),
	})
	if !result.Advanced || result.State != impl.NodeInTransit {
		t.Fatalf("scan after remap = %+v, want advanced to in_transit", result)
	}
}

func TestExceptionBypassAndResolve(t *testing.T) {
	f := newTraceLedger()
	f.SetNow(ledgerBaseTime)
	registerTraceShipment(t, f, "s-1", "WB-1001")
	mapTraceCode(t, f, "carrier-a", "IT", impl.NodeInTransit)
	applyTraceScan(t, f, "s-1", impl.ScanEvent{
		Carrier: "carrier-a", Code: "IT", Waybill: "WB-1001",
		NodeSeq: 3, OccurredAt: ledgerBaseTime,
	})

	exception, err := f.AddException("s-1", "x-1", "damaged carton")
	if err != nil {
		t.Fatalf("AddException(s-1) failed: %v", err)
	}
	if exception.State != impl.ExceptionStateOpen || exception.ShipmentID != "s-1" || exception.Reason != "damaged carton" {
		t.Fatalf("exception = %+v, want open damage record", exception)
	}
	requireTraceState(t, f, "s-1", impl.NodeInTransit)

	resolved, err := f.ResolveException("s-1", "x-1", "repacked")
	if err != nil {
		t.Fatalf("ResolveException(s-1,x-1) failed: %v", err)
	}
	if resolved.State != impl.ExceptionStateResolved || resolved.Note != "repacked" || resolved.ClosedAt.IsZero() {
		t.Fatalf("resolved exception = %+v, want resolved with note and close time", resolved)
	}
	if _, err := f.ResolveException("s-1", "x-1", "again"); !errors.Is(err, impl.ErrExceptionClosed) {
		t.Fatalf("second resolve error = %v, want ErrExceptionClosed", err)
	}
}

func TestExceptionRejectedEarlyAndTerminal(t *testing.T) {
	f := newTraceLedger()
	f.SetNow(ledgerBaseTime)
	registerTraceShipment(t, f, "s-1", "WB-1001")
	if _, err := f.AddException("s-1", "x-1", "too early"); !errors.Is(err, impl.ErrExceptionState) {
		t.Fatalf("exception on created shipment error = %v, want ErrExceptionState", err)
	}

	mapTraceCode(t, f, "carrier-a", "DL", impl.NodeDelivered)
	applyTraceScan(t, f, "s-1", impl.ScanEvent{
		Carrier: "carrier-a", Code: "DL", Waybill: "WB-1001",
		NodeSeq: 5, OccurredAt: ledgerBaseTime.Add(time.Hour),
	})
	requireTraceState(t, f, "s-1", impl.NodeDelivered)
	if _, err := f.AddException("s-1", "x-2", "after delivery"); !errors.Is(err, impl.ErrTerminalState) {
		t.Fatalf("exception on delivered shipment error = %v, want ErrTerminalState", err)
	}
}

func TestHistoryCapKeepsFirstAndLast(t *testing.T) {
	f := impl.NewFulfillTraceLedger(impl.LedgerConfig{
		MaxHistoryPerShipment:    5,
		MaxMappingsPerCarrier:    16,
		MaxQuarantinePerShipment: 4,
	})
	f.SetNow(ledgerBaseTime)
	registerTraceShipment(t, f, "s-1", "WB-1001")
	mapTraceCode(t, f, "carrier-a", "IT", impl.NodeInTransit)

	for seq := 1; seq <= 10; seq++ {
		applyTraceScan(t, f, "s-1", impl.ScanEvent{
			Carrier: "carrier-a", Code: "IT", Waybill: "WB-1001",
			NodeSeq: seq, OccurredAt: ledgerBaseTime.Add(time.Duration(seq) * time.Minute),
		})
	}
	requireTraceState(t, f, "s-1", impl.NodeInTransit)
	history, err := f.ListHistory("s-1")
	if err != nil {
		t.Fatalf("ListHistory(s-1) failed: %v", err)
	}
	if len(history) != 5 {
		t.Fatalf("history length = %d, want cap 5", len(history))
	}
	if history[0].NodeSeq != 1 || history[len(history)-1].NodeSeq != 10 {
		t.Fatalf("history after compaction = %+v, want first seq 1 and last seq 10", history)
	}
}

func TestHistoryCapKeepsExceptions(t *testing.T) {
	f := impl.NewFulfillTraceLedger(impl.LedgerConfig{
		MaxHistoryPerShipment:    4,
		MaxMappingsPerCarrier:    16,
		MaxQuarantinePerShipment: 4,
	})
	f.SetNow(ledgerBaseTime)
	registerTraceShipment(t, f, "s-1", "WB-1001")
	mapTraceCode(t, f, "carrier-a", "IT", impl.NodeInTransit)
	for seq := 1; seq <= 6; seq++ {
		applyTraceScan(t, f, "s-1", impl.ScanEvent{
			Carrier: "carrier-a", Code: "IT", Waybill: "WB-1001",
			NodeSeq: seq, OccurredAt: ledgerBaseTime.Add(time.Duration(seq) * time.Minute),
		})
	}
	if _, err := f.AddException("s-1", "x-1", "held at hub"); err != nil {
		t.Fatalf("AddException(s-1) failed: %v", err)
	}
	history, err := f.ListHistory("s-1")
	if err != nil {
		t.Fatalf("ListHistory(s-1) failed: %v", err)
	}
	if len(history) > 4 {
		t.Fatalf("history length = %d, want at most 4", len(history))
	}
	if history[0].NodeSeq != 1 {
		t.Fatalf("first history record = %+v, want seq 1", history[0])
	}
	foundException := false
	for _, entry := range history {
		if entry.Kind == impl.HistoryKindException && entry.Ref == "x-1" {
			foundException = true
		}
	}
	if !foundException {
		t.Fatalf("exception record missing from history: %+v", history)
	}
}

func TestExportRestoreKeepsLedger(t *testing.T) {
	f := newTraceLedger()
	f.SetNow(ledgerBaseTime)
	registerTraceShipment(t, f, "s-1", "WB-1001")
	mapTraceCode(t, f, "carrier-a", "PU", impl.NodePickedUp)
	applyTraceScan(t, f, "s-1", impl.ScanEvent{
		Carrier: "carrier-a", Code: "PU", Waybill: "WB-1001",
		NodeSeq: 1, OccurredAt: ledgerBaseTime,
	})
	applyTraceScan(t, f, "s-1", impl.ScanEvent{
		Carrier: "carrier-b", Code: "QQ", Waybill: "WB-1001",
		NodeSeq: 2, OccurredAt: ledgerBaseTime.Add(time.Minute),
	})

	data, err := f.ExportLedger()
	if err != nil {
		t.Fatalf("ExportLedger failed: %v", err)
	}
	restored := newTraceLedger()
	if err := restored.RestoreLedger(data); err != nil {
		t.Fatalf("RestoreLedger failed: %v", err)
	}
	requireTraceState(t, restored, "s-1", impl.NodePickedUp)
	history, err := restored.ListHistory("s-1")
	if err != nil {
		t.Fatalf("restored ListHistory failed: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("restored history length = %d, want 1", len(history))
	}
	if got := len(restored.PendingScans("s-1")); got != 1 {
		t.Fatalf("restored pending scans = %d, want 1", got)
	}
	mapTraceCode(t, restored, "carrier-b", "QQ", impl.NodeInTransit)
	applied, err := restored.ReapplyQuarantined("s-1")
	if err != nil {
		t.Fatalf("restored ReapplyQuarantined failed: %v", err)
	}
	if applied != 1 {
		t.Fatalf("restored reapply count = %d, want 1", applied)
	}
	requireTraceState(t, restored, "s-1", impl.NodeInTransit)

	if err := restored.RestoreLedger([]byte(`{"shipments":[{"id":"s-1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	requireTraceState(t, restored, "s-1", impl.NodeInTransit)
}

func TestInvalidScanAndReferences(t *testing.T) {
	f := newTraceLedger()
	f.SetNow(ledgerBaseTime)

	if _, err := f.ApplyScan("ghost", impl.ScanEvent{Carrier: "carrier-a", Code: "PU", NodeSeq: 1, OccurredAt: ledgerBaseTime}); !errors.Is(err, impl.ErrShipmentNotFound) {
		t.Fatalf("scan on unknown shipment error = %v, want ErrShipmentNotFound", err)
	}
	registerTraceShipment(t, f, "s-1", "WB-1001")
	if _, err := f.ApplyScan("s-1", impl.ScanEvent{Carrier: "carrier-a", Code: "PU", NodeSeq: 0, OccurredAt: ledgerBaseTime}); !errors.Is(err, impl.ErrInvalidNodeSeq) {
		t.Fatalf("zero node sequence error = %v, want ErrInvalidNodeSeq", err)
	}
	if _, err := f.ApplyScan("s-1", impl.ScanEvent{Carrier: "carrier-a", Code: "PU", NodeSeq: 1}); !errors.Is(err, impl.ErrInvalidScanTime) {
		t.Fatalf("zero scan time error = %v, want ErrInvalidScanTime", err)
	}
	if _, err := f.ListHistory("ghost"); !errors.Is(err, impl.ErrShipmentNotFound) {
		t.Fatalf("history of unknown shipment error = %v, want ErrShipmentNotFound", err)
	}
	if _, err := f.TransferWaybill("s-1", "  "); !errors.Is(err, impl.ErrInvalidWaybill) {
		t.Fatalf("blank new waybill error = %v, want ErrInvalidWaybill", err)
	}
	if _, err := f.TransferWaybill("ghost", "WB-2002"); !errors.Is(err, impl.ErrShipmentNotFound) {
		t.Fatalf("transfer on unknown shipment error = %v, want ErrShipmentNotFound", err)
	}
}
