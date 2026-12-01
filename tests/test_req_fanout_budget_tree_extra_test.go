package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch54-go-app-req-02"
)

func TestRetryReservationKeepsEpochAndHonoursCaps(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4, MaxReserveAmount: 6})
	mustCreateRoot(t, tree, "root", 10)
	mustAddChild(t, tree, "root", "a")

	first := mustReserve(t, tree, "a", 4)
	if first.Epoch != 1 {
		t.Fatalf("first epoch = %d, want 1", first.Epoch)
	}
	retried, err := tree.RetryReservation("a", first.Epoch, 2)
	if err != nil {
		t.Fatalf("RetryReservation failed: %v", err)
	}
	if retried.Epoch != first.Epoch || retried.Amount != 6 || retried.State != impl.ReservationStateReserved {
		t.Fatalf("retried reservation = %+v, want epoch 1 amount 6 reserved", retried)
	}
	if got := mustBalance(t, tree, "root"); got != 4 {
		t.Fatalf("root balance after retry = %d, want 4", got)
	}
	if got := mustBalance(t, tree, "a"); got != 6 {
		t.Fatalf("child balance after retry = %d, want 6", got)
	}
	if got := len(tree.Reservations("a")); got != 1 {
		t.Fatalf("reservation count after retry = %d, want 1", got)
	}

	if _, err := tree.RetryReservation("a", 99, 1); !errors.Is(err, impl.ErrReservationNotFound) {
		t.Fatalf("unknown retry error = %v, want ErrReservationNotFound", err)
	}
	if _, err := tree.RetryReservation("a", 1, 1); !errors.Is(err, impl.ErrReservationTooLarge) {
		t.Fatalf("over-cap retry error = %v, want ErrReservationTooLarge", err)
	}
	if got := mustBalance(t, tree, "root"); got != 4 {
		t.Fatalf("root balance after rejected retry = %d, want 4", got)
	}

	if _, err := tree.SettleReservation("a", 1, 2); err != nil {
		t.Fatalf("settle retried reservation failed: %v", err)
	}
	if _, err := tree.RetryReservation("a", 1, 1); !errors.Is(err, impl.ErrReservationSettled) {
		t.Fatalf("settled retry error = %v, want ErrReservationSettled", err)
	}
	if got := mustBalance(t, tree, "root"); got != 8 {
		t.Fatalf("root balance after settle = %d, want 8", got)
	}
}

func TestBusyNodeCannotSettleOrReturnInboundQuota(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
	mustCreateRoot(t, tree, "root", 10)
	mustAddChild(t, tree, "root", "a")
	mustAddChild(t, tree, "a", "a1")

	mustReserve(t, tree, "a", 5)
	mustReserve(t, tree, "a1", 3)
	if node, ok := tree.NodeState("a"); !ok || node.State != impl.NodeStateRunning {
		t.Fatalf("parent with outstanding child reservation = %+v, want running", node)
	}
	if _, err := tree.SettleReservation("a", 1, 5); !errors.Is(err, impl.ErrNodeBusy) {
		t.Fatalf("busy settle error = %v, want ErrNodeBusy", err)
	}
	if _, err := tree.ReturnReservation("a", 1); !errors.Is(err, impl.ErrNodeBusy) {
		t.Fatalf("busy return error = %v, want ErrNodeBusy", err)
	}
	if got := mustBalance(t, tree, "root"); got != 5 {
		t.Fatalf("root balance after busy rejections = %d, want 5", got)
	}

	if _, err := tree.SettleReservation("a1", 2, 1); err != nil {
		t.Fatalf("settle child reservation failed: %v", err)
	}
	if node, ok := tree.NodeState("a"); !ok || node.State != impl.NodeStateReserved {
		t.Fatalf("parent after child settlement = %+v, want reserved", node)
	}
	if _, err := tree.SettleReservation("a", 1, 1); err != nil {
		t.Fatalf("settle parent reservation failed: %v", err)
	}
	if got := mustBalance(t, tree, "root"); got != 9 {
		t.Fatalf("root balance after hierarchical settle = %d, want 9", got)
	}
}

