package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-commerce-10"
)

var commerceBaseTime = time.Date(2026, 7, 1, 8, 0, 0, 0, time.UTC)

func newCommerceLedger() *impl.CommercePreorderDeposit {
	return impl.NewCommercePreorderDeposit(impl.PreorderConfig{
		MaxPerUser:        2,
		MaxBalanceRetries: 2,
		BalanceWindow:     24 * time.Hour,
	})
}

func mustCreatePreorder(t *testing.T, ledger *impl.CommercePreorderDeposit, id, user string) impl.Preorder {
	t.Helper()
	preorder, err := ledger.CreatePreorder(impl.PreorderSpec{
		ID:            id,
		UserID:        user,
		ProductID:     "sku-" + id,
		DepositAmount: 1000,
		BalanceAmount: 2000,
	})
	if err != nil {
		t.Fatalf("CreatePreorder(%q) failed: %v", id, err)
	}
	return preorder
}

func mustPayDeposit(t *testing.T, ledger *impl.CommercePreorderDeposit, id string) impl.Preorder {
	t.Helper()
	preorder, err := ledger.PayDeposit(id, 1000)
	if err != nil {
		t.Fatalf("PayDeposit(%q) failed: %v", id, err)
	}
	return preorder
}

func mustPayBalance(t *testing.T, ledger *impl.CommercePreorderDeposit, id string) impl.BalanceSettlement {
	t.Helper()
	settlement, err := ledger.PayBalance(id, 2000)
	if err != nil {
		t.Fatalf("PayBalance(%q) failed: %v", id, err)
	}
	return settlement
}

func TestCreatePreorderInitialState(t *testing.T) {
	ledger := newCommerceLedger()
	ledger.SetNow(commerceBaseTime)

	preorder := mustCreatePreorder(t, ledger, "p-1", "user-1")
	if preorder.State != impl.PreorderStateAwaitingDeposit {
		t.Fatalf("new preorder state = %q, want %q", preorder.State, impl.PreorderStateAwaitingDeposit)
	}
	if preorder.DepositAmount != 1000 || preorder.BalanceAmount != 2000 {
		t.Fatalf("amounts = %d/%d, want 1000/2000", preorder.DepositAmount, preorder.BalanceAmount)
	}
	if preorder.Disposition != impl.DispositionNone {
		t.Fatalf("disposition = %q, want %q", preorder.Disposition, impl.DispositionNone)
	}
	if !preorder.DepositPaidAt.IsZero() || !preorder.ExpiresAt.IsZero() {
		t.Fatalf("preorder unexpectedly has deposit times: %+v", preorder)
	}
	if _, err := ledger.CreatePreorder(impl.PreorderSpec{ID: "", UserID: "user-1", ProductID: "x", DepositAmount: 1, BalanceAmount: 1}); !errors.Is(err, impl.ErrInvalidPreorder) {
		t.Fatalf("blank id error = %v, want ErrInvalidPreorder", err)
	}
	if _, err := ledger.CreatePreorder(impl.PreorderSpec{ID: "p-x", UserID: "user-1", ProductID: "x", DepositAmount: 0, BalanceAmount: 1}); !errors.Is(err, impl.ErrInvalidPreorder) {
		t.Fatalf("zero deposit error = %v, want ErrInvalidPreorder", err)
	}
	if _, err := ledger.CreatePreorder(impl.PreorderSpec{ID: "p-1", UserID: "user-1", ProductID: "x", DepositAmount: 1, BalanceAmount: 1}); !errors.Is(err, impl.ErrPreorderExists) {
		t.Fatalf("duplicate preorder error = %v, want ErrPreorderExists", err)
	}
	mustCreatePreorder(t, ledger, "p-2", "user-1")
	if _, err := ledger.CreatePreorder(impl.PreorderSpec{ID: "p-3", UserID: "user-1", ProductID: "x", DepositAmount: 1, BalanceAmount: 1}); !errors.Is(err, impl.ErrUserPreorderLimit) {
		t.Fatalf("user limit error = %v, want ErrUserPreorderLimit", err)
	}
	mustCreatePreorder(t, ledger, "p-4", "user-2")
}

