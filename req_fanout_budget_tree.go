package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidNodeID       = errors.New("invalid budget node id")
	ErrInvalidAmount       = errors.New("invalid budget amount")
	ErrNodeExists          = errors.New("budget node already exists")
	ErrNodeNotFound        = errors.New("budget node not found")
	ErrNodeSealed          = errors.New("budget node already sealed")
	ErrNodeBusy            = errors.New("budget node still holds child reservations")
	ErrChildrenLimit       = errors.New("child node limit reached")
	ErrNodeLimit           = errors.New("budget tree node limit reached")
	ErrDepthLimit          = errors.New("budget tree depth limit reached")
	ErrInsufficientBudget  = errors.New("parent budget exhausted")
	ErrNoParent            = errors.New("root node has no parent to reserve from")
	ErrReservationSettled  = errors.New("reservation already settled")
	ErrReservationNotFound = errors.New("reservation epoch not found")
	ErrReservationTooLarge = errors.New("reservation exceeds per-call cap")
	ErrBadSnapshot         = errors.New("malformed budget tree snapshot")
)

// Node lifecycle states reported by the tree.
const (
	NodeStateAvailable = "available"
	NodeStateReserved  = "reserved"
	NodeStateRunning   = "running"
	NodeStateSettled   = "settled"
	NodeStateSealed    = "sealed"
)

// ReservationEpoch states.
const (
	ReservationStateReserved = "reserved"
	ReservationStateSettled  = "settled"
	ReservationStateReturned = "returned"
)

// Tree states.
const (
	TreeStateActive  = "active"
	TreeStateSealing = "sealing"
	TreeStateSealed  = "sealed"
)

// BudgetConfig carries the hard caps of one budget tree.
type BudgetConfig struct {
	MaxNodes         int
	MaxChildren      int
	MaxDepth         int
	MaxReserveAmount int64
}

// CallBudgetNode is one node of a request fan-out budget tree.
type CallBudgetNode struct {
	ID       string
	ParentID string
	Depth    int
	Budget   int64
	Held     int64
	Consumed int64
	Sealed   bool
	State    string
	Children []string
}

// ReservationEpoch is one quota hold raised by a child against its parent.
type ReservationEpoch struct {
	NodeID   string
	ParentID string
	Epoch    int64
	Amount   int64
	Used     int64
	State    string
}

// SealReport is the outcome of sealing one node or the whole tree.
type SealReport struct {
	NodeID    string
	Sealed    int
	TreeState string
}

// ReqFanoutBudgetTree owns the quota tree of one inbound request.
type ReqFanoutBudgetTree struct {
	mu           sync.Mutex
	cfg          BudgetConfig
	nodes        map[string]*CallBudgetNode
	reservations map[string][]*ReservationEpoch
	rootID       string
	nextEpoch    int64
}

type budgetTreeSnapshot struct {
	Version      int                         `json:"version"`
	RootID       string                      `json:"root"`
	NextEpoch    int64                       `json:"next_epoch"`
	Nodes        []budgetNodeSnapshot        `json:"nodes"`
	Reservations []budgetReservationSnapshot `json:"reservations"`
}

type budgetNodeSnapshot struct {
	ID       string   `json:"id"`
	ParentID string   `json:"parent_id"`
	Depth    int      `json:"depth"`
	Budget   int64    `json:"budget"`
	Held     int64    `json:"held"`
	Consumed int64    `json:"consumed"`
	Sealed   bool     `json:"sealed"`
	Children []string `json:"children"`
}

type budgetReservationSnapshot struct {
	NodeID   string `json:"node_id"`
	ParentID string `json:"parent_id"`
	Epoch    int64  `json:"epoch"`
	Amount   int64  `json:"amount"`
	Used     int64  `json:"used"`
	State    string `json:"state"`
}

// NewReqFanoutBudgetTree creates an empty tree with the given caps.
func NewReqFanoutBudgetTree(cfg BudgetConfig) *ReqFanoutBudgetTree {
	return &ReqFanoutBudgetTree{
		cfg:          cfg,
		nodes:        make(map[string]*CallBudgetNode),
		reservations: make(map[string][]*ReservationEpoch),
	}
}

