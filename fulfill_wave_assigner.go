package task

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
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
	assignments map[string]WaveAssignment
}

type waveRecord struct {
	wave   *Wave
	orders map[string]OrderRef
	picked map[string]int
}

const snapshotVersion = 1

type snapshotFile struct {
	Version     int                       `json:"version"`
	Config      WaveConfig                `json:"config"`
	Waves       []snapshotWaveRecord      `json:"waves"`
	Assignments map[string]WaveAssignment `json:"assignments"`
}

type snapshotWaveRecord struct {
	Wave   Wave                `json:"wave"`
	Orders map[string]OrderRef `json:"orders"`
	Picked map[string]int      `json:"picked"`
}

// NewFulfillWaveAssigner creates an empty assigner with the given caps.
func NewFulfillWaveAssigner(cfg WaveConfig) *FulfillWaveAssigner {
	return &FulfillWaveAssigner{
		cfg:         cfg,
		waves:       make(map[string]*waveRecord),
		assignments: make(map[string]WaveAssignment),
	}
}

// Config returns the caps the assigner was built with.
func (a *FulfillWaveAssigner) Config() WaveConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetNow moves the assigner clock used for cutoffs.
func (a *FulfillWaveAssigner) SetNow(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

func (a *FulfillWaveAssigner) currentTimeLocked() time.Time {
	if a.now.IsZero() {
		return time.Now()
	}
	return a.now
}

func cloneWave(wave *Wave) Wave {
	if wave == nil {
		return Wave{}
	}
	clone := *wave
	clone.Members = slices.Clone(wave.Members)
	clone.SnapshotMembers = slices.Clone(wave.SnapshotMembers)
	return clone
}

func validIdentifier(value string) bool {
	return strings.TrimSpace(value) != ""
}

func (a *FulfillWaveAssigner) waveLocked(waveID string) (*waveRecord, error) {
	record, ok := a.waves[waveID]
	if !ok {
		return nil, ErrWaveNotFound
	}
	return record, nil
}

func allCurrentOrdersPicked(record *waveRecord) bool {
	return currentOrdersComplete(record.wave.Members, record.orders, record.picked)
}

func refreshReviewingLocked(record *waveRecord) {
	if record.wave.State != WaveStatePicking {
		return
	}
	if allCurrentOrdersPicked(record) {
		record.wave.State = WaveStateReviewing
	}
}

// OpenWave creates an open picking wave for one zone and cutoff.
func (a *FulfillWaveAssigner) OpenWave(waveID, zoneID string, cutoff time.Time) (Wave, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !validIdentifier(waveID) || !validIdentifier(zoneID) || cutoff.IsZero() {
		return Wave{}, ErrInvalidWave
	}
	if _, exists := a.waves[waveID]; exists {
		return Wave{}, ErrWaveExists
	}
	if len(a.waves) >= a.cfg.MaxWaves {
		return Wave{}, ErrWaveLimit
	}

	wave := &Wave{
		ID:              waveID,
		ZoneID:          zoneID,
		State:           WaveStateOpen,
		Cutoff:          cutoff,
		Members:         []string{},
		SlotLimit:       a.cfg.SlotsPerWave,
		SnapshotMembers: []string{},
	}
	a.waves[waveID] = &waveRecord{
		wave:   wave,
		orders: make(map[string]OrderRef),
		picked: make(map[string]int),
	}
	return cloneWave(wave), nil
}

// JoinOrder attaches one order to an open wave before its cutoff.
func (a *FulfillWaveAssigner) JoinOrder(waveID string, order OrderRef) (WaveAssignment, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, err := a.waveLocked(waveID)
	if err != nil {
		return WaveAssignment{}, err
	}
	wave := record.wave

	if wave.State == WaveStateHandedOver {
		return WaveAssignment{}, ErrWaveState
	}
	if wave.State != WaveStateOpen {
		return WaveAssignment{}, ErrWaveNotOpen
	}
	if !a.currentTimeLocked().Before(wave.Cutoff) {
		return WaveAssignment{}, ErrCutoffPassed
	}
	if order.Zone != wave.ZoneID {
		return WaveAssignment{}, ErrZoneMismatch
	}
	if !validIdentifier(order.ID) || order.Lines <= 0 || order.Slots <= 0 {
		return WaveAssignment{}, ErrInvalidOrder
	}
	if existing, ok := a.assignments[order.ID]; ok {
		return existing, ErrOrderAssigned
	}
	if len(wave.Members) >= a.cfg.MaxOrdersPerWave {
		return WaveAssignment{}, ErrWaveFull
	}
	if wave.SlotsUsed+order.Slots > wave.SlotLimit {
		return WaveAssignment{}, ErrSlotBudget
	}

	assignment := WaveAssignment{
		WaveID:   waveID,
		OrderID:  order.ID,
		JoinedAt: a.currentTimeLocked(),
	}
	wave.Members = append(wave.Members, order.ID)
	record.orders[order.ID] = order
	record.picked[order.ID] = 0
	wave.SlotsUsed += order.Slots
	wave.TotalLines += order.Lines
	wave.Revision++
	a.assignments[order.ID] = assignment
	return assignment, nil
}

// SealWave freezes the member list and pick slot budget of a wave.
func (a *FulfillWaveAssigner) SealWave(waveID string) (Wave, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, err := a.waveLocked(waveID)
	if err != nil {
		return Wave{}, err
	}
	wave := record.wave
	if wave.State != WaveStateOpen {
		return Wave{}, ErrWaveState
	}
	if len(wave.Members) < a.cfg.MinPickOrders {
		return Wave{}, ErrBelowMinPick
	}

	wave.State = WaveStateSealed
	wave.SealedAt = a.currentTimeLocked()
	wave.SnapshotMembers = slices.Clone(wave.Members)
	wave.SnapshotSlots = wave.SlotsUsed
	wave.Revision++
	return cloneWave(wave), nil
}

// RecordPick records picked lines for one member order.
func (a *FulfillWaveAssigner) RecordPick(waveID, orderID string, lines int) (Wave, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, err := a.waveLocked(waveID)
	if err != nil {
		return Wave{}, err
	}
	wave := record.wave
	if wave.State != WaveStateSealed && wave.State != WaveStatePicking {
		return Wave{}, ErrWaveState
	}

	order, ok := record.orders[orderID]
	if !ok {
		return Wave{}, ErrOrderNotMember
	}
	if lines <= 0 {
		return Wave{}, ErrInvalidPick
	}
	if record.picked[orderID]+lines > order.Lines {
		return Wave{}, ErrPickOverflow
	}

	if wave.State == WaveStateSealed {
		wave.State = WaveStatePicking
	}
	record.picked[orderID] += lines
	wave.PickedLines += lines
	wave.Revision++
	refreshReviewingLocked(record)
	return cloneWave(wave), nil
}

// LeaveOrder removes a whole order from a sealed or picking wave.
func (a *FulfillWaveAssigner) LeaveOrder(waveID, orderID, reason string) (Wave, error) {
	_ = reason
	a.mu.Lock()
	defer a.mu.Unlock()

	record, err := a.waveLocked(waveID)
	if err != nil {
		return Wave{}, err
	}
	wave := record.wave
	if wave.State != WaveStateSealed && wave.State != WaveStatePicking {
		return Wave{}, ErrWaveState
	}
	order, ok := record.orders[orderID]
	if !ok {
		return Wave{}, ErrOrderNotMember
	}

	memberIndex := slices.Index(wave.Members, orderID)
	if memberIndex < 0 {
		return Wave{}, ErrOrderNotMember
	}
	wave.Members = append(wave.Members[:memberIndex], wave.Members[memberIndex+1:]...)
	delete(record.orders, orderID)

	wave.SlotsUsed -= order.Slots
	wave.TotalLines -= order.Lines
	wave.Revision++
	delete(a.assignments, orderID)

	refreshReviewingLocked(record)
	return cloneWave(wave), nil
}

// ReopenWave moves a reviewing wave back to picking without changing members.
func (a *FulfillWaveAssigner) ReopenWave(waveID string) (Wave, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, err := a.waveLocked(waveID)
	if err != nil {
		return Wave{}, err
	}
	if record.wave.State != WaveStateReviewing {
		return Wave{}, ErrWaveState
	}

	record.wave.State = WaveStatePicking
	record.wave.Revision++
	return cloneWave(record.wave), nil
}

// CloseWave hands a reviewing wave over to the next station.
func (a *FulfillWaveAssigner) CloseWave(waveID string) (Wave, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, err := a.waveLocked(waveID)
	if err != nil {
		return Wave{}, err
	}
	wave := record.wave
	if wave.State != WaveStateReviewing {
		return Wave{}, ErrWaveState
	}

	wave.State = WaveStateHandedOver
	wave.Revision++
	for _, orderID := range wave.Members {
		delete(a.assignments, orderID)
	}
	return cloneWave(wave), nil
}

// WaveState returns a copy of one wave record.
func (a *FulfillWaveAssigner) WaveState(waveID string) (Wave, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.waves[waveID]
	if !ok {
		return Wave{}, false
	}
	return cloneWave(record.wave), true
}

// WaveMembers lists the member orders of one wave in join order.
func (a *FulfillWaveAssigner) WaveMembers(waveID string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, ok := a.waves[waveID]
	if !ok {
		return nil
	}
	return slices.Clone(record.wave.Members)
}

// SlotBudget returns the pick slot budget of one wave.
func (a *FulfillWaveAssigner) SlotBudget(waveID string) (SlotBudget, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	record, err := a.waveLocked(waveID)
	if err != nil {
		return SlotBudget{}, err
	}
	wave := record.wave
	return SlotBudget{
		WaveID:    wave.ID,
		Limit:     wave.SlotLimit,
		Used:      wave.SlotsUsed,
		Remaining: wave.SlotLimit - wave.SlotsUsed,
	}, nil
}

// OrderAssignment returns the unfinished wave an order belongs to.
func (a *FulfillWaveAssigner) OrderAssignment(orderID string) (WaveAssignment, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	assignment, ok := a.assignments[orderID]
	if !ok {
		return WaveAssignment{}, false
	}
	return assignment, true
}

// Export serialises waves, memberships and assignments for recovery.
func (a *FulfillWaveAssigner) Export() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	waveIDs := make([]string, 0, len(a.waves))
	for waveID := range a.waves {
		waveIDs = append(waveIDs, waveID)
	}
	slices.Sort(waveIDs)

	snapshot := snapshotFile{
		Version:     snapshotVersion,
		Config:      a.cfg,
		Waves:       make([]snapshotWaveRecord, 0, len(waveIDs)),
		Assignments: make(map[string]WaveAssignment, len(a.assignments)),
	}
	for _, waveID := range waveIDs {
		record := a.waves[waveID]
		orders := make(map[string]OrderRef, len(record.orders))
		for orderID, order := range record.orders {
			orders[orderID] = order
		}
		picked := make(map[string]int, len(record.picked))
		for orderID, pickedLines := range record.picked {
			picked[orderID] = pickedLines
		}
		snapshot.Waves = append(snapshot.Waves, snapshotWaveRecord{
			Wave:   cloneWave(record.wave),
			Orders: orders,
			Picked: picked,
		})
	}
	for orderID, assignment := range a.assignments {
		snapshot.Assignments[orderID] = assignment
	}
	return json.Marshal(snapshot)
}