func TestPayDepositOpensBalanceWindow(t *testing.T) {
	ledger := newCommerceLedger()
	ledger.SetNow(commerceBaseTime)
	mustCreatePreorder(t, ledger, "p-1", "user-1")

	if _, err := ledger.PayDeposit("p-1", 999); !errors.Is(err, impl.ErrAmountMismatch) {
		t.Fatalf("wrong deposit error = %v, want ErrAmountMismatch", err)
	}
	state, _ := ledger.PreorderState("p-1")
	if state.State != impl.PreorderStateAwaitingDeposit {
		t.Fatalf("state after wrong deposit = %q, want awaiting", state.State)
	}

	paid := mustPayDeposit(t, ledger, "p-1")
	if paid.State != impl.PreorderStateBalanceDue {
		t.Fatalf("state after deposit = %q, want %q", paid.State, impl.PreorderStateBalanceDue)
	}
	if !paid.DepositPaidAt.Equal(commerceBaseTime) {
		t.Fatalf("deposit paid time = %v, want %v", paid.DepositPaidAt, commerceBaseTime)
	}
	if !paid.ExpiresAt.Equal(commerceBaseTime.Add(24 * time.Hour)) {
		t.Fatalf("balance expiry = %v, want %v", paid.ExpiresAt, commerceBaseTime.Add(24*time.Hour))
	}
	if _, err := ledger.PayDeposit("p-1", 1000); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("repeat deposit error = %v, want ErrStateConflict", err)
	}
	if _, err := ledger.PayDeposit("missing", 1000); !errors.Is(err, impl.ErrPreorderNotFound) {
		t.Fatalf("unknown preorder error = %v, want ErrPreorderNotFound", err)
	}
}

func TestBalanceDueQueryStates(t *testing.T) {
	ledger := newCommerceLedger()
	ledger.SetNow(commerceBaseTime)
	mustCreatePreorder(t, ledger, "p-1", "user-1")

	if _, err := ledger.BalanceDue("p-1"); !errors.Is(err, impl.ErrBalanceNotDue) {
		t.Fatalf("balance on awaiting error = %v, want ErrBalanceNotDue", err)
	}
	mustPayDeposit(t, ledger, "p-1")
	amount, err := ledger.BalanceDue("p-1")
	if err != nil {
		t.Fatalf("BalanceDue failed: %v", err)
	}
	if amount != 2000 {
		t.Fatalf("balance due = %d, want 2000", amount)
	}
	mustPayBalance(t, ledger, "p-1")
	if _, err := ledger.BalanceDue("p-1"); !errors.Is(err, impl.ErrBalanceNotDue) {
		t.Fatalf("balance after payment error = %v, want ErrBalanceNotDue", err)
	}
	if _, err := ledger.BalanceDue("missing"); !errors.Is(err, impl.ErrPreorderNotFound) {
		t.Fatalf("unknown balance error = %v, want ErrPreorderNotFound", err)
	}
}

