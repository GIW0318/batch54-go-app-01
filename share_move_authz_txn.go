package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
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

const (
	defaultMaxNodes = 1000
	defaultMaxBatch = 1000
	defaultMaxDepth = 32
	snapshotVersion = 1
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

	// The two precheck outcomes are retained on the transaction so a later
	// audit can distinguish "not checked" from "checked and rejected".
	CycleChecked     bool
	CycleOK          bool
	CycleReason      string
	AuthorityChecked bool
	AuthorityOK      bool
	AuthorityReason  string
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
	mu sync.RWMutex

	cfg        ShareConfig
	nodes      map[string]ResourceNode
	grants     map[string]map[string]struct{}
	txns       map[string]MoveRequest
	nextTxn    uint64
	chainCache map[string]string
}

// NewShareMoveAuthzTxn builds an empty resource tree.
func NewShareMoveAuthzTxn(cfg ShareConfig) *ShareMoveAuthzTxn {
	cfg = normalizeConfig(cfg)
	return &ShareMoveAuthzTxn{
		cfg:        cfg,
		nodes:      make(map[string]ResourceNode),
		grants:     make(map[string]map[string]struct{}),
		txns:       make(map[string]MoveRequest),
		nextTxn:    1,
		chainCache: make(map[string]string),
	}
}

func normalizeConfig(cfg ShareConfig) ShareConfig {
	if cfg.MaxNodes <= 0 {
		cfg.MaxNodes = defaultMaxNodes
	} else if cfg.MaxNodes > defaultMaxNodes {
		cfg.MaxNodes = defaultMaxNodes
	}
	if cfg.MaxBatch <= 0 {
		cfg.MaxBatch = defaultMaxBatch
	} else if cfg.MaxBatch > defaultMaxBatch {
		cfg.MaxBatch = defaultMaxBatch
	}
	if cfg.MaxDepth <= 0 {
		cfg.MaxDepth = defaultMaxDepth
	} else if cfg.MaxDepth > defaultMaxDepth {
		cfg.MaxDepth = defaultMaxDepth
	}
	return cfg
}

// Config returns the limits the engine was built with.
func (e *ShareMoveAuthzTxn) Config() ShareConfig {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.cfg
}

// AddResource registers one resource under an existing parent.
func (e *ShareMoveAuthzTxn) AddResource(resourceID, parentID string) (ResourceNode, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if isBlank(resourceID) {
		return ResourceNode{}, ErrInvalidResource
	}
	if _, exists := e.nodes[resourceID]; exists {
		return ResourceNode{}, ErrResourceExists
	}

	depth := 0
	if parentID != "" {
		parent, ok := e.nodes[parentID]
		if !ok {
			return ResourceNode{}, ErrResourceNotFound
		}
		depth = parent.Depth + 1
	}
	if len(e.nodes) >= e.cfg.MaxNodes {
		return ResourceNode{}, ErrResourceLimit
	}
	if depth > e.cfg.MaxDepth {
		return ResourceNode{}, ErrDepthLimit
	}

	node := ResourceNode{ID: resourceID, ParentID: parentID, Depth: depth}
	e.nodes[resourceID] = node
	if digest, err := chainDigestIn(e.nodes, resourceID); err == nil {
		e.chainCache[resourceID] = digest
	}
	return node, nil
}

// Node returns one resource node.
func (e *ShareMoveAuthzTxn) Node(resourceID string) (ResourceNode, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	node, ok := e.nodes[resourceID]
	return node, ok
}

// GrantManager grants manage rights on one resource to a principal.
func (e *ShareMoveAuthzTxn) GrantManager(resourceID, principalID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if _, ok := e.nodes[resourceID]; !ok {
		return ErrResourceNotFound
	}
	if isBlank(principalID) {
		return ErrInvalidPrincipal
	}
	if e.grants[resourceID] == nil {
		e.grants[resourceID] = make(map[string]struct{})
	}
	e.grants[resourceID][principalID] = struct{}{}
	return nil
}

