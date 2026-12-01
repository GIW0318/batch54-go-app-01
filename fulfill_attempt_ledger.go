package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidWaybillID    = errors.New("invalid waybill id")
	ErrInvalidAddress      = errors.New("invalid address id")
	ErrWaybillExists       = errors.New("waybill already exists")
	ErrWaybillNotFound     = errors.New("waybill not found")
	ErrWaybillClosed       = errors.New("waybill already closed")
	ErrAttemptNotFound     = errors.New("delivery attempt not found")
	ErrAttemptState        = errors.New("delivery attempt state conflict")
	ErrInvalidAttemptSeq   = errors.New("invalid attempt sequence")
	ErrInvalidOutcome      = errors.New("invalid delivery outcome")
	ErrOutcomeConflict     = errors.New("delivery outcome conflicts with first record")
	ErrAttemptLimitReached = errors.New("waybill attempt limit reached")
	ErrReturnNotAllowed    = errors.New("waybill not eligible for return")
	ErrAddressVersionLimit = errors.New("address version limit reached")
	ErrBadSnapshot         = errors.New("malformed delivery ledger snapshot")
)

const snapshotFormatVersion = 1

// Delivery attempt states.
const (
	AttemptStateScheduled = "scheduled"
	AttemptStateDeparted  = "departed"
	AttemptStateDelivered = "delivered"
	AttemptStateFailed    = "failed"
)

// Waybill states.
const (
	WaybillStateScheduled = "scheduled"
	WaybillStateDeparted  = "departed"
	WaybillStateFailed    = "failed"
	WaybillStateDelivered = "delivered"
	WaybillStateReturned  = "returned"
)

// Delivery outcomes accepted by RecordOutcome.
const (
	OutcomeDelivered = "delivered"
	OutcomeFailed    = "failed"
)

// DeliveryConfig carries the hard limits of the delivery ledger.
type DeliveryConfig struct {
	MaxAttempts        int
	MaxAddressVersions int
}

// DeliveryAttempt is one numbered attempt of a waybill.
type DeliveryAttempt struct {
	WaybillID      string
	Seq            int
	State          string
	AddressVersion int
	ScheduledAt    time.Time
	DepartedAt     time.Time
	FinishedAt     time.Time
	Result         string
	Reason         string
}

// Waybill is the delivery state of one shipment.
type Waybill struct {
	WaybillID      string
	State          string
	AttemptCount   int
	MaxAttempts    int
	AddressID      string
	AddressVersion int
	ReturnReason   string
	CreatedAt      time.Time
	ClosedAt       time.Time
}

// RecordResult is the idempotent result of one outcome report.
type RecordResult struct {
	WaybillID    string
	Seq          int
	Result       string
	Recorded     bool
	Anomaly      bool
	AttemptCount int
	WaybillState string
}

// AddressVersion is one version of the delivery address of a waybill.
type AddressVersion struct {
	WaybillID string
	Version   int
	AddressID string
	CreatedAt time.Time
}

type snapshotPayload struct {
	Version         int                          `json:"version"`
	Waybills        map[string]Waybill           `json:"waybills"`
	Attempts        map[string][]DeliveryAttempt `json:"attempts"`
	AddressVersions map[string][]AddressVersion  `json:"address_versions"`
}

// FulfillAttemptLedger owns waybills, numbered attempts and address versions.
type FulfillAttemptLedger struct {
	mu              sync.Mutex
	cfg             DeliveryConfig
	now             time.Time
	nowConfigured   bool
	waybills        map[string]*Waybill
	attempts        map[string][]DeliveryAttempt
	addressVersions map[string][]AddressVersion
}

// NewFulfillAttemptLedger builds an empty delivery ledger with the given limits.
func NewFulfillAttemptLedger(cfg DeliveryConfig) *FulfillAttemptLedger {
	return &FulfillAttemptLedger{
		cfg:             cfg,
		waybills:        make(map[string]*Waybill),
		attempts:        make(map[string][]DeliveryAttempt),
		addressVersions: make(map[string][]AddressVersion),
	}
}

// Config returns the limits the ledger was built with.
func (l *FulfillAttemptLedger) Config() DeliveryConfig {
	return l.cfg
}

