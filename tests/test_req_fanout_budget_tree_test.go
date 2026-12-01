package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch54-go-app-req-02"
)

func newBudgetTree(cfg impl.BudgetConfig) *impl.ReqFanoutBudgetTree {
	return impl.NewReqFanoutBudgetTree(cfg)
}

func mustCreateRoot(t *testing.T, tree *impl.ReqFanoutBudgetTree, rootID string, budget int64) impl.CallBudgetNode {
	t.Helper()

	node, err := tree.CreateRoot(rootID, budget)
	if err != nil {
		t.Fatalf("CreateRoot(%q, %d) failed: %v", rootID, budget, err)
	}
	return node
}

func mustAddChild(t *testing.T, tree *impl.ReqFanoutBudgetTree, parentID, childID string) impl.CallBudgetNode {
	t.Helper()

	node, err := tree.AddChild(parentID, childID)
	if err != nil {
		t.Fatalf("AddChild(%q, %q) failed: %v", parentID, childID, err)
	}
	return node
}

func mustReserve(t *testing.T, tree *impl.ReqFanoutBudgetTree, nodeID string, amount int64) impl.ReservationEpoch {
	t.Helper()

	reservation, err := tree.Reserve(nodeID, amount)
	if err != nil {
		t.Fatalf("Reserve(%q, %d) failed: %v", nodeID, amount, err)
	}
	return reservation
}

func mustBalance(t *testing.T, tree *impl.ReqFanoutBudgetTree, nodeID string) int64 {
	t.Helper()

	balance, err := tree.Balance(nodeID)
	if err != nil {
		t.Fatalf("Balance(%q) failed: %v", nodeID, err)
	}
	return balance
}

func TestCreateRootValidatesAndSeedsBudget(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})

	root := mustCreateRoot(t, tree, "root", 10)
	if root.State != impl.NodeStateAvailable {
		t.Fatalf("new root state = %q, want %q", root.State, impl.NodeStateAvailable)
	}
	if root.Budget != 10 {
		t.Fatalf("new root budget = %d, want 10", root.Budget)
	}
	if got := mustBalance(t, tree, "root"); got != 10 {
		t.Fatalf("new root balance = %d, want 10", got)
	}
	if got := tree.TreeState(); got != impl.TreeStateActive {
		t.Fatalf("new tree state = %q, want %q", got, impl.TreeStateActive)
	}
	if got := tree.NodeCount(); got != 1 {
		t.Fatalf("node count = %d, want 1", got)
	}

	if _, err := tree.CreateRoot("  ", 5); !errors.Is(err, impl.ErrInvalidNodeID) {
		t.Fatalf("blank root error = %v, want ErrInvalidNodeID", err)
	}
	if _, err := tree.CreateRoot("root-2", 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero budget root error = %v, want ErrInvalidAmount", err)
	}
	if _, err := tree.CreateRoot("root", 10); !errors.Is(err, impl.ErrNodeExists) {
		t.Fatalf("duplicate root error = %v, want ErrNodeExists", err)
	}
}

func TestAddChildEnforcesTreeLimits(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 10, MaxChildren: 2, MaxDepth: 2})
	mustCreateRoot(t, tree, "root", 10)

	a := mustAddChild(t, tree, "root", "a")
	if a.ParentID != "root" || a.Depth != 1 {
		t.Fatalf("child a = %+v, want parent root at depth 1", a)
	}
	mustAddChild(t, tree, "root", "b")
	if _, err := tree.AddChild("root", "c"); !errors.Is(err, impl.ErrChildrenLimit) {
		t.Fatalf("third child error = %v, want ErrChildrenLimit", err)
	}
	mustAddChild(t, tree, "a", "a1")
	if _, err := tree.AddChild("a1", "a2"); !errors.Is(err, impl.ErrDepthLimit) {
		t.Fatalf("depth overflow error = %v, want ErrDepthLimit", err)
	}
	if _, err := tree.AddChild("root", "a"); !errors.Is(err, impl.ErrNodeExists) {
		t.Fatalf("duplicate child error = %v, want ErrNodeExists", err)
	}
	if _, err := tree.AddChild("ghost", "x"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrNodeNotFound", err)
	}

	small := newBudgetTree(impl.BudgetConfig{MaxNodes: 3, MaxChildren: 3, MaxDepth: 5})
	mustCreateRoot(t, small, "root", 9)
	mustAddChild(t, small, "root", "a")
	mustAddChild(t, small, "root", "b")
	if _, err := small.AddChild("a", "a1"); !errors.Is(err, impl.ErrNodeLimit) {
		t.Fatalf("node overflow error = %v, want ErrNodeLimit", err)
	}
}