// SubmitMove opens a move transaction in the submitted stage.
func (e *ShareMoveAuthzTxn) SubmitMove(resourceID, toParentID, moverID string) (MoveRequest, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	req, err := e.newMoveRequestLocked(resourceID, toParentID, moverID)
	if err != nil {
		return MoveRequest{}, err
	}
	return cloneMoveRequest(req), nil
}

// Txn returns one move transaction.
func (e *ShareMoveAuthzTxn) Txn(txnID string) (MoveRequest, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	req, ok := e.txns[txnID]
	if !ok {
		return MoveRequest{}, false
	}
	return cloneMoveRequest(req), true
}

// PrecheckCycle rejects moves whose target sits inside the moved subtree.
func (e *ShareMoveAuthzTxn) PrecheckCycle(txnID string) (PrecheckResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	req, ok := e.txns[txnID]
	if !ok {
		return PrecheckResult{}, ErrTxnNotFound
	}
	if req.Stage == MoveCompleted {
		return PrecheckResult{}, ErrTxnCompleted
	}

	cycle := e.precheckCycleLocked(req)
	req.CycleChecked = true
	req.CycleOK = cycle.CycleOK
	req.CycleReason = cycle.Reason
	refreshTxnRejection(&req)
	if !cycle.CycleOK {
		req.Stage = MoveRejected
	}
	e.txns[txnID] = req
	return cycle, nil
}

// PrecheckAuthority checks manage rights on the target parent.
func (e *ShareMoveAuthzTxn) PrecheckAuthority(txnID string) (PrecheckResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	req, ok := e.txns[txnID]
	if !ok {
		return PrecheckResult{}, ErrTxnNotFound
	}
	if req.Stage == MoveCompleted {
		return PrecheckResult{}, ErrTxnCompleted
	}

	authority := e.precheckAuthorityLocked(req)
	req.AuthorityChecked = true
	req.AuthorityOK = authority.AuthorityOK
	req.AuthorityReason = authority.Reason
	refreshTxnRejection(&req)
	if !authority.AuthorityOK {
		req.Stage = MoveRejected
	}
	e.txns[txnID] = req
	return authority, nil
}

// Preflight runs both prechecks and marks the transaction prechecked.
func (e *ShareMoveAuthzTxn) Preflight(txnID string) (PrecheckResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	req, ok := e.txns[txnID]
	if !ok {
		return PrecheckResult{}, ErrTxnNotFound
	}
	if req.Stage == MoveCompleted {
		return PrecheckResult{}, ErrTxnCompleted
	}

	wasRejected := req.Stage == MoveRejected
	cycle := e.precheckCycleLocked(req)
	authority := e.precheckAuthorityLocked(req)

	req.CycleChecked = true
	req.CycleOK = cycle.CycleOK
	req.CycleReason = cycle.Reason
	req.AuthorityChecked = true
	req.AuthorityOK = authority.AuthorityOK
	req.AuthorityReason = authority.Reason
	refreshTxnRejection(&req)

	result := PrecheckResult{
		CycleOK:     cycle.CycleOK,
		AuthorityOK: authority.AuthorityOK,
		Reason:      req.Reason,
	}

	switch {
	case !cycle.CycleOK:
		req.Stage = MoveRejected
		e.txns[txnID] = req
		return result, ErrWouldCycle
	case !authority.AuthorityOK:
		req.Stage = MoveRejected
		e.txns[txnID] = req
		return result, ErrNoAuthority
	case wasRejected:
		// A transaction that has already been rejected is never revived by a
		// later mutation of grants or tree state.
		req.Stage = MoveRejected
		e.txns[txnID] = req
		return result, ErrPrecheckFailed
	default:
		req.Stage = MovePrechecked
		e.txns[txnID] = req
		return result, nil
	}
}