// SetNow moves the ledger clock used for attempt timestamps.
func (l *FulfillAttemptLedger) SetNow(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now = now
	l.nowConfigured = true
}

func (l *FulfillAttemptLedger) ensureLocked() {
	if l.waybills == nil {
		l.waybills = make(map[string]*Waybill)
	}
	if l.attempts == nil {
		l.attempts = make(map[string][]DeliveryAttempt)
	}
	if l.addressVersions == nil {
		l.addressVersions = make(map[string][]AddressVersion)
	}
}

func (l *FulfillAttemptLedger) currentTimeLocked() time.Time {
	if l.nowConfigured {
		return l.now
	}
	return time.Now()
}

func nonBlank(value string) bool {
	return strings.TrimSpace(value) != ""
}

func isTerminalWaybillState(state string) bool {
	return state == WaybillStateDelivered || state == WaybillStateReturned
}

func validWaybillState(state string) bool {
	switch state {
	case WaybillStateScheduled, WaybillStateDeparted, WaybillStateFailed,
		WaybillStateDelivered, WaybillStateReturned:
		return true
	default:
		return false
	}
}

func validAttemptState(state string) bool {
	switch state {
	case AttemptStateScheduled, AttemptStateDeparted, AttemptStateDelivered, AttemptStateFailed:
		return true
	default:
		return false
	}
}

func validOutcome(result string) bool {
	return result == OutcomeDelivered || result == OutcomeFailed
}

func copyAttempts(attempts []DeliveryAttempt) []DeliveryAttempt {
	return append([]DeliveryAttempt(nil), attempts...)
}

func copyAddressVersions(versions []AddressVersion) []AddressVersion {
	return append([]AddressVersion(nil), versions...)
}

func findAttemptIndex(attempts []DeliveryAttempt, seq int) int {
	for index := range attempts {
		if attempts[index].Seq == seq {
			return index
		}
	}
	return -1
}

func recordResultFor(waybill *Waybill, seq int, result string, recorded, anomaly bool) RecordResult {
	return RecordResult{
		WaybillID:    waybill.WaybillID,
		Seq:          seq,
		Result:       result,
		Recorded:     recorded,
		Anomaly:      anomaly,
		AttemptCount: waybill.AttemptCount,
		WaybillState: waybill.State,
	}
}

// ScheduleAttempt creates a waybill and its first scheduled attempt.
func (l *FulfillAttemptLedger) ScheduleAttempt(waybillID, addressID string) (DeliveryAttempt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !nonBlank(waybillID) {
		return DeliveryAttempt{}, ErrInvalidWaybillID
	}
	if !nonBlank(addressID) {
		return DeliveryAttempt{}, ErrInvalidAddress
	}

	l.ensureLocked()
	if _, exists := l.waybills[waybillID]; exists {
		return DeliveryAttempt{}, ErrWaybillExists
	}

	now := l.currentTimeLocked()
	waybill := Waybill{
		WaybillID:      waybillID,
		State:          WaybillStateScheduled,
		AttemptCount:   1,
		MaxAttempts:    l.cfg.MaxAttempts,
		AddressID:      addressID,
		AddressVersion: 1,
		CreatedAt:      now,
	}
	addressVersion := AddressVersion{
		WaybillID: waybillID,
		Version:   1,
		AddressID: addressID,
		CreatedAt: now,
	}
	attempt := DeliveryAttempt{
		WaybillID:      waybillID,
		Seq:            1,
		State:          AttemptStateScheduled,
		AddressVersion: 0,
		ScheduledAt:    now,
	}

	l.waybills[waybillID] = &waybill
	l.addressVersions[waybillID] = []AddressVersion{addressVersion}
	l.attempts[waybillID] = []DeliveryAttempt{attempt}
	return attempt, nil
}