func TestPayBalanceCreatesFormalOrder(t *testing.T) {
	ledger := newCommerceLedger()
	ledger.SetNow(commerceBaseTime)
	mustCreatePreorder(t, ledger, "p-1", "user-1")
	mustPayDeposit(t, ledger, "p-1")

	if _, err := ledger.ConvertToOrder("p-1"); !errors.Is(err, impl.ErrOrderNotReady) {
		t.Fatalf("order before balance error = %v, want ErrOrderNotReady", err)
	}
	settlement := mustPayBalance(t, ledger, "p-1")
	if settlement.Preorder.State != impl.PreorderStatePaid {
		t.Fatalf("paid state = %q, want %q", settlement.Preorder.State, impl.PreorderStatePaid)
	}
	if settlement.Preorder.OrderID == "" || settlement.Order.OrderID != settlement.Preorder.OrderID {
		t.Fatalf("order ids = %q/%q, want equal and non-empty", settlement.Preorder.OrderID, settlement.Order.OrderID)
	}
	if settlement.Order.PreorderID != "p-1" || settlement.Order.UserID != "user-1" || settlement.Order.Amount != 2000 {
		t.Fatalf("formal order = %+v, want p-1 user-1 amount 2000", settlement.Order)
	}
	if !settlement.Preorder.BalancePaidAt.Equal(commerceBaseTime) {
		t.Fatalf("balance paid time = %v, want %v", settlement.Preorder.BalancePaidAt, commerceBaseTime)
	}
	if settlement.Preorder.Disposition != impl.DispositionApplied || settlement.Preorder.DispositionAmount != 1000 {
		t.Fatalf("deposit disposition = %q/%d, want applied/1000", settlement.Preorder.Disposition, settlement.Preorder.DispositionAmount)
	}
	order, err := ledger.ConvertToOrder("p-1")
	if err != nil {
		t.Fatalf("ConvertToOrder failed: %v", err)
	}
	if order.OrderID != settlement.Order.OrderID || order.Amount != 2000 {
		t.Fatalf("converted order = %+v, want same as settlement", order)
	}
}

func TestPayBalanceRetryLimit(t *testing.T) {
	ledger := newCommerceLedger()
	ledger.SetNow(commerceBaseTime)
	mustCreatePreorder(t, ledger, "p-1", "user-1")
	mustPayDeposit(t, ledger, "p-1")

	if _, err := ledger.PayBalance("p-1", 1); !errors.Is(err, impl.ErrAmountMismatch) {
		t.Fatalf("first wrong balance error = %v, want ErrAmountMismatch", err)
	}
	if _, err := ledger.PayBalance("p-1", 2); !errors.Is(err, impl.ErrBalanceRetryLimit) {
		t.Fatalf("second wrong balance error = %v, want ErrBalanceRetryLimit", err)
	}
	if _, err := ledger.PayBalance("p-1", 2000); !errors.Is(err, impl.ErrBalanceRetryLimit) {
		t.Fatalf("correct balance after hard cap error = %v, want ErrBalanceRetryLimit", err)
	}
	state, _ := ledger.PreorderState("p-1")
	if state.State != impl.PreorderStateBalanceDue || state.BalanceAttempts != 2 {
		t.Fatalf("preorder after retry cap = %+v, want balance_due with 2 attempts", state)
	}
	if state.OrderID != "" {
		t.Fatalf("order id after retry cap = %q, want empty", state.OrderID)
	}

	mustCreatePreorder(t, ledger, "p-2", "user-2")
	mustPayDeposit(t, ledger, "p-2")
	if _, err := ledger.PayBalance("p-2", 1); !errors.Is(err, impl.ErrAmountMismatch) {
		t.Fatalf("wrong balance error = %v, want ErrAmountMismatch", err)
	}
	settlement := mustPayBalance(t, ledger, "p-2")
	if settlement.Preorder.State != impl.PreorderStatePaid {
		t.Fatalf("retry then pay state = %q, want paid", settlement.Preorder.State)
	}
}

func TestPayBalanceAfterWindowRejected(t *testing.T) {
	ledger := newCommerceLedger()
	ledger.SetNow(commerceBaseTime)
	mustCreatePreorder(t, ledger, "p-1", "user-1")
	mustPayDeposit(t, ledger, "p-1")

	ledger.SetNow(commerceBaseTime.Add(25 * time.Hour))
	if _, err := ledger.PayBalance("p-1", 2000); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("late balance error = %v, want ErrWindowClosed", err)
	}
	state, _ := ledger.PreorderState("p-1")
	if state.State != impl.PreorderStateBalanceDue || state.OrderID != "" {
		t.Fatalf("preorder after late payment = %+v, want balance_due without order", state)
	}
	amount, err := ledger.BalanceDue("p-1")
	if err != nil || amount != 2000 {
		t.Fatalf("late BalanceDue = %d/%v, want 2000/nil", amount, err)
	}
}

