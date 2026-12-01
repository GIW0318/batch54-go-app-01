package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidEntry      = errors.New("invalid split entry")
	ErrInvalidMerchant   = errors.New("invalid merchant or currency")
	ErrInvalidAmount     = errors.New("invalid amount")
	ErrInvalidSplit      = errors.New("invalid split amounts")
	ErrEntryExists       = errors.New("split entry already registered")
	ErrEntryNotFound     = errors.New("split entry not found")
	ErrEntryState        = errors.New("split entry state conflict")
	ErrEntryLimit        = errors.New("split entry limit reached")
	ErrInvalidReserve    = errors.New("invalid reserve lot")
	ErrReserveExists     = errors.New("reserve lot already registered")
	ErrReserveNotFound   = errors.New("reserve lot not found")
	ErrInvalidAdjustment = errors.New("invalid negative adjustment")
	ErrAdjustmentExists  = errors.New("negative adjustment already registered")
	ErrInvalidPeriod     = errors.New("invalid settlement period")
	ErrNoSettleableItems = errors.New("no settleable items for merchant and currency")
	ErrBatchNotFound     = errors.New("settlement batch not found")
	ErrBatchState        = errors.New("settlement batch state conflict")
	ErrBadSnapshot       = errors.New("malformed settlement snapshot")
)

// Split entry states.
const (
	EntryStateOpen    = "open"
	EntryStateBatched = "batched"
	EntryStatePaid    = "paid"
)

// Reserve lot states.
const (
	ReserveStateHeld     = "held"
	ReserveStateAged     = "aged"
	ReserveStateReleased = "released"
)

// Settlement batch states.
const (
	BatchStateOpen   = "open"
	BatchStateClosed = "closed"
	BatchStatePaid   = "paid"
	BatchStateFailed = "failed"
)

// Negative adjustment states.
const (
	AdjustmentStateOpen    = "open"
	AdjustmentStateApplied = "applied"
	AdjustmentStateCarried = "carried"
)

// SettlementConfig carries the hard limits of the settlement book.
type SettlementConfig struct {
	ReserveAge time.Duration
	MaxEntries int
}

// SplitEntry is one captured merchant split of a settled order.
type SplitEntry struct {
	EntryID       string
	MerchantID    string
	Currency      string
	PeriodID      string
	Amount        int64
	Fee           int64
	Reserve       int64
	MerchantShare int64
	Captured      bool
	State         string
	BatchID       string
}

// ReserveLot is the withheld part of a split entry.
type ReserveLot struct {
	ReserveID  string
	MerchantID string
	Currency   string
	Amount     int64
	HeldAt     time.Duration
	State      string
	BatchID    string
}

// NegativeAdjustment is a correction carried into a later settlement batch.
type NegativeAdjustment struct {
	AdjustmentID string
	MerchantID   string
	Currency     string
	Amount       int64
	State        string
	BatchID      string
}

// SettlementBatch is one merchant and currency settlement.
type SettlementBatch struct {
	BatchID         string
	MerchantID      string
	Currency        string
	Periods         []string
	EntryIDs        []string
	ReserveIDs      []string
	AdjustmentIDs   []string
	EntryTotal      int64
	ReserveTotal    int64
	AdjustmentTotal int64
	Payout          int64
	State           string
	FailReason      string
}

type adjustmentRecord struct {
	adjustment NegativeAdjustment
	remaining  int64
}

// CommerceSettlementBatch owns split entries, reserves and settlement batches.
type CommerceSettlementBatch struct {
	cfg  SettlementConfig
	mu   sync.RWMutex
	now  time.Duration
	next int

	entries         map[string]*SplitEntry
	reserves        map[string]*ReserveLot
	adjustments     map[string]*adjustmentRecord
	closedPeriods   map[string]bool
	batches         map[string]*SettlementBatch
	batchOrder      []string
	lastBatchByPair map[string]string
}

// NewCommerceSettlementBatch builds an empty settlement book.
func NewCommerceSettlementBatch(cfg SettlementConfig) *CommerceSettlementBatch {
	s := &CommerceSettlementBatch{cfg: cfg}
	s.initLocked()
	return s
}