func TestReserveMovesBudgetFromParentToChild(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
	mustCreateRoot(t, tree, "root", 5)
	mustAddChild(t, tree, "root", "a")

	first := mustReserve(t, tree, "a", 2)
	if first.Epoch != 1 {
		t.Fatalf("first reservation epoch = %d, want 1", first.Epoch)
	}
	if first.State != impl.ReservationStateReserved {
		t.Fatalf("first reservation state = %q, want %q", first.State, impl.ReservationStateReserved)
	}
	if got := mustBalance(t, tree, "root"); got != 3 {
		t.Fatalf("root balance after reserve = %d, want 3", got)
	}
	if got := mustBalance(t, tree, "a"); got != 2 {
		t.Fatalf("child balance after reserve = %d, want 2", got)
	}
	node, ok := tree.NodeState("a")
	if !ok || node.State != impl.NodeStateReserved {
		t.Fatalf("child state = %+v, want reserved", node)
	}

	mustReserve(t, tree, "a", 1)
	if got := mustBalance(t, tree, "root"); got != 2 {
		t.Fatalf("root balance after second reserve = %d, want 2", got)
	}
	if got := mustBalance(t, tree, "a"); got != 3 {
		t.Fatalf("child balance after second reserve = %d, want 3", got)
	}
}

func TestReserveRejectsOverdraftWithoutGoingNegative(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
	mustCreateRoot(t, tree, "root", 2)
	mustAddChild(t, tree, "root", "a")
	mustAddChild(t, tree, "root", "b")

	mustReserve(t, tree, "a", 2)
	if _, err := tree.Reserve("b", 2); !errors.Is(err, impl.ErrInsufficientBudget) {
		t.Fatalf("second sibling reserve error = %v, want ErrInsufficientBudget", err)
	}
	if got := mustBalance(t, tree, "root"); got != 0 {
		t.Fatalf("root balance after rejected reserve = %d, want 0", got)
	}
	if got := mustBalance(t, tree, "b"); got != 0 {
		t.Fatalf("rejected child balance = %d, want 0", got)
	}
	if got := len(tree.Reservations("b")); got != 0 {
		t.Fatalf("rejected child reservations = %d, want 0", got)
	}
	if _, err := tree.Reserve("b", 1); !errors.Is(err, impl.ErrInsufficientBudget) {
		t.Fatalf("small overdraft error = %v, want ErrInsufficientBudget", err)
	}
	if got := mustBalance(t, tree, "root"); got != 0 {
		t.Fatalf("root balance after small overdraft = %d, want 0", got)
	}
}

func TestReservationEpochsAreMonotonicAcrossNodes(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
	mustCreateRoot(t, tree, "root", 10)
	mustAddChild(t, tree, "root", "a")
	mustAddChild(t, tree, "root", "b")

	if epoch := mustReserve(t, tree, "a", 2).Epoch; epoch != 1 {
		t.Fatalf("first epoch = %d, want 1", epoch)
	}
	if epoch := mustReserve(t, tree, "b", 3).Epoch; epoch != 2 {
		t.Fatalf("second epoch = %d, want 2", epoch)
	}
	if epoch := mustReserve(t, tree, "a", 1).Epoch; epoch != 3 {
		t.Fatalf("third epoch = %d, want 3", epoch)
	}

	onA := tree.Reservations("a")
	if len(onA) != 2 || onA[0].Epoch != 1 || onA[0].Amount != 2 || onA[1].Epoch != 3 || onA[1].Amount != 1 {
		t.Fatalf("reservations on a = %+v, want epochs [1 3]", onA)
	}
	onB := tree.Reservations("b")
	if len(onB) != 1 || onB[0].Epoch != 2 || onB[0].Amount != 3 {
		t.Fatalf("reservations on b = %+v, want epoch 2 amount 3", onB)
	}
	if got := mustBalance(t, tree, "root"); got != 4 {
		t.Fatalf("root balance = %d, want 4", got)
	}
}