func TestRepeatPayBalanceDoesNotCreateSecondOrder(t *testing.T) {
	ledger := newCommerceLedger()
	ledger.SetNow(commerceBaseTime)
	mustCreatePreorder(t, ledger, "p-1", "user-1")
	mustPayDeposit(t, ledger, "p-1")
	settlement := mustPayBalance(t, ledger, "p-1")

	if _, err := ledger.PayBalance("p-1", 2000); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("repeat balance error = %v, want ErrStateConflict", err)
	}
	order, err := ledger.ConvertToOrder("p-1")
	if err != nil {
		t.Fatalf("ConvertToOrder failed: %v", err)
	}
	if order.OrderID != settlement.Order.OrderID {
		t.Fatalf("order id after repeat = %q, want %q", order.OrderID, settlement.Order.OrderID)
	}
	state, _ := ledger.PreorderState("p-1")
	if state.State != impl.PreorderStatePaid || state.OrderID != settlement.Order.OrderID {
		t.Fatalf("preorder after repeat = %+v, want paid with original order", state)
	}
}

func TestCancelThenRefundDeposit(t *testing.T) {
	ledger := newCommerceLedger()
	ledger.SetNow(commerceBaseTime)
	mustCreatePreorder(t, ledger, "p-1", "user-1")
	mustPayDeposit(t, ledger, "p-1")

	canceled, err := ledger.CancelPreorder("p-1", "user changed mind")
	if err != nil {
		t.Fatalf("CancelPreorder failed: %v", err)
	}
	if canceled.State != impl.PreorderStateCanceled || !canceled.CanceledAt.Equal(commerceBaseTime) {
		t.Fatalf("canceled preorder = %+v, want canceled at base time", canceled)
	}
	if canceled.Disposition != impl.DispositionNone {
		t.Fatalf("disposition after cancel = %q, want none", canceled.Disposition)
	}
	if _, err := ledger.PayBalance("p-1", 2000); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("balance after cancel error = %v, want ErrStateConflict", err)
	}
	refunded, err := ledger.RefundDeposit("p-1")
	if err != nil {
		t.Fatalf("RefundDeposit failed: %v", err)
	}
	if refunded.Disposition != impl.DispositionRefunded || refunded.DispositionAmount != 1000 {
		t.Fatalf("refunded disposition = %q/%d, want refunded/1000", refunded.Disposition, refunded.DispositionAmount)
	}
	if !refunded.DispositionAt.Equal(commerceBaseTime) {
		t.Fatalf("refund time = %v, want %v", refunded.DispositionAt, commerceBaseTime)
	}
	if _, err := ledger.RefundDeposit("p-1"); !errors.Is(err, impl.ErrDispositionDone) {
		t.Fatalf("repeat refund error = %v, want ErrDispositionDone", err)
	}
}

func TestCancelAfterWindowRejected(t *testing.T) {
	ledger := newCommerceLedger()
	ledger.SetNow(commerceBaseTime)
	mustCreatePreorder(t, ledger, "p-1", "user-1")
	mustPayDeposit(t, ledger, "p-1")

	ledger.SetNow(commerceBaseTime.Add(25 * time.Hour))
	if _, err := ledger.CancelPreorder("p-1", "late cancel"); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("late cancel error = %v, want ErrWindowClosed", err)
	}
	state, _ := ledger.PreorderState("p-1")
	if state.State != impl.PreorderStateBalanceDue || !state.CanceledAt.IsZero() {
		t.Fatalf("preorder after late cancel = %+v, want balance_due not canceled", state)
	}
}

