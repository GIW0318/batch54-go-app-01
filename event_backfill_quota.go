package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidSessionID = errors.New("invalid backfill session id")
	ErrSessionExists    = errors.New("backfill session already exists")
	ErrSessionNotFound  = errors.New("backfill session not found")
	ErrSessionLimit     = errors.New("concurrent backfill session limit reached")
	ErrSessionState     = errors.New("backfill session state conflict")
	ErrSessionExpired   = errors.New("backfill session reclaimed after pause expiry")
	ErrAdmissionDenied  = errors.New("backfill admission denied")
	ErrInvalidUnits     = errors.New("invalid quota units")
	ErrBatchExists      = errors.New("backfill batch sequence already used")
	ErrBatchNotFound    = errors.New("backfill batch not found")
	ErrBatchState       = errors.New("backfill batch state conflict")
	ErrBatchTooLarge    = errors.New("backfill batch exceeds size limit")
	ErrInFlightLimit    = errors.New("in-flight backfill batch limit reached")
	ErrQuotaExhausted   = errors.New("outbound quota exhausted")
	ErrBadSnapshot      = errors.New("malformed quota snapshot")
)

// Backfill session states.
const (
	SessionStateAdmitted    = "admitted"
	SessionStateBackfilling = "backfilling"
	SessionStateCaughtUp    = "caught_up"
	SessionStatePaused      = "paused"
	SessionStateReclaimed   = "reclaimed"
	SessionStateEnded       = "ended"
)

// Backfill batch states.
const (
	BatchStatePending   = "pending"
	BatchStateClaimed   = "claimed"
	BatchStateSent      = "sent"
	BatchStateConfirmed = "confirmed"
)

// Admission reasons.
const (
	AdmissionReasonBudget = "insufficient_budget"
)

// QuotaConfig carries the shared outbound budgets.
type QuotaConfig struct {
	TotalQuota         int
	RealtimeReserve    int
	MaxSessions        int
	MaxInFlightBatches int
	MaxBatchSize       int
	PauseTTL           time.Duration
}

// QuotaView is the three-way split of the outbound quota.
type QuotaView struct {
	Total            int
	RealtimeReserved int
	BackfillCap      int
	Borrowed         int
	RealtimeUsed     int
	Available        int
}

// BackfillSession is one admitted backfill consumer.
type BackfillSession struct {
	SessionID    string
	State        string
	ConfirmedSeq int64
	PausedAt     time.Time
	Reclaimed    bool
}

// BackfillBatch is one claimable slice of a session's backfill.
type BackfillBatch struct {
	SessionID   string
	Seq         int64
	Count       int
	State       string
	ClaimedAt   time.Time
	SentAt      time.Time
	ConfirmedAt time.Time
}

// AdmissionResult reports whether a session may start backfilling.
type AdmissionResult struct {
	Admitted  bool
	Requested int
	Available int
	Reason    string
}

// BackfillProgress is the durable progress of one session.
type BackfillProgress struct {
	SessionID        string
	State            string
	ConfirmedSeq     int64
	ConfirmedBatches int
	InFlightBatches  int
	PendingBatches   int
	Reclaimed        bool
}

type quotaSnapshot struct {
	Sessions     []BackfillSession `json:"sessions"`
	Batches      []BackfillBatch   `json:"batches"`
	Borrowed     int               `json:"borrowed"`
	RealtimeUsed int               `json:"realtime_used"`
}

// EventBackfillQuota arbitrates one outbound quota between realtime and backfill.
type EventBackfillQuota struct {
	cfg      QuotaConfig
	now      time.Time
	sessions map[string]*BackfillSession
	batches  map[string]map[int64]*BackfillBatch
	borrowed int
	realtime int
}

// NewEventBackfillQuota builds an empty arbiter with the given budgets.
func NewEventBackfillQuota(cfg QuotaConfig) *EventBackfillQuota {
	return &EventBackfillQuota{cfg: cfg}
}

// Config returns the budgets the arbiter was built with.
func (q *EventBackfillQuota) Config() QuotaConfig {
	return q.cfg
}

// SetNow moves the arbiter clock used for pause expiry.
func (q *EventBackfillQuota) SetNow(now time.Time) {
}

// Quota returns the current three-way split of the outbound quota.
func (q *EventBackfillQuota) Quota() QuotaView {
	return QuotaView{}
}

// Admit decides whether a session may start backfilling.
func (q *EventBackfillQuota) Admit(sessionID string, requested int) (AdmissionResult, error) {
	return AdmissionResult{}, errNotImplemented
}

// ClaimBatch claims one batch sequence for a session.
func (q *EventBackfillQuota) ClaimBatch(sessionID string, seq int64, count int) (BackfillBatch, error) {
	return BackfillBatch{}, errNotImplemented
}

// SendBatch marks a claimed batch as sent to the subscriber.
func (q *EventBackfillQuota) SendBatch(sessionID string, seq int64) (BackfillBatch, error) {
	return BackfillBatch{}, errNotImplemented
}

// ConfirmBatch acknowledges a sent batch and releases its quota.
func (q *EventBackfillQuota) ConfirmBatch(sessionID string, seq int64) (BackfillBatch, error) {
	return BackfillBatch{}, errNotImplemented
}

// PauseSession pauses a session and returns unconfirmed batches to pending.
func (q *EventBackfillQuota) PauseSession(sessionID string) (BackfillSession, error) {
	return BackfillSession{}, errNotImplemented
}

// ResumeSession resumes a paused session when it is still inside the pause limit.
func (q *EventBackfillQuota) ResumeSession(sessionID string) (BackfillSession, error) {
	return BackfillSession{}, errNotImplemented
}

// ReclaimPaused reclaims sessions paused past the limit.
func (q *EventBackfillQuota) ReclaimPaused() []BackfillSession {
	return nil
}

// Progress returns the durable progress of a session.
func (q *EventBackfillQuota) Progress(sessionID string) (BackfillProgress, error) {
	return BackfillProgress{}, errNotImplemented
}

// RealtimeEmit sends realtime events, squeezing backfill when necessary.
func (q *EventBackfillQuota) RealtimeEmit(units int) (QuotaView, error) {
	return QuotaView{}, errNotImplemented
}

// Snapshot serialises the arbiter for recovery.
func (q *EventBackfillQuota) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the arbiter content with a snapshot payload.
func (q *EventBackfillQuota) Restore(data []byte) error {
	return errNotImplemented
}