// ExecuteMove switches the parent chain and recomputes the subtree cache.
func (e *ShareMoveAuthzTxn) ExecuteMove(txnID string) (MoveResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	req, ok := e.txns[txnID]
	if !ok {
		return MoveResult{}, ErrTxnNotFound
	}
	if req.Stage == MoveCompleted {
		return MoveResult{}, ErrTxnCompleted
	}
	if req.Stage != MovePrechecked {
		return MoveResult{}, ErrPrecheckRequired
	}

	// A prechecked transaction can become stale if another transaction moved
	// one of its endpoints. Re-evaluate before touching the live tree.
	node, ok := e.nodes[req.ResourceID]
	if !ok || node.ParentID != req.FromParent {
		req.Stage = MoveRejected
		req.Reason = "resource parent changed after precheck"
		e.txns[txnID] = req
		return MoveResult{}, ErrPrecheckFailed
	}
	cycle := e.precheckCycleLocked(req)
	authority := e.precheckAuthorityLocked(req)
	req.CycleChecked = true
	req.CycleOK = cycle.CycleOK
	req.CycleReason = cycle.Reason
	req.AuthorityChecked = true
	req.AuthorityOK = authority.AuthorityOK
	req.AuthorityReason = authority.Reason
	refreshTxnRejection(&req)
	if !cycle.CycleOK {
		req.Stage = MoveRejected
		e.txns[txnID] = req
		return MoveResult{}, ErrWouldCycle
	}
	if !authority.AuthorityOK {
		req.Stage = MoveRejected
		e.txns[txnID] = req
		return MoveResult{}, ErrNoAuthority
	}

	sim, err := e.simulateMovesLocked([]MoveRequest{req})
	if err != nil {
		if errors.Is(err, ErrWouldCycle) || errors.Is(err, ErrNoAuthority) || errors.Is(err, ErrDepthLimit) {
			req.Stage = MoveRejected
			req.Reason = err.Error()
			e.txns[txnID] = req
		}
		return MoveResult{}, err
	}

	affected := append([]string(nil), sim.affected[0]...)
	digests := make(map[string]string, len(affected))
	for _, id := range affected {
		digest, err := chainDigestIn(sim.nodes, id)
		if err != nil {
			return MoveResult{}, err
		}
		digests[id] = digest
	}

	e.nodes = sim.nodes
	e.refreshDigestCacheLocked(affected, digests)
	req.Stage = MoveCompleted
	req.Reason = ""
	req.Affected = append([]string(nil), affected...)
	e.txns[txnID] = req

	return MoveResult{
		TxnID:      req.TxnID,
		ResourceID: req.ResourceID,
		FromParent: req.FromParent,
		ToParent:   req.ToParent,
		Affected:   append([]string(nil), affected...),
		Digests:    cloneStringMap(digests),
	}, nil
}

// SubmitBatch moves many resources as one all-or-nothing transaction.
func (e *ShareMoveAuthzTxn) SubmitBatch(specs []MoveSpec, moverID string) (BatchResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if len(specs) > e.cfg.MaxBatch {
		return BatchResult{}, ErrBatchLimit
	}
	if len(specs) == 0 {
		return BatchResult{}, nil
	}

	startTxn := e.nextTxn
	reqs := make([]MoveRequest, 0, len(specs))
	for _, spec := range specs {
		req, err := e.newMoveRequestLocked(spec.ResourceID, spec.ToParent, moverID)
		if err != nil {
			for i := range reqs {
				delete(e.txns, reqs[i].TxnID)
			}
			e.nextTxn = startTxn
			return BatchResult{}, err
		}
		reqs = append(reqs, req)
	}

	for i := range reqs {
		cycle := e.precheckCycleLocked(reqs[i])
		authority := e.precheckAuthorityLocked(reqs[i])
		reqs[i].CycleChecked = true
		reqs[i].CycleOK = cycle.CycleOK
		reqs[i].CycleReason = cycle.Reason
		reqs[i].AuthorityChecked = true
		reqs[i].AuthorityOK = authority.AuthorityOK
		reqs[i].AuthorityReason = authority.Reason
		refreshTxnRejection(&reqs[i])
	}
	for i := range reqs {
		if !reqs[i].CycleOK || !reqs[i].AuthorityOK {
			e.rejectBatchLocked(reqs)
			return BatchResult{}, ErrBatchRejected
		}
		reqs[i].Stage = MovePrechecked
	}

	sim, err := e.simulateMovesLocked(reqs)
	if err != nil {
		e.rejectBatchLocked(reqs)
		return BatchResult{}, ErrBatchRejected
	}

	digests := make(map[string]string)
	for i := range reqs {
		affected := append([]string(nil), sim.affected[i]...)
		for _, id := range affected {
			digest, digestErr := chainDigestIn(sim.nodes, id)
			if digestErr != nil {
				e.rejectBatchLocked(reqs)
				return BatchResult{}, ErrBatchRejected
			}
			digests[id] = digest
		}
		reqs[i].Affected = affected
		reqs[i].Stage = MoveCompleted
		reqs[i].Reason = ""
	}

	e.nodes = sim.nodes
	allAffected := make([]string, 0, len(digests))
	for id := range digests {
		allAffected = append(allAffected, id)
	}
	e.refreshDigestCacheLocked(allAffected, digests)

	moved := make([]string, 0, len(reqs))
	for _, req := range reqs {
		e.txns[req.TxnID] = cloneMoveRequest(req)
		moved = append(moved, req.ResourceID)
	}
	return BatchResult{Applied: len(moved), Moved: moved}, nil
}

