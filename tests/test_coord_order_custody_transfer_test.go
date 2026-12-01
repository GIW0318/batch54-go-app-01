package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-coord-02"
)

var custodyBase = time.Date(2026, 5, 11, 9, 0, 0, 0, time.UTC)

func newCustodyLedger() *impl.CoordOrderCustodyTransfer {
	return impl.NewCoordOrderCustodyTransfer(impl.CustodyConfig{
		MaxInflightPerOrder:  2,
		MaxTransfersPerOrder: 3,
	})
}

func mustCreateOrder(t *testing.T, ledger *impl.CoordOrderCustodyTransfer, orderID, owner string) impl.OrderCustody {
	t.Helper()
	order, err := ledger.CreateOrder(orderID, owner)
	if err != nil {
		t.Fatalf("CreateOrder(%q, %q) failed: %v", orderID, owner, err)
	}
	return order
}

func mustPropose(t *testing.T, ledger *impl.CoordOrderCustodyTransfer, transferID, orderID, from, to string) impl.CustodyTransfer {
	t.Helper()
	transfer, err := ledger.ProposeTransfer(impl.TransferSpec{
		ID:        transferID,
		OrderID:   orderID,
		FromOwner: from,
		ToOwner:   to,
		Reason:    "shift handover",
	})
	if err != nil {
		t.Fatalf("ProposeTransfer(%q) failed: %v", transferID, err)
	}
	return transfer
}

func TestProposeTransferStartsAsDraft(t *testing.T) {
	ledger := newCustodyLedger()
	ledger.SetNow(custodyBase)
	mustCreateOrder(t, ledger, "ord-1", "alice")

	transfer := mustPropose(t, ledger, "tr-1", "ord-1", "alice", "bob")
	if transfer.State != impl.TransferStateDraft {
		t.Fatalf("new transfer state = %q, want %q", transfer.State, impl.TransferStateDraft)
	}
	if transfer.FromOwner != "alice" || transfer.ToOwner != "bob" {
		t.Fatalf("transfer owners = %q -> %q, want alice -> bob", transfer.FromOwner, transfer.ToOwner)
	}
	if !transfer.CreatedAt.Equal(custodyBase) {
		t.Fatalf("created time = %v, want %v", transfer.CreatedAt, custodyBase)
	}
	order, ok := ledger.OrderState("ord-1")
	if !ok {
		t.Fatal("OrderState(ord-1) not found")
	}
	if order.Owner != "alice" || order.State != impl.OrderStateOwned || order.TransferID != "" {
		t.Fatalf("order after proposal = %+v, want alice still owning and unfrozen", order)
	}
	if _, err := ledger.ProposeTransfer(impl.TransferSpec{ID: "tr-2", OrderID: "ord-1", FromOwner: "alice"}); !errors.Is(err, impl.ErrInvalidTransfer) {
		t.Fatalf("blank receiver error = %v, want ErrInvalidTransfer", err)
	}
	if _, err := ledger.ProposeTransfer(impl.TransferSpec{ID: "tr-1", OrderID: "ord-1", FromOwner: "alice", ToOwner: "bob"}); !errors.Is(err, impl.ErrTransferExists) {
		t.Fatalf("duplicate transfer error = %v, want ErrTransferExists", err)
	}
}

func TestSubmitFreezesOrderAndRejectsOwnerWrite(t *testing.T) {
	ledger := newCustodyLedger()
	ledger.SetNow(custodyBase)
	mustCreateOrder(t, ledger, "ord-1", "alice")
	mustPropose(t, ledger, "tr-1", "ord-1", "alice", "bob")

	transfer, err := ledger.SubmitTransfer("tr-1")
	if err != nil {
		t.Fatalf("SubmitTransfer failed: %v", err)
	}
	if transfer.State != impl.TransferStatePending {
		t.Fatalf("submitted transfer state = %q, want %q", transfer.State, impl.TransferStatePending)
	}
	if !transfer.SubmittedAt.Equal(custodyBase) {
		t.Fatalf("submitted time = %v, want %v", transfer.SubmittedAt, custodyBase)
	}
	order, ok := ledger.OrderState("ord-1")
	if !ok {
		t.Fatal("OrderState(ord-1) not found")
	}
	if order.State != impl.OrderStateFrozen || order.TransferID != "tr-1" {
		t.Fatalf("order after submit = %+v, want frozen by tr-1", order)
	}

	_, err = ledger.WriteOrder("ord-1", "alice", "amount=42")
	if !errors.Is(err, impl.ErrOrderFrozen) {
		t.Fatalf("write during freeze error = %v, want ErrOrderFrozen", err)
	}
	var frozen *impl.FrozenError
	if !errors.As(err, &frozen) {
		t.Fatalf("write during freeze error = %v, want *FrozenError", err)
	}
	if frozen.TransferID != "tr-1" || frozen.OrderID != "ord-1" {
		t.Fatalf("frozen error = %+v, want order ord-1 and transfer tr-1", frozen)
	}
}

