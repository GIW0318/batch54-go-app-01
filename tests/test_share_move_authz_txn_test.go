package task

import (
	"errors"
	"testing"

	impl "gsb/batch54-go-app-share-02"
)

func newShareTree() *impl.ShareMoveAuthzTxn {
	return impl.NewShareMoveAuthzTxn(impl.ShareConfig{MaxNodes: 32, MaxBatch: 4, MaxDepth: 8})
}

func addResource(t *testing.T, engine *impl.ShareMoveAuthzTxn, id, parent string) impl.ResourceNode {
	t.Helper()
	node, err := engine.AddResource(id, parent)
	if err != nil {
		t.Fatalf("AddResource(%q, %q) failed: %v", id, parent, err)
	}
	return node
}

func grantManager(t *testing.T, engine *impl.ShareMoveAuthzTxn, resourceID, principal string) {
	t.Helper()
	if err := engine.GrantManager(resourceID, principal); err != nil {
		t.Fatalf("GrantManager(%q, %q) failed: %v", resourceID, principal, err)
	}
}

func submitMove(t *testing.T, engine *impl.ShareMoveAuthzTxn, resourceID, toParent, mover string) impl.MoveRequest {
	t.Helper()
	txn, err := engine.SubmitMove(resourceID, toParent, mover)
	if err != nil {
		t.Fatalf("SubmitMove(%q -> %q) failed: %v", resourceID, toParent, err)
	}
	return txn
}

func preflight(t *testing.T, engine *impl.ShareMoveAuthzTxn, txnID string) impl.PrecheckResult {
	t.Helper()
	result, err := engine.Preflight(txnID)
	if err != nil {
		t.Fatalf("Preflight(%q) failed: %v", txnID, err)
	}
	return result
}

func executeMove(t *testing.T, engine *impl.ShareMoveAuthzTxn, txnID string) impl.MoveResult {
	t.Helper()
	result, err := engine.ExecuteMove(txnID)
	if err != nil {
		t.Fatalf("ExecuteMove(%q) failed: %v", txnID, err)
	}
	return result
}

func mustNode(t *testing.T, engine *impl.ShareMoveAuthzTxn, id string) impl.ResourceNode {
	t.Helper()
	node, ok := engine.Node(id)
	if !ok {
		t.Fatalf("Node(%q) not found", id)
	}
	return node
}

func TestAddResourceValidation(t *testing.T) {
	engine := newShareTree()

	root := addResource(t, engine, "root", "")
	if root.Depth != 0 || root.ParentID != "" {
		t.Fatalf("root node = %+v, want depth 0 without parent", root)
	}
	child := addResource(t, engine, "a", "root")
	if child.Depth != 1 || child.ParentID != "root" {
		t.Fatalf("child node = %+v, want depth 1 under root", child)
	}

	if _, err := engine.AddResource(" ", ""); !errors.Is(err, impl.ErrInvalidResource) {
		t.Fatalf("blank resource error = %v, want ErrInvalidResource", err)
	}
	if _, err := engine.AddResource("root", ""); !errors.Is(err, impl.ErrResourceExists) {
		t.Fatalf("duplicate resource error = %v, want ErrResourceExists", err)
	}
	if _, err := engine.AddResource("orphan", "missing"); !errors.Is(err, impl.ErrResourceNotFound) {
		t.Fatalf("missing parent error = %v, want ErrResourceNotFound", err)
	}
}

func TestAddResourceLimitAndDepth(t *testing.T) {
	limited := impl.NewShareMoveAuthzTxn(impl.ShareConfig{MaxNodes: 2, MaxBatch: 2, MaxDepth: 8})
	addResource(t, limited, "root", "")
	addResource(t, limited, "a", "root")
	if _, err := limited.AddResource("b", "root"); !errors.Is(err, impl.ErrResourceLimit) {
		t.Fatalf("third resource error = %v, want ErrResourceLimit", err)
	}

	deep := impl.NewShareMoveAuthzTxn(impl.ShareConfig{MaxNodes: 16, MaxBatch: 2, MaxDepth: 2})
	addResource(t, deep, "d0", "")
	addResource(t, deep, "d1", "d0")
	addResource(t, deep, "d2", "d1")
	if _, err := deep.AddResource("d3", "d2"); !errors.Is(err, impl.ErrDepthLimit) {
		t.Fatalf("depth overflow error = %v, want ErrDepthLimit", err)
	}
}