// EffectiveGrants reports whether a principal manages a resource by inheritance.
func (e *ShareMoveAuthzTxn) EffectiveGrants(resourceID, principalID string) (bool, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()

	if _, ok := e.nodes[resourceID]; !ok {
		return false, ErrResourceNotFound
	}
	if isBlank(principalID) {
		return false, ErrInvalidPrincipal
	}
	return effectiveGrantsIn(e.nodes, e.grants, resourceID, principalID)
}

// ChainDigest returns the parent chain digest of one resource.
func (e *ShareMoveAuthzTxn) ChainDigest(resourceID string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	digest, err := chainDigestIn(e.nodes, resourceID)
	if err != nil {
		return "", err
	}
	e.chainCache[resourceID] = digest
	return digest, nil
}

type snapshotData struct {
	Version      int                 `json:"version"`
	Config       ShareConfig         `json:"config"`
	Nodes        []ResourceNode      `json:"nodes"`
	Grants       map[string][]string `json:"grants"`
	Transactions []MoveRequest       `json:"transactions"`
	NextTxn      uint64              `json:"next_txn"`
}

// Snapshot serialises the resource tree, grants and move transactions.
func (e *ShareMoveAuthzTxn) Snapshot() ([]byte, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()

	snap := snapshotData{
		Version: snapshotVersion,
		Config:  e.cfg,
		Nodes:   make([]ResourceNode, 0, len(e.nodes)),
		Grants:  make(map[string][]string),
		NextTxn: e.nextTxn,
	}
	for _, node := range e.nodes {
		snap.Nodes = append(snap.Nodes, node)
	}
	sort.Slice(snap.Nodes, func(i, j int) bool { return snap.Nodes[i].ID < snap.Nodes[j].ID })

	for resourceID, principals := range e.grants {
		list := make([]string, 0, len(principals))
		for principalID := range principals {
			list = append(list, principalID)
		}
		sort.Strings(list)
		snap.Grants[resourceID] = list
	}

	snap.Transactions = make([]MoveRequest, 0, len(e.txns))
	for _, req := range e.txns {
		snap.Transactions = append(snap.Transactions, cloneMoveRequest(req))
	}
	sort.Slice(snap.Transactions, func(i, j int) bool {
		return snap.Transactions[i].TxnID < snap.Transactions[j].TxnID
	})

	return json.Marshal(snap)
}