// Config returns the caps the tree was built with.
func (t *ReqFanoutBudgetTree) Config() BudgetConfig {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cfg
}

// CreateRoot creates the funding node of the tree.
func (t *ReqFanoutBudgetTree) CreateRoot(rootID string, budget int64) (CallBudgetNode, error) {
	if !validNodeID(rootID) {
		return CallBudgetNode{}, ErrInvalidNodeID
	}
	if budget <= 0 {
		return CallBudgetNode{}, ErrInvalidAmount
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.rootID != "" {
		return CallBudgetNode{}, ErrNodeExists
	}
	if _, ok := t.nodes[rootID]; ok {
		return CallBudgetNode{}, ErrNodeExists
	}
	if t.cfg.MaxNodes > 0 && len(t.nodes)+1 > t.cfg.MaxNodes {
		return CallBudgetNode{}, ErrNodeLimit
	}

	node := &CallBudgetNode{
		ID:       rootID,
		Depth:    0,
		Budget:   budget,
		State:    NodeStateAvailable,
		Children: []string{},
	}
	t.nodes[rootID] = node
	t.rootID = rootID
	return copyNode(node), nil
}

// AddChild attaches a new branch node below parentID.
func (t *ReqFanoutBudgetTree) AddChild(parentID, childID string) (CallBudgetNode, error) {
	if !validNodeID(parentID) || !validNodeID(childID) {
		return CallBudgetNode{}, ErrInvalidNodeID
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	parent, ok := t.nodes[parentID]
	if !ok {
		return CallBudgetNode{}, ErrNodeNotFound
	}
	if parent.Sealed {
		return CallBudgetNode{}, ErrNodeSealed
	}
	if _, ok := t.nodes[childID]; ok {
		return CallBudgetNode{}, ErrNodeExists
	}
	if t.cfg.MaxChildren > 0 && len(parent.Children) >= t.cfg.MaxChildren {
		return CallBudgetNode{}, ErrChildrenLimit
	}
	if t.cfg.MaxNodes > 0 && len(t.nodes)+1 > t.cfg.MaxNodes {
		return CallBudgetNode{}, ErrNodeLimit
	}
	depth := parent.Depth + 1
	if t.cfg.MaxDepth > 0 && depth > t.cfg.MaxDepth {
		return CallBudgetNode{}, ErrDepthLimit
	}

	node := &CallBudgetNode{
		ID:       childID,
		ParentID: parentID,
		Depth:    depth,
		State:    NodeStateAvailable,
		Children: []string{},
	}
	t.nodes[childID] = node
	parent.Children = append(parent.Children, childID)
	return copyNode(node), nil
}

// Reserve raises a new reservation on nodeID against its parent.
func (t *ReqFanoutBudgetTree) Reserve(nodeID string, amount int64) (ReservationEpoch, error) {
	if !validNodeID(nodeID) {
		return ReservationEpoch{}, ErrInvalidNodeID
	}
	if amount <= 0 {
		return ReservationEpoch{}, ErrInvalidAmount
	}
	if t.cfg.MaxReserveAmount > 0 && amount > t.cfg.MaxReserveAmount {
		return ReservationEpoch{}, ErrReservationTooLarge
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	node, ok := t.nodes[nodeID]
	if !ok {
		return ReservationEpoch{}, ErrNodeNotFound
	}
	if node.ParentID == "" {
		return ReservationEpoch{}, ErrNoParent
	}
	parent, ok := t.nodes[node.ParentID]
	if !ok {
		return ReservationEpoch{}, ErrNodeNotFound
	}
	if node.Sealed || parent.Sealed {
		return ReservationEpoch{}, ErrNodeSealed
	}
	if parent.Budget < amount {
		return ReservationEpoch{}, ErrInsufficientBudget
	}
	if t.nextEpoch == int64(^uint64(0)>>1) {
		return ReservationEpoch{}, ErrReservationTooLarge
	}

	t.nextEpoch++
	parent.Budget -= amount
	node.Budget += amount
	node.Held += amount
	reservation := &ReservationEpoch{
		NodeID:   nodeID,
		ParentID: parent.ID,
		Epoch:    t.nextEpoch,
		Amount:   amount,
		State:    ReservationStateReserved,
	}
	t.reservations[nodeID] = append(t.reservations[nodeID], reservation)
	t.refreshNodeState(node)
	t.refreshNodeState(parent)
	return copyReservation(reservation), nil
}

// RetryReservation adds quota to an existing reservation epoch.
func (t *ReqFanoutBudgetTree) RetryReservation(nodeID string, epoch, extra int64) (ReservationEpoch, error) {
	if !validNodeID(nodeID) {
		return ReservationEpoch{}, ErrInvalidNodeID
	}
	if extra <= 0 {
		return ReservationEpoch{}, ErrInvalidAmount
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	node, ok := t.nodes[nodeID]
	if !ok {
		return ReservationEpoch{}, ErrNodeNotFound
	}
	reservation := t.findReservation(nodeID, epoch)
	if reservation == nil {
		return ReservationEpoch{}, ErrReservationNotFound
	}
	if reservation.State != ReservationStateReserved {
		return ReservationEpoch{}, ErrReservationSettled
	}

	parent, ok := t.nodes[reservation.ParentID]
	if !ok {
		return ReservationEpoch{}, ErrNodeNotFound
	}
	if node.Sealed || parent.Sealed {
		return ReservationEpoch{}, ErrNodeSealed
	}
	if extra > int64(^uint64(0)>>1)-reservation.Amount {
		return ReservationEpoch{}, ErrReservationTooLarge
	}
	newAmount := reservation.Amount + extra
	if t.cfg.MaxReserveAmount > 0 && newAmount > t.cfg.MaxReserveAmount {
		return ReservationEpoch{}, ErrReservationTooLarge
	}
	if parent.Budget < extra {
		return ReservationEpoch{}, ErrInsufficientBudget
	}

	parent.Budget -= extra
	node.Budget += extra
	node.Held += extra
	reservation.Amount = newAmount
	t.refreshNodeState(node)
	t.refreshNodeState(parent)
	return copyReservation(reservation), nil
}

// SettleReservation closes one reservation epoch with the amount actually used.
func (t *ReqFanoutBudgetTree) SettleReservation(nodeID string, epoch, used int64) (ReservationEpoch, error) {
	if !validNodeID(nodeID) {
		return ReservationEpoch{}, ErrInvalidNodeID
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	node, ok := t.nodes[nodeID]
	if !ok {
		return ReservationEpoch{}, ErrNodeNotFound
	}
	reservation := t.findReservation(nodeID, epoch)
	if reservation == nil {
		return ReservationEpoch{}, ErrReservationNotFound
	}
	if reservation.State != ReservationStateReserved {
		return ReservationEpoch{}, ErrReservationSettled
	}
	if used < 0 || used > reservation.Amount {
		return ReservationEpoch{}, ErrInvalidAmount
	}
	if t.hasBusyChildren(nodeID) {
		return ReservationEpoch{}, ErrNodeBusy
	}

	parent, ok := t.nodes[reservation.ParentID]
	if !ok {
		return ReservationEpoch{}, ErrNodeNotFound
	}
	unused := reservation.Amount - used
	parent.Budget += unused
	removeNodeBudget(node, reservation.Amount)
	node.Held -= reservation.Amount
	node.Consumed += used
	reservation.Used = used
	reservation.State = ReservationStateSettled
	t.refreshNodeState(node)
	t.refreshNodeState(parent)
	return copyReservation(reservation), nil
}

// ReturnReservation returns the whole reservation amount to the parent.
func (t *ReqFanoutBudgetTree) ReturnReservation(nodeID string, epoch int64) (ReservationEpoch, error) {
	if !validNodeID(nodeID) {
		return ReservationEpoch{}, ErrInvalidNodeID
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	node, ok := t.nodes[nodeID]
	if !ok {
		return ReservationEpoch{}, ErrNodeNotFound
	}
	reservation := t.findReservation(nodeID, epoch)
	if reservation == nil {
		return ReservationEpoch{}, ErrReservationNotFound
	}
	if reservation.State != ReservationStateReserved {
		return ReservationEpoch{}, ErrReservationSettled
	}
	if t.hasBusyChildren(nodeID) {
		return ReservationEpoch{}, ErrNodeBusy
	}

	parent, ok := t.nodes[reservation.ParentID]
	if !ok {
		return ReservationEpoch{}, ErrNodeNotFound
	}
	parent.Budget += reservation.Amount
	removeNodeBudget(node, reservation.Amount)
	node.Held -= reservation.Amount
	reservation.Used = 0
	reservation.State = ReservationStateReturned
	t.refreshNodeState(node)
	t.refreshNodeState(parent)
	return copyReservation(reservation), nil
}

// Seal freezes nodeID and every descendant against new branches.
func (t *ReqFanoutBudgetTree) Seal(nodeID string) (SealReport, error) {
	if !validNodeID(nodeID) {
		return SealReport{}, ErrInvalidNodeID
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sealLocked(nodeID)
}

// SealTree seals the root and therefore the whole tree.
func (t *ReqFanoutBudgetTree) SealTree() (SealReport, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.rootID == "" {
		return SealReport{}, ErrNodeNotFound
	}
	return t.sealLocked(t.rootID)
}

func (t *ReqFanoutBudgetTree) sealLocked(nodeID string) (SealReport, error) {
	root, ok := t.nodes[nodeID]
	if !ok {
		return SealReport{}, ErrNodeNotFound
	}
	if root.Sealed {
		return SealReport{}, ErrNodeSealed
	}

	sealed := 0
	var walk func(*CallBudgetNode)
	walk = func(node *CallBudgetNode) {
		if !node.Sealed {
			node.Sealed = true
			node.State = NodeStateSealed
			sealed++
		}
		for _, childID := range node.Children {
			if child, exists := t.nodes[childID]; exists {
				walk(child)
			}
		}
	}
	walk(root)

	return SealReport{
		NodeID:    nodeID,
		Sealed:    sealed,
		TreeState: t.treeStateLocked(),
	}, nil
}

// Balance returns the quota still available at nodeID.
func (t *ReqFanoutBudgetTree) Balance(nodeID string) (int64, error) {
	if !validNodeID(nodeID) {
		return 0, ErrInvalidNodeID
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	node, ok := t.nodes[nodeID]
	if !ok {
		return 0, ErrNodeNotFound
	}
	return node.Budget, nil
}

// NodeState returns a copy of one node record.
func (t *ReqFanoutBudgetTree) NodeState(nodeID string) (CallBudgetNode, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	node, ok := t.nodes[nodeID]
	if !ok {
		return CallBudgetNode{}, false
	}
	t.refreshNodeState(node)
	return copyNode(node), true
}

// Children lists the direct children of nodeID in attach order.
func (t *ReqFanoutBudgetTree) Children(nodeID string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()

	node, ok := t.nodes[nodeID]
	if !ok {
		return nil
	}
	return append([]string{}, node.Children...)
}

// Reservations lists the reservations raised on nodeID in epoch order.
func (t *ReqFanoutBudgetTree) Reservations(nodeID string) []ReservationEpoch {
	t.mu.Lock()
	defer t.mu.Unlock()

	stored := t.reservations[nodeID]
	if len(stored) == 0 {
		return nil
	}
	results := make([]ReservationEpoch, 0, len(stored))
	for _, reservation := range stored {
		results = append(results, copyReservation(reservation))
	}
	sort.Slice(results, func(i, j int) bool {
		return results[i].Epoch < results[j].Epoch
	})
	return results
}

// TreeState reports active, sealing or sealed.
func (t *ReqFanoutBudgetTree) TreeState() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.treeStateLocked()
}

// NodeCount returns the number of nodes currently in the tree.
func (t *ReqFanoutBudgetTree) NodeCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.nodes)
}

// Export serialises the tree for recovery.
func (t *ReqFanoutBudgetTree) Export() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	snapshot := budgetTreeSnapshot{
		Version:      1,
		RootID:       t.rootID,
		NextEpoch:    t.nextEpoch,
		Nodes:        []budgetNodeSnapshot{},
		Reservations: []budgetReservationSnapshot{},
	}

	if t.rootID != "" {
		var appendNode func(string)
		appendNode = func(nodeID string) {
			node, ok := t.nodes[nodeID]
			if !ok {
				return
			}
			snapshot.Nodes = append(snapshot.Nodes, budgetNodeSnapshot{
				ID:       node.ID,
				ParentID: node.ParentID,
				Depth:    node.Depth,
				Budget:   node.Budget,
				Held:     node.Held,
				Consumed: node.Consumed,
				Sealed:   node.Sealed,
				Children: append([]string{}, node.Children...),
			})
			for _, childID := range node.Children {
				appendNode(childID)
			}
		}
		appendNode(t.rootID)
	}

	for _, reservations := range t.reservations {
		for _, reservation := range reservations {
			snapshot.Reservations = append(snapshot.Reservations, budgetReservationSnapshot{
				NodeID:   reservation.NodeID,
				ParentID: reservation.ParentID,
				Epoch:    reservation.Epoch,
				Amount:   reservation.Amount,
				Used:     reservation.Used,
				State:    reservation.State,
			})
		}
	}
	sort.Slice(snapshot.Reservations, func(i, j int) bool {
		return snapshot.Reservations[i].Epoch < snapshot.Reservations[j].Epoch
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the tree with a snapshot payload.
func (t *ReqFanoutBudgetTree) Restore(data []byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	var snapshot budgetTreeSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	nodes, reservations, rootID, nextEpoch, ok := restoreSnapshot(snapshot, t.cfg)
	if !ok {
		return ErrBadSnapshot
	}

	t.nodes = nodes
	t.reservations = reservations
	t.rootID = rootID
	t.nextEpoch = nextEpoch
	return nil
}

func restoreSnapshot(snapshot budgetTreeSnapshot, cfg BudgetConfig) (map[string]*CallBudgetNode, map[string][]*ReservationEpoch, string, int64, bool) {
	if snapshot.Version != 1 || snapshot.NextEpoch < 0 {
		return nil, nil, "", 0, false
	}
	if snapshot.RootID == "" {
		if len(snapshot.Nodes) != 0 || len(snapshot.Reservations) != 0 || snapshot.NextEpoch != 0 {
			return nil, nil, "", 0, false
		}
		return make(map[string]*CallBudgetNode), make(map[string][]*ReservationEpoch), "", 0, true
	}
	if len(snapshot.Nodes) == 0 {
		return nil, nil, "", 0, false
	}
	if cfg.MaxNodes > 0 && len(snapshot.Nodes) > cfg.MaxNodes {
		return nil, nil, "", 0, false
	}

	nodes := make(map[string]*CallBudgetNode, len(snapshot.Nodes))
	for _, saved := range snapshot.Nodes {
		if !validNodeID(saved.ID) || saved.ID == snapshot.RootID && saved.ParentID != "" {
			return nil, nil, "", 0, false
		}
		if _, exists := nodes[saved.ID]; exists {
			return nil, nil, "", 0, false
		}
		if saved.Depth < 0 || saved.Budget < 0 || saved.Held < 0 || saved.Consumed < 0 {
			return nil, nil, "", 0, false
		}
		children := append([]string{}, saved.Children...)
		if children == nil {
			children = []string{}
		}
		seenChildren := make(map[string]struct{}, len(children))
		for _, childID := range children {
			if !validNodeID(childID) {
				return nil, nil, "", 0, false
			}
			if _, exists := seenChildren[childID]; exists {
				return nil, nil, "", 0, false
			}
			seenChildren[childID] = struct{}{}
		}
		nodes[saved.ID] = &CallBudgetNode{
			ID:       saved.ID,
			ParentID: saved.ParentID,
			Depth:    saved.Depth,
			Budget:   saved.Budget,
			Held:     saved.Held,
			Consumed: saved.Consumed,
			Sealed:   saved.Sealed,
			Children: children,
		}
	}

	root, ok := nodes[snapshot.RootID]
	if !ok || root.ParentID != "" || root.Depth != 0 {
		return nil, nil, "", 0, false
	}
	expectedChildren := make(map[string]map[string]struct{}, len(nodes))
	parentless := 0
	for nodeID, node := range nodes {
		if node.ParentID == "" {
			parentless++
			if nodeID != snapshot.RootID {
				return nil, nil, "", 0, false
			}
			continue
		}
		parent, exists := nodes[node.ParentID]
		if !exists {
			return nil, nil, "", 0, false
		}
		if node.Depth != parent.Depth+1 {
			return nil, nil, "", 0, false
		}
		if cfg.MaxDepth > 0 && node.Depth > cfg.MaxDepth {
			return nil, nil, "", 0, false
		}
		if expectedChildren[node.ParentID] == nil {
			expectedChildren[node.ParentID] = make(map[string]struct{})
		}
		expectedChildren[node.ParentID][nodeID] = struct{}{}
	}
	if parentless != 1 {
		return nil, nil, "", 0, false
	}
	for nodeID, node := range nodes {
		if cfg.MaxChildren > 0 && len(node.Children) > cfg.MaxChildren {
			return nil, nil, "", 0, false
		}
		expected := expectedChildren[nodeID]
		if len(expected) != len(node.Children) {
			return nil, nil, "", 0, false
		}
		for childID := range expected {
			if _, exists := nodes[childID]; !exists {
				return nil, nil, "", 0, false
			}
			found := false
			for _, listed := range node.Children {
				if listed == childID {
					found = true
					break
				}
			}
			if !found {
				return nil, nil, "", 0, false
			}
		}
	}

	visited := make(map[string]bool, len(nodes))
	var visit func(*CallBudgetNode) bool
	visit = func(node *CallBudgetNode) bool {
		if visited[node.ID] {
			return false
		}
		visited[node.ID] = true
		for _, childID := range node.Children {
			child := nodes[childID]
			if node.Sealed && !child.Sealed {
				return false
			}
			if !visit(child) {
				return false
			}
		}
		return true
	}
	if !visit(root) || len(visited) != len(nodes) {
		return nil, nil, "", 0, false
	}

	reservations := make(map[string][]*ReservationEpoch, len(nodes))
	var maxEpoch int64
	seenEpochs := make(map[int64]struct{}, len(snapshot.Reservations))
	held := make(map[string]int64, len(nodes))
	consumed := make(map[string]int64, len(nodes))
	for _, saved := range snapshot.Reservations {
		node, exists := nodes[saved.NodeID]
		if !exists || node.ParentID == "" || saved.ParentID != node.ParentID {
			return nil, nil, "", 0, false
		}
		if saved.Epoch <= 0 || saved.Amount <= 0 || saved.Used < 0 || saved.Used > saved.Amount {
			return nil, nil, "", 0, false
		}
		if cfg.MaxReserveAmount > 0 && saved.Amount > cfg.MaxReserveAmount {
			return nil, nil, "", 0, false
		}
		if _, duplicate := seenEpochs[saved.Epoch]; duplicate {
			return nil, nil, "", 0, false
		}
		seenEpochs[saved.Epoch] = struct{}{}
		switch saved.State {
		case ReservationStateReserved:
			if saved.Used != 0 {
				return nil, nil, "", 0, false
			}
			held[saved.NodeID] += saved.Amount
		case ReservationStateSettled, ReservationStateReturned:
			consumed[saved.NodeID] += saved.Used
		default:
			return nil, nil, "", 0, false
		}
		if saved.Epoch > maxEpoch {
			maxEpoch = saved.Epoch
		}
		reservation := &ReservationEpoch{
			NodeID:   saved.NodeID,
			ParentID: saved.ParentID,
			Epoch:    saved.Epoch,
			Amount:   saved.Amount,
			Used:     saved.Used,
			State:    saved.State,
		}
		reservations[saved.NodeID] = append(reservations[saved.NodeID], reservation)
	}
	if snapshot.NextEpoch < maxEpoch {
		return nil, nil, "", 0, false
	}
	for nodeID, node := range nodes {
		if node.Held != held[nodeID] || node.Consumed != consumed[nodeID] {
			return nil, nil, "", 0, false
		}
		sort.Slice(reservations[nodeID], func(i, j int) bool {
			return reservations[nodeID][i].Epoch < reservations[nodeID][j].Epoch
		})
		node.State = NodeStateAvailable
	}

	restoredTree := &ReqFanoutBudgetTree{
		cfg:          cfg,
		nodes:        nodes,
		reservations: reservations,
		rootID:       snapshot.RootID,
		nextEpoch:    snapshot.NextEpoch,
	}
	for _, node := range nodes {
		restoredTree.refreshNodeState(node)
	}
	return nodes, reservations, snapshot.RootID, snapshot.NextEpoch, true
}

func validNodeID(nodeID string) bool {
	return strings.TrimSpace(nodeID) != ""
}

func copyNode(node *CallBudgetNode) CallBudgetNode {
	clone := *node
	clone.Children = append([]string{}, node.Children...)
	if clone.Children == nil {
		clone.Children = []string{}
	}
	return clone
}

func copyReservation(reservation *ReservationEpoch) ReservationEpoch {
	return *reservation
}

func removeNodeBudget(node *CallBudgetNode, amount int64) {
	if node.Budget <= amount {
		node.Budget = 0
		return
	}
	node.Budget -= amount
}

func (t *ReqFanoutBudgetTree) findReservation(nodeID string, epoch int64) *ReservationEpoch {
	for _, reservation := range t.reservations[nodeID] {
		if reservation.Epoch == epoch {
			return reservation
		}
	}
	return nil
}

func (t *ReqFanoutBudgetTree) hasBusyChildren(nodeID string) bool {
	node, ok := t.nodes[nodeID]
	if !ok {
		return false
	}
	for _, childID := range node.Children {
		for _, reservation := range t.reservations[childID] {
			if reservation.State == ReservationStateReserved {
				return true
			}
		}
	}
	return false
}

func (t *ReqFanoutBudgetTree) refreshNodeState(node *CallBudgetNode) {
	if node == nil {
		return
	}
	if node.Sealed {
		node.State = NodeStateSealed
		return
	}

	outstandingInbound := false
	ownReservations := t.reservations[node.ID]
	for _, reservation := range ownReservations {
		if reservation.State == ReservationStateReserved {
			outstandingInbound = true
			break
		}
	}

	outstandingOutbound := false
	hasHistory := len(ownReservations) > 0
	for _, childID := range node.Children {
		childReservations := t.reservations[childID]
		if len(childReservations) > 0 {
			hasHistory = true
		}
		for _, reservation := range childReservations {
			if reservation.State == ReservationStateReserved {
				outstandingOutbound = true
				break
			}
		}
	}

	switch {
	case outstandingOutbound:
		node.State = NodeStateRunning
	case outstandingInbound:
		node.State = NodeStateReserved
	case hasHistory:
		node.State = NodeStateSettled
	default:
		node.State = NodeStateAvailable
	}
}

func (t *ReqFanoutBudgetTree) treeStateLocked() string {
	if t.rootID == "" {
		return TreeStateActive
	}
	root, ok := t.nodes[t.rootID]
	if !ok || !root.Sealed {
		return TreeStateActive
	}
	for _, reservations := range t.reservations {
		for _, reservation := range reservations {
			if reservation.State == ReservationStateReserved {
				return TreeStateSealing
			}
		}
	}
	return TreeStateSealed
}