func TestGrantManagerValidation(t *testing.T) {
	engine := newShareTree()
	addResource(t, engine, "root", "")

	if err := engine.GrantManager("missing", "alice"); !errors.Is(err, impl.ErrResourceNotFound) {
		t.Fatalf("unknown resource grant error = %v, want ErrResourceNotFound", err)
	}
	if err := engine.GrantManager("root", "  "); !errors.Is(err, impl.ErrInvalidPrincipal) {
		t.Fatalf("blank principal error = %v, want ErrInvalidPrincipal", err)
	}
	grantManager(t, engine, "root", "alice")
	ok, err := engine.EffectiveGrants("root", "alice")
	if err != nil {
		t.Fatalf("EffectiveGrants failed: %v", err)
	}
	if !ok {
		t.Fatalf("granted principal must manage the resource")
	}
}

func TestSubmitMoveValidation(t *testing.T) {
	engine := newShareTree()
	addResource(t, engine, "root", "")
	addResource(t, engine, "a", "root")
	addResource(t, engine, "b", "a")

	if _, err := engine.SubmitMove("missing", "root", "alice"); !errors.Is(err, impl.ErrResourceNotFound) {
		t.Fatalf("unknown resource error = %v, want ErrResourceNotFound", err)
	}
	if _, err := engine.SubmitMove("b", "missing", "alice"); !errors.Is(err, impl.ErrResourceNotFound) {
		t.Fatalf("unknown target error = %v, want ErrResourceNotFound", err)
	}
	if _, err := engine.SubmitMove("b", "root", " "); !errors.Is(err, impl.ErrInvalidMover) {
		t.Fatalf("blank mover error = %v, want ErrInvalidMover", err)
	}
	if _, err := engine.SubmitMove("root", "a", "alice"); !errors.Is(err, impl.ErrMoveRoot) {
		t.Fatalf("root move error = %v, want ErrMoveRoot", err)
	}
	if _, err := engine.SubmitMove("b", "a", "alice"); !errors.Is(err, impl.ErrInvalidMove) {
		t.Fatalf("same parent error = %v, want ErrInvalidMove", err)
	}
}

func TestPrecheckCycleRejectsDescendant(t *testing.T) {
	engine := newShareTree()
	addResource(t, engine, "root", "")
	addResource(t, engine, "a", "root")
	addResource(t, engine, "b", "a")
	addResource(t, engine, "c", "b")

	txn := submitMove(t, engine, "a", "c", "alice")
	result, err := engine.PrecheckCycle(txn.TxnID)
	if err != nil {
		t.Fatalf("PrecheckCycle failed: %v", err)
	}
	if result.CycleOK {
		t.Fatalf("move into own descendant must fail the cycle precheck")
	}
	if result.Reason == "" {
		t.Fatalf("rejected precheck must carry a reason")
	}
	if stored, ok := engine.Txn(txn.TxnID); !ok || stored.Stage != impl.MoveRejected {
		t.Fatalf("transaction = %+v ok=%v, want rejected stage", stored, ok)
	}
}

func TestPrecheckCycleRejectsSelf(t *testing.T) {
	engine := newShareTree()
	addResource(t, engine, "root", "")
	addResource(t, engine, "a", "root")

	txn := submitMove(t, engine, "a", "a", "alice")
	result, err := engine.PrecheckCycle(txn.TxnID)
	if err != nil {
		t.Fatalf("PrecheckCycle failed: %v", err)
	}
	if result.CycleOK {
		t.Fatalf("moving a resource under itself must fail the cycle precheck")
	}
}

func TestPrecheckAuthorityRejectsOutsider(t *testing.T) {
	engine := newShareTree()
	addResource(t, engine, "root", "")
	addResource(t, engine, "a", "root")
	addResource(t, engine, "b", "a")
	grantManager(t, engine, "root", "alice")

	txn := submitMove(t, engine, "b", "root", "bob")
	result, err := engine.PrecheckAuthority(txn.TxnID)
	if err != nil {
		t.Fatalf("PrecheckAuthority failed: %v", err)
	}
	if result.AuthorityOK {
		t.Fatalf("mover without manage rights must fail the authority precheck")
	}
	if result.Reason == "" {
		t.Fatalf("rejected precheck must carry a reason")
	}
}