// Restore reloads a snapshot produced by Snapshot.
func (e *ShareMoveAuthzTxn) Restore(data []byte) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if !validSnapshotConfig(snap.Config) || snap.NextTxn == 0 {
		return ErrBadSnapshot
	}
	cfg := snap.Config
	if len(snap.Nodes) > cfg.MaxNodes {
		return ErrBadSnapshot
	}

	nodes := make(map[string]ResourceNode, len(snap.Nodes))
	for _, node := range snap.Nodes {
		if isBlank(node.ID) || node.Depth < 0 {
			return ErrBadSnapshot
		}
		if _, exists := nodes[node.ID]; exists {
			return ErrBadSnapshot
		}
		nodes[node.ID] = node
	}

	depths := make(map[string]int, len(nodes))
	visiting := make(map[string]bool, len(nodes))
	var depthOf func(string) (int, bool)
	depthOf = func(id string) (int, bool) {
		if depth, ok := depths[id]; ok {
			return depth, true
		}
		if visiting[id] {
			return 0, false
		}
		node, exists := nodes[id]
		if !exists {
			return 0, false
		}
		visiting[id] = true
		depth := 0
		if node.ParentID != "" {
			parentDepth, ok := depthOf(node.ParentID)
			if !ok {
				return 0, false
			}
			depth = parentDepth + 1
		}
		delete(visiting, id)
		depths[id] = depth
		return depth, true
	}
	for id, node := range nodes {
		depth, ok := depthOf(id)
		if !ok || depth != node.Depth || depth > cfg.MaxDepth {
			return ErrBadSnapshot
		}
	}

	grants := make(map[string]map[string]struct{}, len(snap.Grants))
	for resourceID, principals := range snap.Grants {
		if _, ok := nodes[resourceID]; !ok {
			return ErrBadSnapshot
		}
		set := make(map[string]struct{}, len(principals))
		for _, principalID := range principals {
			if isBlank(principalID) {
				return ErrBadSnapshot
			}
			set[principalID] = struct{}{}
		}
		if len(set) > 0 {
			grants[resourceID] = set
		}
	}

	txns := make(map[string]MoveRequest, len(snap.Transactions))
	maxTxn := uint64(0)
	for _, req := range snap.Transactions {
		if isBlank(req.TxnID) || isBlank(req.MoverID) || isBlank(req.ResourceID) || isBlank(req.ToParent) {
			return ErrBadSnapshot
		}
		if !validStage(req.Stage) {
			return ErrBadSnapshot
		}
		if _, exists := txns[req.TxnID]; exists {
			return ErrBadSnapshot
		}
		if _, ok := nodes[req.ResourceID]; !ok {
			return ErrBadSnapshot
		}
		if _, ok := nodes[req.ToParent]; !ok {
			return ErrBadSnapshot
		}
		if req.FromParent != "" {
			if _, ok := nodes[req.FromParent]; !ok {
				return ErrBadSnapshot
			}
		}
		for _, id := range req.Affected {
			if _, ok := nodes[id]; !ok {
				return ErrBadSnapshot
			}
		}
		if n, ok := parseTxnSequence(req.TxnID); ok && n > maxTxn {
			maxTxn = n
		}
		txns[req.TxnID] = cloneMoveRequest(req)
	}
	nextTxn := snap.NextTxn
	if nextTxn <= maxTxn {
		nextTxn = maxTxn + 1
	}
	if nextTxn == 0 {
		nextTxn = 1
	}

	chainCache := make(map[string]string, len(nodes))
	for id := range nodes {
		digest, err := chainDigestIn(nodes, id)
		if err != nil {
			return ErrBadSnapshot
		}
		chainCache[id] = digest
	}

	e.cfg = cfg
	e.nodes = nodes
	e.grants = grants
	e.txns = txns
	e.nextTxn = nextTxn
	e.chainCache = chainCache
	return nil
}

func (e *ShareMoveAuthzTxn) newMoveRequestLocked(resourceID, toParentID, moverID string) (MoveRequest, error) {
	node, ok := e.nodes[resourceID]
	if !ok {
		return MoveRequest{}, ErrResourceNotFound
	}
	if _, ok := e.nodes[toParentID]; !ok {
		return MoveRequest{}, ErrResourceNotFound
	}
	if isBlank(moverID) {
		return MoveRequest{}, ErrInvalidMover
	}
	if node.ParentID == "" {
		return MoveRequest{}, ErrMoveRoot
	}
	if node.ParentID == toParentID {
		return MoveRequest{}, ErrInvalidMove
	}

	txnID := "txn-" + uintToString(e.nextTxn)
	e.nextTxn++
	req := MoveRequest{
		TxnID:      txnID,
		ResourceID: resourceID,
		FromParent: node.ParentID,
		ToParent:   toParentID,
		MoverID:    moverID,
		Stage:      MoveSubmitted,
	}
	e.txns[txnID] = req
	return req, nil
}