func TestOwnerWriteAllowedBeforeSubmit(t *testing.T) {
	ledger := newCustodyLedger()
	ledger.SetNow(custodyBase)
	mustCreateOrder(t, ledger, "ord-1", "alice")

	operation, err := ledger.IssueOperation("ord-1", "op-1")
	if err != nil {
		t.Fatalf("IssueOperation failed: %v", err)
	}
	if operation.State != impl.OperationStateIssued || operation.Owner != "alice" {
		t.Fatalf("issued operation = %+v, want issued under alice", operation)
	}
	order, err := ledger.WriteOrder("ord-1", "alice", "amount=42")
	if err != nil {
		t.Fatalf("owner write failed: %v", err)
	}
	if order.LastWriteBy != "alice" || !order.UpdatedAt.Equal(custodyBase) {
		t.Fatalf("order after write = %+v, want alice writing at base time", order)
	}
	if order.State != impl.OrderStateOwned {
		t.Fatalf("order state after write = %q, want %q", order.State, impl.OrderStateOwned)
	}
}

func TestIssueOperationBlockedAfterFreeze(t *testing.T) {
	ledger := newCustodyLedger()
	ledger.SetNow(custodyBase)
	mustCreateOrder(t, ledger, "ord-1", "alice")
	mustPropose(t, ledger, "tr-1", "ord-1", "alice", "bob")
	if _, err := ledger.SubmitTransfer("tr-1"); err != nil {
		t.Fatalf("SubmitTransfer failed: %v", err)
	}

	if _, err := ledger.IssueOperation("ord-1", "op-late"); !errors.Is(err, impl.ErrOrderFrozen) {
		t.Fatalf("late operation error = %v, want ErrOrderFrozen", err)
	}
	if got := len(ledger.ListInflight("ord-1")); got != 0 {
		t.Fatalf("inflight count after rejected issue = %d, want 0", got)
	}
}

func TestAcceptSwitchesOwnership(t *testing.T) {
	ledger := newCustodyLedger()
	ledger.SetNow(custodyBase)
	mustCreateOrder(t, ledger, "ord-1", "alice")
	mustPropose(t, ledger, "tr-1", "ord-1", "alice", "bob")
	if _, err := ledger.SubmitTransfer("tr-1"); err != nil {
		t.Fatalf("SubmitTransfer failed: %v", err)
	}
	if _, err := ledger.BeginAcceptance("tr-1", "bob"); err != nil {
		t.Fatalf("BeginAcceptance failed: %v", err)
	}

	transfer, err := ledger.AcceptTransfer("tr-1", "bob")
	if err != nil {
		t.Fatalf("AcceptTransfer failed: %v", err)
	}
	if transfer.State != impl.TransferStateEffective {
		t.Fatalf("accepted transfer state = %q, want %q", transfer.State, impl.TransferStateEffective)
	}
	if !transfer.DecidedAt.Equal(custodyBase) {
		t.Fatalf("decided time = %v, want %v", transfer.DecidedAt, custodyBase)
	}
	order, ok := ledger.OrderState("ord-1")
	if !ok {
		t.Fatal("OrderState(ord-1) not found")
	}
	if order.Owner != "bob" || order.State != impl.OrderStateOwned || order.TransferID != "" {
		t.Fatalf("order after acceptance = %+v, want bob owning and unfrozen", order)
	}
	if order.HandoverCount != 1 {
		t.Fatalf("handover count = %d, want 1", order.HandoverCount)
	}
	if _, err := ledger.WriteOrder("ord-1", "bob", "amount=43"); err != nil {
		t.Fatalf("new owner write failed: %v", err)
	}
	if _, err := ledger.WriteOrder("ord-1", "alice", "amount=44"); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("old owner write error = %v, want ErrNotOwner", err)
	}
}