func (s *CommerceSettlementBatch) initLocked() {
	if s.entries == nil {
		s.entries = make(map[string]*SplitEntry)
	}
	if s.reserves == nil {
		s.reserves = make(map[string]*ReserveLot)
	}
	if s.adjustments == nil {
		s.adjustments = make(map[string]*adjustmentRecord)
	}
	if s.closedPeriods == nil {
		s.closedPeriods = make(map[string]bool)
	}
	if s.batches == nil {
		s.batches = make(map[string]*SettlementBatch)
	}
	if s.lastBatchByPair == nil {
		s.lastBatchByPair = make(map[string]string)
	}
}

// Config returns the limits the book was built with.
func (s *CommerceSettlementBatch) Config() SettlementConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

// Advance moves the settlement clock forward by the given elapsed time.
func (s *CommerceSettlementBatch) Advance(elapsed time.Duration) error {
	if elapsed < 0 {
		return ErrInvalidAmount
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	const maxDuration = time.Duration(1<<63 - 1)
	if s.now > maxDuration-elapsed {
		return ErrInvalidAmount
	}
	s.now += elapsed
	return nil
}

// RegisterEntry records one captured or pending split entry.
func (s *CommerceSettlementBatch) RegisterEntry(entry SplitEntry) (SplitEntry, error) {
	if blank(entry.EntryID) || blank(entry.MerchantID) || blank(entry.Currency) || blank(entry.PeriodID) {
		return SplitEntry{}, ErrInvalidEntry
	}
	if entry.Amount <= 0 {
		return SplitEntry{}, ErrInvalidAmount
	}
	if entry.Fee < 0 || entry.Reserve < 0 {
		return SplitEntry{}, ErrInvalidSplit
	}
	if entry.Fee > entry.Amount || entry.Reserve > entry.Amount-entry.Fee {
		return SplitEntry{}, ErrInvalidSplit
	}
	share := entry.Amount - entry.Fee - entry.Reserve

	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if _, exists := s.entries[entry.EntryID]; exists {
		return SplitEntry{}, ErrEntryExists
	}
	if s.cfg.MaxEntries > 0 && len(s.entries) >= s.cfg.MaxEntries {
		return SplitEntry{}, ErrEntryLimit
	}

	entry.MerchantShare = share
	entry.State = EntryStateOpen
	entry.BatchID = ""
	s.entries[entry.EntryID] = cloneEntryPointer(entry)
	return entry, nil
}

// CaptureEntry marks one split entry as captured.
func (s *CommerceSettlementBatch) CaptureEntry(entryID string) (SplitEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()

	entry, ok := s.entries[entryID]
	if !ok {
		return SplitEntry{}, ErrEntryNotFound
	}
	if entry.State != EntryStateOpen || entry.BatchID != "" {
		return SplitEntry{}, ErrEntryState
	}
	entry.Captured = true
	return cloneEntry(*entry), nil
}

// RegisterReserve records one held reserve lot.
func (s *CommerceSettlementBatch) RegisterReserve(lot ReserveLot) (ReserveLot, error) {
	if blank(lot.ReserveID) || blank(lot.MerchantID) || blank(lot.Currency) {
		return ReserveLot{}, ErrInvalidReserve
	}
	if lot.Amount <= 0 {
		return ReserveLot{}, ErrInvalidAmount
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if _, exists := s.reserves[lot.ReserveID]; exists {
		return ReserveLot{}, ErrReserveExists
	}

	lot.HeldAt = s.now
	lot.State = ReserveStateHeld
	lot.BatchID = ""
	s.reserves[lot.ReserveID] = cloneReservePointer(lot)
	return lot, nil
}

// RegisterAdjustment records one negative adjustment.
func (s *CommerceSettlementBatch) RegisterAdjustment(adj NegativeAdjustment) (NegativeAdjustment, error) {
	if blank(adj.AdjustmentID) || blank(adj.MerchantID) || blank(adj.Currency) || adj.Amount >= 0 {
		return NegativeAdjustment{}, ErrInvalidAdjustment
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	if _, exists := s.adjustments[adj.AdjustmentID]; exists {
		return NegativeAdjustment{}, ErrAdjustmentExists
	}

	adj.State = AdjustmentStateOpen
	adj.BatchID = ""
	s.adjustments[adj.AdjustmentID] = &adjustmentRecord{
		adjustment: cloneAdjustment(adj),
		remaining:  adj.Amount,
	}
	return adj, nil
}

// ClosePeriod closes one settlement period.
func (s *CommerceSettlementBatch) ClosePeriod(periodID string) error {
	if blank(periodID) {
		return ErrInvalidPeriod
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	s.closedPeriods[periodID] = true
	return nil
}

// PeriodClosed reports whether one settlement period is closed.
func (s *CommerceSettlementBatch) PeriodClosed(periodID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.closedPeriods[periodID]
}

// CloseBatch aggregates every settleable item of one merchant and currency.
func (s *CommerceSettlementBatch) CloseBatch(merchantID, currency string) (SettlementBatch, error) {
	if blank(merchantID) || blank(currency) {
		return SettlementBatch{}, ErrInvalidMerchant
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()

	pair := pairKey(merchantID, currency)
	eligible := make([]*SplitEntry, 0)
	for _, entry := range s.entries {
		if entry.MerchantID == merchantID &&
			entry.Currency == currency &&
			entry.State == EntryStateOpen &&
			entry.BatchID == "" &&
			entry.Captured &&
			s.closedPeriods[entry.PeriodID] {
			eligible = append(eligible, entry)
		}
	}

	if len(eligible) == 0 {
		if batchID, ok := s.lastBatchByPair[pair]; ok {
			if batch, exists := s.batches[batchID]; exists {
				return cloneBatch(*batch), nil
			}
		}
		return SettlementBatch{}, ErrNoSettleableItems
	}

	sort.Slice(eligible, func(i, j int) bool { return eligible[i].EntryID < eligible[j].EntryID })

	agedReserves := make([]*ReserveLot, 0)
	for _, lot := range s.reserves {
		if lot.MerchantID != merchantID || lot.Currency != currency || lot.State != ReserveStateHeld {
			continue
		}
		if reserveAged(s.now, lot.HeldAt, s.cfg.ReserveAge) {
			agedReserves = append(agedReserves, lot)
		}
	}
	sort.Slice(agedReserves, func(i, j int) bool { return agedReserves[i].ReserveID < agedReserves[j].ReserveID })

	openAdjustments := make([]*adjustmentRecord, 0)
	for _, record := range s.adjustments {
		adj := record.adjustment
		if adj.MerchantID != merchantID || adj.Currency != currency {
			continue
		}
		if (adj.State == AdjustmentStateOpen || adj.State == AdjustmentStateCarried) && record.remaining < 0 {
			openAdjustments = append(openAdjustments, record)
		}
	}
	sort.Slice(openAdjustments, func(i, j int) bool {
		return openAdjustments[i].adjustment.AdjustmentID < openAdjustments[j].adjustment.AdjustmentID
	})

	batch := SettlementBatch{
		BatchID:    s.nextBatchIDLocked(),
		MerchantID: merchantID,
		Currency:   currency,
		State:      BatchStateClosed,
	}

	periodSet := make(map[string]bool)
	for _, entry := range eligible {
		batch.EntryIDs = append(batch.EntryIDs, entry.EntryID)
		batch.EntryTotal += entry.MerchantShare
		periodSet[entry.PeriodID] = true
	}
	for period := range periodSet {
		batch.Periods = append(batch.Periods, period)
	}
	sort.Strings(batch.Periods)

	for _, lot := range agedReserves {
		batch.ReserveIDs = append(batch.ReserveIDs, lot.ReserveID)
		batch.ReserveTotal += lot.Amount
	}
	sort.Strings(batch.ReserveIDs)

	available := batch.EntryTotal + batch.ReserveTotal
	remainingAvailable := available
	for _, record := range openAdjustments {
		if remainingAvailable <= 0 {
			break
		}
		deduction := -record.remaining
		if deduction > remainingAvailable {
			deduction = remainingAvailable
		}
		if deduction <= 0 {
			continue
		}

		record.remaining += deduction
		record.adjustment.BatchID = batch.BatchID
		if record.remaining == 0 {
			record.adjustment.State = AdjustmentStateApplied
		} else {
			record.adjustment.State = AdjustmentStateCarried
		}
		batch.AdjustmentIDs = append(batch.AdjustmentIDs, record.adjustment.AdjustmentID)
		batch.AdjustmentTotal -= deduction
		remainingAvailable -= deduction
	}
	sort.Strings(batch.AdjustmentIDs)
	batch.Payout = batch.EntryTotal + batch.ReserveTotal + batch.AdjustmentTotal
	if batch.Payout < 0 {
		batch.Payout = 0
	}

	for _, entry := range eligible {
		entry.State = EntryStateBatched
		entry.BatchID = batch.BatchID
	}
	for _, lot := range agedReserves {
		lot.State = ReserveStateAged
		lot.BatchID = batch.BatchID
	}

	s.batches[batch.BatchID] = cloneBatchPointer(batch)
	s.batchOrder = append(s.batchOrder, batch.BatchID)
	s.lastBatchByPair[pair] = batch.BatchID
	return cloneBatch(batch), nil
}

// Batch returns one settlement batch by identifier.
func (s *CommerceSettlementBatch) Batch(batchID string) (SettlementBatch, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	batch, ok := s.batches[batchID]
	if !ok {
		return SettlementBatch{}, false
	}
	return cloneBatch(*batch), true
}

// BatchEntries returns the split entries of one batch sorted by entry identifier.
func (s *CommerceSettlementBatch) BatchEntries(batchID string) []SplitEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	batch, ok := s.batches[batchID]
	if !ok {
		return nil
	}
	entries := make([]SplitEntry, 0, len(batch.EntryIDs))
	for _, entryID := range batch.EntryIDs {
		if entry, exists := s.entries[entryID]; exists {
			entries = append(entries, cloneEntry(*entry))
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].EntryID < entries[j].EntryID })
	return entries
}

// Payout pays one closed or failed batch exactly once.
func (s *CommerceSettlementBatch) Payout(batchID string) (SettlementBatch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()

	batch, ok := s.batches[batchID]
	if !ok {
		return SettlementBatch{}, ErrBatchNotFound
	}
	if batch.State == BatchStatePaid {
		return cloneBatch(*batch), nil
	}
	if batch.State != BatchStateClosed && batch.State != BatchStateFailed {
		return SettlementBatch{}, ErrBatchState
	}

	for _, entryID := range batch.EntryIDs {
		if entry, exists := s.entries[entryID]; exists {
			entry.State = EntryStatePaid
			entry.BatchID = batch.BatchID
		}
	}
	for _, reserveID := range batch.ReserveIDs {
		if lot, exists := s.reserves[reserveID]; exists {
			lot.State = ReserveStateReleased
			lot.BatchID = batch.BatchID
		}
	}
	batch.State = BatchStatePaid
	batch.FailReason = ""
	return cloneBatch(*batch), nil
}

// FailPayout records a failed payout for one closed batch.
func (s *CommerceSettlementBatch) FailPayout(batchID, reason string) (SettlementBatch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()

	batch, ok := s.batches[batchID]
	if !ok {
		return SettlementBatch{}, ErrBatchNotFound
	}
	if batch.State != BatchStateClosed {
		return SettlementBatch{}, ErrBatchState
	}
	batch.State = BatchStateFailed
	batch.FailReason = reason
	return cloneBatch(*batch), nil
}

// EntryState returns one split entry record.
func (s *CommerceSettlementBatch) EntryState(entryID string) (SplitEntry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry, ok := s.entries[entryID]
	if !ok {
		return SplitEntry{}, false
	}
	return cloneEntry(*entry), true
}

// ReserveState returns one reserve lot record.
func (s *CommerceSettlementBatch) ReserveState(reserveID string) (ReserveLot, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	lot, ok := s.reserves[reserveID]
	if !ok {
		return ReserveLot{}, false
	}
	return cloneReserve(*lot), true
}

const (
	snapshotMagic   = "commerce-settlement-batch"
	snapshotVersion = 1
)

type snapshotEnvelope struct {
	Magic    string          `json:"magic"`
	Version  int             `json:"version"`
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

type adjustmentSnapshot struct {
	AdjustmentID string `json:"adjustment_id"`
	MerchantID   string `json:"merchant_id"`
	Currency     string `json:"currency"`
	Amount       int64  `json:"amount"`
	State        string `json:"state"`
	BatchID      string `json:"batch_id,omitempty"`
	Remaining    int64  `json:"remaining"`
}

type settlementSnapshot struct {
	Config       SettlementConfig     `json:"config"`
	Now          time.Duration        `json:"now"`
	NextBatchSeq int                  `json:"next_batch_seq"`
	Entries      []SplitEntry         `json:"entries"`
	Reserves     []ReserveLot         `json:"reserves"`
	Adjustments  []adjustmentSnapshot `json:"adjustments"`
	Periods      []string             `json:"periods"`
	Batches      []SettlementBatch    `json:"batches"`
	BatchOrder   []string             `json:"batch_order"`
	LastBatch    map[string]string    `json:"last_batch_by_pair"`
}

// Snapshot serialises the settlement book for recovery.
func (s *CommerceSettlementBatch) Snapshot() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	snapshot := settlementSnapshot{
		Config:       s.cfg,
		Now:          s.now,
		NextBatchSeq: s.next,
		Entries:      make([]SplitEntry, 0, len(s.entries)),
		Reserves:     make([]ReserveLot, 0, len(s.reserves)),
		Adjustments:  make([]adjustmentSnapshot, 0, len(s.adjustments)),
		Periods:      make([]string, 0, len(s.closedPeriods)),
		Batches:      make([]SettlementBatch, 0, len(s.batches)),
		BatchOrder:   append([]string(nil), s.batchOrder...),
		LastBatch:    make(map[string]string, len(s.lastBatchByPair)),
	}

	for _, entry := range s.entries {
		snapshot.Entries = append(snapshot.Entries, cloneEntry(*entry))
	}
	sort.Slice(snapshot.Entries, func(i, j int) bool { return snapshot.Entries[i].EntryID < snapshot.Entries[j].EntryID })
	for _, lot := range s.reserves {
		snapshot.Reserves = append(snapshot.Reserves, cloneReserve(*lot))
	}
	sort.Slice(snapshot.Reserves, func(i, j int) bool { return snapshot.Reserves[i].ReserveID < snapshot.Reserves[j].ReserveID })
	for _, record := range s.adjustments {
		adj := record.adjustment
		snapshot.Adjustments = append(snapshot.Adjustments, adjustmentSnapshot{
			AdjustmentID: adj.AdjustmentID,
			MerchantID:   adj.MerchantID,
			Currency:     adj.Currency,
			Amount:       adj.Amount,
			State:        adj.State,
			BatchID:      adj.BatchID,
			Remaining:    record.remaining,
		})
	}
	sort.Slice(snapshot.Adjustments, func(i, j int) bool {
		return snapshot.Adjustments[i].AdjustmentID < snapshot.Adjustments[j].AdjustmentID
	})
	for period := range s.closedPeriods {
		snapshot.Periods = append(snapshot.Periods, period)
	}
	sort.Strings(snapshot.Periods)
	for _, batchID := range s.batchOrder {
		if batch, ok := s.batches[batchID]; ok {
			snapshot.Batches = append(snapshot.Batches, cloneBatch(*batch))
		}
	}
	for key, batchID := range s.lastBatchByPair {
		snapshot.LastBatch[key] = batchID
	}

	payload, err := json.Marshal(snapshot)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	sum := sha256.Sum256(payload)
	envelope, err := json.Marshal(snapshotEnvelope{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Payload:  payload,
		Checksum: hex.EncodeToString(sum[:]),
	})
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return envelope, nil
}

// Restore replaces the settlement book with a snapshot payload.
func (s *CommerceSettlementBatch) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion || len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.Payload)
	if !strings.EqualFold(envelope.Checksum, hex.EncodeToString(sum[:])) {
		return ErrBadSnapshot
	}

	var snapshot settlementSnapshot
	if err := json.Unmarshal(envelope.Payload, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	restored, err := restoreLedger(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = restored.cfg
	s.now = restored.now
	s.next = restored.next
	s.entries = restored.entries
	s.reserves = restored.reserves
	s.adjustments = restored.adjustments
	s.closedPeriods = restored.closedPeriods
	s.batches = restored.batches
	s.batchOrder = restored.batchOrder
	s.lastBatchByPair = restored.lastBatchByPair
	return nil
}

func restoreLedger(snapshot settlementSnapshot) (*CommerceSettlementBatch, error) {
	if snapshot.Now < 0 || snapshot.NextBatchSeq < 0 {
		return nil, ErrBadSnapshot
	}
	restored := &CommerceSettlementBatch{
		cfg:             snapshot.Config,
		now:             snapshot.Now,
		next:            snapshot.NextBatchSeq,
		entries:         make(map[string]*SplitEntry, len(snapshot.Entries)),
		reserves:        make(map[string]*ReserveLot, len(snapshot.Reserves)),
		adjustments:     make(map[string]*adjustmentRecord, len(snapshot.Adjustments)),
		closedPeriods:   make(map[string]bool, len(snapshot.Periods)),
		batches:         make(map[string]*SettlementBatch, len(snapshot.Batches)),
		batchOrder:      append([]string(nil), snapshot.BatchOrder...),
		lastBatchByPair: make(map[string]string, len(snapshot.LastBatch)),
	}

	for _, period := range snapshot.Periods {
		if blank(period) {
			return nil, ErrBadSnapshot
		}
		if restored.closedPeriods[period] {
			return nil, ErrBadSnapshot
		}
		restored.closedPeriods[period] = true
	}

	for _, entry := range snapshot.Entries {
		if !validEntryRecord(entry) {
			return nil, ErrBadSnapshot
		}
		if _, exists := restored.entries[entry.EntryID]; exists {
			return nil, ErrBadSnapshot
		}
		restored.entries[entry.EntryID] = cloneEntryPointer(entry)
	}
	if restored.cfg.MaxEntries > 0 && len(restored.entries) > restored.cfg.MaxEntries {
		return nil, ErrBadSnapshot
	}

	for _, lot := range snapshot.Reserves {
		if blank(lot.ReserveID) || blank(lot.MerchantID) || blank(lot.Currency) || lot.Amount <= 0 {
			return nil, ErrBadSnapshot
		}
		if lot.State != ReserveStateHeld && lot.State != ReserveStateAged && lot.State != ReserveStateReleased {
			return nil, ErrBadSnapshot
		}
		if _, exists := restored.reserves[lot.ReserveID]; exists {
			return nil, ErrBadSnapshot
		}
		restored.reserves[lot.ReserveID] = cloneReservePointer(lot)
	}

	for _, adj := range snapshot.Adjustments {
		if blank(adj.AdjustmentID) || blank(adj.MerchantID) || blank(adj.Currency) || adj.Amount >= 0 {
			return nil, ErrBadSnapshot
		}
		if adj.Remaining > 0 || adj.Remaining < adj.Amount {
			return nil, ErrBadSnapshot
		}
		switch adj.State {
		case AdjustmentStateOpen:
			if adj.Remaining != adj.Amount || adj.BatchID != "" {
				return nil, ErrBadSnapshot
			}
		case AdjustmentStateApplied:
			if adj.Remaining != 0 || adj.BatchID == "" {
				return nil, ErrBadSnapshot
			}
		case AdjustmentStateCarried:
			if adj.Remaining == 0 || adj.BatchID == "" {
				return nil, ErrBadSnapshot
			}
		default:
			return nil, ErrBadSnapshot
		}
		if _, exists := restored.adjustments[adj.AdjustmentID]; exists {
			return nil, ErrBadSnapshot
		}
		record := &adjustmentRecord{
			adjustment: NegativeAdjustment{
				AdjustmentID: adj.AdjustmentID,
				MerchantID:   adj.MerchantID,
				Currency:     adj.Currency,
				Amount:       adj.Amount,
				State:        adj.State,
				BatchID:      adj.BatchID,
			},
			remaining: adj.Remaining,
		}
		restored.adjustments[adj.AdjustmentID] = record
	}

	for _, batch := range snapshot.Batches {
		if blank(batch.BatchID) || blank(batch.MerchantID) || blank(batch.Currency) {
			return nil, ErrBadSnapshot
		}
		if _, exists := restored.batches[batch.BatchID]; exists {
			return nil, ErrBadSnapshot
		}
		switch batch.State {
		case BatchStateOpen, BatchStateClosed, BatchStatePaid, BatchStateFailed:
		default:
			return nil, ErrBadSnapshot
		}
		if batch.Payout < 0 || batch.EntryTotal < 0 || batch.ReserveTotal < 0 || batch.AdjustmentTotal > 0 {
			return nil, ErrBadSnapshot
		}
		if batch.Payout != batch.EntryTotal+batch.ReserveTotal+batch.AdjustmentTotal {
			return nil, ErrBadSnapshot
		}
		seenEntries := make(map[string]bool)
		var entryTotal int64
		for _, entryID := range batch.EntryIDs {
			if seenEntries[entryID] {
				return nil, ErrBadSnapshot
			}
			seenEntries[entryID] = true
			entry, ok := restored.entries[entryID]
			if !ok || entry.MerchantID != batch.MerchantID || entry.Currency != batch.Currency {
				return nil, ErrBadSnapshot
			}
			entryTotal += entry.MerchantShare
		}
		if entryTotal != batch.EntryTotal {
			return nil, ErrBadSnapshot
		}
		seenReserves := make(map[string]bool)
		var reserveTotal int64
		for _, reserveID := range batch.ReserveIDs {
			if seenReserves[reserveID] {
				return nil, ErrBadSnapshot
			}
			seenReserves[reserveID] = true
			lot, ok := restored.reserves[reserveID]
			if !ok || lot.MerchantID != batch.MerchantID || lot.Currency != batch.Currency {
				return nil, ErrBadSnapshot
			}
			reserveTotal += lot.Amount
		}
		if reserveTotal != batch.ReserveTotal {
			return nil, ErrBadSnapshot
		}
		seenAdjustments := make(map[string]bool)
		for _, adjustmentID := range batch.AdjustmentIDs {
			if seenAdjustments[adjustmentID] {
				return nil, ErrBadSnapshot
			}
			seenAdjustments[adjustmentID] = true
			record, ok := restored.adjustments[adjustmentID]
			if !ok || record.adjustment.MerchantID != batch.MerchantID || record.adjustment.Currency != batch.Currency {
				return nil, ErrBadSnapshot
			}
		}
		restored.batches[batch.BatchID] = cloneBatchPointer(batch)
	}

	if len(restored.batchOrder) != len(restored.batches) {
		return nil, ErrBadSnapshot
	}
	seenBatches := make(map[string]bool)
	for _, batchID := range restored.batchOrder {
		if seenBatches[batchID] {
			return nil, ErrBadSnapshot
		}
		if _, ok := restored.batches[batchID]; !ok {
			return nil, ErrBadSnapshot
		}
		seenBatches[batchID] = true
	}

	for key, batchID := range snapshot.LastBatch {
		merchantID, currency, ok := splitPairKey(key)
		if !ok {
			return nil, ErrBadSnapshot
		}
		batch, exists := restored.batches[batchID]
		if !exists || batch.MerchantID != merchantID || batch.Currency != currency {
			return nil, ErrBadSnapshot
		}
		restored.lastBatchByPair[key] = batchID
	}

	if len(restored.batches) > 0 && restored.next < len(restored.batches) {
		return nil, ErrBadSnapshot
	}

	for _, entry := range restored.entries {
		switch entry.State {
		case EntryStateOpen:
			if entry.BatchID != "" {
				return nil, ErrBadSnapshot
			}
		case EntryStateBatched, EntryStatePaid:
			batch, ok := restored.batches[entry.BatchID]
			if !ok || !batchContains(batch.EntryIDs, entry.EntryID) {
				return nil, ErrBadSnapshot
			}
			if entry.State == EntryStateBatched && !entry.Captured {
				return nil, ErrBadSnapshot
			}
			if entry.State == EntryStatePaid && batch.State != BatchStatePaid {
				return nil, ErrBadSnapshot
			}
		default:
			return nil, ErrBadSnapshot
		}
	}
	for _, lot := range restored.reserves {
		switch lot.State {
		case ReserveStateHeld:
			if lot.BatchID != "" {
				return nil, ErrBadSnapshot
			}
		case ReserveStateAged:
			batch, ok := restored.batches[lot.BatchID]
			if !ok || !batchContains(batch.ReserveIDs, lot.ReserveID) || batch.State == BatchStatePaid {
				return nil, ErrBadSnapshot
			}
		case ReserveStateReleased:
			batch, ok := restored.batches[lot.BatchID]
			if !ok || !batchContains(batch.ReserveIDs, lot.ReserveID) || batch.State != BatchStatePaid {
				return nil, ErrBadSnapshot
			}
		}
	}

	return restored, nil
}

func validEntryRecord(entry SplitEntry) bool {
	if blank(entry.EntryID) || blank(entry.MerchantID) || blank(entry.Currency) || blank(entry.PeriodID) {
		return false
	}
	if entry.Amount <= 0 || entry.Fee < 0 || entry.Reserve < 0 {
		return false
	}
	if entry.MerchantShare != entry.Amount-entry.Fee-entry.Reserve || entry.MerchantShare < 0 {
		return false
	}
	switch entry.State {
	case EntryStateOpen, EntryStateBatched, EntryStatePaid:
		return true
	default:
		return false
	}
}

func (s *CommerceSettlementBatch) nextBatchIDLocked() string {
	s.next++
	return fmt.Sprintf("batch-%d", s.next)
}

func reserveAged(now, heldAt, age time.Duration) bool {
	if age <= 0 {
		return true
	}
	return now >= heldAt && now-heldAt >= age
}

func batchContains(ids []string, id string) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}
	return false
}

func blank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func pairKey(merchantID, currency string) string {
	return merchantID + "\x00" + currency
}

func splitPairKey(key string) (string, string, bool) {
	merchantID, currency, ok := strings.Cut(key, "\x00")
	if !ok || blank(merchantID) || blank(currency) || strings.Contains(currency, "\x00") {
		return "", "", false
	}
	return merchantID, currency, true
}

func cloneEntry(entry SplitEntry) SplitEntry {
	return entry
}

func cloneEntryPointer(entry SplitEntry) *SplitEntry {
	copy := entry
	return &copy
}

func cloneReserve(lot ReserveLot) ReserveLot {
	return lot
}

func cloneReservePointer(lot ReserveLot) *ReserveLot {
	copy := lot
	return &copy
}

func cloneAdjustment(adj NegativeAdjustment) NegativeAdjustment {
	return adj
}

func cloneBatch(batch SettlementBatch) SettlementBatch {
	batch.Periods = append([]string(nil), batch.Periods...)
	batch.EntryIDs = append([]string(nil), batch.EntryIDs...)
	batch.ReserveIDs = append([]string(nil), batch.ReserveIDs...)
	batch.AdjustmentIDs = append([]string(nil), batch.AdjustmentIDs...)
	return batch
}

func cloneBatchPointer(batch SettlementBatch) *SettlementBatch {
	copy := cloneBatch(batch)
	return &copy
}
