package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidRequestID  = errors.New("invalid request id")
	ErrInvalidAttemptID  = errors.New("invalid attempt id")
	ErrGroupExists       = errors.New("hedge group already exists")
	ErrGroupNotFound     = errors.New("hedge group not found")
	ErrGroupLimit        = errors.New("hedge group limit reached")
	ErrGroupSettled      = errors.New("hedge group already settled")
	ErrAttemptExists     = errors.New("attempt already exists")
	ErrAttemptNotFound   = errors.New("attempt not found")
	ErrAttemptState      = errors.New("attempt state conflict")
	ErrHedgeNotDue       = errors.New("hedge trigger window not reached")
	ErrHedgeLimit        = errors.New("hedge attempt already dispatched")
	ErrCancelNotSent     = errors.New("cancel request was not issued")
	ErrCancelTimeout     = errors.New("cancel confirmation deadline passed")
	ErrIrreversibleStage = errors.New("attempt passed the irreversible write stage")
	ErrBadSnapshot       = errors.New("malformed scheduler snapshot")
)

// Group lifecycle states.
const (
	GroupStatePending  = "pending"
	GroupStatePrimary  = "primary_in_flight"
	GroupStateHedge    = "hedge_in_flight"
	GroupStateSettling = "settling"
	GroupStateSettled  = "settled"
)

// Attempt roles.
const (
	AttemptRolePrimary = "primary"
	AttemptRoleHedge   = "hedge"
)

// Attempt stages.
const (
	AttemptStageDispatched   = "dispatched"
	AttemptStageProbing      = "probing"
	AttemptStageIrreversible = "irreversible"
	AttemptStageCompleted    = "completed"
	AttemptStageCanceled     = "canceled"
)

// Attempt outcomes.
const (
	AttemptOutcomeSuccess  = "success"
	AttemptOutcomeFailure  = "failure"
	AttemptOutcomeCanceled = "canceled"
)

// Cancel request states.
const (
	CancelStateNone        = "none"
	CancelStateSent        = "sent"
	CancelStateConfirmed   = "confirmed"
	CancelStateUnconfirmed = "unconfirmed"
)

// Hedge decision reasons.
const (
	HedgeReasonDue               = "window_elapsed"
	HedgeReasonWindowNotDue      = "window_not_due"
	HedgeReasonAlreadyDispatched = "hedge_already_dispatched"
	HedgeReasonSettled           = "group_settled"
	HedgeReasonNoPrimary         = "no_primary_attempt"
)

// HedgeConfig carries the budgets of the scheduler.
type HedgeConfig struct {
	HedgeAfter          time.Duration
	CancelTimeout       time.Duration
	MaxGroups           int
	MaxAttemptsPerGroup int
}

// HedgeAttempt is one dispatched try inside a hedge group.
type HedgeAttempt struct {
	ReqID           string
	AttemptID       string
	Role            string
	Stage           string
	Outcome         string
	CancelState     string
	DispatchedAt    time.Time
	IrreversibleAt  time.Time
	FinishedAt      time.Time
	WriteAttributed bool
}

// HedgeGroup is the execution group of one logical request.
type HedgeGroup struct {
	ReqID               string
	State               string
	PrimaryID           string
	HedgeID             string
	Reason              string
	OpenedAt            time.Time
	PrimaryDispatchedAt time.Time
	HedgeDispatchedAt   time.Time
	SettledAt           time.Time
}

// AttemptResult is the outcome an attempt reports back.
type AttemptResult struct {
	Success bool
	Failure string
}

// HedgeDecision reports whether a hedge attempt may be dispatched.
type HedgeDecision struct {
	ShouldDispatch bool
	Reason         string
}

// CancelTicket records one cancel request and its confirmation state.
type CancelTicket struct {
	ReqID       string
	AttemptID   string
	State       string
	SentAt      time.Time
	Deadline    time.Time
	ConfirmedAt time.Time
}

// AttemptStage is the per-attempt ledger line of a settlement.
type AttemptStage struct {
	AttemptID   string
	Role        string
	Stage       string
	Outcome     string
	CancelState string
}

// AttemptWrite attributes one irreversible side effect to an attempt.
type AttemptWrite struct {
	AttemptID string
	Role      string
	Stage     string
}