// Restore replaces the assigner content with a snapshot payload.
func (a *FulfillWaveAssigner) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	waves, assignments, err := buildRestoredState(a.cfg, &snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	a.waves = waves
	a.assignments = assignments
	return nil
}

func buildRestoredState(cfg WaveConfig, snapshot *snapshotFile) (map[string]*waveRecord, map[string]WaveAssignment, error) {
	if snapshot.Version != snapshotVersion || len(snapshot.Waves) > cfg.MaxWaves {
		return nil, nil, ErrBadSnapshot
	}

	waves := make(map[string]*waveRecord, len(snapshot.Waves))
	for index := range snapshot.Waves {
		item := snapshot.Waves[index]
		wave := item.Wave
		if !validIdentifier(wave.ID) || !validIdentifier(wave.ZoneID) {
			return nil, nil, ErrBadSnapshot
		}
		if _, exists := waves[wave.ID]; exists {
			return nil, nil, ErrBadSnapshot
		}
		if wave.SlotLimit <= 0 || wave.SlotLimit > cfg.SlotsPerWave {
			return nil, nil, ErrBadSnapshot
		}
		if len(wave.Members) > cfg.MaxOrdersPerWave {
			return nil, nil, ErrBadSnapshot
		}
		if wave.SlotsUsed < 0 || wave.TotalLines < 0 || wave.PickedLines < 0 || wave.SnapshotSlots < 0 || wave.Revision < 0 {
			return nil, nil, ErrBadSnapshot
		}
		switch wave.State {
		case WaveStateOpen, WaveStateSealed, WaveStatePicking, WaveStateReviewing, WaveStateHandedOver:
		default:
			return nil, nil, ErrBadSnapshot
		}

		members := make([]string, 0, len(wave.Members))
		memberSet := make(map[string]struct{}, len(wave.Members))
		for _, orderID := range wave.Members {
			if !validIdentifier(orderID) {
				return nil, nil, ErrBadSnapshot
			}
			if _, duplicate := memberSet[orderID]; duplicate {
				return nil, nil, ErrBadSnapshot
			}
			memberSet[orderID] = struct{}{}
			members = append(members, orderID)
		}
		wave.Members = members

		orders := make(map[string]OrderRef, len(item.Orders))
		var slotsUsed int
		var totalLines int
		for orderID, order := range item.Orders {
			if orderID != order.ID || !validIdentifier(orderID) || order.Zone != wave.ZoneID {
				return nil, nil, ErrBadSnapshot
			}
			if order.Lines <= 0 || order.Slots <= 0 {
				return nil, nil, ErrBadSnapshot
			}
			if _, isMember := memberSet[orderID]; !isMember {
				return nil, nil, ErrBadSnapshot
			}
			orders[orderID] = order
			slotsUsed += order.Slots
			totalLines += order.Lines
		}
		if len(orders) != len(members) || slotsUsed != wave.SlotsUsed || totalLines != wave.TotalLines {
			return nil, nil, ErrBadSnapshot
		}

		picked := make(map[string]int, len(item.Picked))
		var pickedLinesTotal int
		for orderID, pickedLines := range item.Picked {
			if !validIdentifier(orderID) || pickedLines < 0 {
				return nil, nil, ErrBadSnapshot
			}
			if order, isCurrent := orders[orderID]; isCurrent && pickedLines > order.Lines {
				return nil, nil, ErrBadSnapshot
			}
			picked[orderID] = pickedLines
			pickedLinesTotal += pickedLines
		}
		if pickedLinesTotal != wave.PickedLines {
			return nil, nil, ErrBadSnapshot
		}

		if err := validateRestoredSnapshot(&wave, cfg, memberSet); err != nil {
			return nil, nil, err
		}
		if err := validateRestoredProgress(&wave, orders, picked); err != nil {
			return nil, nil, err
		}
		waves[wave.ID] = &waveRecord{wave: &wave, orders: orders, picked: picked}
	}

	assignments := make(map[string]WaveAssignment, len(snapshot.Assignments))
	for orderID, assignment := range snapshot.Assignments {
		if !validIdentifier(orderID) || assignment.OrderID != orderID || !validIdentifier(assignment.WaveID) || assignment.JoinedAt.IsZero() {
			return nil, nil, ErrBadSnapshot
		}
		record, exists := waves[assignment.WaveID]
		if !exists || !slices.Contains(record.wave.Members, orderID) {
			return nil, nil, ErrBadSnapshot
		}
		assignments[orderID] = assignment
	}

	for waveID, record := range waves {
		if record.wave.State == WaveStateHandedOver {
			for _, orderID := range record.wave.Members {
				if _, active := assignments[orderID]; active {
					return nil, nil, ErrBadSnapshot
				}
			}
			continue
		}
		for _, orderID := range record.wave.Members {
			assignment, exists := assignments[orderID]
			if !exists || assignment.WaveID != waveID {
				return nil, nil, ErrBadSnapshot
			}
		}
	}

	return waves, assignments, nil
}

