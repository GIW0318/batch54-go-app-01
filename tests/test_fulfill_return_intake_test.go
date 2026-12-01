package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-fulfill-05"
)

var intakeBaseTime = time.Date(2026, 7, 20, 10, 15, 0, 0, time.UTC)

func newIntake() *impl.FulfillReturnIntake {
	return impl.NewFulfillReturnIntake(impl.IntakeConfig{
		MaxCases:         5,
		MaxLinesPerCase:  4,
		MaxAuthorizedQty: 100,
	})
}

func authorizeCase(t *testing.T, f *impl.FulfillReturnIntake, caseID string, lines ...impl.AuthorizedLine) impl.ReturnCase {
	t.Helper()
	spec := impl.ReturnAuthorization{CaseID: caseID, OrderID: "order-" + caseID, Lines: lines}
	got, err := f.AuthorizeReturn(spec)
	if err != nil {
		t.Fatalf("AuthorizeReturn(%q) failed: %v", caseID, err)
	}
	return got
}

func startTransit(t *testing.T, f *impl.FulfillReturnIntake, caseID string) impl.ReturnCase {
	t.Helper()
	got, err := f.StartTransit(caseID)
	if err != nil {
		t.Fatalf("StartTransit(%q) failed: %v", caseID, err)
	}
	return got
}

func receiveParcel(t *testing.T, f *impl.FulfillReturnIntake, parcelID string, lines ...impl.ParcelLine) impl.ParcelReceipt {
	t.Helper()
	got, err := f.ReceiveParcel(parcelID, lines)
	if err != nil {
		t.Fatalf("ReceiveParcel(%q) failed: %v", parcelID, err)
	}
	return got
}

func caseLine(t *testing.T, f *impl.FulfillReturnIntake, caseID, lineID string) impl.AuthorizedLine {
	t.Helper()
	state, ok := f.CaseState(caseID)
	if !ok {
		t.Fatalf("CaseState(%q) not found", caseID)
	}
	for _, line := range state.Lines {
		if line.LineID == lineID {
			return line
		}
	}
	t.Fatalf("line %q not found in case %q", lineID, caseID)
	return impl.AuthorizedLine{}
}

func TestAuthorizeReturnCreatesCase(t *testing.T) {
	f := newIntake()
	f.SetNow(intakeBaseTime)
	got := authorizeCase(t, f, "RMA-1",
		impl.AuthorizedLine{LineID: "l-1", SKU: "SKU-A", AuthorizedQty: 5},
		impl.AuthorizedLine{LineID: "l-2", SKU: "SKU-B", AuthorizedQty: 3},
	)
	if got.State != impl.CaseStateAuthorized {
		t.Fatalf("new case state = %q, want authorized", got.State)
	}
	if len(got.Lines) != 2 || got.Lines[0].ReceivedQty != 0 || got.Lines[1].AuthorizedQty != 3 {
		t.Fatalf("new case lines = %+v", got.Lines)
	}
	if !got.CreatedAt.Equal(intakeBaseTime) {
		t.Fatalf("created at = %v", got.CreatedAt)
	}

	if _, err := f.AuthorizeReturn(impl.ReturnAuthorization{CaseID: "RMA-1", OrderID: "o", Lines: []impl.AuthorizedLine{{LineID: "l-9", AuthorizedQty: 1}}}); !errors.Is(err, impl.ErrCaseExists) {
		t.Fatalf("duplicate case error = %v, want ErrCaseExists", err)
	}
	if _, err := f.AuthorizeReturn(impl.ReturnAuthorization{CaseID: "  ", Lines: []impl.AuthorizedLine{{LineID: "l-1", AuthorizedQty: 1}}}); !errors.Is(err, impl.ErrInvalidCase) {
		t.Fatalf("blank case error = %v, want ErrInvalidCase", err)
	}
	if _, err := f.AuthorizeReturn(impl.ReturnAuthorization{CaseID: "RMA-2", Lines: []impl.AuthorizedLine{
		{LineID: "l-1", AuthorizedQty: 1},
		{LineID: "l-1", AuthorizedQty: 2},
	}}); !errors.Is(err, impl.ErrDuplicateLine) {
		t.Fatalf("duplicate line error = %v, want ErrDuplicateLine", err)
	}
	if _, err := f.AuthorizeReturn(impl.ReturnAuthorization{CaseID: "RMA-3", Lines: []impl.AuthorizedLine{{LineID: "l-1", AuthorizedQty: 0}}}); !errors.Is(err, impl.ErrInvalidQuantity) {
		t.Fatalf("zero authorized qty error = %v, want ErrInvalidQuantity", err)
	}
}