func TestPreflightMarksPrechecked(t *testing.T) {
	engine := newShareTree()
	addResource(t, engine, "root", "")
	addResource(t, engine, "a", "root")
	addResource(t, engine, "b", "a")
	addResource(t, engine, "c", "b")
	grantManager(t, engine, "root", "alice")

	txn := submitMove(t, engine, "c", "root", "alice")
	result := preflight(t, engine, txn.TxnID)
	if !result.CycleOK || !result.AuthorityOK {
		t.Fatalf("preflight = %+v, want both checks passing", result)
	}
	stored, ok := engine.Txn(txn.TxnID)
	if !ok || stored.Stage != impl.MovePrechecked {
		t.Fatalf("transaction = %+v ok=%v, want prechecked", stored, ok)
	}
}

func TestExecuteRequiresPrecheck(t *testing.T) {
	engine := newShareTree()
	addResource(t, engine, "root", "")
	addResource(t, engine, "a", "root")
	addResource(t, engine, "b", "root")
	grantManager(t, engine, "root", "alice")

	txn := submitMove(t, engine, "a", "b", "alice")
	if _, err := engine.ExecuteMove(txn.TxnID); !errors.Is(err, impl.ErrPrecheckRequired) {
		t.Fatalf("execute before preflight error = %v, want ErrPrecheckRequired", err)
	}
	if node := mustNode(t, engine, "a"); node.ParentID != "root" {
		t.Fatalf("resource moved before preflight: %+v", node)
	}
}

func TestExecuteSwitchesParentAndAffected(t *testing.T) {
	engine := newShareTree()
	addResource(t, engine, "root", "")
	addResource(t, engine, "a", "root")
	addResource(t, engine, "b", "a")
	addResource(t, engine, "c", "b")
	grantManager(t, engine, "root", "alice")

	txn := submitMove(t, engine, "b", "root", "alice")
	preflight(t, engine, txn.TxnID)
	result := executeMove(t, engine, txn.TxnID)
	if result.ToParent != "root" || result.FromParent != "a" {
		t.Fatalf("move result = %+v, want a -> root", result)
	}
	if len(result.Affected) != 2 || result.Affected[0] != "b" || result.Affected[1] != "c" {
		t.Fatalf("affected subtree = %v, want [b c]", result.Affected)
	}
	if digest := result.Digests["b"]; digest == "" {
		t.Fatalf("moved node must carry a new chain digest")
	}
	if node := mustNode(t, engine, "b"); node.ParentID != "root" || node.Depth != 1 {
		t.Fatalf("moved node = %+v, want parent root depth 1", node)
	}
	if node := mustNode(t, engine, "c"); node.ParentID != "b" || node.Depth != 2 {
		t.Fatalf("child node = %+v, want parent b depth 2", node)
	}
	if stored, _ := engine.Txn(txn.TxnID); stored.Stage != impl.MoveCompleted {
		t.Fatalf("transaction stage = %q, want completed", stored.Stage)
	}
	if _, err := engine.ExecuteMove(txn.TxnID); !errors.Is(err, impl.ErrTxnCompleted) {
		t.Fatalf("second execute error = %v, want ErrTxnCompleted", err)
	}
}

func TestEffectiveGrantsInherited(t *testing.T) {
	engine := newShareTree()
	addResource(t, engine, "root", "")
	addResource(t, engine, "a", "root")
	addResource(t, engine, "b", "a")
	grantManager(t, engine, "root", "alice")

	inherited, err := engine.EffectiveGrants("b", "alice")
	if err != nil {
		t.Fatalf("EffectiveGrants failed: %v", err)
	}
	if !inherited {
		t.Fatalf("grant on root must reach the grandchild")
	}
	outsider, err := engine.EffectiveGrants("b", "bob")
	if err != nil {
		t.Fatalf("EffectiveGrants for outsider failed: %v", err)
	}
	if outsider {
		t.Fatalf("principal without a grant must not manage the resource")
	}
}