// Depart starts the latest scheduled attempt and locks its address version.
func (l *FulfillAttemptLedger) Depart(waybillID string) (DeliveryAttempt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	waybill, exists := l.waybills[waybillID]
	if !exists {
		return DeliveryAttempt{}, ErrWaybillNotFound
	}
	if isTerminalWaybillState(waybill.State) {
		return DeliveryAttempt{}, ErrWaybillClosed
	}

	attempts := l.attempts[waybillID]
	if len(attempts) == 0 {
		return DeliveryAttempt{}, ErrAttemptState
	}

	index := len(attempts) - 1
	attempt := attempts[index]
	if attempt.State != AttemptStateScheduled {
		return DeliveryAttempt{}, ErrAttemptState
	}

	now := l.currentTimeLocked()
	attempt.State = AttemptStateDeparted
	attempt.AddressVersion = waybill.AddressVersion
	attempt.DepartedAt = now
	attempts[index] = attempt
	l.attempts[waybillID] = attempts
	waybill.State = WaybillStateDeparted
	return attempt, nil
}

// RecordOutcome records the first outcome of one departed attempt.
func (l *FulfillAttemptLedger) RecordOutcome(waybillID string, seq int, result, reason string) (RecordResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	waybill, exists := l.waybills[waybillID]
	if !exists {
		return RecordResult{WaybillID: waybillID, Seq: seq}, ErrWaybillNotFound
	}
	if seq <= 0 {
		return recordResultFor(waybill, seq, "", false, false), ErrInvalidAttemptSeq
	}

	attempts := l.attempts[waybillID]
	index := findAttemptIndex(attempts, seq)
	if index < 0 {
		return recordResultFor(waybill, seq, "", false, false), ErrAttemptNotFound
	}

	attempt := attempts[index]
	if !validOutcome(result) {
		return recordResultFor(waybill, seq, attempt.Result, false, false), ErrInvalidOutcome
	}

	if attempt.Result != "" {
		conflict := attempt.Result != result
		record := recordResultFor(waybill, seq, attempt.Result, false, conflict)
		if conflict {
			return record, ErrOutcomeConflict
		}
		return record, nil
	}

	if attempt.State != AttemptStateDeparted {
		return recordResultFor(waybill, seq, "", false, false), ErrAttemptState
	}
	if isTerminalWaybillState(waybill.State) {
		return recordResultFor(waybill, seq, "", false, false), ErrWaybillClosed
	}

	now := l.currentTimeLocked()
	attempt.Result = result
	attempt.Reason = reason
	attempt.FinishedAt = now
	if result == OutcomeDelivered {
		attempt.State = AttemptStateDelivered
		waybill.State = WaybillStateDelivered
		waybill.ClosedAt = now
	} else {
		attempt.State = AttemptStateFailed
		waybill.State = WaybillStateFailed
	}
	attempts[index] = attempt
	l.attempts[waybillID] = attempts

	return recordResultFor(waybill, seq, result, true, false), nil
}

// Reschedule creates the next scheduled attempt after a failed attempt.
func (l *FulfillAttemptLedger) Reschedule(waybillID string) (DeliveryAttempt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	waybill, exists := l.waybills[waybillID]
	if !exists {
		return DeliveryAttempt{}, ErrWaybillNotFound
	}
	if isTerminalWaybillState(waybill.State) {
		return DeliveryAttempt{}, ErrWaybillClosed
	}

	attempts := l.attempts[waybillID]
	if len(attempts) == 0 {
		return DeliveryAttempt{}, ErrAttemptState
	}

	latest := attempts[len(attempts)-1]
	if latest.State != AttemptStateFailed || latest.Result != OutcomeFailed {
		return DeliveryAttempt{}, ErrAttemptState
	}
	if waybill.AttemptCount >= l.cfg.MaxAttempts || len(attempts) >= l.cfg.MaxAttempts {
		return DeliveryAttempt{}, ErrAttemptLimitReached
	}

	nextSeq := waybill.AttemptCount + 1
	now := l.currentTimeLocked()
	attempt := DeliveryAttempt{
		WaybillID:   waybillID,
		Seq:         nextSeq,
		State:       AttemptStateScheduled,
		ScheduledAt: now,
	}
	attempts = append(attempts, attempt)
	l.attempts[waybillID] = attempts

	waybill.AttemptCount = nextSeq
	waybill.State = WaybillStateScheduled
	return attempt, nil
}