func TestInflightOperationsStayWithOriginalOwner(t *testing.T) {
	ledger := newCustodyLedger()
	ledger.SetNow(custodyBase)
	mustCreateOrder(t, ledger, "ord-1", "alice")
	if _, err := ledger.IssueOperation("ord-1", "op-1"); err != nil {
		t.Fatalf("IssueOperation failed: %v", err)
	}
	mustPropose(t, ledger, "tr-1", "ord-1", "alice", "bob")
	if _, err := ledger.SubmitTransfer("tr-1"); err != nil {
		t.Fatalf("SubmitTransfer failed: %v", err)
	}
	if _, err := ledger.BeginAcceptance("tr-1", "bob"); err != nil {
		t.Fatalf("BeginAcceptance failed: %v", err)
	}
	if _, err := ledger.AcceptTransfer("tr-1", "bob"); err != nil {
		t.Fatalf("AcceptTransfer failed: %v", err)
	}

	operations := ledger.ListInflight("ord-1")
	if len(operations) != 1 {
		t.Fatalf("inflight count = %d, want 1", len(operations))
	}
	if operations[0].Owner != "alice" {
		t.Fatalf("inflight owner = %q, want alice", operations[0].Owner)
	}
	if operations[0].State != impl.OperationStateIssued {
		t.Fatalf("inflight state = %q, want %q", operations[0].State, impl.OperationStateIssued)
	}
}

func TestRejectReturnsOrderToOriginalOwner(t *testing.T) {
	ledger := newCustodyLedger()
	ledger.SetNow(custodyBase)
	mustCreateOrder(t, ledger, "ord-1", "alice")
	mustPropose(t, ledger, "tr-1", "ord-1", "alice", "bob")
	if _, err := ledger.SubmitTransfer("tr-1"); err != nil {
		t.Fatalf("SubmitTransfer failed: %v", err)
	}
	if _, err := ledger.BeginAcceptance("tr-1", "bob"); err != nil {
		t.Fatalf("BeginAcceptance failed: %v", err)
	}

	transfer, err := ledger.RejectTransfer("tr-1", "bob", "order belongs to another desk")
	if err != nil {
		t.Fatalf("RejectTransfer failed: %v", err)
	}
	if transfer.State != impl.TransferStateRejected {
		t.Fatalf("rejected transfer state = %q, want %q", transfer.State, impl.TransferStateRejected)
	}
	if transfer.Reason != "order belongs to another desk" {
		t.Fatalf("rejected transfer reason = %q", transfer.Reason)
	}
	order, ok := ledger.OrderState("ord-1")
	if !ok {
		t.Fatal("OrderState(ord-1) not found")
	}
	if order.Owner != "alice" || order.State != impl.OrderStateOwned || order.TransferID != "" {
		t.Fatalf("order after rejection = %+v, want alice owning and unfrozen", order)
	}
	if _, err := ledger.WriteOrder("ord-1", "alice", "amount=45"); err != nil {
		t.Fatalf("owner write after rejection failed: %v", err)
	}
	if _, err := ledger.WriteOrder("ord-1", "bob", "amount=46"); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("rejected receiver write error = %v, want ErrNotOwner", err)
	}
}