func (e *ShareMoveAuthzTxn) precheckCycleLocked(req MoveRequest) PrecheckResult {
	result := PrecheckResult{CycleOK: true}
	visited := make(map[string]struct{})
	for current := req.ToParent; current != ""; {
		if current == req.ResourceID {
			result.CycleOK = false
			result.Reason = "target parent is inside the moved subtree"
			return result
		}
		if _, seen := visited[current]; seen {
			result.CycleOK = false
			result.Reason = "target parent chain is invalid"
			return result
		}
		visited[current] = struct{}{}
		node, ok := e.nodes[current]
		if !ok {
			result.CycleOK = false
			result.Reason = "target parent chain is invalid"
			return result
		}
		current = node.ParentID
	}
	return result
}

func (e *ShareMoveAuthzTxn) precheckAuthorityLocked(req MoveRequest) PrecheckResult {
	result := PrecheckResult{AuthorityOK: true}
	ok, err := effectiveGrantsIn(e.nodes, e.grants, req.ToParent, req.MoverID)
	if err != nil || !ok {
		result.AuthorityOK = false
		result.Reason = "mover has no effective manage grant on target parent"
	}
	return result
}

type simulation struct {
	nodes    map[string]ResourceNode
	affected [][]string
}

func (e *ShareMoveAuthzTxn) simulateMovesLocked(reqs []MoveRequest) (simulation, error) {
	nodes := make(map[string]ResourceNode, len(e.nodes))
	for id, node := range e.nodes {
		nodes[id] = node
	}
	sim := simulation{nodes: nodes, affected: make([][]string, 0, len(reqs))}
	for _, req := range reqs {
		node, ok := nodes[req.ResourceID]
		if !ok {
			return simulation{}, ErrResourceNotFound
		}
		target, ok := nodes[req.ToParent]
		if !ok {
			return simulation{}, ErrResourceNotFound
		}
		subtree, err := collectSubtreeIn(nodes, req.ResourceID)
		if err != nil {
			return simulation{}, err
		}
		for _, id := range subtree {
			if id == req.ToParent {
				return simulation{}, ErrWouldCycle
			}
		}
		hasAuthority, err := effectiveGrantsIn(nodes, e.grants, req.ToParent, req.MoverID)
		if err != nil {
			return simulation{}, err
		}
		if !hasAuthority {
			return simulation{}, ErrNoAuthority
		}

		depthDelta := target.Depth + 1 - node.Depth
		for _, id := range subtree {
			updated := nodes[id]
			updated.Depth += depthDelta
			if updated.Depth > e.cfg.MaxDepth {
				return simulation{}, ErrDepthLimit
			}
			if id == req.ResourceID {
				updated.ParentID = req.ToParent
			}
			nodes[id] = updated
		}
		sim.affected = append(sim.affected, subtree)
	}
	return sim, nil
}

func (e *ShareMoveAuthzTxn) rejectBatchLocked(reqs []MoveRequest) {
	for i := range reqs {
		reqs[i].Stage = MoveRejected
		if reqs[i].Reason == "" {
			reqs[i].Reason = ErrBatchRejected.Error()
		}
		e.txns[reqs[i].TxnID] = cloneMoveRequest(reqs[i])
	}
}

func (e *ShareMoveAuthzTxn) refreshDigestCacheLocked(ids []string, digests map[string]string) {
	for _, id := range ids {
		if digest, ok := digests[id]; ok {
			e.chainCache[id] = digest
		}
	}
}