func TestSettleOverdueForfeitsDeposit(t *testing.T) {
	ledger := newCommerceLedger()
	ledger.SetNow(commerceBaseTime)
	mustCreatePreorder(t, ledger, "p-1", "user-1")
	mustPayDeposit(t, ledger, "p-1")

	if _, err := ledger.SettleOverdue("p-1"); !errors.Is(err, impl.ErrWindowOpen) {
		t.Fatalf("early settle error = %v, want ErrWindowOpen", err)
	}
	ledger.SetNow(commerceBaseTime.Add(24 * time.Hour))
	forfeited, err := ledger.SettleOverdue("p-1")
	if err != nil {
		t.Fatalf("SettleOverdue failed: %v", err)
	}
	if forfeited.State != impl.PreorderStateForfeited || forfeited.Disposition != impl.DispositionForfeited {
		t.Fatalf("settled preorder = %+v, want forfeited", forfeited)
	}
	if forfeited.DispositionAmount != 1000 {
		t.Fatalf("forfeit disposition amount = %d, want 1000", forfeited.DispositionAmount)
	}
	if _, err := ledger.SettleOverdue("p-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("repeat settle error = %v, want ErrStateConflict", err)
	}
	if _, err := ledger.PayBalance("p-1", 2000); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("balance after forfeit error = %v, want ErrStateConflict", err)
	}
}

func TestForfeitDepositExplicit(t *testing.T) {
	ledger := newCommerceLedger()
	ledger.SetNow(commerceBaseTime)
	mustCreatePreorder(t, ledger, "p-1", "user-1")
	mustPayDeposit(t, ledger, "p-1")

	forfeited, err := ledger.ForfeitDeposit("p-1")
	if err != nil {
		t.Fatalf("ForfeitDeposit failed: %v", err)
	}
	if forfeited.State != impl.PreorderStateForfeited || forfeited.Disposition != impl.DispositionForfeited {
		t.Fatalf("forfeited preorder = %+v, want forfeited disposition", forfeited)
	}
	if _, err := ledger.ForfeitDeposit("p-1"); !errors.Is(err, impl.ErrDispositionDone) {
		t.Fatalf("repeat forfeit error = %v, want ErrDispositionDone", err)
	}
	if _, err := ledger.RefundDeposit("p-1"); !errors.Is(err, impl.ErrStateConflict) && !errors.Is(err, impl.ErrDispositionDone) {
		t.Fatalf("refund after forfeit error = %v, want state or disposition error", err)
	}

	mustCreatePreorder(t, ledger, "p-2", "user-2")
	mustPayDeposit(t, ledger, "p-2")
	mustPayBalance(t, ledger, "p-2")
	if _, err := ledger.ForfeitDeposit("p-2"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("forfeit paid preorder error = %v, want ErrStateConflict", err)
	}
}

func TestDepositDispositionAndStateLookup(t *testing.T) {
	ledger := newCommerceLedger()
	ledger.SetNow(commerceBaseTime)
	mustCreatePreorder(t, ledger, "p-1", "user-1")
	mustPayDeposit(t, ledger, "p-1")

	disposition, err := ledger.DepositDisposition("p-1")
	if err != nil || disposition != impl.DispositionNone {
		t.Fatalf("disposition before settle = %q/%v, want none/nil", disposition, err)
	}
	mustPayBalance(t, ledger, "p-1")
	disposition, err = ledger.DepositDisposition("p-1")
	if err != nil || disposition != impl.DispositionApplied {
		t.Fatalf("disposition after pay = %q/%v, want applied/nil", disposition, err)
	}
	state, ok := ledger.PreorderState("p-1")
	if !ok || state.OrderID == "" {
		t.Fatalf("PreorderState = %+v/%v, want paid record", state, ok)
	}
	if _, ok := ledger.PreorderState("missing"); ok {
		t.Fatal("unknown preorder reported as found")
	}
	if _, err := ledger.DepositDisposition("missing"); !errors.Is(err, impl.ErrPreorderNotFound) {
		t.Fatalf("unknown disposition error = %v, want ErrPreorderNotFound", err)
	}
}