func TestChainDigestChangesOnMove(t *testing.T) {
	engine := newShareTree()
	addResource(t, engine, "root", "")
	addResource(t, engine, "a", "root")
	addResource(t, engine, "b", "a")
	grantManager(t, engine, "root", "alice")

	before, err := engine.ChainDigest("b")
	if err != nil {
		t.Fatalf("ChainDigest before move failed: %v", err)
	}
	if before == "" {
		t.Fatalf("chain digest must not be empty")
	}
	txn := submitMove(t, engine, "b", "root", "alice")
	preflight(t, engine, txn.TxnID)
	executeMove(t, engine, txn.TxnID)

	after, err := engine.ChainDigest("b")
	if err != nil {
		t.Fatalf("ChainDigest after move failed: %v", err)
	}
	if after == before {
		t.Fatalf("chain digest must change when the parent chain changes")
	}
	again, err := engine.ChainDigest("b")
	if err != nil {
		t.Fatalf("repeat ChainDigest failed: %v", err)
	}
	if again != after {
		t.Fatalf("chain digest must be stable between reads")
	}
}

func TestBatchAllOrNothing(t *testing.T) {
	engine := newShareTree()
	addResource(t, engine, "root", "")
	addResource(t, engine, "a", "root")
	addResource(t, engine, "b", "a")
	addResource(t, engine, "x", "root")
	grantManager(t, engine, "root", "alice")

	_, err := engine.SubmitBatch([]impl.MoveSpec{
		{ResourceID: "b", ToParent: "x"},
		{ResourceID: "a", ToParent: "b"},
	}, "alice")
	if !errors.Is(err, impl.ErrBatchRejected) {
		t.Fatalf("batch with a cycle error = %v, want ErrBatchRejected", err)
	}
	if node := mustNode(t, engine, "b"); node.ParentID != "a" {
		t.Fatalf("batch rejection must leave b under a, got %+v", node)
	}
	if node := mustNode(t, engine, "a"); node.ParentID != "root" {
		t.Fatalf("batch rejection must leave a under root, got %+v", node)
	}
}

func TestBatchLimitAndSuccess(t *testing.T) {
	limited := impl.NewShareMoveAuthzTxn(impl.ShareConfig{MaxNodes: 16, MaxBatch: 2, MaxDepth: 8})
	addResource(t, limited, "root", "")
	addResource(t, limited, "a", "root")
	grantManager(t, limited, "root", "alice")
	if _, err := limited.SubmitBatch([]impl.MoveSpec{
		{ResourceID: "a", ToParent: "root"},
		{ResourceID: "a", ToParent: "root"},
		{ResourceID: "a", ToParent: "root"},
	}, "alice"); !errors.Is(err, impl.ErrBatchLimit) {
		t.Fatalf("over limit batch error = %v, want ErrBatchLimit", err)
	}

	engine := newShareTree()
	addResource(t, engine, "root", "")
	addResource(t, engine, "a", "root")
	addResource(t, engine, "b", "a")
	addResource(t, engine, "x", "root")
	grantManager(t, engine, "root", "alice")

	result, err := engine.SubmitBatch([]impl.MoveSpec{
		{ResourceID: "b", ToParent: "x"},
		{ResourceID: "a", ToParent: "x"},
	}, "alice")
	if err != nil {
		t.Fatalf("valid batch failed: %v", err)
	}
	if result.Applied != 2 {
		t.Fatalf("applied = %d, want 2", result.Applied)
	}
	if node := mustNode(t, engine, "a"); node.ParentID != "x" {
		t.Fatalf("a parent = %q, want x", node.ParentID)
	}
	if node := mustNode(t, engine, "b"); node.ParentID != "x" {
		t.Fatalf("b parent = %q, want x", node.ParentID)
	}
}

func TestSnapshotRestore(t *testing.T) {
	engine := newShareTree()
	addResource(t, engine, "root", "")
	addResource(t, engine, "a", "root")
	addResource(t, engine, "b", "a")
	grantManager(t, engine, "root", "alice")
	txn := submitMove(t, engine, "b", "root", "alice")
	preflight(t, engine, txn.TxnID)
	executeMove(t, engine, txn.TxnID)

	data, err := engine.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newShareTree()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if node := mustNode(t, restored, "b"); node.ParentID != "root" {
		t.Fatalf("restored b parent = %q, want root", node.ParentID)
	}
	if stored, ok := restored.Txn(txn.TxnID); !ok || stored.Stage != impl.MoveCompleted {
		t.Fatalf("restored transaction = %+v ok=%v, want completed", stored, ok)
	}
	ok, err := restored.EffectiveGrants("b", "alice")
	if err != nil || !ok {
		t.Fatalf("restored grants = %v err=%v, want inherited manage right", ok, err)
	}
	if err := restored.Restore([]byte("junk")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
}