func TestStartTransitGatesReceiving(t *testing.T) {
	f := newIntake()
	f.SetNow(intakeBaseTime)
	authorizeCase(t, f, "RMA-1", impl.AuthorizedLine{LineID: "l-1", SKU: "SKU-A", AuthorizedQty: 5})

	line := impl.ParcelLine{CaseID: "RMA-1", LineID: "l-1", Quantity: 1}
	if _, err := f.ReceiveParcel("P-1", []impl.ParcelLine{line}); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("receive before transit error = %v, want ErrStateConflict", err)
	}
	startTransit(t, f, "RMA-1")
	if _, err := f.StartTransit("RMA-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second transit error = %v, want ErrStateConflict", err)
	}
	if _, err := f.StartTransit("RMA-404"); !errors.Is(err, impl.ErrCaseNotFound) {
		t.Fatalf("unknown transit error = %v, want ErrCaseNotFound", err)
	}
	receiveParcel(t, f, "P-1", line)
	state, _ := f.CaseState("RMA-1")
	if state.State != impl.CaseStateArrived {
		t.Fatalf("case state after receipt = %q, want arrived", state.State)
	}
}

func TestReceiveWithinAuthorizationRestocks(t *testing.T) {
	f := newIntake()
	f.SetNow(intakeBaseTime)
	authorizeCase(t, f, "RMA-1", impl.AuthorizedLine{LineID: "l-1", SKU: "SKU-A", AuthorizedQty: 5})
	startTransit(t, f, "RMA-1")

	receipt := receiveParcel(t, f, "P-1", impl.ParcelLine{CaseID: "RMA-1", LineID: "l-1", SKU: "SKU-A", Quantity: 5})
	if receipt.Duplicate {
		t.Fatal("first receipt marked duplicate")
	}
	if len(receipt.Lines) != 1 || receipt.Lines[0].Accepted != 5 || receipt.Lines[0].Excess != 0 {
		t.Fatalf("receipt lines = %+v", receipt.Lines)
	}
	balance := f.GetBalance()
	if balance.AvailableQty != 5 || balance.QuarantineQty != 0 || balance.ReceivedQty != 5 {
		t.Fatalf("balance after receipt = %+v", balance)
	}
	if got := caseLine(t, f, "RMA-1", "l-1"); got.ReceivedQty != 5 {
		t.Fatalf("line received qty = %d, want 5", got.ReceivedQty)
	}
}

func TestReceiveOverageQuarantined(t *testing.T) {
	f := newIntake()
	f.SetNow(intakeBaseTime)
	authorizeCase(t, f, "RMA-1", impl.AuthorizedLine{LineID: "l-1", SKU: "SKU-A", AuthorizedQty: 5})
	startTransit(t, f, "RMA-1")

	receipt := receiveParcel(t, f, "P-1", impl.ParcelLine{CaseID: "RMA-1", LineID: "l-1", Quantity: 8})
	if len(receipt.Lines) != 1 || receipt.Lines[0].Accepted != 5 || receipt.Lines[0].Excess != 3 {
		t.Fatalf("overage receipt = %+v", receipt.Lines)
	}
	if !receipt.Lines[0].Quarantined || receipt.Lines[0].Reason == "" {
		t.Fatalf("overage line quarantine = %+v", receipt.Lines[0])
	}
	balance := f.GetBalance()
	if balance.AvailableQty != 5 || balance.QuarantineQty != 3 || balance.OverReceivedQty != 3 {
		t.Fatalf("balance after overage = %+v", balance)
	}
	if got := caseLine(t, f, "RMA-1", "l-1"); got.ReceivedQty != 5 {
		t.Fatalf("line received qty = %d, want capped 5", got.ReceivedQty)
	}

	second := receiveParcel(t, f, "P-2", impl.ParcelLine{CaseID: "RMA-1", LineID: "l-1", Quantity: 2})
	if second.Lines[0].Accepted != 0 || second.Lines[0].Excess != 2 {
		t.Fatalf("second overage receipt = %+v", second.Lines)
	}
	balance = f.GetBalance()
	if balance.AvailableQty != 5 || balance.QuarantineQty != 5 || balance.OverReceivedQty != 5 {
		t.Fatalf("balance after second overage = %+v", balance)
	}
}