// CorrectAddress creates a new address version for future departures.
func (l *FulfillAttemptLedger) CorrectAddress(waybillID, addressID string) (AddressVersion, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !nonBlank(addressID) {
		return AddressVersion{}, ErrInvalidAddress
	}

	waybill, exists := l.waybills[waybillID]
	if !exists {
		return AddressVersion{}, ErrWaybillNotFound
	}
	if isTerminalWaybillState(waybill.State) {
		return AddressVersion{}, ErrWaybillClosed
	}

	versions := l.addressVersions[waybillID]
	if l.cfg.MaxAddressVersions > 0 && len(versions) >= l.cfg.MaxAddressVersions {
		return AddressVersion{}, ErrAddressVersionLimit
	}

	version := AddressVersion{
		WaybillID: waybillID,
		Version:   len(versions) + 1,
		AddressID: addressID,
		CreatedAt: l.currentTimeLocked(),
	}
	versions = append(versions, version)
	l.addressVersions[waybillID] = versions

	waybill.AddressID = addressID
	waybill.AddressVersion = version.Version
	return version, nil
}

// ReturnToSender closes a waybill that exhausted its attempts.
func (l *FulfillAttemptLedger) ReturnToSender(waybillID, reason string) (Waybill, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	waybill, exists := l.waybills[waybillID]
	if !exists {
		return Waybill{}, ErrWaybillNotFound
	}
	if isTerminalWaybillState(waybill.State) {
		return Waybill{}, ErrWaybillClosed
	}
	if waybill.AttemptCount < l.cfg.MaxAttempts {
		return Waybill{}, ErrReturnNotAllowed
	}

	now := l.currentTimeLocked()
	waybill.State = WaybillStateReturned
	waybill.ReturnReason = reason
	waybill.ClosedAt = now
	return *waybill, nil
}

// GetAttempts returns the numbered attempts of one waybill in ascending order.
func (l *FulfillAttemptLedger) GetAttempts(waybillID string) ([]DeliveryAttempt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	attempts, exists := l.attempts[waybillID]
	if !exists {
		return nil, ErrWaybillNotFound
	}

	result := copyAttempts(attempts)
	sort.SliceStable(result, func(i, j int) bool {
		return result[i].Seq < result[j].Seq
	})
	return result, nil
}

// WaybillState returns a copy of one waybill.
func (l *FulfillAttemptLedger) WaybillState(waybillID string) (Waybill, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	waybill, exists := l.waybills[waybillID]
	if !exists {
		return Waybill{}, false
	}
	return *waybill, true
}

// Snapshot serialises the delivery ledger for recovery.
func (l *FulfillAttemptLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureLocked()

	payload := snapshotPayload{
		Version:         snapshotFormatVersion,
		Waybills:        make(map[string]Waybill, len(l.waybills)),
		Attempts:        make(map[string][]DeliveryAttempt, len(l.attempts)),
		AddressVersions: make(map[string][]AddressVersion, len(l.addressVersions)),
	}
	for waybillID, waybill := range l.waybills {
		payload.Waybills[waybillID] = *waybill
	}
	for waybillID, attempts := range l.attempts {
		payload.Attempts[waybillID] = copyAttempts(attempts)
	}
	for waybillID, versions := range l.addressVersions {
		payload.AddressVersions[waybillID] = copyAddressVersions(versions)
	}

	return json.Marshal(payload)
}

// Restore replaces the delivery content with a snapshot payload.
func (l *FulfillAttemptLedger) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if !snapshotValid(&payload, l.cfg) {
		return ErrBadSnapshot
	}

	waybills := make(map[string]*Waybill, len(payload.Waybills))
	for waybillID, waybill := range payload.Waybills {
		waybillCopy := waybill
		waybills[waybillID] = &waybillCopy
	}

	attempts := make(map[string][]DeliveryAttempt, len(payload.Attempts))
	for waybillID, storedAttempts := range payload.Attempts {
		restoredAttempts := copyAttempts(storedAttempts)
		sort.SliceStable(restoredAttempts, func(i, j int) bool {
			return restoredAttempts[i].Seq < restoredAttempts[j].Seq
		})
		attempts[waybillID] = restoredAttempts
	}

	addressVersions := make(map[string][]AddressVersion, len(payload.AddressVersions))
	for waybillID, storedVersions := range payload.AddressVersions {
		addressVersions[waybillID] = copyAddressVersions(storedVersions)
	}

	l.waybills = waybills
	l.attempts = attempts
	l.addressVersions = addressVersions
	return nil
}