func effectiveGrantsIn(nodes map[string]ResourceNode, grants map[string]map[string]struct{}, resourceID, principalID string) (bool, error) {
	if _, ok := nodes[resourceID]; !ok {
		return false, ErrResourceNotFound
	}
	if isBlank(principalID) {
		return false, ErrInvalidPrincipal
	}
	visited := make(map[string]struct{})
	for current := resourceID; current != ""; {
		if _, seen := visited[current]; seen {
			return false, ErrBadSnapshot
		}
		visited[current] = struct{}{}
		if principals := grants[current]; principals != nil {
			if _, ok := principals[principalID]; ok {
				return true, nil
			}
		}
		node, ok := nodes[current]
		if !ok {
			return false, ErrBadSnapshot
		}
		current = node.ParentID
	}
	return false, nil
}

func collectSubtreeIn(nodes map[string]ResourceNode, root string) ([]string, error) {
	if _, ok := nodes[root]; !ok {
		return nil, ErrResourceNotFound
	}
	children := make(map[string][]string, len(nodes))
	for id, node := range nodes {
		children[node.ParentID] = append(children[node.ParentID], id)
	}
	seen := make(map[string]struct{})
	stack := []string{root}
	result := make([]string, 0)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if _, ok := seen[id]; ok {
			return nil, ErrBadSnapshot
		}
		seen[id] = struct{}{}
		result = append(result, id)
		stack = append(stack, children[id]...)
	}
	sort.Strings(result)
	return result, nil
}

func chainDigestIn(nodes map[string]ResourceNode, resourceID string) (string, error) {
	if _, ok := nodes[resourceID]; !ok {
		return "", ErrResourceNotFound
	}
	path := make([]string, 0)
	visited := make(map[string]struct{})
	for current := resourceID; current != ""; {
		if _, seen := visited[current]; seen {
			return "", ErrBadSnapshot
		}
		visited[current] = struct{}{}
		node, ok := nodes[current]
		if !ok {
			return "", ErrBadSnapshot
		}
		path = append(path, current)
		current = node.ParentID
	}
	for left, right := 0, len(path)-1; left < right; left, right = left+1, right-1 {
		path[left], path[right] = path[right], path[left]
	}

	hash := sha256.New()
	for _, id := range path {
		hash.Write([]byte{byte(len(id) >> 24), byte(len(id) >> 16), byte(len(id) >> 8), byte(len(id))})
		hash.Write([]byte(id))
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func refreshTxnRejection(req *MoveRequest) {
	reasons := make([]string, 0, 2)
	if req.CycleChecked && !req.CycleOK {
		if req.CycleReason != "" {
			reasons = append(reasons, req.CycleReason)
		} else {
			reasons = append(reasons, ErrWouldCycle.Error())
		}
	}
	if req.AuthorityChecked && !req.AuthorityOK {
		if req.AuthorityReason != "" {
			reasons = append(reasons, req.AuthorityReason)
		} else {
			reasons = append(reasons, ErrNoAuthority.Error())
		}
	}
	req.Reason = strings.Join(reasons, "; ")
}

func cloneMoveRequest(req MoveRequest) MoveRequest {
	req.Affected = append([]string(nil), req.Affected...)
	return req
}

func cloneStringMap(src map[string]string) map[string]string {
	dst := make(map[string]string, len(src))
	for key, value := range src {
		dst[key] = value
	}
	return dst
}

func validStage(stage string) bool {
	switch stage {
	case MoveSubmitted, MovePrechecked, MoveCompleted, MoveRejected:
		return true
	default:
		return false
	}
}

func validSnapshotConfig(cfg ShareConfig) bool {
	return cfg.MaxNodes > 0 && cfg.MaxNodes <= defaultMaxNodes &&
		cfg.MaxBatch > 0 && cfg.MaxBatch <= defaultMaxBatch &&
		cfg.MaxDepth > 0 && cfg.MaxDepth <= defaultMaxDepth
}

func parseTxnSequence(txnID string) (uint64, bool) {
	const prefix = "txn-"
	if !strings.HasPrefix(txnID, prefix) || len(txnID) == len(prefix) {
		return 0, false
	}
	var n uint64
	for _, ch := range txnID[len(prefix):] {
		if ch < '0' || ch > '9' {
			return 0, false
		}
		n = n*10 + uint64(ch-'0')
	}
	return n, true
}

func uintToString(n uint64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}