func TestReceiveUnauthorizedQuantitiesQuarantined(t *testing.T) {
	f := newIntake()
	f.SetNow(intakeBaseTime)
	authorizeCase(t, f, "RMA-1", impl.AuthorizedLine{LineID: "l-1", SKU: "SKU-A", AuthorizedQty: 5})
	startTransit(t, f, "RMA-1")

	receipt := receiveParcel(t, f, "P-1",
		impl.ParcelLine{CaseID: "RMA-1", LineID: "l-404", SKU: "SKU-X", Quantity: 4},
		impl.ParcelLine{CaseID: "RMA-404", LineID: "l-1", SKU: "SKU-Y", Quantity: 3},
	)
	if len(receipt.Lines) != 2 {
		t.Fatalf("receipt line count = %d, want 2", len(receipt.Lines))
	}
	for _, line := range receipt.Lines {
		if line.Accepted != 0 || line.Excess != line.Quantity || !line.Quarantined {
			t.Fatalf("unauthorized line result = %+v", line)
		}
	}
	balance := f.GetBalance()
	if balance.AvailableQty != 0 || balance.QuarantineQty != 7 || balance.UnauthorizedQty != 7 {
		t.Fatalf("balance after unauthorized receipt = %+v", balance)
	}
	if got := caseLine(t, f, "RMA-1", "l-1"); got.ReceivedQty != 0 {
		t.Fatalf("authorized line changed by unauthorized parcel: %+v", got)
	}
}

func TestReceiveParcelIdempotent(t *testing.T) {
	f := newIntake()
	f.SetNow(intakeBaseTime)
	authorizeCase(t, f, "RMA-1", impl.AuthorizedLine{LineID: "l-1", SKU: "SKU-A", AuthorizedQty: 5})
	startTransit(t, f, "RMA-1")
	lines := []impl.ParcelLine{{CaseID: "RMA-1", LineID: "l-1", Quantity: 5}}
	first := receiveParcel(t, f, "P-1", lines...)
	if first.Duplicate {
		t.Fatal("first receipt marked duplicate")
	}

	again := receiveParcel(t, f, "P-1", lines...)
	if !again.Duplicate {
		t.Fatal("second receipt not marked duplicate")
	}
	if len(again.Lines) != 1 || again.Lines[0].Accepted != 5 {
		t.Fatalf("duplicate receipt lines = %+v", again.Lines)
	}
	balance := f.GetBalance()
	if balance.AvailableQty != 5 || balance.ReceivedQty != 5 {
		t.Fatalf("balance after duplicate receipt = %+v", balance)
	}
	if _, err := f.ReceiveParcel("P-1", []impl.ParcelLine{{CaseID: "RMA-1", LineID: "l-1", Quantity: 1}}); !errors.Is(err, impl.ErrParcelConflict) {
		t.Fatalf("conflicting parcel error = %v, want ErrParcelConflict", err)
	}
	if _, err := f.ReceiveParcel("  ", lines); !errors.Is(err, impl.ErrInvalidParcel) {
		t.Fatalf("blank parcel error = %v, want ErrInvalidParcel", err)
	}
	if _, err := f.ReceiveParcel("P-2", []impl.ParcelLine{{CaseID: "RMA-1", LineID: "l-1", Quantity: 0}}); !errors.Is(err, impl.ErrInvalidQuantity) {
		t.Fatalf("zero quantity error = %v, want ErrInvalidQuantity", err)
	}
}

