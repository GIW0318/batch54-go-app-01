package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidResource  = errors.New("invalid resource")
	ErrResourceExists   = errors.New("resource already registered")
	ErrResourceNotFound = errors.New("resource not found")
	ErrResourceLimit    = errors.New("resource limit reached")
	ErrDepthLimit       = errors.New("tree depth limit reached")
	ErrInvalidPrincipal = errors.New("invalid principal")
	ErrInvalidMover     = errors.New("invalid mover")
	ErrInvalidMove      = errors.New("invalid move")
	ErrMoveRoot         = errors.New("root resource cannot be moved")
	ErrTxnNotFound      = errors.New("move transaction not found")
	ErrPrecheckRequired = errors.New("move transaction not prechecked")
	ErrPrecheckFailed   = errors.New("move precheck failed")
	ErrWouldCycle       = errors.New("move would create a cycle")
	ErrNoAuthority      = errors.New("mover lacks authority on the target parent")
	ErrTxnCompleted     = errors.New("move transaction already completed")
	ErrBatchLimit       = errors.New("batch move limit reached")
	ErrBatchRejected    = errors.New("batch move rejected")
	ErrBadSnapshot      = errors.New("malformed move snapshot")
)

// Move transaction stages.
const (
	MoveSubmitted  = "submitted"
	MovePrechecked = "prechecked"
	MoveCompleted  = "completed"
	MoveRejected   = "rejected"
)

// ShareConfig carries the hard limits of the move transaction engine.
type ShareConfig struct {
	MaxNodes int
	MaxBatch int
	MaxDepth int
}

// ResourceNode is one shareable resource in the ownership tree.
type ResourceNode struct {
	ID       string
	ParentID string
	Depth    int
}

// MoveSpec is one requested parent change inside a batch.
type MoveSpec struct {
	ResourceID string
	ToParent   string
}

// MoveRequest is one authorization recompute transaction.
type MoveRequest struct {
	TxnID      string
	ResourceID string
	FromParent string
	ToParent   string
	MoverID    string
	Stage      string
	Reason     string
	Affected   []string
}

// PrecheckResult is the outcome of one move precheck.
type PrecheckResult struct {
	CycleOK     bool
	AuthorityOK bool
	Reason      string
}

// MoveResult is the committed outcome of one move transaction.
type MoveResult struct {
	TxnID      string
	ResourceID string
	FromParent string
	ToParent   string
	Affected   []string
	Digests    map[string]string
}

// BatchResult is the committed outcome of one batch move.
type BatchResult struct {
	Applied int
	Moved   []string
}

// ShareMoveAuthzTxn owns the resource tree, grants and move transactions.
type ShareMoveAuthzTxn struct {
	cfg ShareConfig
}

// NewShareMoveAuthzTxn builds an empty resource tree.
func NewShareMoveAuthzTxn(cfg ShareConfig) *ShareMoveAuthzTxn {
	return &ShareMoveAuthzTxn{cfg: cfg}
}

// Config returns the limits the engine was built with.
func (e *ShareMoveAuthzTxn) Config() ShareConfig {
	return e.cfg
}

// AddResource registers one resource under an existing parent.
func (e *ShareMoveAuthzTxn) AddResource(resourceID, parentID string) (ResourceNode, error) {
	return ResourceNode{}, errNotImplemented
}

// Node returns one resource node.
func (e *ShareMoveAuthzTxn) Node(resourceID string) (ResourceNode, bool) {
	return ResourceNode{}, false
}

// GrantManager grants manage rights on one resource to a principal.
func (e *ShareMoveAuthzTxn) GrantManager(resourceID, principalID string) error {
	return errNotImplemented
}

// SubmitMove opens a move transaction in the submitted stage.
func (e *ShareMoveAuthzTxn) SubmitMove(resourceID, toParentID, moverID string) (MoveRequest, error) {
	return MoveRequest{}, errNotImplemented
}

// Txn returns one move transaction.
func (e *ShareMoveAuthzTxn) Txn(txnID string) (MoveRequest, bool) {
	return MoveRequest{}, false
}

// PrecheckCycle rejects moves whose target sits inside the moved subtree.
func (e *ShareMoveAuthzTxn) PrecheckCycle(txnID string) (PrecheckResult, error) {
	return PrecheckResult{}, errNotImplemented
}

// PrecheckAuthority checks manage rights on the target parent.
func (e *ShareMoveAuthzTxn) PrecheckAuthority(txnID string) (PrecheckResult, error) {
	return PrecheckResult{}, errNotImplemented
}

// Preflight runs both prechecks and marks the transaction prechecked.
func (e *ShareMoveAuthzTxn) Preflight(txnID string) (PrecheckResult, error) {
	return PrecheckResult{}, errNotImplemented
}

// ExecuteMove switches the parent chain and recomputes the subtree cache.
func (e *ShareMoveAuthzTxn) ExecuteMove(txnID string) (MoveResult, error) {
	return MoveResult{}, errNotImplemented
}

// SubmitBatch moves many resources as one all-or-nothing transaction.
func (e *ShareMoveAuthzTxn) SubmitBatch(specs []MoveSpec, moverID string) (BatchResult, error) {
	return BatchResult{}, errNotImplemented
}

// EffectiveGrants reports whether a principal manages a resource by inheritance.
func (e *ShareMoveAuthzTxn) EffectiveGrants(resourceID, principalID string) (bool, error) {
	return false, errNotImplemented
}

// ChainDigest returns the parent chain digest of one resource.
func (e *ShareMoveAuthzTxn) ChainDigest(resourceID string) (string, error) {
	return "", errNotImplemented
}

// Snapshot serialises the resource tree, grants and move transactions.
func (e *ShareMoveAuthzTxn) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore reloads a snapshot produced by Snapshot.
func (e *ShareMoveAuthzTxn) Restore(data []byte) error {
	return errNotImplemented
}
