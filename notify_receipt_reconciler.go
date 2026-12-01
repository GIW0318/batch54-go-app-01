package task

import (
	"errors"
	"time"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidNotify    = errors.New("invalid notification id")
	ErrInvalidChannel   = errors.New("invalid channel")
	ErrInvalidMessageID = errors.New("invalid channel message id")
	ErrInvalidAttemptID = errors.New("invalid attempt id")
	ErrAttemptExists    = errors.New("channel attempt already exists")
	ErrAttemptLimit     = errors.New("channel attempt limit reached")
	ErrMessageIDInUse   = errors.New("channel message id already bound")
	ErrInvalidReceipt   = errors.New("invalid receipt")
	ErrUnknownSource    = errors.New("unknown receipt source")
	ErrUnknownStatus    = errors.New("unknown receipt status")
	ErrNoEvidence       = errors.New("no evidence for channel message")
	ErrNoAttempts       = errors.New("no channel attempts for notification")
	ErrVerdictNotReady  = errors.New("notification verdict not ready to settle")
	ErrBadSnapshot      = errors.New("malformed reconciler snapshot")
)

// Receipt sources ordered from lowest to highest authority.
const (
	SourceCarrier = "carrier"
	SourceGateway = "gateway"
	SourceClient  = "client"
)

// Channel level receipt outcomes.
const (
	ReceiptDelivered = "delivered"
	ReceiptBounced   = "bounced"
	ReceiptFailed    = "failed"
)

// Notification level verdicts.
const (
	VerdictPending      = "pending"
	VerdictInsufficient = "insufficient_evidence"
	VerdictDelivered    = "delivered"
	VerdictFailed       = "failed"
	VerdictSettled      = "settled"
)

// ReconcileConfig carries the per channel attempt limit.
type ReconcileConfig struct {
	MaxAttemptsPerChannel int
}

// ChannelAttempt is one delivery try of one notification on one channel.
type ChannelAttempt struct {
	NotifyID   string
	Channel    string
	AttemptID  string
	MessageID  string
	Token      string
	Superseded bool
	CreatedAt  time.Time
}

// Receipt is one channel receipt keyed by channel message id and event time.
type Receipt struct {
	NotifyID   string
	Channel    string
	MessageID  string
	AttemptID  string
	Source     string
	Status     string
	EventAt    time.Time
	ReceivedAt time.Time
	Attributed bool
}

// Evidence is one attributed receipt fact of a channel message.
type Evidence struct {
	NotifyID   string
	MessageID  string
	Source     string
	Status     string
	EventAt    time.Time
	ReceivedAt time.Time
}

// Resolution is the conflict decision outcome of one channel message.
type Resolution struct {
	NotifyID  string
	MessageID string
	Resolved  bool
	Status    string
	Source    string
	EventAt   time.Time
	Reason    string
}

// NotificationVerdict is the notification level conclusion recomputed from evidence.
type NotificationVerdict struct {
	NotifyID          string
	Status            string
	DeliveredChannels []string
	RetryChannels     []string
	Reason            string
	EvidenceCount     int
	Settled           bool
	ComputedAt        time.Time
}

// QueryTicket is a request for a human to settle an undecidable receipt conflict.
type QueryTicket struct {
	ID        string
	NotifyID  string
	MessageID string
	Reason    string
	OpenedAt  time.Time
}

// NotifyReceiptReconciler reconciles per channel receipts into one verdict.
type NotifyReceiptReconciler struct {
	cfg ReconcileConfig
}

// NewNotifyReceiptReconciler builds an empty reconciler with the given limits.
func NewNotifyReceiptReconciler(cfg ReconcileConfig) *NotifyReceiptReconciler {
	return &NotifyReceiptReconciler{cfg: cfg}
}

// Config returns the limits the reconciler was built with.
func (r *NotifyReceiptReconciler) Config() ReconcileConfig {
	return r.cfg
}

// SetNow moves the clock used for attempts, receipts and tickets.
func (r *NotifyReceiptReconciler) SetNow(now time.Time) {
}

// RegisterAttempt binds one channel message id to a notification attempt.
func (r *NotifyReceiptReconciler) RegisterAttempt(notifyID, channel, attemptID, messageID, token string) (ChannelAttempt, error) {
	return ChannelAttempt{}, errNotImplemented
}

// SubmitReceipt records one receipt and attributes it by channel message id.
func (r *NotifyReceiptReconciler) SubmitReceipt(receipt Receipt) (Receipt, error) {
	return Receipt{}, errNotImplemented
}

// Attempts lists the channel attempts of a notification.
func (r *NotifyReceiptReconciler) Attempts(notifyID string) ([]ChannelAttempt, error) {
	return nil, errNotImplemented
}

// Receipts lists the submitted receipts of a notification in receipt order.
func (r *NotifyReceiptReconciler) Receipts(notifyID string) ([]Receipt, error) {
	return nil, errNotImplemented
}

// ResolveConflict decides one channel message from its evidence set.
func (r *NotifyReceiptReconciler) ResolveConflict(notifyID, messageID string) (Resolution, error) {
	return Resolution{}, errNotImplemented
}

// RecomputeVerdict derives the notification verdict from all channel evidence.
func (r *NotifyReceiptReconciler) RecomputeVerdict(notifyID string) (NotificationVerdict, error) {
	return NotificationVerdict{}, errNotImplemented
}

// OpenQuery opens a query ticket for an undecidable record.
func (r *NotifyReceiptReconciler) OpenQuery(notifyID, messageID, reason string) (QueryTicket, error) {
	return QueryTicket{}, errNotImplemented
}

// Queries lists the opened query tickets.
func (r *NotifyReceiptReconciler) Queries() []QueryTicket {
	return nil
}

// Reconcile settles a verdict that is ready and keeps it settled.
func (r *NotifyReceiptReconciler) Reconcile(notifyID string) (NotificationVerdict, error) {
	return NotificationVerdict{}, errNotImplemented
}

// GetVerdict returns the current verdict of a notification.
func (r *NotifyReceiptReconciler) GetVerdict(notifyID string) (NotificationVerdict, bool) {
	return NotificationVerdict{}, false
}

// Snapshot serialises the reconciler contents for recovery.
func (r *NotifyReceiptReconciler) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the reconciler contents with a snapshot payload.
func (r *NotifyReceiptReconciler) Restore(data []byte) error {
	return errNotImplemented
}