func TestSplitMixedParcelGroupsByCase(t *testing.T) {
	f := newIntake()
	f.SetNow(intakeBaseTime)
	authorizeCase(t, f, "RMA-1",
		impl.AuthorizedLine{LineID: "l-1", SKU: "SKU-A", AuthorizedQty: 5},
		impl.AuthorizedLine{LineID: "l-2", SKU: "SKU-B", AuthorizedQty: 5},
	)
	authorizeCase(t, f, "RMA-2", impl.AuthorizedLine{LineID: "l-3", SKU: "SKU-C", AuthorizedQty: 5})

	lines := []impl.ParcelLine{
		{CaseID: "RMA-1", LineID: "l-1", Quantity: 1, Batch: "B1"},
		{CaseID: "RMA-2", LineID: "l-3", Quantity: 2, Batch: "B2"},
		{CaseID: "RMA-1", LineID: "l-2", Quantity: 1, Batch: "B1"},
		{CaseID: "RMA-404", LineID: "l-9", Quantity: 1, Batch: "B3"},
	}
	groups, err := f.SplitMixedParcel("P-9", lines)
	if err != nil {
		t.Fatalf("SplitMixedParcel failed: %v", err)
	}
	if len(groups) != 3 {
		t.Fatalf("group count = %d, want 3", len(groups))
	}
	if groups[0].CaseID != "RMA-1" || len(groups[0].Lines) != 2 || !groups[0].Authorized {
		t.Fatalf("first group = %+v", groups[0])
	}
	if groups[1].CaseID != "RMA-2" || !groups[1].Authorized {
		t.Fatalf("second group = %+v", groups[1])
	}
	if groups[2].CaseID != "RMA-404" || groups[2].Authorized {
		t.Fatalf("third group = %+v", groups[2])
	}
	if _, err := f.SplitMixedParcel("  ", lines); !errors.Is(err, impl.ErrInvalidParcel) {
		t.Fatalf("blank split parcel error = %v, want ErrInvalidParcel", err)
	}
	if _, err := f.SplitMixedParcel("P-9", nil); !errors.Is(err, impl.ErrInvalidLine) {
		t.Fatalf("empty split lines error = %v, want ErrInvalidLine", err)
	}
}

func TestInspectLineStateAndResults(t *testing.T) {
	f := newIntake()
	f.SetNow(intakeBaseTime)
	authorizeCase(t, f, "RMA-1",
		impl.AuthorizedLine{LineID: "l-1", SKU: "SKU-A", AuthorizedQty: 5},
		impl.AuthorizedLine{LineID: "l-2", SKU: "SKU-B", AuthorizedQty: 5},
	)
	startTransit(t, f, "RMA-1")
	receiveParcel(t, f, "P-1", impl.ParcelLine{CaseID: "RMA-1", LineID: "l-2", Quantity: 1})

	if _, err := f.InspectLine("RMA-1", "l-1", impl.InspectionPass); !errors.Is(err, impl.ErrNotReceived) {
		t.Fatalf("inspect unreceived line error = %v, want ErrNotReceived", err)
	}
	if _, err := f.InspectLine("RMA-1", "l-2", "maybe"); !errors.Is(err, impl.ErrInvalidInspection) {
		t.Fatalf("invalid inspection error = %v, want ErrInvalidInspection", err)
	}
	got, err := f.InspectLine("RMA-1", "l-2", impl.InspectionPass)
	if err != nil {
		t.Fatalf("InspectLine failed: %v", err)
	}
	if got.InspectResult != impl.InspectionPass {
		t.Fatalf("inspection result = %q", got.InspectResult)
	}
	if _, err := f.InspectLine("RMA-1", "l-2", impl.InspectionFail); !errors.Is(err, impl.ErrAlreadyInspected) {
		t.Fatalf("repeat inspection error = %v, want ErrAlreadyInspected", err)
	}
	state, _ := f.CaseState("RMA-1")
	if state.State != impl.CaseStateInspecting {
		t.Fatalf("case state = %q, want inspecting", state.State)
	}
}

func TestInspectFailMovesToQuarantine(t *testing.T) {
	f := newIntake()
	f.SetNow(intakeBaseTime)
	authorizeCase(t, f, "RMA-1", impl.AuthorizedLine{LineID: "l-1", SKU: "SKU-A", AuthorizedQty: 5})
	startTransit(t, f, "RMA-1")
	receiveParcel(t, f, "P-1", impl.ParcelLine{CaseID: "RMA-1", LineID: "l-1", Quantity: 5})
	if balance := f.GetBalance(); balance.AvailableQty != 5 {
		t.Fatalf("balance before inspection = %+v", balance)
	}

	got, err := f.InspectLine("RMA-1", "l-1", impl.InspectionFail)
	if err != nil {
		t.Fatalf("InspectLine(fail) failed: %v", err)
	}
	if got.InspectResult != impl.InspectionFail {
		t.Fatalf("inspection result = %q, want fail", got.InspectResult)
	}
	balance := f.GetBalance()
	if balance.AvailableQty != 0 || balance.QuarantineQty != 5 || balance.ReceivedQty != 5 {
		t.Fatalf("balance after failed inspection = %+v", balance)
	}
}