func TestReserveValidatesAmountAndNode(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4, MaxReserveAmount: 4})
	mustCreateRoot(t, tree, "root", 10)
	mustAddChild(t, tree, "root", "a")

	if _, err := tree.Reserve("ghost", 1); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("unknown node reserve error = %v, want ErrNodeNotFound", err)
	}
	if _, err := tree.Reserve("a", 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero reserve error = %v, want ErrInvalidAmount", err)
	}
	if _, err := tree.Reserve("a", -5); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("negative reserve error = %v, want ErrInvalidAmount", err)
	}
	if _, err := tree.Reserve("root", 1); !errors.Is(err, impl.ErrNoParent) {
		t.Fatalf("root reserve error = %v, want ErrNoParent", err)
	}
	if _, err := tree.Reserve("a", 5); !errors.Is(err, impl.ErrReservationTooLarge) {
		t.Fatalf("oversized reserve error = %v, want ErrReservationTooLarge", err)
	}
	if got := mustBalance(t, tree, "root"); got != 10 {
		t.Fatalf("root balance after rejected reserves = %d, want 10", got)
	}
	if got := mustBalance(t, tree, "a"); got != 0 {
		t.Fatalf("child balance after rejected reserves = %d, want 0", got)
	}
}

func TestSettleReturnsUnusedAndRecordsUsage(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
	mustCreateRoot(t, tree, "root", 4)
	mustAddChild(t, tree, "root", "a")

	mustReserve(t, tree, "a", 3)
	settled, err := tree.SettleReservation("a", 1, 1)
	if err != nil {
		t.Fatalf("SettleReservation failed: %v", err)
	}
	if settled.State != impl.ReservationStateSettled || settled.Used != 1 {
		t.Fatalf("settled reservation = %+v, want settled with used 1", settled)
	}
	if got := mustBalance(t, tree, "root"); got != 3 {
		t.Fatalf("root balance after partial settle = %d, want 3", got)
	}
	if got := mustBalance(t, tree, "a"); got != 0 {
		t.Fatalf("child balance after settle = %d, want 0", got)
	}
	node, ok := tree.NodeState("a")
	if !ok || node.State != impl.NodeStateSettled {
		t.Fatalf("child state after settle = %+v, want settled", node)
	}

	mustReserve(t, tree, "a", 2)
	if _, err := tree.SettleReservation("a", 2, 3); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("over-used settle error = %v, want ErrInvalidAmount", err)
	}
	if got := mustBalance(t, tree, "root"); got != 1 {
		t.Fatalf("root balance after rejected settle = %d, want 1", got)
	}
}

func TestRepeatedSettleIsRejectedWithoutExtraBalance(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
	mustCreateRoot(t, tree, "root", 2)
	mustAddChild(t, tree, "root", "a")

	mustReserve(t, tree, "a", 2)
	if _, err := tree.SettleReservation("a", 1, 2); err != nil {
		t.Fatalf("first settle failed: %v", err)
	}
	if _, err := tree.SettleReservation("a", 1, 2); !errors.Is(err, impl.ErrReservationSettled) {
		t.Fatalf("repeated settle error = %v, want ErrReservationSettled", err)
	}
	if got := mustBalance(t, tree, "root"); got != 0 {
		t.Fatalf("root balance after repeated settle = %d, want 0", got)
	}
	if _, err := tree.SettleReservation("a", 99, 1); !errors.Is(err, impl.ErrReservationNotFound) {
		t.Fatalf("unknown epoch settle error = %v, want ErrReservationNotFound", err)
	}
}

