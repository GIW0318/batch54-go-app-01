package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidWave    = errors.New("invalid picking wave")
	ErrWaveExists     = errors.New("picking wave already exists")
	ErrWaveNotFound   = errors.New("picking wave not found")
	ErrWaveLimit      = errors.New("picking wave limit reached")
	ErrInvalidOrder   = errors.New("invalid order reference")
	ErrOrderAssigned  = errors.New("order already belongs to a wave")
	ErrWaveNotOpen    = errors.New("picking wave does not accept new orders")
	ErrCutoffPassed   = errors.New("wave cutoff already passed")
	ErrZoneMismatch   = errors.New("order zone does not match the wave zone")
	ErrWaveFull       = errors.New("picking wave order limit reached")
	ErrSlotBudget     = errors.New("pick slot budget exhausted")
	ErrBelowMinPick   = errors.New("wave is below the minimum pick quantity")
	ErrWaveState      = errors.New("picking wave state conflict")
	ErrOrderNotMember = errors.New("order is not a member of the wave")
	ErrInvalidPick    = errors.New("invalid pick quantity")
	ErrPickOverflow   = errors.New("pick quantity exceeds the order line count")
	ErrBadSnapshot    = errors.New("malformed wave snapshot")
)

// Wave states.
const (
	WaveStateOpen       = "open"
	WaveStateSealed     = "sealed"
	WaveStatePicking    = "picking"
	WaveStateReviewing  = "reviewing"
	WaveStateHandedOver = "handed_over"
)

// WaveConfig carries the hard caps of the assigner.
type WaveConfig struct {
	MaxOrdersPerWave int
	MaxWaves         int
	SlotsPerWave     int
	MinPickOrders    int
}

// OrderRef is the order shape a wave can accept.
type OrderRef struct {
	ID    string
	Zone  string
	Lines int
	Slots int
}

// Wave is the externally visible state of one picking wave.
type Wave struct {
	ID              string
	ZoneID          string
	State           string
	Cutoff          time.Time
	Members         []string
	SlotLimit       int
	SlotsUsed       int
	PickedLines     int
	TotalLines      int
	SealedAt        time.Time
	Revision        int
	SnapshotMembers []string
	SnapshotSlots   int
}

// WaveAssignment records where one order currently lives.
type WaveAssignment struct {
	WaveID   string
	OrderID  string
	JoinedAt time.Time
}

// SlotBudget reports the pick slot budget of one wave.
type SlotBudget struct {
	WaveID    string
	Limit     int
	Used      int
	Remaining int
}

// FulfillWaveAssigner owns waves, memberships and pick slot budgets.
type FulfillWaveAssigner struct {
	mu          sync.Mutex
	cfg         WaveConfig
	now         time.Time
	waves       map[string]*waveRecord
	assignments map[string]string
}

type waveRecord struct {
	wave   *Wave
	orders map[string]OrderRef
	picked map[string]int
}

// NewFulfillWaveAssigner creates an empty assigner with the given caps.
func NewFulfillWaveAssigner(cfg WaveConfig) *FulfillWaveAssigner {
	return &FulfillWaveAssigner{
		cfg:         cfg,
		waves:       make(map[string]*waveRecord),
		assignments: make(map[string]string),
	}
}

// Config returns the caps the assigner was built with.
func (a *FulfillWaveAssigner) Config() WaveConfig {
	return a.cfg
}

// SetNow moves the assigner clock used for cutoffs.
func (a *FulfillWaveAssigner) SetNow(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

// OpenWave creates an open picking wave for one zone and cutoff.
func (a *FulfillWaveAssigner) OpenWave(waveID, zoneID string, cutoff time.Time) (Wave, error) {
	return Wave{}, errNotImplemented
}

// JoinOrder attaches one order to an open wave before its cutoff.
func (a *FulfillWaveAssigner) JoinOrder(waveID string, order OrderRef) (WaveAssignment, error) {
	return WaveAssignment{}, errNotImplemented
}

// SealWave freezes the member list and pick slot budget of a wave.
func (a *FulfillWaveAssigner) SealWave(waveID string) (Wave, error) {
	return Wave{}, errNotImplemented
}

// RecordPick records picked lines for one member order.
func (a *FulfillWaveAssigner) RecordPick(waveID, orderID string, lines int) (Wave, error) {
	return Wave{}, errNotImplemented
}

// LeaveOrder removes a whole order from a sealed or picking wave.
func (a *FulfillWaveAssigner) LeaveOrder(waveID, orderID, reason string) (Wave, error) {
	return Wave{}, errNotImplemented
}

// ReopenWave moves a reviewing wave back to picking without changing members.
func (a *FulfillWaveAssigner) ReopenWave(waveID string) (Wave, error) {
	return Wave{}, errNotImplemented
}

// CloseWave hands a reviewing wave over to the next station.
func (a *FulfillWaveAssigner) CloseWave(waveID string) (Wave, error) {
	return Wave{}, errNotImplemented
}

// WaveState returns a copy of one wave record.
func (a *FulfillWaveAssigner) WaveState(waveID string) (Wave, bool) {
	return Wave{}, false
}

// WaveMembers lists the member orders of one wave in join order.
func (a *FulfillWaveAssigner) WaveMembers(waveID string) []string {
	return nil
}

// SlotBudget returns the pick slot budget of one wave.
func (a *FulfillWaveAssigner) SlotBudget(waveID string) (SlotBudget, error) {
	return SlotBudget{}, errNotImplemented
}

// OrderAssignment returns the unfinished wave an order belongs to.
func (a *FulfillWaveAssigner) OrderAssignment(orderID string) (WaveAssignment, bool) {
	return WaveAssignment{}, false
}

// Export serialises waves, memberships and assignments for recovery.
func (a *FulfillWaveAssigner) Export() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the assigner content with a snapshot payload.
func (a *FulfillWaveAssigner) Restore(data []byte) error {
	return errNotImplemented
}