func TestDisposeAccounting(t *testing.T) {
	f := newIntake()
	f.SetNow(intakeBaseTime)
	authorizeCase(t, f, "RMA-1",
		impl.AuthorizedLine{LineID: "l-1", SKU: "SKU-A", AuthorizedQty: 5},
		impl.AuthorizedLine{LineID: "l-2", SKU: "SKU-B", AuthorizedQty: 5},
		impl.AuthorizedLine{LineID: "l-3", SKU: "SKU-C", AuthorizedQty: 5},
	)
	startTransit(t, f, "RMA-1")
	receiveParcel(t, f, "P-1",
		impl.ParcelLine{CaseID: "RMA-1", LineID: "l-1", Quantity: 5},
		impl.ParcelLine{CaseID: "RMA-1", LineID: "l-2", Quantity: 5},
		impl.ParcelLine{CaseID: "RMA-1", LineID: "l-3", Quantity: 5},
	)
	for _, lineID := range []string{"l-1", "l-2", "l-3"} {
		if _, err := f.InspectLine("RMA-1", lineID, impl.InspectionPass); err != nil {
			t.Fatalf("InspectLine(%q) failed: %v", lineID, err)
		}
	}
	if balance := f.GetBalance(); balance.AvailableQty != 15 {
		t.Fatalf("balance before disposal = %+v", balance)
	}

	restocked, err := f.DisposeLine("RMA-1", "l-1", impl.DispositionRestock)
	if err != nil {
		t.Fatalf("DisposeLine(restock) failed: %v", err)
	}
	if restocked.Disposition != impl.DispositionRestock || !restocked.Disposed {
		t.Fatalf("restocked line = %+v", restocked)
	}
	if _, err := f.DisposeLine("RMA-1", "l-2", impl.DispositionIsolate); err != nil {
		t.Fatalf("DisposeLine(isolate) failed: %v", err)
	}
	if _, err := f.DisposeLine("RMA-1", "l-3", impl.DispositionScrap); err != nil {
		t.Fatalf("DisposeLine(scrap) failed: %v", err)
	}
	balance := f.GetBalance()
	if balance.AvailableQty != 5 || balance.QuarantineQty != 5 || balance.ScrappedQty != 5 {
		t.Fatalf("balance after disposal = %+v, want 5/5/5", balance)
	}
}

func TestDisposeValidation(t *testing.T) {
	f := newIntake()
	f.SetNow(intakeBaseTime)
	authorizeCase(t, f, "RMA-1", impl.AuthorizedLine{LineID: "l-1", SKU: "SKU-A", AuthorizedQty: 5})
	authorizeCase(t, f, "RMA-2", impl.AuthorizedLine{LineID: "l-2", SKU: "SKU-B", AuthorizedQty: 5})
	startTransit(t, f, "RMA-1")
	startTransit(t, f, "RMA-2")
	receiveParcel(t, f, "P-1",
		impl.ParcelLine{CaseID: "RMA-1", LineID: "l-1", Quantity: 5},
		impl.ParcelLine{CaseID: "RMA-2", LineID: "l-2", Quantity: 5},
	)

	if _, err := f.DisposeLine("RMA-1", "l-1", impl.DispositionRestock); !errors.Is(err, impl.ErrNotInspected) {
		t.Fatalf("dispose before inspection error = %v, want ErrNotInspected", err)
	}
	if _, err := f.InspectLine("RMA-1", "l-1", impl.InspectionPass); err != nil {
		t.Fatalf("InspectLine(pass) failed: %v", err)
	}
	if _, err := f.DisposeLine("RMA-1", "l-1", "return"); !errors.Is(err, impl.ErrInvalidDisposition) {
		t.Fatalf("invalid disposition error = %v, want ErrInvalidDisposition", err)
	}
	if _, err := f.DisposeLine("RMA-1", "l-1", impl.DispositionRestock); err != nil {
		t.Fatalf("DisposeLine(restock) failed: %v", err)
	}
	if _, err := f.DisposeLine("RMA-1", "l-1", impl.DispositionRestock); !errors.Is(err, impl.ErrAlreadyDisposed) {
		t.Fatalf("repeat disposal error = %v, want ErrAlreadyDisposed", err)
	}

	if _, err := f.InspectLine("RMA-2", "l-2", impl.InspectionFail); err != nil {
		t.Fatalf("InspectLine(fail) failed: %v", err)
	}
	if _, err := f.DisposeLine("RMA-2", "l-2", impl.DispositionRestock); !errors.Is(err, impl.ErrNotRestockable) {
		t.Fatalf("restock failed line error = %v, want ErrNotRestockable", err)
	}
	if _, err := f.DisposeLine("RMA-2", "l-2", impl.DispositionIsolate); err != nil {
		t.Fatalf("isolate failed line failed: %v", err)
	}
}

