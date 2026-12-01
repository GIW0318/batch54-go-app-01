package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

var (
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

const (
	GroupStatePending  = "pending"
	GroupStatePrimary  = "primary_in_flight"
	GroupStateHedge    = "hedge_in_flight"
	GroupStateSettling = "settling"
	GroupStateSettled  = "settled"
)

const (
	AttemptRolePrimary = "primary"
	AttemptRoleHedge   = "hedge"
)

const (
	AttemptStageDispatched   = "dispatched"
	AttemptStageProbing      = "probing"
	AttemptStageIrreversible = "irreversible"
	AttemptStageCompleted    = "completed"
	AttemptStageCanceled     = "canceled"
)

const (
	AttemptOutcomeSuccess  = "success"
	AttemptOutcomeFailure  = "failure"
	AttemptOutcomeCanceled = "canceled"
)

const (
	CancelStateNone        = "none"
	CancelStateSent        = "sent"
	CancelStateConfirmed   = "confirmed"
	CancelStateUnconfirmed = "unconfirmed"
)

const (
	HedgeReasonDue               = "window_elapsed"
	HedgeReasonWindowNotDue      = "window_not_due"
	HedgeReasonAlreadyDispatched = "hedge_already_dispatched"
	HedgeReasonSettled           = "group_settled"
	HedgeReasonNoPrimary         = "no_primary_attempt"
	HedgeReasonPrimaryFinished   = "primary_attempt_finished"
)

type HedgeConfig struct {
	HedgeAfter          time.Duration
	CancelTimeout       time.Duration
	MaxGroups           int
	MaxAttemptsPerGroup int
}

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

type AttemptResult struct {
	Success bool
	Failure string
}

type HedgeDecision struct {
	ShouldDispatch bool
	Reason         string
}

type CancelTicket struct {
	ReqID       string
	AttemptID   string
	State       string
	SentAt      time.Time
	Deadline    time.Time
	ConfirmedAt time.Time
}

type AttemptStage struct {
	AttemptID   string
	Role        string
	Stage       string
	Outcome     string
	CancelState string
}

type AttemptWrite struct {
	AttemptID string
	Role      string
	Stage     string
}

type GroupSettlement struct {
	ReqID    string
	State    string
	Reason   string
	Attempts []AttemptStage
	Writes   []AttemptWrite
}

type hedgeGroupRecord struct {
	group    HedgeGroup
	attempts []HedgeAttempt
	tickets  []CancelTicket
}

type ReqHedgeGroupScheduler struct {
	mu           sync.Mutex
	cfg          HedgeConfig
	now          time.Time
	clockSet     bool
	groups       map[string]*hedgeGroupRecord
	groupOrder   []string
	attemptIndex map[string]string
}

func NewReqHedgeGroupScheduler(cfg HedgeConfig) *ReqHedgeGroupScheduler {
	return &ReqHedgeGroupScheduler{
		cfg:          cfg,
		groups:       make(map[string]*hedgeGroupRecord),
		attemptIndex: make(map[string]string),
	}
}

func (s *ReqHedgeGroupScheduler) Config() HedgeConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

func (s *ReqHedgeGroupScheduler) SetNow(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.advanceClockLocked(now)
}

func (s *ReqHedgeGroupScheduler) advanceClockLocked(now time.Time) {
	if !s.clockSet {
		s.now = now
		s.clockSet = true
		return
	}
	if now.After(s.now) {
		s.now = now
	}
}

func (s *ReqHedgeGroupScheduler) currentTimeLocked() time.Time {
	if !s.clockSet {
		return time.Now()
	}
	return s.now
}

func (s *ReqHedgeGroupScheduler) OpenGroup(reqID string) (HedgeGroup, error) {
	if strings.TrimSpace(reqID) == "" {
		return HedgeGroup{}, ErrInvalidRequestID
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.groups[reqID]; ok {
		return HedgeGroup{}, ErrGroupExists
	}
	if s.cfg.MaxGroups > 0 && s.inFlightGroupsLocked() >= s.cfg.MaxGroups {
		return HedgeGroup{}, ErrGroupLimit
	}

	now := s.currentTimeLocked()
	rec := &hedgeGroupRecord{
		group: HedgeGroup{
			ReqID:    reqID,
			State:    GroupStatePending,
			OpenedAt: now,
		},
	}
	s.groups[reqID] = rec
	s.groupOrder = append(s.groupOrder, reqID)
	return rec.group, nil
}

func (s *ReqHedgeGroupScheduler) DispatchPrimary(reqID, attemptID string) (HedgeAttempt, error) {
	if strings.TrimSpace(reqID) == "" {
		return HedgeAttempt{}, ErrInvalidRequestID
	}
	if strings.TrimSpace(attemptID) == "" {
		return HedgeAttempt{}, ErrInvalidAttemptID
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.groups[reqID]
	if !ok {
		return HedgeAttempt{}, ErrGroupNotFound
	}
	if rec.group.State != GroupStatePending {
		return HedgeAttempt{}, ErrAttemptState
	}
	if _, ok := s.attemptIndex[attemptID]; ok {
		return HedgeAttempt{}, ErrAttemptExists
	}

	now := s.currentTimeLocked()
	attempt := HedgeAttempt{
		ReqID:        reqID,
		AttemptID:    attemptID,
		Role:         AttemptRolePrimary,
		Stage:        AttemptStageDispatched,
		CancelState:  CancelStateNone,
		DispatchedAt: now,
	}
	rec.attempts = append(rec.attempts, attempt)
	rec.group.PrimaryID = attemptID
	rec.group.PrimaryDispatchedAt = now
	rec.group.State = GroupStatePrimary
	s.attemptIndex[attemptID] = reqID
	return attempt, nil
}

func (s *ReqHedgeGroupScheduler) EvaluateHedge(reqID string) (HedgeDecision, error) {
	if strings.TrimSpace(reqID) == "" {
		return HedgeDecision{}, ErrInvalidRequestID
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.groups[reqID]
	if !ok {
		return HedgeDecision{}, ErrGroupNotFound
	}
	return s.evaluateHedgeLocked(rec), nil
}

func (s *ReqHedgeGroupScheduler) evaluateHedgeLocked(rec *hedgeGroupRecord) HedgeDecision {
	if rec.group.State == GroupStateSettled || rec.group.State == GroupStateSettling {
		return HedgeDecision{ShouldDispatch: false, Reason: HedgeReasonSettled}
	}
	if rec.group.HedgeID != "" {
		return HedgeDecision{ShouldDispatch: false, Reason: HedgeReasonAlreadyDispatched}
	}
	if rec.group.PrimaryID == "" {
		return HedgeDecision{ShouldDispatch: false, Reason: HedgeReasonNoPrimary}
	}
	idx, ok := s.findAttemptLocked(rec, rec.group.PrimaryID)
	if !ok {
		return HedgeDecision{ShouldDispatch: false, Reason: HedgeReasonNoPrimary}
	}
	primary := rec.attempts[idx]
	if attemptFinished(primary) {
		return HedgeDecision{ShouldDispatch: false, Reason: HedgeReasonPrimaryFinished}
	}

	now := s.currentTimeLocked()
	if now.Sub(rec.group.PrimaryDispatchedAt) < s.cfg.HedgeAfter {
		return HedgeDecision{ShouldDispatch: false, Reason: HedgeReasonWindowNotDue}
	}
	return HedgeDecision{ShouldDispatch: true, Reason: HedgeReasonDue}
}

func (s *ReqHedgeGroupScheduler) DispatchHedge(reqID, attemptID string) (HedgeAttempt, error) {
	if strings.TrimSpace(reqID) == "" {
		return HedgeAttempt{}, ErrInvalidRequestID
	}
	if strings.TrimSpace(attemptID) == "" {
		return HedgeAttempt{}, ErrInvalidAttemptID
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.groups[reqID]
	if !ok {
		return HedgeAttempt{}, ErrGroupNotFound
	}
	if rec.group.State == GroupStateSettled || rec.group.State == GroupStateSettling {
		return HedgeAttempt{}, ErrGroupSettled
	}
	if rec.group.PrimaryID == "" {
		return HedgeAttempt{}, ErrAttemptState
	}
	if rec.group.HedgeID != "" {
		return HedgeAttempt{}, ErrHedgeLimit
	}
	if s.maxAttemptsLocked() <= len(rec.attempts) {
		return HedgeAttempt{}, ErrHedgeLimit
	}
	if _, ok := s.attemptIndex[attemptID]; ok {
		return HedgeAttempt{}, ErrAttemptExists
	}
	primaryIdx, ok := s.findAttemptLocked(rec, rec.group.PrimaryID)
	if !ok || attemptFinished(rec.attempts[primaryIdx]) {
		return HedgeAttempt{}, ErrAttemptState
	}

	now := s.currentTimeLocked()
	if now.Sub(rec.group.PrimaryDispatchedAt) < s.cfg.HedgeAfter {
		return HedgeAttempt{}, ErrHedgeNotDue
	}

	attempt := HedgeAttempt{
		ReqID:        reqID,
		AttemptID:    attemptID,
		Role:         AttemptRoleHedge,
		Stage:        AttemptStageDispatched,
		CancelState:  CancelStateNone,
		DispatchedAt: now,
	}
	rec.attempts = append(rec.attempts, attempt)
	rec.group.HedgeID = attemptID
	rec.group.HedgeDispatchedAt = now
	rec.group.State = GroupStateHedge
	s.attemptIndex[attemptID] = reqID
	return attempt, nil
}

func (s *ReqHedgeGroupScheduler) MarkIrreversible(reqID, attemptID string) (HedgeAttempt, error) {
	if strings.TrimSpace(reqID) == "" {
		return HedgeAttempt{}, ErrInvalidRequestID
	}
	if strings.TrimSpace(attemptID) == "" {
		return HedgeAttempt{}, ErrInvalidAttemptID
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.groups[reqID]
	if !ok {
		return HedgeAttempt{}, ErrGroupNotFound
	}
	if rec.group.State == GroupStateSettled || rec.group.State == GroupStateSettling {
		return HedgeAttempt{}, ErrGroupSettled
	}
	idx, ok := s.findAttemptLocked(rec, attemptID)
	if !ok {
		return HedgeAttempt{}, ErrAttemptNotFound
	}
	attempt := rec.attempts[idx]
	if attempt.Stage == AttemptStageCompleted || attempt.Stage == AttemptStageCanceled {
		return HedgeAttempt{}, ErrAttemptState
	}
	if attempt.Stage == AttemptStageIrreversible {
		return attempt, nil
	}

	attempt.Stage = AttemptStageIrreversible
	attempt.IrreversibleAt = s.currentTimeLocked()
	attempt.WriteAttributed = true
	rec.attempts[idx] = attempt
	return attempt, nil
}

func (s *ReqHedgeGroupScheduler) RequestCancel(reqID, attemptID string) (CancelTicket, error) {
	if strings.TrimSpace(reqID) == "" {
		return CancelTicket{}, ErrInvalidRequestID
	}
	if strings.TrimSpace(attemptID) == "" {
		return CancelTicket{}, ErrInvalidAttemptID
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.groups[reqID]
	if !ok {
		return CancelTicket{}, ErrGroupNotFound
	}
	if rec.group.State == GroupStateSettled || rec.group.State == GroupStateSettling {
		return CancelTicket{}, ErrGroupSettled
	}
	idx, ok := s.findAttemptLocked(rec, attemptID)
	if !ok {
		return CancelTicket{}, ErrAttemptNotFound
	}
	attempt := rec.attempts[idx]
	if attemptFinished(attempt) {
		return CancelTicket{}, ErrAttemptState
	}
	if attempt.Stage == AttemptStageIrreversible || attempt.WriteAttributed {
		return CancelTicket{}, ErrIrreversibleStage
	}
	if ticket, ok := s.findTicketLocked(rec, attemptID); ok {
		switch ticket.State {
		case CancelStateSent:
			return ticket, nil
		case CancelStateConfirmed:
			return CancelTicket{}, ErrAttemptState
		case CancelStateUnconfirmed:
			return CancelTicket{}, ErrAttemptState
		default:
			return CancelTicket{}, ErrAttemptState
		}
	}

	now := s.currentTimeLocked()
	ticket := CancelTicket{
		ReqID:     reqID,
		AttemptID: attemptID,
		State:     CancelStateSent,
		SentAt:    now,
		Deadline:  now.Add(s.cfg.CancelTimeout),
	}
	rec.tickets = append(rec.tickets, ticket)
	attempt.CancelState = CancelStateSent
	rec.attempts[idx] = attempt
	return ticket, nil
}

func (s *ReqHedgeGroupScheduler) ConfirmCancel(reqID, attemptID string) (CancelTicket, error) {
	if strings.TrimSpace(reqID) == "" {
		return CancelTicket{}, ErrInvalidRequestID
	}
	if strings.TrimSpace(attemptID) == "" {
		return CancelTicket{}, ErrInvalidAttemptID
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.groups[reqID]
	if !ok {
		return CancelTicket{}, ErrGroupNotFound
	}
	if rec.group.State == GroupStateSettled || rec.group.State == GroupStateSettling {
		return CancelTicket{}, ErrGroupSettled
	}
	attemptIdx, ok := s.findAttemptLocked(rec, attemptID)
	if !ok {
		return CancelTicket{}, ErrAttemptNotFound
	}
	ticketIdx, ok := s.findTicketIndexLocked(rec, attemptID)
	if !ok {
		return CancelTicket{}, ErrCancelNotSent
	}
	ticket := rec.tickets[ticketIdx]
	if ticket.State == CancelStateConfirmed {
		return CancelTicket{}, ErrAttemptState
	}
	if ticket.State == CancelStateUnconfirmed {
		return CancelTicket{}, ErrCancelTimeout
	}
	if ticket.State != CancelStateSent {
		return CancelTicket{}, ErrCancelNotSent
	}

	now := s.currentTimeLocked()
	if now.After(ticket.Deadline) {
		ticket.State = CancelStateUnconfirmed
		rec.tickets[ticketIdx] = ticket
		attempt := rec.attempts[attemptIdx]
		attempt.CancelState = CancelStateUnconfirmed
		rec.attempts[attemptIdx] = attempt
		return ticket, ErrCancelTimeout
	}

	attempt := rec.attempts[attemptIdx]
	if attempt.Stage == AttemptStageIrreversible || attempt.WriteAttributed {
		return CancelTicket{}, ErrIrreversibleStage
	}
	if attempt.Stage == AttemptStageCanceled {
		return CancelTicket{}, ErrAttemptState
	}

	ticket.State = CancelStateConfirmed
	ticket.ConfirmedAt = now
	rec.tickets[ticketIdx] = ticket
	attempt.Stage = AttemptStageCanceled
	attempt.Outcome = AttemptOutcomeCanceled
	attempt.CancelState = CancelStateConfirmed
	attempt.FinishedAt = now
	rec.attempts[attemptIdx] = attempt
	return ticket, nil
}

func (s *ReqHedgeGroupScheduler) ExpireCancels(now time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.advanceClockLocked(now)
	effectiveNow := s.now
	expired := 0
	for _, reqID := range s.groupOrder {
		rec, ok := s.groups[reqID]
		if !ok {
			continue
		}
		for i := range rec.tickets {
			ticket := rec.tickets[i]
			if ticket.State != CancelStateSent || !effectiveNow.After(ticket.Deadline) {
				continue
			}
			ticket.State = CancelStateUnconfirmed
			rec.tickets[i] = ticket
			expired++
			attemptIdx, ok := s.findAttemptLocked(rec, ticket.AttemptID)
			if !ok {
				continue
			}
			attempt := rec.attempts[attemptIdx]
			attempt.CancelState = CancelStateUnconfirmed
			rec.attempts[attemptIdx] = attempt
		}
	}
	return expired, nil
}

func (s *ReqHedgeGroupScheduler) RecordResult(reqID, attemptID string, result AttemptResult) (HedgeAttempt, error) {
	if strings.TrimSpace(reqID) == "" {
		return HedgeAttempt{}, ErrInvalidRequestID
	}
	if strings.TrimSpace(attemptID) == "" {
		return HedgeAttempt{}, ErrInvalidAttemptID
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.groups[reqID]
	if !ok {
		return HedgeAttempt{}, ErrGroupNotFound
	}
	if rec.group.State == GroupStateSettled || rec.group.State == GroupStateSettling {
		return HedgeAttempt{}, ErrGroupSettled
	}
	idx, ok := s.findAttemptLocked(rec, attemptID)
	if !ok {
		return HedgeAttempt{}, ErrAttemptNotFound
	}
	attempt := rec.attempts[idx]
	if attemptFinished(attempt) {
		return HedgeAttempt{}, ErrAttemptState
	}

	attempt.Stage = AttemptStageCompleted
	if result.Success {
		attempt.Outcome = AttemptOutcomeSuccess
	} else {
		attempt.Outcome = AttemptOutcomeFailure
	}
	attempt.FinishedAt = s.currentTimeLocked()
	rec.attempts[idx] = attempt
	return attempt, nil
}

func (s *ReqHedgeGroupScheduler) SettleGroup(reqID, reason string) (GroupSettlement, error) {
	if strings.TrimSpace(reqID) == "" {
		return GroupSettlement{}, ErrInvalidRequestID
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.groups[reqID]
	if !ok {
		return GroupSettlement{}, ErrGroupNotFound
	}
	if rec.group.State == GroupStateSettled || rec.group.State == GroupStateSettling {
		return GroupSettlement{}, ErrGroupSettled
	}

	now := s.currentTimeLocked()
	rec.group.State = GroupStateSettled
	rec.group.Reason = reason
	rec.group.SettledAt = now

	settlement := GroupSettlement{
		ReqID:  reqID,
		State:  GroupStateSettled,
		Reason: reason,
	}
	for i := range rec.attempts {
		attempt := rec.attempts[i]
		cancelState := attempt.CancelState
		if cancelState == "" {
			cancelState = CancelStateNone
		}
		settlement.Attempts = append(settlement.Attempts, AttemptStage{
			AttemptID:   attempt.AttemptID,
			Role:        attempt.Role,
			Stage:       attempt.Stage,
			Outcome:     attempt.Outcome,
			CancelState: cancelState,
		})
		if attempt.WriteAttributed || attempt.Stage == AttemptStageIrreversible {
			settlement.Writes = append(settlement.Writes, AttemptWrite{
				AttemptID: attempt.AttemptID,
				Role:      attempt.Role,
				Stage:     AttemptStageIrreversible,
			})
		}
	}
	return settlement, nil
}

func (s *ReqHedgeGroupScheduler) GroupState(reqID string) (HedgeGroup, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.groups[reqID]
	if !ok {
		return HedgeGroup{}, false
	}
	return rec.group, true
}

func (s *ReqHedgeGroupScheduler) Attempts(reqID string) []HedgeAttempt {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.groups[reqID]
	if !ok {
		return nil
	}
	return append([]HedgeAttempt(nil), rec.attempts...)
}

func (s *ReqHedgeGroupScheduler) CancelTickets(reqID string) []CancelTicket {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.groups[reqID]
	if !ok {
		return nil
	}
	return append([]CancelTicket(nil), rec.tickets...)
}

func (s *ReqHedgeGroupScheduler) InFlightGroups() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inFlightGroupsLocked()
}

func (s *ReqHedgeGroupScheduler) inFlightGroupsLocked() int {
	count := 0
	for _, rec := range s.groups {
		if rec.group.State != GroupStateSettled {
			count++
		}
	}
	return count
}

func (s *ReqHedgeGroupScheduler) maxAttemptsLocked() int {
	maxAttempts := 2
	if s.cfg.MaxAttemptsPerGroup > 0 && s.cfg.MaxAttemptsPerGroup < maxAttempts {
		maxAttempts = s.cfg.MaxAttemptsPerGroup
	}
	return maxAttempts
}

func (s *ReqHedgeGroupScheduler) findAttemptLocked(rec *hedgeGroupRecord, attemptID string) (int, bool) {
	for i := range rec.attempts {
		if rec.attempts[i].AttemptID == attemptID {
			return i, true
		}
	}
	return 0, false
}

func (s *ReqHedgeGroupScheduler) findTicketLocked(rec *hedgeGroupRecord, attemptID string) (CancelTicket, bool) {
	idx, ok := s.findTicketIndexLocked(rec, attemptID)
	if !ok {
		return CancelTicket{}, false
	}
	return rec.tickets[idx], true
}

func (s *ReqHedgeGroupScheduler) findTicketIndexLocked(rec *hedgeGroupRecord, attemptID string) (int, bool) {
	for i := range rec.tickets {
		if rec.tickets[i].AttemptID == attemptID {
			return i, true
		}
	}
	return 0, false
}

func attemptFinished(attempt HedgeAttempt) bool {
	return attempt.Stage == AttemptStageCompleted || attempt.Stage == AttemptStageCanceled
}

const snapshotVersion = 1

type snapshotEnvelope struct {
	Version  int             `json:"version"`
	State    json.RawMessage `json:"state"`
	Checksum []byte          `json:"checksum"`
}

type snapshotState struct {
	Now      time.Time       `json:"now"`
	ClockSet bool            `json:"clock_set"`
	Groups   []snapshotGroup `json:"groups"`
}

type snapshotGroup struct {
	Group    HedgeGroup     `json:"group"`
	Attempts []HedgeAttempt `json:"attempts"`
	Tickets  []CancelTicket `json:"tickets"`
}

func (s *ReqHedgeGroupScheduler) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	state := snapshotState{
		Now:      s.now,
		ClockSet: s.clockSet,
		Groups:   make([]snapshotGroup, 0, len(s.groupOrder)),
	}
	for _, reqID := range s.groupOrder {
		rec, ok := s.groups[reqID]
		if !ok {
			continue
		}
		state.Groups = append(state.Groups, snapshotGroup{
			Group:    rec.group,
			Attempts: append([]HedgeAttempt(nil), rec.attempts...),
			Tickets:  append([]CancelTicket(nil), rec.tickets...),
		})
	}

	rawState, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	envelope := snapshotEnvelope{
		Version:  snapshotVersion,
		State:    rawState,
		Checksum: sha256Sum(rawState),
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func (s *ReqHedgeGroupScheduler) Restore(data []byte) error {
	state, ok := decodeSnapshot(data)
	if !ok {
		return ErrBadSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	groups := make(map[string]*hedgeGroupRecord, len(state.Groups))
	order := make([]string, 0, len(state.Groups))
	attemptIndex := make(map[string]string)
	for _, item := range state.Groups {
		rec := &hedgeGroupRecord{
			group:    item.Group,
			attempts: append([]HedgeAttempt(nil), item.Attempts...),
			tickets:  append([]CancelTicket(nil), item.Tickets...),
		}
		groups[rec.group.ReqID] = rec
		order = append(order, rec.group.ReqID)
		for _, attempt := range rec.attempts {
			attemptIndex[attempt.AttemptID] = rec.group.ReqID
		}
	}

	s.groups = groups
	s.groupOrder = order
	s.attemptIndex = attemptIndex
	s.now = state.Now
	s.clockSet = state.ClockSet
	return nil
}

func decodeSnapshot(data []byte) (snapshotState, bool) {
	if len(data) == 0 {
		return snapshotState{}, false
	}
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return snapshotState{}, false
	}
	if envelope.Version != snapshotVersion || len(envelope.State) == 0 || !bytes.Equal(envelope.Checksum, sha256Sum(envelope.State)) {
		return snapshotState{}, false
	}
	var state snapshotState
	if err := json.Unmarshal(envelope.State, &state); err != nil {
		return snapshotState{}, false
	}
	if !validateSnapshotState(state) {
		return snapshotState{}, false
	}
	return state, true
}

func validateSnapshotState(state snapshotState) bool {
	if !state.ClockSet && !state.Now.IsZero() {
		return false
	}
	seenRequests := make(map[string]struct{}, len(state.Groups))
	seenAttempts := make(map[string]struct{})
	for _, item := range state.Groups {
		group := item.Group
		if strings.TrimSpace(group.ReqID) == "" {
			return false
		}
		if _, ok := seenRequests[group.ReqID]; ok {
			return false
		}
		seenRequests[group.ReqID] = struct{}{}
		if !validGroupState(group.State) {
			return false
		}
		if len(item.Attempts) > 2 {
			return false
		}
		primarySeen := false
		hedgeSeen := false
		for _, attempt := range item.Attempts {
			if attempt.ReqID != group.ReqID || strings.TrimSpace(attempt.AttemptID) == "" {
				return false
			}
			if _, ok := seenAttempts[attempt.AttemptID]; ok {
				return false
			}
			seenAttempts[attempt.AttemptID] = struct{}{}
			if !validAttemptRole(attempt.Role) || !validAttemptStage(attempt.Stage) || !validAttemptCancelState(attempt.CancelState) {
				return false
			}
			switch attempt.Role {
			case AttemptRolePrimary:
				if primarySeen {
					return false
				}
				primarySeen = true
				if group.PrimaryID != attempt.AttemptID {
					return false
				}
			case AttemptRoleHedge:
				if hedgeSeen {
					return false
				}
				hedgeSeen = true
				if group.HedgeID != attempt.AttemptID {
					return false
				}
			}
			if attempt.Stage == AttemptStageCanceled {
				if attempt.Outcome != AttemptOutcomeCanceled || attempt.CancelState != CancelStateConfirmed {
					return false
				}
			}
			if attempt.Stage == AttemptStageIrreversible && !attempt.WriteAttributed {
				return false
			}
			if attempt.WriteAttributed && attempt.Stage != AttemptStageIrreversible && attempt.Stage != AttemptStageCompleted {
				return false
			}
		}
		if group.PrimaryID == "" {
			if primarySeen || hedgeSeen || len(item.Attempts) != 0 {
				return false
			}
		} else if !primarySeen {
			return false
		}
		if group.HedgeID == "" && hedgeSeen {
			return false
		}
		if group.State == GroupStatePending && len(item.Attempts) != 0 {
			return false
		}
		seenTickets := make(map[string]struct{}, len(item.Tickets))
		for _, ticket := range item.Tickets {
			if ticket.ReqID != group.ReqID {
				return false
			}
			if _, ok := seenTickets[ticket.AttemptID]; ok {
				return false
			}
			seenTickets[ticket.AttemptID] = struct{}{}
			if !validCancelState(ticket.State) {
				return false
			}
			attemptIDOK := false
			for _, attempt := range item.Attempts {
				if attempt.AttemptID == ticket.AttemptID {
					attemptIDOK = true
					break
				}
			}
			if !attemptIDOK {
				return false
			}
		}
	}
	return true
}

func validGroupState(state string) bool {
	switch state {
	case GroupStatePending, GroupStatePrimary, GroupStateHedge, GroupStateSettling, GroupStateSettled:
		return true
	default:
		return false
	}
}

func validAttemptRole(role string) bool {
	return role == AttemptRolePrimary || role == AttemptRoleHedge
}

func validAttemptStage(stage string) bool {
	switch stage {
	case AttemptStageDispatched, AttemptStageProbing, AttemptStageIrreversible, AttemptStageCompleted, AttemptStageCanceled:
		return true
	default:
		return false
	}
}

func validAttemptCancelState(state string) bool {
	switch state {
	case CancelStateNone, CancelStateSent, CancelStateConfirmed, CancelStateUnconfirmed:
		return true
	default:
		return false
	}
}

func validCancelState(state string) bool {
	switch state {
	case CancelStateSent, CancelStateConfirmed, CancelStateUnconfirmed:
		return true
	default:
		return false
	}
}

func sha256Sum(data []byte) []byte {
	sum := sha256.Sum256(data)
	return sum[:]
}