func validateRestoredSnapshot(wave *Wave, cfg WaveConfig, currentMembers map[string]struct{}) error {
	switch wave.State {
	case WaveStateOpen:
		if !wave.SealedAt.IsZero() || len(wave.SnapshotMembers) != 0 || wave.SnapshotSlots != 0 || wave.PickedLines != 0 {
			return ErrBadSnapshot
		}
		return nil
	case WaveStateSealed, WaveStatePicking, WaveStateReviewing, WaveStateHandedOver:
		if wave.SealedAt.IsZero() || len(wave.SnapshotMembers) < cfg.MinPickOrders || wave.SnapshotSlots < wave.SlotsUsed {
			return ErrBadSnapshot
		}
		snapshotMembers := make(map[string]struct{}, len(wave.SnapshotMembers))
		for _, orderID := range wave.SnapshotMembers {
			if !validIdentifier(orderID) {
				return ErrBadSnapshot
			}
			if _, duplicate := snapshotMembers[orderID]; duplicate {
				return ErrBadSnapshot
			}
			snapshotMembers[orderID] = struct{}{}
		}
		for orderID := range currentMembers {
			if _, sealed := snapshotMembers[orderID]; !sealed {
				return ErrBadSnapshot
			}
		}
		return nil
	default:
		return ErrBadSnapshot
	}
}

func validateRestoredProgress(wave *Wave, orders map[string]OrderRef, picked map[string]int) error {
	switch wave.State {
	case WaveStatePicking:
		if len(wave.Members) > 0 && currentOrdersComplete(wave.Members, orders, picked) {
			return ErrBadSnapshot
		}
	case WaveStateReviewing, WaveStateHandedOver:
		if len(wave.Members) == 0 {
			return ErrBadSnapshot
		}
		for orderID, order := range orders {
			if picked[orderID] < order.Lines {
				return ErrBadSnapshot
			}
		}
	}
	return nil
}

func currentOrdersComplete(members []string, orders map[string]OrderRef, picked map[string]int) bool {
	if len(members) == 0 {
		return false
	}
	for _, orderID := range members {
		order := orders[orderID]
		if picked[orderID] < order.Lines {
			return false
		}
	}
	return true
}