func TestCloseCaseRequiresAllDisposed(t *testing.T) {
	f := newIntake()
	f.SetNow(intakeBaseTime)
	authorizeCase(t, f, "RMA-1",
		impl.AuthorizedLine{LineID: "l-1", SKU: "SKU-A", AuthorizedQty: 5},
		impl.AuthorizedLine{LineID: "l-2", SKU: "SKU-B", AuthorizedQty: 5},
	)
	startTransit(t, f, "RMA-1")
	receiveParcel(t, f, "P-1",
		impl.ParcelLine{CaseID: "RMA-1", LineID: "l-1", Quantity: 5},
		impl.ParcelLine{CaseID: "RMA-1", LineID: "l-2", Quantity: 5},
	)
	if _, err := f.InspectLine("RMA-1", "l-1", impl.InspectionPass); err != nil {
		t.Fatalf("InspectLine(l-1) failed: %v", err)
	}
	if _, err := f.DisposeLine("RMA-1", "l-1", impl.DispositionRestock); err != nil {
		t.Fatalf("DisposeLine(l-1) failed: %v", err)
	}
	if _, err := f.CloseCase("RMA-1"); !errors.Is(err, impl.ErrOpenLines) {
		t.Fatalf("close with open line error = %v, want ErrOpenLines", err)
	}
	state, _ := f.CaseState("RMA-1")
	if state.State != impl.CaseStateInspecting {
		t.Fatalf("case state after rejected close = %q, want inspecting", state.State)
	}

	if _, err := f.InspectLine("RMA-1", "l-2", impl.InspectionPass); err != nil {
		t.Fatalf("InspectLine(l-2) failed: %v", err)
	}
	if _, err := f.DisposeLine("RMA-1", "l-2", impl.DispositionScrap); err != nil {
		t.Fatalf("DisposeLine(l-2) failed: %v", err)
	}
	state, _ = f.CaseState("RMA-1")
	if state.State != impl.CaseStateDisposed {
		t.Fatalf("case state after all lines disposed = %q, want disposed", state.State)
	}
	closed, err := f.CloseCase("RMA-1")
	if err != nil {
		t.Fatalf("CloseCase failed: %v", err)
	}
	if closed.State != impl.CaseStateClosed {
		t.Fatalf("closed case state = %q", closed.State)
	}
	if _, err := f.ReceiveParcel("P-2", []impl.ParcelLine{{CaseID: "RMA-1", LineID: "l-1", Quantity: 1}}); !errors.Is(err, impl.ErrCaseClosed) {
		t.Fatalf("receive after close error = %v, want ErrCaseClosed", err)
	}
}