func TestSealSubtreeAndRejectLateDescendants(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
	mustCreateRoot(t, tree, "root", 10)
	mustAddChild(t, tree, "root", "a")
	mustAddChild(t, tree, "a", "a1")
	mustAddChild(t, tree, "root", "b")

	report, err := tree.Seal("a")
	if err != nil {
		t.Fatalf("Seal(a) failed: %v", err)
	}
	if report.Sealed != 2 || report.TreeState != impl.TreeStateActive {
		t.Fatalf("subtree seal report = %+v, want 2 nodes and active tree", report)
	}
	if _, err := tree.Seal("a"); !errors.Is(err, impl.ErrNodeSealed) {
		t.Fatalf("repeat seal error = %v, want ErrNodeSealed", err)
	}
	if _, err := tree.AddChild("a", "late"); !errors.Is(err, impl.ErrNodeSealed) {
		t.Fatalf("sealed parent add error = %v, want ErrNodeSealed", err)
	}
	if _, err := tree.AddChild("a1", "late"); !errors.Is(err, impl.ErrNodeSealed) {
		t.Fatalf("sealed descendant add error = %v, want ErrNodeSealed", err)
	}
	if _, err := tree.Reserve("a1", 1); !errors.Is(err, impl.ErrNodeSealed) {
		t.Fatalf("sealed reserve error = %v, want ErrNodeSealed", err)
	}
	if _, err := tree.Reserve("b", 1); err != nil {
		t.Fatalf("unsealed sibling reserve failed: %v", err)
	}

	report, err = tree.SealTree()
	if err != nil {
		t.Fatalf("SealTree failed: %v", err)
	}
	if report.Sealed != 2 || report.TreeState != impl.TreeStateSealing {
		t.Fatalf("root seal report = %+v, want 2 newly sealed and sealing", report)
	}
	if _, err := tree.AddChild("b", "late"); !errors.Is(err, impl.ErrNodeSealed) {
		t.Fatalf("late child after root seal error = %v, want ErrNodeSealed", err)
	}
}

func TestRestoreKeepsSealAndEpochSequence(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
	mustCreateRoot(t, tree, "root", 10)
	mustAddChild(t, tree, "root", "a")
	mustReserve(t, tree, "a", 3)
	if _, err := tree.Seal("a"); err != nil {
		t.Fatalf("Seal(a) failed: %v", err)
	}

	data, err := tree.Export()
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	restored := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if node, ok := restored.NodeState("a"); !ok || !node.Sealed {
		t.Fatalf("restored sealed node = %+v, want sealed", node)
	}
	if _, err := restored.AddChild("a", "late"); !errors.Is(err, impl.ErrNodeSealed) {
		t.Fatalf("restored sealed add error = %v, want ErrNodeSealed", err)
	}
	if _, err := restored.AddChild("root", "b"); err != nil {
		t.Fatalf("restored unsealed root add failed: %v", err)
	}
	bEpoch := mustReserve(t, restored, "b", 2).Epoch
	if bEpoch != 2 {
		t.Fatalf("epoch after restore = %d, want 2", bEpoch)
	}
	if _, err := restored.SettleReservation("a", 1, 2); err != nil {
		t.Fatalf("settle restored sealed reservation failed: %v", err)
	}
}

func TestRestoreBadSnapshotDoesNotMutateSealedTree(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
	mustCreateRoot(t, tree, "root", 10)
	mustAddChild(t, tree, "root", "a")
	mustReserve(t, tree, "a", 2)
	if _, err := tree.Seal("a"); err != nil {
		t.Fatalf("Seal(a) failed: %v", err)
	}

	if err := tree.Restore([]byte(`{"version":1,"root":"root","nodes":[{"id":"root","children":["a"]}]}`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if got := tree.NodeCount(); got != 2 {
		t.Fatalf("node count after bad restore = %d, want 2", got)
	}
	if node, ok := tree.NodeState("a"); !ok || !node.Sealed {
		t.Fatalf("sealed node after bad restore = %+v, want sealed", node)
	}
	if got := mustBalance(t, tree, "root"); got != 8 {
		t.Fatalf("root balance after bad restore = %d, want 8", got)
	}
	if got := len(tree.Reservations("a")); got != 1 {
		t.Fatalf("reservations after bad restore = %d, want 1", got)
	}
}

func TestConcurrentExportRestoreSeesConsistentSnapshots(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
	mustCreateRoot(t, tree, "root", 20)
	mustAddChild(t, tree, "root", "a")
	mustAddChild(t, tree, "root", "b")

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			if _, err := tree.Reserve("a", 1); err == nil {
				_, _ = tree.ReturnReservation("a", tree.Reservations("a")[len(tree.Reservations("a"))-1].Epoch)
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			if _, err := tree.Reserve("b", 1); err == nil {
				_, _ = tree.SettleReservation("b", tree.Reservations("b")[len(tree.Reservations("b"))-1].Epoch, 0)
			}
		}
	}()

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	for {
		select {
		case <-done:
			return
		default:
			data, err := tree.Export()
			if err != nil {
				t.Fatalf("concurrent Export failed: %v", err)
			}
			restored := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
			if err := restored.Restore(data); err != nil {
				t.Fatalf("concurrent Restore failed: %v", err)
			}
		}
	}
}