func TestWithdrawTransferBlocksLaterAcceptance(t *testing.T) {
	ledger := newCustodyLedger()
	ledger.SetNow(custodyBase)
	mustCreateOrder(t, ledger, "ord-1", "alice")
	mustPropose(t, ledger, "tr-1", "ord-1", "alice", "bob")
	if _, err := ledger.SubmitTransfer("tr-1"); err != nil {
		t.Fatalf("SubmitTransfer failed: %v", err)
	}

	transfer, err := ledger.WithdrawTransfer("tr-1", "alice")
	if err != nil {
		t.Fatalf("WithdrawTransfer failed: %v", err)
	}
	if transfer.State != impl.TransferStateWithdrawn {
		t.Fatalf("withdrawn transfer state = %q, want %q", transfer.State, impl.TransferStateWithdrawn)
	}
	order, ok := ledger.OrderState("ord-1")
	if !ok {
		t.Fatal("OrderState(ord-1) not found")
	}
	if order.Owner != "alice" || order.State != impl.OrderStateOwned || order.TransferID != "" {
		t.Fatalf("order after withdrawal = %+v, want alice owning and unfrozen", order)
	}
	if _, err := ledger.BeginAcceptance("tr-1", "bob"); !errors.Is(err, impl.ErrTransferState) {
		t.Fatalf("acceptance after withdrawal error = %v, want ErrTransferState", err)
	}
	if _, err := ledger.AcceptTransfer("tr-1", "bob"); !errors.Is(err, impl.ErrTransferState) {
		t.Fatalf("accept after withdrawal error = %v, want ErrTransferState", err)
	}
}

func TestAcceptanceRequiresReceivingActor(t *testing.T) {
	ledger := newCustodyLedger()
	ledger.SetNow(custodyBase)
	mustCreateOrder(t, ledger, "ord-1", "alice")
	mustPropose(t, ledger, "tr-1", "ord-1", "alice", "bob")
	if _, err := ledger.SubmitTransfer("tr-1"); err != nil {
		t.Fatalf("SubmitTransfer failed: %v", err)
	}

	if _, err := ledger.AcceptTransfer("tr-1", "bob"); !errors.Is(err, impl.ErrTransferState) {
		t.Fatalf("accept before begin error = %v, want ErrTransferState", err)
	}
	if _, err := ledger.BeginAcceptance("tr-1", "alice"); !errors.Is(err, impl.ErrNotAcceptor) {
		t.Fatalf("begin by old owner error = %v, want ErrNotAcceptor", err)
	}
	if _, err := ledger.BeginAcceptance("tr-1", "bob"); err != nil {
		t.Fatalf("begin by receiver failed: %v", err)
	}
	if _, err := ledger.AcceptTransfer("tr-1", "alice"); !errors.Is(err, impl.ErrNotAcceptor) {
		t.Fatalf("accept by old owner error = %v, want ErrNotAcceptor", err)
	}
	order, ok := ledger.OrderState("ord-1")
	if !ok {
		t.Fatal("OrderState(ord-1) not found")
	}
	if order.Owner != "alice" || order.State != impl.OrderStateFrozen {
		t.Fatalf("order after failed acceptance = %+v, want alice owning and frozen", order)
	}
}

func TestDuplicateReceiptRejected(t *testing.T) {
	ledger := newCustodyLedger()
	ledger.SetNow(custodyBase)
	mustCreateOrder(t, ledger, "ord-1", "alice")
	if _, err := ledger.IssueOperation("ord-1", "op-1"); err != nil {
		t.Fatalf("IssueOperation failed: %v", err)
	}

	operation, err := ledger.RecordReceipt("ord-1", "op-1", true)
	if err != nil {
		t.Fatalf("RecordReceipt failed: %v", err)
	}
	if operation.State != impl.OperationStateSettled || operation.Outcome != impl.OperationOutcomeSucceeded {
		t.Fatalf("settled operation = %+v, want settled successfully", operation)
	}
	if !operation.SettledAt.Equal(custodyBase) {
		t.Fatalf("settled time = %v, want %v", operation.SettledAt, custodyBase)
	}
	if _, err := ledger.RecordReceipt("ord-1", "op-1", false); !errors.Is(err, impl.ErrOperationState) {
		t.Fatalf("second receipt error = %v, want ErrOperationState", err)
	}
	operations := ledger.ListInflight("ord-1")
	if len(operations) != 1 || operations[0].Outcome != impl.OperationOutcomeSucceeded {
		t.Fatalf("operations after duplicate receipt = %+v, want one succeeded record", operations)
	}
}

