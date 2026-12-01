package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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

// FulfillAttemptLedger owns waybills, numbered attempts and address versions.
type FulfillAttemptLedger struct {
	mu  sync.Mutex
	cfg DeliveryConfig
}

// NewFulfillAttemptLedger builds an empty delivery ledger with the given limits.
func NewFulfillAttemptLedger(cfg DeliveryConfig) *FulfillAttemptLedger {
	return &FulfillAttemptLedger{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (l *FulfillAttemptLedger) Config() DeliveryConfig {
	return l.cfg
}

// SetNow moves the ledger clock used for attempt timestamps.
func (l *FulfillAttemptLedger) SetNow(now time.Time) {
}

// ScheduleAttempt creates a waybill and its first scheduled attempt.
func (l *FulfillAttemptLedger) ScheduleAttempt(waybillID, addressID string) (DeliveryAttempt, error) {
	return DeliveryAttempt{}, errNotImplemented
}

// Depart starts the latest scheduled attempt and locks its address version.
func (l *FulfillAttemptLedger) Depart(waybillID string) (DeliveryAttempt, error) {
	return DeliveryAttempt{}, errNotImplemented
}

// RecordOutcome records the first outcome of one departed attempt.
func (l *FulfillAttemptLedger) RecordOutcome(waybillID string, seq int, result, reason string) (RecordResult, error) {
	return RecordResult{}, errNotImplemented
}

// Reschedule creates the next scheduled attempt after a failed attempt.
func (l *FulfillAttemptLedger) Reschedule(waybillID string) (DeliveryAttempt, error) {
	return DeliveryAttempt{}, errNotImplemented
}

// CorrectAddress creates a new address version for future departures.
func (l *FulfillAttemptLedger) CorrectAddress(waybillID, addressID string) (AddressVersion, error) {
	return AddressVersion{}, errNotImplemented
}

// ReturnToSender closes a waybill that exhausted its attempts.
func (l *FulfillAttemptLedger) ReturnToSender(waybillID, reason string) (Waybill, error) {
	return Waybill{}, errNotImplemented
}

// GetAttempts returns the numbered attempts of one waybill in ascending order.
func (l *FulfillAttemptLedger) GetAttempts(waybillID string) ([]DeliveryAttempt, error) {
	return nil, errNotImplemented
}

// WaybillState returns a copy of one waybill.
func (l *FulfillAttemptLedger) WaybillState(waybillID string) (Waybill, bool) {
	return Waybill{}, false
}

// Snapshot serialises the delivery ledger for recovery.
func (l *FulfillAttemptLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the delivery content with a snapshot payload.
func (l *FulfillAttemptLedger) Restore(data []byte) error {
	return errNotImplemented
}
