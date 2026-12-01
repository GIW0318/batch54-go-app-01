package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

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
	return t.cfg
}

// CreateRoot creates the funding node of the tree.
func (t *ReqFanoutBudgetTree) CreateRoot(rootID string, budget int64) (CallBudgetNode, error) {
	return CallBudgetNode{}, errNotImplemented
}

// AddChild attaches a new branch node below parentID.
func (t *ReqFanoutBudgetTree) AddChild(parentID, childID string) (CallBudgetNode, error) {
	return CallBudgetNode{}, errNotImplemented
}

// Reserve raises a new reservation on nodeID against its parent.
func (t *ReqFanoutBudgetTree) Reserve(nodeID string, amount int64) (ReservationEpoch, error) {
	return ReservationEpoch{}, errNotImplemented
}

// RetryReservation adds quota to an existing reservation epoch.
func (t *ReqFanoutBudgetTree) RetryReservation(nodeID string, epoch, extra int64) (ReservationEpoch, error) {
	return ReservationEpoch{}, errNotImplemented
}

// SettleReservation closes one reservation epoch with the amount actually used.
func (t *ReqFanoutBudgetTree) SettleReservation(nodeID string, epoch, used int64) (ReservationEpoch, error) {
	return ReservationEpoch{}, errNotImplemented
}

// ReturnReservation returns the whole reservation amount to the parent.
func (t *ReqFanoutBudgetTree) ReturnReservation(nodeID string, epoch int64) (ReservationEpoch, error) {
	return ReservationEpoch{}, errNotImplemented
}

// Seal freezes nodeID and every descendant against new branches.
func (t *ReqFanoutBudgetTree) Seal(nodeID string) (SealReport, error) {
	return SealReport{}, errNotImplemented
}

// SealTree seals the root and therefore the whole tree.
func (t *ReqFanoutBudgetTree) SealTree() (SealReport, error) {
	return SealReport{}, errNotImplemented
}

// Balance returns the quota still available at nodeID.
func (t *ReqFanoutBudgetTree) Balance(nodeID string) (int64, error) {
	return 0, errNotImplemented
}

// NodeState returns a copy of one node record.
func (t *ReqFanoutBudgetTree) NodeState(nodeID string) (CallBudgetNode, bool) {
	return CallBudgetNode{}, false
}

// Children lists the direct children of nodeID in attach order.
func (t *ReqFanoutBudgetTree) Children(nodeID string) []string {
	return nil
}

// Reservations lists the reservations raised on nodeID in epoch order.
func (t *ReqFanoutBudgetTree) Reservations(nodeID string) []ReservationEpoch {
	return nil
}

// TreeState reports active, sealing or sealed.
func (t *ReqFanoutBudgetTree) TreeState() string {
	return ""
}

// NodeCount returns the number of nodes currently in the tree.
func (t *ReqFanoutBudgetTree) NodeCount() int {
	return 0
}

// Export serialises the tree for recovery.
func (t *ReqFanoutBudgetTree) Export() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the tree with a snapshot payload.
func (t *ReqFanoutBudgetTree) Restore(data []byte) error {
	return errNotImplemented
}