func snapshotValid(payload *snapshotPayload, cfg DeliveryConfig) bool {
	if payload.Version != snapshotFormatVersion {
		return false
	}
	if payload.Waybills == nil || payload.Attempts == nil || payload.AddressVersions == nil {
		return false
	}

	for waybillID, waybill := range payload.Waybills {
		if !nonBlank(waybillID) || waybill.WaybillID != waybillID || !nonBlank(waybill.WaybillID) {
			return false
		}
		if !validWaybillState(waybill.State) || waybill.AttemptCount < 1 {
			return false
		}
		if cfg.MaxAttempts > 0 && waybill.AttemptCount > cfg.MaxAttempts {
			return false
		}
		if !nonBlank(waybill.AddressID) || waybill.AddressVersion < 1 || waybill.CreatedAt.IsZero() {
			return false
		}
		if isTerminalWaybillState(waybill.State) {
			if waybill.ClosedAt.IsZero() {
				return false
			}
		} else if !waybill.ClosedAt.IsZero() {
			return false
		}

		versions := payload.AddressVersions[waybillID]
		if len(versions) != waybill.AddressVersion {
			return false
		}
		for index, version := range versions {
			if version.WaybillID != waybillID || version.Version != index+1 ||
				!nonBlank(version.AddressID) || version.CreatedAt.IsZero() {
				return false
			}
		}
		if waybill.AddressID != versions[len(versions)-1].AddressID {
			return false
		}
		if cfg.MaxAddressVersions > 0 && len(versions) > cfg.MaxAddressVersions {
			return false
		}

		attempts := copyAttempts(payload.Attempts[waybillID])
		if len(attempts) != waybill.AttemptCount {
			return false
		}
		sort.SliceStable(attempts, func(i, j int) bool {
			return attempts[i].Seq < attempts[j].Seq
		})

		for index, attempt := range attempts {
			if attempt.WaybillID != waybillID || attempt.Seq != index+1 {
				return false
			}
			if !validAttemptState(attempt.State) || attempt.ScheduledAt.IsZero() {
				return false
			}
			if attempt.AddressVersion < 0 || attempt.AddressVersion > waybill.AddressVersion {
				return false
			}

			switch attempt.State {
			case AttemptStateScheduled:
				if attempt.AddressVersion != 0 || !attempt.DepartedAt.IsZero() ||
					!attempt.FinishedAt.IsZero() || attempt.Result != "" {
					return false
				}
			case AttemptStateDeparted:
				if attempt.AddressVersion == 0 || attempt.DepartedAt.IsZero() ||
					!attempt.FinishedAt.IsZero() || attempt.Result != "" {
					return false
				}
			case AttemptStateDelivered:
				if attempt.AddressVersion == 0 || attempt.DepartedAt.IsZero() ||
					attempt.FinishedAt.IsZero() || attempt.Result != OutcomeDelivered {
					return false
				}
			case AttemptStateFailed:
				if attempt.AddressVersion == 0 || attempt.DepartedAt.IsZero() ||
					attempt.FinishedAt.IsZero() || attempt.Result != OutcomeFailed {
					return false
				}
			}
		}

		latest := attempts[len(attempts)-1]
		switch waybill.State {
		case WaybillStateScheduled:
			if latest.State != AttemptStateScheduled {
				return false
			}
		case WaybillStateDeparted:
			if latest.State != AttemptStateDeparted {
				return false
			}
		case WaybillStateFailed:
			if latest.State != AttemptStateFailed {
				return false
			}
		case WaybillStateDelivered:
			if len(attempts) != 1 || latest.State != AttemptStateDelivered {
				return false
			}
		}
	}

	for waybillID := range payload.Attempts {
		if _, exists := payload.Waybills[waybillID]; !exists {
			return false
		}
	}
	for waybillID := range payload.AddressVersions {
		if _, exists := payload.Waybills[waybillID]; !exists {
			return false
		}
	}
	return true
}