// GroupSettlement is the closing ledger of a hedge group.
type GroupSettlement struct {
	ReqID    string
	State    string
	Reason   string
	Attempts []AttemptStage
	Writes   []AttemptWrite
}

// ReqHedgeGroupScheduler owns hedge groups for logical requests.
type ReqHedgeGroupScheduler struct {
	cfg HedgeConfig
}

// NewReqHedgeGroupScheduler builds an empty scheduler with the given budgets.
func NewReqHedgeGroupScheduler(cfg HedgeConfig) *ReqHedgeGroupScheduler {
	return &ReqHedgeGroupScheduler{cfg: cfg}
}

// Config returns the budgets the scheduler was built with.
func (s *ReqHedgeGroupScheduler) Config() HedgeConfig {
	return s.cfg
}

// SetNow moves the scheduler clock used for trigger windows and cancel deadlines.
func (s *ReqHedgeGroupScheduler) SetNow(now time.Time) {
}

// OpenGroup creates a pending group for one logical request.
func (s *ReqHedgeGroupScheduler) OpenGroup(reqID string) (HedgeGroup, error) {
	return HedgeGroup{}, errNotImplemented
}

// DispatchPrimary starts the primary attempt of a pending group.
func (s *ReqHedgeGroupScheduler) DispatchPrimary(reqID, attemptID string) (HedgeAttempt, error) {
	return HedgeAttempt{}, errNotImplemented
}

// EvaluateHedge reports whether the group may add its single hedge attempt.
func (s *ReqHedgeGroupScheduler) EvaluateHedge(reqID string) (HedgeDecision, error) {
	return HedgeDecision{}, errNotImplemented
}

// DispatchHedge adds the hedge attempt to a group whose trigger window elapsed.
func (s *ReqHedgeGroupScheduler) DispatchHedge(reqID, attemptID string) (HedgeAttempt, error) {
	return HedgeAttempt{}, errNotImplemented
}

// MarkIrreversible records that an attempt entered the irreversible write stage.
func (s *ReqHedgeGroupScheduler) MarkIrreversible(reqID, attemptID string) (HedgeAttempt, error) {
	return HedgeAttempt{}, errNotImplemented
}

// RequestCancel issues a cancel request with a confirmation deadline.
func (s *ReqHedgeGroupScheduler) RequestCancel(reqID, attemptID string) (CancelTicket, error) {
	return CancelTicket{}, errNotImplemented
}

// ConfirmCancel records that the downstream confirmed the cancel request.
func (s *ReqHedgeGroupScheduler) ConfirmCancel(reqID, attemptID string) (CancelTicket, error) {
	return CancelTicket{}, errNotImplemented
}

// ExpireCancels marks overdue unconfirmed cancel requests and returns how many expired.
func (s *ReqHedgeGroupScheduler) ExpireCancels(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// RecordResult records the success or failure of one in-flight attempt.
func (s *ReqHedgeGroupScheduler) RecordResult(reqID, attemptID string, result AttemptResult) (HedgeAttempt, error) {
	return HedgeAttempt{}, errNotImplemented
}

// SettleGroup closes a group and returns the per-attempt settlement ledger.
func (s *ReqHedgeGroupScheduler) SettleGroup(reqID, reason string) (GroupSettlement, error) {
	return GroupSettlement{}, errNotImplemented
}

// GroupState returns a copy of the group record.
func (s *ReqHedgeGroupScheduler) GroupState(reqID string) (HedgeGroup, bool) {
	return HedgeGroup{}, false
}

// Attempts returns the attempts of a group in dispatch order.
func (s *ReqHedgeGroupScheduler) Attempts(reqID string) []HedgeAttempt {
	return nil
}

// CancelTickets returns the cancel tickets of a group in issue order.
func (s *ReqHedgeGroupScheduler) CancelTickets(reqID string) []CancelTicket {
	return nil
}

// InFlightGroups counts the groups that are not settled yet.
func (s *ReqHedgeGroupScheduler) InFlightGroups() int {
	return 0
}

// Snapshot serialises the scheduler for recovery.
func (s *ReqHedgeGroupScheduler) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the scheduler content with a snapshot payload.
func (s *ReqHedgeGroupScheduler) Restore(data []byte) error {
	return errNotImplemented
}
