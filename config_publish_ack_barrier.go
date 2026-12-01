package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidPublishID          = errors.New("invalid publish id")
	ErrInvalidVersion            = errors.New("invalid config version")
	ErrNoSubscribers             = errors.New("no subscribers registered")
	ErrTooManySubscribers        = errors.New("subscriber limit reached")
	ErrPublishExists             = errors.New("config publish already registered")
	ErrPublishNotFound           = errors.New("config publish not found")
	ErrGateFrozen                = errors.New("publish gate already frozen")
	ErrGateNotFrozen             = errors.New("publish gate not frozen")
	ErrStateConflict             = errors.New("publish gate state conflict")
	ErrNotSubscriber             = errors.New("subscriber not in frozen list")
	ErrMissingListRequired       = errors.New("manual commit requires a missing list")
	ErrInvalidMissingList        = errors.New("invalid missing subscriber list")
	ErrMissingListMismatch       = errors.New("missing list does not match pending acks")
	ErrMissingRequiredSubscriber = errors.New("required subscriber from previous version missing")
	ErrBadSnapshot               = errors.New("malformed publish barrier snapshot")
)

// Publish gate states.
const (
	GatePrepared     = "prepared"
	GateDistributing = "distributing"
	GateWaitingAck   = "waiting_ack"
	GateCommitted    = "committed"
	GateSuspended    = "suspended"
	GateAborted      = "aborted"
)

// Audit entry kinds.
const (
	AuditAck          = "ack"
	AuditLateAck      = "late_ack"
	AuditAutoCommit   = "auto_commit"
	AuditManualCommit = "manual_commit"
	AuditSuspend      = "suspend"
	AuditAbort        = "abort"
)

// BarrierConfig carries the subscriber and acknowledgement budgets.
type BarrierConfig struct {
	MaxSubscribers int
	AckWindow      time.Duration
}

// Gate is the frozen state of one configuration publish.
type Gate struct {
	PublishID   string
	Version     string
	State       string
	Subscribers []string
	Acked       []string
	Missing     []string
	Frozen      bool
	AckDeadline time.Time
	CommittedAt time.Time
	MissingList []string
}

// AuditEntry is one append-only record of a publish gate.
type AuditEntry struct {
	PublishID    string
	Kind         string
	SubscriberID string
	At           time.Time
	Subscribers  []string
}

// ConfigPublishAckBarrier gates configuration commits on subscriber acks.
type ConfigPublishAckBarrier struct {
	cfg BarrierConfig
}

// NewConfigPublishAckBarrier builds an empty publish barrier.
func NewConfigPublishAckBarrier(cfg BarrierConfig) *ConfigPublishAckBarrier {
	return &ConfigPublishAckBarrier{cfg: cfg}
}

// Config returns the barrier budgets.
func (b *ConfigPublishAckBarrier) Config() BarrierConfig {
	return b.cfg
}

// SetNow moves the barrier clock used for acknowledgement deadlines.
func (b *ConfigPublishAckBarrier) SetNow(now time.Time) {
}

// RegisterPublish prepares one configuration publish with its subscribers.
func (b *ConfigPublishAckBarrier) RegisterPublish(publishID, version string, subscribers []string) (Gate, error) {
	return Gate{}, errNotImplemented
}

// JoinSubscriber adds one subscriber before the gate is frozen.
func (b *ConfigPublishAckBarrier) JoinSubscriber(publishID, subscriberID string) (Gate, error) {
	return Gate{}, errNotImplemented
}

// LeaveSubscriber removes one subscriber before the gate is frozen.
func (b *ConfigPublishAckBarrier) LeaveSubscriber(publishID, subscriberID string) error {
	return errNotImplemented
}

// Freeze fixes the subscriber list and acknowledgement bitmap.
func (b *ConfigPublishAckBarrier) Freeze(publishID string) (Gate, error) {
	return Gate{}, errNotImplemented
}

// Distribute moves a frozen publish to the acknowledgement wait.
func (b *ConfigPublishAckBarrier) Distribute(publishID string) (Gate, error) {
	return Gate{}, errNotImplemented
}

// Ack records one subscriber acknowledgement.
func (b *ConfigPublishAckBarrier) Ack(publishID, subscriberID string) (Gate, error) {
	return Gate{}, errNotImplemented
}

// ExpireDue suspends waiting publishes whose acknowledgement window ended.
func (b *ConfigPublishAckBarrier) ExpireDue(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// ManualCommit commits a suspended publish with its missing list.
func (b *ConfigPublishAckBarrier) ManualCommit(publishID string, missing []string) (Gate, error) {
	return Gate{}, errNotImplemented
}

// Abort aborts a publish that has not reached a terminal state.
func (b *ConfigPublishAckBarrier) Abort(publishID string) (Gate, error) {
	return Gate{}, errNotImplemented
}

// GateState returns a copy of one publish gate.
func (b *ConfigPublishAckBarrier) GateState(publishID string) (Gate, bool) {
	return Gate{}, false
}

// Audit returns the append-only audit trail of one publish.
func (b *ConfigPublishAckBarrier) Audit(publishID string) []AuditEntry {
	return nil
}

// Snapshot serialises gates, bitmaps, missing lists and audit entries.
func (b *ConfigPublishAckBarrier) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the barrier content with a snapshot payload.
func (b *ConfigPublishAckBarrier) Restore(data []byte) error {
	return errNotImplemented
}
