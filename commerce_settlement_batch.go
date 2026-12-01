package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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

// CommerceSettlementBatch owns split entries, reserves and settlement batches.
type CommerceSettlementBatch struct {
	cfg SettlementConfig
}

// NewCommerceSettlementBatch builds an empty settlement book.
func NewCommerceSettlementBatch(cfg SettlementConfig) *CommerceSettlementBatch {
	return &CommerceSettlementBatch{cfg: cfg}
}

// Config returns the limits the book was built with.
func (s *CommerceSettlementBatch) Config() SettlementConfig {
	return s.cfg
}

// Advance moves the settlement clock forward by the given elapsed time.
func (s *CommerceSettlementBatch) Advance(elapsed time.Duration) error {
	return errNotImplemented
}

// RegisterEntry records one captured or pending split entry.
func (s *CommerceSettlementBatch) RegisterEntry(entry SplitEntry) (SplitEntry, error) {
	return SplitEntry{}, errNotImplemented
}

// CaptureEntry marks one split entry as captured.
func (s *CommerceSettlementBatch) CaptureEntry(entryID string) (SplitEntry, error) {
	return SplitEntry{}, errNotImplemented
}

// RegisterReserve records one held reserve lot.
func (s *CommerceSettlementBatch) RegisterReserve(lot ReserveLot) (ReserveLot, error) {
	return ReserveLot{}, errNotImplemented
}

// RegisterAdjustment records one negative adjustment.
func (s *CommerceSettlementBatch) RegisterAdjustment(adj NegativeAdjustment) (NegativeAdjustment, error) {
	return NegativeAdjustment{}, errNotImplemented
}

// ClosePeriod closes one settlement period.
func (s *CommerceSettlementBatch) ClosePeriod(periodID string) error {
	return errNotImplemented
}

// PeriodClosed reports whether one settlement period is closed.
func (s *CommerceSettlementBatch) PeriodClosed(periodID string) bool {
	return false
}

// CloseBatch aggregates every settleable item of one merchant and currency.
func (s *CommerceSettlementBatch) CloseBatch(merchantID, currency string) (SettlementBatch, error) {
	return SettlementBatch{}, errNotImplemented
}

// Batch returns one settlement batch by identifier.
func (s *CommerceSettlementBatch) Batch(batchID string) (SettlementBatch, bool) {
	return SettlementBatch{}, false
}

// BatchEntries returns the split entries of one batch sorted by entry identifier.
func (s *CommerceSettlementBatch) BatchEntries(batchID string) []SplitEntry {
	return nil
}

// Payout pays one closed or failed batch exactly once.
func (s *CommerceSettlementBatch) Payout(batchID string) (SettlementBatch, error) {
	return SettlementBatch{}, errNotImplemented
}

// FailPayout records a failed payout for one closed batch.
func (s *CommerceSettlementBatch) FailPayout(batchID, reason string) (SettlementBatch, error) {
	return SettlementBatch{}, errNotImplemented
}

// EntryState returns one split entry record.
func (s *CommerceSettlementBatch) EntryState(entryID string) (SplitEntry, bool) {
	return SplitEntry{}, false
}

// ReserveState returns one reserve lot record.
func (s *CommerceSettlementBatch) ReserveState(reserveID string) (ReserveLot, bool) {
	return ReserveLot{}, false
}

// Snapshot serialises the settlement book for recovery.
func (s *CommerceSettlementBatch) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the settlement book with a snapshot payload.
func (s *CommerceSettlementBatch) Restore(data []byte) error {
	return errNotImplemented
}