func TestInflightLimitPerOrder(t *testing.T) {
	ledger := newCustodyLedger()
	ledger.SetNow(custodyBase)
	mustCreateOrder(t, ledger, "ord-1", "alice")
	if _, err := ledger.IssueOperation("ord-1", "op-1"); err != nil {
		t.Fatalf("IssueOperation(op-1) failed: %v", err)
	}
	if _, err := ledger.IssueOperation("ord-1", "op-2"); err != nil {
		t.Fatalf("IssueOperation(op-2) failed: %v", err)
	}
	if _, err := ledger.IssueOperation("ord-1", "op-3"); !errors.Is(err, impl.ErrInflightLimit) {
		t.Fatalf("third operation error = %v, want ErrInflightLimit", err)
	}
	if got := len(ledger.ListInflight("ord-1")); got != 2 {
		t.Fatalf("inflight count = %d, want 2", got)
	}
}

func TestStrangerCannotWriteOrder(t *testing.T) {
	ledger := newCustodyLedger()
	ledger.SetNow(custodyBase)
	mustCreateOrder(t, ledger, "ord-1", "alice")

	if _, err := ledger.WriteOrder("ord-1", "mallory", "amount=0"); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("stranger write error = %v, want ErrNotOwner", err)
	}
	order, ok := ledger.OrderState("ord-1")
	if !ok {
		t.Fatal("OrderState(ord-1) not found")
	}
	if order.Owner != "alice" || order.LastWriteBy != "" {
		t.Fatalf("order after stranger write = %+v, want untouched", order)
	}
}

func TestTransferLimitPerOrder(t *testing.T) {
	ledger := impl.NewCoordOrderCustodyTransfer(impl.CustodyConfig{
		MaxInflightPerOrder:  2,
		MaxTransfersPerOrder: 1,
	})
	ledger.SetNow(custodyBase)
	mustCreateOrder(t, ledger, "ord-1", "alice")
	mustPropose(t, ledger, "tr-1", "ord-1", "alice", "bob")

	if _, err := ledger.ProposeTransfer(impl.TransferSpec{ID: "tr-2", OrderID: "ord-1", FromOwner: "alice", ToOwner: "carol"}); !errors.Is(err, impl.ErrTransferLimit) {
		t.Fatalf("second transfer error = %v, want ErrTransferLimit", err)
	}
	if got := len(ledger.ListTransfers("ord-1")); got != 1 {
		t.Fatalf("transfer count = %d, want 1", got)
	}
}

func TestSnapshotRestoreKeepsOwnership(t *testing.T) {
	ledger := newCustodyLedger()
	ledger.SetNow(custodyBase)
	mustCreateOrder(t, ledger, "ord-1", "alice")
	mustPropose(t, ledger, "tr-1", "ord-1", "alice", "bob")
	if _, err := ledger.SubmitTransfer("tr-1"); err != nil {
		t.Fatalf("SubmitTransfer failed: %v", err)
	}
	if _, err := ledger.BeginAcceptance("tr-1", "bob"); err != nil {
		t.Fatalf("BeginAcceptance failed: %v", err)
	}
	if _, err := ledger.AcceptTransfer("tr-1", "bob"); err != nil {
		t.Fatalf("AcceptTransfer failed: %v", err)
	}
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newCustodyLedger()
	restored.SetNow(custodyBase.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	order, ok := restored.OrderState("ord-1")
	if !ok {
		t.Fatal("OrderState(ord-1) missing after restore")
	}
	if order.Owner != "bob" || order.HandoverCount != 1 {
		t.Fatalf("restored order = %+v, want bob with one handover", order)
	}
	transfer, ok := restored.TransferState("tr-1")
	if !ok || transfer.State != impl.TransferStateEffective {
		t.Fatalf("restored transfer = %+v, want effective", transfer)
	}
	if _, err := restored.WriteOrder("ord-1", "alice", "amount=47"); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("restored old owner write error = %v, want ErrNotOwner", err)
	}
	if _, err := restored.BeginAcceptance("tr-1", "bob"); !errors.Is(err, impl.ErrTransferState) {
		t.Fatalf("restored acceptance error = %v, want ErrTransferState", err)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	ledger := newCustodyLedger()
	ledger.SetNow(custodyBase)
	mustCreateOrder(t, ledger, "ord-1", "alice")

	if err := ledger.Restore([]byte("not-a-custody-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("corrupt restore error = %v, want ErrBadSnapshot", err)
	}
	order, ok := ledger.OrderState("ord-1")
	if !ok || order.Owner != "alice" {
		t.Fatalf("order after corrupt restore = %+v, want alice preserved", order)
	}
}