func TestAdjustAuthorizationMovesExcess(t *testing.T) {
	f := newIntake()
	f.SetNow(intakeBaseTime)
	authorizeCase(t, f, "RMA-1", impl.AuthorizedLine{LineID: "l-1", SKU: "SKU-A", AuthorizedQty: 10})
	startTransit(t, f, "RMA-1")

	adjusted, err := f.AdjustAuthorization("RMA-1", "l-1", 4)
	if err != nil {
		t.Fatalf("AdjustAuthorization failed: %v", err)
	}
	if adjusted.AuthorizedQty != 4 || adjusted.ReceivedQty != 0 {
		t.Fatalf("adjusted line before receipt = %+v", adjusted)
	}
	receipt := receiveParcel(t, f, "P-1", impl.ParcelLine{CaseID: "RMA-1", LineID: "l-1", Quantity: 6})
	if receipt.Lines[0].Accepted != 4 || receipt.Lines[0].Excess != 2 {
		t.Fatalf("receipt after downward adjust = %+v", receipt.Lines)
	}

	second := newIntake()
	second.SetNow(intakeBaseTime)
	authorizeCase(t, second, "RMA-2", impl.AuthorizedLine{LineID: "l-2", SKU: "SKU-B", AuthorizedQty: 6})
	startTransit(t, second, "RMA-2")
	receiveParcel(t, second, "P-2", impl.ParcelLine{CaseID: "RMA-2", LineID: "l-2", Quantity: 6})
	if balance := second.GetBalance(); balance.AvailableQty != 6 {
		t.Fatalf("balance before adjust = %+v", balance)
	}
	adjusted, err = second.AdjustAuthorization("RMA-2", "l-2", 3)
	if err != nil {
		t.Fatalf("second AdjustAuthorization failed: %v", err)
	}
	if adjusted.AuthorizedQty != 3 || adjusted.ReceivedQty != 3 || adjusted.ExceptionQty != 3 {
		t.Fatalf("adjusted line after receipt = %+v", adjusted)
	}
	balance := second.GetBalance()
	if balance.AvailableQty != 3 || balance.QuarantineQty != 3 || balance.OverReceivedQty != 3 {
		t.Fatalf("balance after adjust = %+v", balance)
	}
}

func TestSnapshotRestoreKeepsReceipts(t *testing.T) {
	f := newIntake()
	f.SetNow(intakeBaseTime)
	authorizeCase(t, f, "RMA-1", impl.AuthorizedLine{LineID: "l-1", SKU: "SKU-A", AuthorizedQty: 5})
	startTransit(t, f, "RMA-1")
	lines := []impl.ParcelLine{{CaseID: "RMA-1", LineID: "l-1", Quantity: 3}}
	receiveParcel(t, f, "P-1", lines...)

	data, err := f.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newIntake()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	balance := restored.GetBalance()
	if balance.AvailableQty != 3 || balance.ReceivedQty != 3 {
		t.Fatalf("restored balance = %+v", balance)
	}
	state, ok := restored.CaseState("RMA-1")
	if !ok || state.State != impl.CaseStateArrived {
		t.Fatalf("restored case = %+v, ok=%v", state, ok)
	}
	again := receiveParcel(t, restored, "P-1", lines...)
	if !again.Duplicate {
		t.Fatal("restored duplicate receipt not detected")
	}
	if got := restored.GetBalance(); got.AvailableQty != 3 {
		t.Fatalf("restored balance after duplicate = %+v", got)
	}
	if _, err := restored.InspectLine("RMA-1", "l-1", impl.InspectionPass); err != nil {
		t.Fatalf("restored inspect failed: %v", err)
	}
	if _, err := restored.DisposeLine("RMA-1", "l-1", impl.DispositionRestock); err != nil {
		t.Fatalf("restored dispose failed: %v", err)
	}
	closed, err := restored.CloseCase("RMA-1")
	if err != nil || closed.State != impl.CaseStateClosed {
		t.Fatalf("restored close = %+v, err=%v", closed, err)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	f := newIntake()
	f.SetNow(intakeBaseTime)
	authorizeCase(t, f, "RMA-1", impl.AuthorizedLine{LineID: "l-1", SKU: "SKU-A", AuthorizedQty: 5})
	startTransit(t, f, "RMA-1")
	lines := []impl.ParcelLine{{CaseID: "RMA-1", LineID: "l-1", Quantity: 2}}
	receiveParcel(t, f, "P-1", lines...)

	if err := f.Restore([]byte(`{"cases":[{"case_id":"RMA-1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	state, ok := f.CaseState("RMA-1")
	if !ok || state.State != impl.CaseStateArrived {
		t.Fatalf("case lost after malformed restore: %+v", state)
	}
	if balance := f.GetBalance(); balance.AvailableQty != 2 {
		t.Fatalf("balance after malformed restore = %+v", balance)
	}
	if again := receiveParcel(t, f, "P-1", lines...); !again.Duplicate {
		t.Fatal("parcel index lost after malformed restore")
	}
}