func TestReturnRestoresFullAmount(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
	mustCreateRoot(t, tree, "root", 5)
	mustAddChild(t, tree, "root", "a")

	mustReserve(t, tree, "a", 3)
	returned, err := tree.ReturnReservation("a", 1)
	if err != nil {
		t.Fatalf("ReturnReservation failed: %v", err)
	}
	if returned.State != impl.ReservationStateReturned || returned.Used != 0 {
		t.Fatalf("returned reservation = %+v, want returned with zero usage", returned)
	}
	if got := mustBalance(t, tree, "root"); got != 5 {
		t.Fatalf("root balance after return = %d, want 5", got)
	}
	if got := mustBalance(t, tree, "a"); got != 0 {
		t.Fatalf("child balance after return = %d, want 0", got)
	}
	if _, err := tree.ReturnReservation("a", 1); !errors.Is(err, impl.ErrReservationSettled) {
		t.Fatalf("repeated return error = %v, want ErrReservationSettled", err)
	}
	if epoch := mustReserve(t, tree, "a", 2).Epoch; epoch != 2 {
		t.Fatalf("reservation epoch after return = %d, want 2", epoch)
	}
}

func TestSealRejectsNewChildrenAndKeepsBudget(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
	mustCreateRoot(t, tree, "root", 4)
	mustAddChild(t, tree, "root", "a")
	mustReserve(t, tree, "a", 2)

	report, err := tree.SealTree()
	if err != nil {
		t.Fatalf("SealTree failed: %v", err)
	}
	if report.Sealed != 2 {
		t.Fatalf("sealed node count = %d, want 2", report.Sealed)
	}
	if report.TreeState != impl.TreeStateSealing {
		t.Fatalf("tree state after seal = %q, want %q", report.TreeState, impl.TreeStateSealing)
	}
	if _, err := tree.AddChild("root", "b"); !errors.Is(err, impl.ErrNodeSealed) {
		t.Fatalf("add child on sealed tree error = %v, want ErrNodeSealed", err)
	}
	if got := tree.NodeCount(); got != 2 {
		t.Fatalf("node count after rejected add = %d, want 2", got)
	}
	if got := len(tree.Children("root")); got != 1 {
		t.Fatalf("root children after rejected add = %d, want 1", got)
	}
	if got := mustBalance(t, tree, "root"); got != 2 {
		t.Fatalf("root balance after seal = %d, want 2", got)
	}
}

func TestSealedReservationStillSettlesAndSealsTree(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
	mustCreateRoot(t, tree, "root", 4)
	mustAddChild(t, tree, "root", "a")
	mustReserve(t, tree, "a", 2)
	if _, err := tree.SealTree(); err != nil {
		t.Fatalf("SealTree failed: %v", err)
	}

	if _, err := tree.SettleReservation("a", 1, 1); err != nil {
		t.Fatalf("settle after seal failed: %v", err)
	}
	if got := mustBalance(t, tree, "root"); got != 3 {
		t.Fatalf("root balance after sealed settle = %d, want 3", got)
	}
	if got := tree.TreeState(); got != impl.TreeStateSealed {
		t.Fatalf("tree state after settling sealed reservation = %q, want %q", got, impl.TreeStateSealed)
	}
	node, ok := tree.NodeState("a")
	if !ok || node.State != impl.NodeStateSealed {
		t.Fatalf("sealed child state = %+v, want sealed", node)
	}
}

func TestReturnAfterSealRestoresBalanceWithoutReviving(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
	mustCreateRoot(t, tree, "root", 3)
	mustAddChild(t, tree, "root", "a")
	mustReserve(t, tree, "a", 2)
	if _, err := tree.SealTree(); err != nil {
		t.Fatalf("SealTree failed: %v", err)
	}

	if _, err := tree.ReturnReservation("a", 1); err != nil {
		t.Fatalf("return after seal failed: %v", err)
	}
	if got := mustBalance(t, tree, "root"); got != 3 {
		t.Fatalf("root balance after sealed return = %d, want 3", got)
	}
	node, ok := tree.NodeState("a")
	if !ok || node.State != impl.NodeStateSealed {
		t.Fatalf("child state after sealed return = %+v, want sealed", node)
	}
	if _, err := tree.AddChild("a", "a1"); !errors.Is(err, impl.ErrNodeSealed) {
		t.Fatalf("add child after sealed return error = %v, want ErrNodeSealed", err)
	}
	if got := tree.TreeState(); got != impl.TreeStateSealed {
		t.Fatalf("tree state after sealed return = %q, want %q", got, impl.TreeStateSealed)
	}
}