func TestSnapshotRestorePreorderLedger(t *testing.T) {
	ledger := newCommerceLedger()
	ledger.SetNow(commerceBaseTime)
	mustCreatePreorder(t, ledger, "p-paid", "user-1")
	mustPayDeposit(t, ledger, "p-paid")
	paid := mustPayBalance(t, ledger, "p-paid")

	mustCreatePreorder(t, ledger, "p-refund", "user-2")
	mustPayDeposit(t, ledger, "p-refund")
	if _, err := ledger.CancelPreorder("p-refund", "change"); err != nil {
		t.Fatalf("CancelPreorder failed: %v", err)
	}
	if _, err := ledger.RefundDeposit("p-refund"); err != nil {
		t.Fatalf("RefundDeposit failed: %v", err)
	}

	mustCreatePreorder(t, ledger, "p-forfeit", "user-3")
	mustPayDeposit(t, ledger, "p-forfeit")
	if _, err := ledger.ForfeitDeposit("p-forfeit"); err != nil {
		t.Fatalf("ForfeitDeposit failed: %v", err)
	}

	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCommerceLedger()
	restored.SetNow(commerceBaseTime.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := restored.PreorderState("p-paid")
	if !ok || state.State != impl.PreorderStatePaid || state.OrderID != paid.Order.OrderID {
		t.Fatalf("restored paid = %+v, want paid with order %q", state, paid.Order.OrderID)
	}
	order, err := restored.ConvertToOrder("p-paid")
	if err != nil || order.OrderID != paid.Order.OrderID {
		t.Fatalf("restored order = %+v/%v, want %q", order, err, paid.Order.OrderID)
	}
	refund, ok := restored.PreorderState("p-refund")
	if !ok || refund.Disposition != impl.DispositionRefunded {
		t.Fatalf("restored refund = %+v, want refunded", refund)
	}
	forfeit, ok := restored.PreorderState("p-forfeit")
	if !ok || forfeit.Disposition != impl.DispositionForfeited {
		t.Fatalf("restored forfeit = %+v, want forfeited", forfeit)
	}
}

func TestMalformedSnapshotPreservesLedger(t *testing.T) {
	ledger := newCommerceLedger()
	ledger.SetNow(commerceBaseTime)
	mustCreatePreorder(t, ledger, "p-1", "user-1")
	mustPayDeposit(t, ledger, "p-1")
	mustPayBalance(t, ledger, "p-1")

	if err := ledger.Restore([]byte(`{"preorders":[{"id":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	state, ok := ledger.PreorderState("p-1")
	if !ok || state.State != impl.PreorderStatePaid {
		t.Fatalf("preorder after malformed restore = %+v, want paid", state)
	}
	order, err := ledger.ConvertToOrder("p-1")
	if err != nil || order.PreorderID != "p-1" {
		t.Fatalf("order after malformed restore = %+v/%v, want p-1", order, err)
	}
}

func TestConcurrentPayBalanceCreatesOneOrder(t *testing.T) {
	ledger := newCommerceLedger()
	ledger.SetNow(commerceBaseTime)
	mustCreatePreorder(t, ledger, "p-1", "user-1")
	mustPayDeposit(t, ledger, "p-1")

	var wg sync.WaitGroup
	settlements := make([]impl.BalanceSettlement, 2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			settlements[idx], errs[idx] = ledger.PayBalance("p-1", 2000)
		}(i)
	}
	wg.Wait()

	success := 0
	var orderID string
	for i := 0; i < 2; i++ {
		if errs[i] == nil {
			success++
			orderID = settlements[i].Order.OrderID
		}
	}
	if success != 1 {
		t.Fatalf("successful payments = %d, want 1 (errors %v)", success, errs)
	}
	order, err := ledger.ConvertToOrder("p-1")
	if err != nil {
		t.Fatalf("ConvertToOrder failed: %v", err)
	}
	if order.OrderID != orderID {
		t.Fatalf("order id = %q, want %q", order.OrderID, orderID)
	}
	state, _ := ledger.PreorderState("p-1")
	if state.State != impl.PreorderStatePaid {
		t.Fatalf("final state = %q, want paid", state.State)
	}
}