func TestExportRestorePreservesTreeAndEpochs(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
	mustCreateRoot(t, tree, "root", 6)
	mustAddChild(t, tree, "root", "a")
	mustAddChild(t, tree, "root", "b")
	mustReserve(t, tree, "a", 2)
	mustReserve(t, tree, "b", 1)
	if _, err := tree.SealTree(); err != nil {
		t.Fatalf("SealTree failed: %v", err)
	}

	data, err := tree.Export()
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}

	restored := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.NodeCount(); got != 3 {
		t.Fatalf("restored node count = %d, want 3", got)
	}
	if got := mustBalance(t, restored, "root"); got != 3 {
		t.Fatalf("restored root balance = %d, want 3", got)
	}
	if got := restored.TreeState(); got != impl.TreeStateSealing {
		t.Fatalf("restored tree state = %q, want %q", got, impl.TreeStateSealing)
	}
	onA := restored.Reservations("a")
	if len(onA) != 1 || onA[0].Epoch != 1 || onA[0].State != impl.ReservationStateReserved {
		t.Fatalf("restored reservations on a = %+v, want epoch 1 reserved", onA)
	}
	if _, err := restored.SettleReservation("a", 1, 2); err != nil {
		t.Fatalf("settle restored reservation failed: %v", err)
	}
	if _, err := restored.SettleReservation("b", 2, 0); err != nil {
		t.Fatalf("settle restored b reservation failed: %v", err)
	}
	if got := mustBalance(t, restored, "root"); got != 4 {
		t.Fatalf("restored root balance after settles = %d, want 4", got)
	}
	if got := restored.TreeState(); got != impl.TreeStateSealed {
		t.Fatalf("restored tree state after settles = %q, want %q", got, impl.TreeStateSealed)
	}
}

func TestMalformedSnapshotLeavesTreeIntact(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
	mustCreateRoot(t, tree, "root", 10)
	mustAddChild(t, tree, "root", "a")

	if err := tree.Restore([]byte(`{"root":"root","nodes":[`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	if got := tree.NodeCount(); got != 2 {
		t.Fatalf("node count after malformed restore = %d, want 2", got)
	}
	if got := mustBalance(t, tree, "root"); got != 10 {
		t.Fatalf("root balance after malformed restore = %d, want 10", got)
	}
	if got := len(tree.Children("root")); got != 1 {
		t.Fatalf("root children after malformed restore = %d, want 1", got)
	}
}

func TestConcurrentSiblingReservationsNeverOverdraw(t *testing.T) {
	tree := newBudgetTree(impl.BudgetConfig{MaxNodes: 8, MaxChildren: 3, MaxDepth: 4})
	mustCreateRoot(t, tree, "root", 3)
	mustAddChild(t, tree, "root", "a")
	mustAddChild(t, tree, "root", "b")

	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, nodeID := range []string{"a", "b"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			<-start
			_, err := tree.Reserve(id, 2)
			results <- err
		}(nodeID)
	}
	close(start)
	wg.Wait()
	close(results)

	successes := 0
	for err := range results {
		if err == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent reserve successes = %d, want 1", successes)
	}
	if got := mustBalance(t, tree, "root"); got != 1 {
		t.Fatalf("root balance after concurrent reserves = %d, want 1", got)
	}
	total := mustBalance(t, tree, "a") + mustBalance(t, tree, "b")
	if total != 2 {
		t.Fatalf("children budgets total = %d, want 2", total)
	}
	held := len(tree.Reservations("a")) + len(tree.Reservations("b"))
	if held != 1 {
		t.Fatalf("reservation count after concurrency = %d, want 1", held)
	}
}
