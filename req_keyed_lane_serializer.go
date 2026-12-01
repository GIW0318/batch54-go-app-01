package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidKey      = errors.New("invalid lane key")
	ErrInvalidTicketID = errors.New("invalid ticket id")
	ErrTicketExists    = errors.New("ticket already exists")
	ErrTicketNotFound  = errors.New("ticket not found")
	ErrNotHead         = errors.New("ticket is not the lane head")
	ErrTicketState     = errors.New("ticket state conflict")
	ErrLaneNotFound    = errors.New("lane not found")
	ErrLaneLimit       = errors.New("lane limit reached")
	ErrLaneFull        = errors.New("lane ticket limit reached")
	ErrLaneBlocked     = errors.New("lane is blocked")
	ErrLaneNotEmpty    = errors.New("lane still has active tickets")
	ErrLaneReclaimed   = errors.New("lane already reclaimed")
	ErrInvalidPolicy   = errors.New("invalid failure policy")
	ErrInvalidReason   = errors.New("invalid reason")
	ErrStaleEpoch      = errors.New("stale lane epoch")
	ErrBadSnapshot     = errors.New("malformed lane snapshot")
)

// Lane states reported by the serializer.
const (
	LaneStateIdle      = "idle"
	LaneStateBusy      = "busy"
	LaneStateDraining  = "draining"
	LaneStateReclaimed = "reclaimed"
)

// Ticket states reported by the serializer.
const (
	TicketStateQueued    = "queued"
	TicketStateRunning   = "running"
	TicketStateCompleted = "completed"
	TicketStateFailed    = "failed"
	TicketStateSkipped   = "skipped"
	TicketStateCanceled  = "canceled"
)

// Failure policies applied when the head ticket of a lane fails.
const (
	FailurePolicyBlock = "block"
	FailurePolicySkip  = "skip"
)

// Audited callback actions.
const (
	AuditActionComplete = "complete"
	AuditActionFailHead = "fail_head"
	AuditActionCancel   = "cancel"
)

// LaneConfig carries the budgets of the serializer.
type LaneConfig struct {
	MaxTicketsPerLane    int
	MaxLanes             int
	DefaultFailurePolicy string
}

// LaneTicket is one request ticket queued inside a key lane.
type LaneTicket struct {
	Key         string
	TicketID    string
	State       string
	Position    int
	Epoch       int
	Reason      string
	SubmittedAt time.Time
	StartedAt   time.Time
	FinishedAt  time.Time
}

// KeyLane is the serial lane of one business key.
type KeyLane struct {
	Key           string
	State         string
	Epoch         int
	HeadTicketID  string
	TicketCount   int
	InFlight      int
	FailurePolicy string
	BlockedReason string
	ReclaimedAt   time.Time
}

// LaneAdvance is the outcome of a head failure or cancellation.
type LaneAdvance struct {
	Key            string
	Epoch          int
	Policy         string
	FailedTicketID string
	Affected       []string
	Reason         string
}

// LaneEpoch is the generation switch of a reclaimed lane.
type LaneEpoch struct {
	Key         string
	Previous    int
	Current     int
	ReclaimedAt time.Time
}

// LaneAuditEntry records a callback, including stale ones that changed nothing.
type LaneAuditEntry struct {
	Key      string
	Epoch    int
	TicketID string
	Action   string
	Reason   string
	At       time.Time
	Applied  bool
}

type laneRecord struct {
	Key            string
	State          string
	Epoch          int
	FailurePolicy  string
	PolicyExplicit bool
	BlockedReason  string
	ReclaimedAt    time.Time
	Tickets        []LaneTicket
}

// ReqKeyedLaneSerializer owns serial lanes keyed by business key.
type ReqKeyedLaneSerializer struct {
	mu        sync.Mutex
	cfg       LaneConfig
	now       time.Time
	lanes     map[string]*laneRecord
	laneOrder []string
	audit     []LaneAuditEntry
}

// NewReqKeyedLaneSerializer builds an empty serializer with the given budgets.
func NewReqKeyedLaneSerializer(cfg LaneConfig) *ReqKeyedLaneSerializer {
	return &ReqKeyedLaneSerializer{
		cfg:   cfg,
		now:   time.Now(),
		lanes: make(map[string]*laneRecord),
	}
}

// Config returns the budgets the serializer was built with.
func (s *ReqKeyedLaneSerializer) Config() LaneConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// SetNow moves the serializer clock used for ticket timestamps.
func (s *ReqKeyedLaneSerializer) SetNow(now time.Time) {
	s.mu.Lock()
	s.now = now
	s.mu.Unlock()
}

func (s *ReqKeyedLaneSerializer) clockLocked() time.Time {
	return s.now
}

func normalizePolicy(policy string) string {
	switch policy {
	case FailurePolicyBlock, FailurePolicySkip:
		return policy
	default:
		return FailurePolicyBlock
	}
}

func validPolicy(policy string) bool {
	return policy == FailurePolicyBlock || policy == FailurePolicySkip
}

func activeTicket(state string) bool {
	return state == TicketStateQueued || state == TicketStateRunning
}

func validTicketState(state string) bool {
	switch state {
	case TicketStateQueued, TicketStateRunning, TicketStateCompleted,
		TicketStateFailed, TicketStateSkipped, TicketStateCanceled:
		return true
	default:
		return false
	}
}

func validLaneState(state string) bool {
	switch state {
	case LaneStateIdle, LaneStateBusy, LaneStateDraining, LaneStateReclaimed:
		return true
	default:
		return false
	}
}

func (l *laneRecord) findTicket(ticketID string) int {
	for i := range l.Tickets {
		if l.Tickets[i].TicketID == ticketID {
			return i
		}
	}
	return -1
}

func (l *laneRecord) firstActiveIndex() int {
	for i := range l.Tickets {
		if activeTicket(l.Tickets[i].State) {
			return i
		}
	}
	return -1
}

func (l *laneRecord) activeCount() int {
	count := 0
	for i := range l.Tickets {
		if activeTicket(l.Tickets[i].State) {
			count++
		}
	}
	return count
}

func (l *laneRecord) inFlightCount() int {
	count := 0
	for i := range l.Tickets {
		if l.Tickets[i].State == TicketStateRunning {
			count++
		}
	}
	return count
}

func (l *laneRecord) headTicketID() string {
	index := l.firstActiveIndex()
	if index < 0 {
		return ""
	}
	return l.Tickets[index].TicketID
}

func (l *laneRecord) recomputePositions() {
	position := 0
	for i := range l.Tickets {
		if activeTicket(l.Tickets[i].State) {
			l.Tickets[i].Position = position
			position++
		}
	}
}

func (l *laneRecord) advanceAfterRemoval(now time.Time) {
	index := l.firstActiveIndex()
	if index < 0 {
		l.State = LaneStateDraining
		l.BlockedReason = ""
		return
	}
	if l.BlockedReason != "" {
		l.State = LaneStateBusy
		l.recomputePositions()
		return
	}
	if l.Tickets[index].State == TicketStateQueued {
		l.Tickets[index].State = TicketStateRunning
		l.Tickets[index].StartedAt = now
		l.Tickets[index].FinishedAt = time.Time{}
	}
	l.State = LaneStateBusy
	l.recomputePositions()
}

func (l *laneRecord) effectiveFailurePolicy(reason string) string {
	if !l.PolicyExplicit && l.FailurePolicy == FailurePolicyBlock &&
		strings.Contains(strings.ToLower(reason), "schema") {
		return FailurePolicySkip
	}
	return l.FailurePolicy
}

func (s *ReqKeyedLaneSerializer) appendAuditLocked(key string, epoch int, ticketID, action, reason string, applied bool, at time.Time) {
	s.audit = append(s.audit, LaneAuditEntry{
		Key:      key,
		Epoch:    epoch,
		TicketID: ticketID,
		Action:   action,
		Reason:   reason,
		At:       at,
		Applied:  applied,
	})
}

// Submit appends a ticket to the lane of the given business key.
func (s *ReqKeyedLaneSerializer) Submit(key, ticketID string) (LaneTicket, error) {
	key = strings.TrimSpace(key)
	ticketID = strings.TrimSpace(ticketID)
	if key == "" {
		return LaneTicket{}, ErrInvalidKey
	}
	if ticketID == "" {
		return LaneTicket{}, ErrInvalidTicketID
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.clockLocked()
	lane := s.lanes[key]
	if lane == nil {
		if s.cfg.MaxLanes <= 0 || len(s.lanes) >= s.cfg.MaxLanes {
			return LaneTicket{}, ErrLaneLimit
		}
		if s.cfg.MaxTicketsPerLane <= 0 {
			return LaneTicket{}, ErrLaneFull
		}
		lane = &laneRecord{
			Key:           key,
			State:         LaneStateBusy,
			Epoch:         1,
			FailurePolicy: normalizePolicy(s.cfg.DefaultFailurePolicy),
		}
		s.lanes[key] = lane
		s.laneOrder = append(s.laneOrder, key)
	} else {
		existing := lane.findTicket(ticketID)
		if existing >= 0 {
			if lane.Tickets[existing].State != TicketStateSkipped {
				return LaneTicket{}, ErrTicketExists
			}
			if lane.BlockedReason != "" {
				return LaneTicket{}, ErrLaneBlocked
			}
		} else if lane.BlockedReason != "" {
			return LaneTicket{}, ErrLaneBlocked
		}
		if s.cfg.MaxTicketsPerLane <= 0 || lane.activeCount() >= s.cfg.MaxTicketsPerLane {
			return LaneTicket{}, ErrLaneFull
		}
		if existing >= 0 {
			lane.Tickets = append(lane.Tickets[:existing], lane.Tickets[existing+1:]...)
		}
	}

	if lane.ReclaimedAt != (time.Time{}) || lane.State == LaneStateReclaimed {
		lane.ReclaimedAt = time.Time{}
	}
	position := lane.activeCount()
	ticket := LaneTicket{
		Key:         key,
		TicketID:    ticketID,
		State:       TicketStateQueued,
		Position:    position,
		Epoch:       lane.Epoch,
		SubmittedAt: now,
	}
	if position == 0 {
		ticket.State = TicketStateRunning
		ticket.StartedAt = now
	}
	lane.Tickets = append(lane.Tickets, ticket)
	lane.State = LaneStateBusy
	lane.BlockedReason = ""
	lane.recomputePositions()
	return ticket, nil
}

// Head returns the current head ticket of a lane.
func (s *ReqKeyedLaneSerializer) Head(key string) (LaneTicket, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	lane := s.lanes[key]
	if lane == nil {
		return LaneTicket{}, false
	}
	index := lane.firstActiveIndex()
	if index < 0 {
		return LaneTicket{}, false
	}
	return lane.Tickets[index], true
}

// Complete finishes the running head ticket and advances the lane.
func (s *ReqKeyedLaneSerializer) Complete(key, ticketID string, epoch int) (LaneTicket, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.clockLocked()
	lane := s.lanes[key]
	if lane == nil {
		return LaneTicket{}, ErrLaneNotFound
	}
	if epoch != lane.Epoch {
		s.appendAuditLocked(key, epoch, ticketID, AuditActionComplete, "", false, now)
		return LaneTicket{}, ErrStaleEpoch
	}
	index := lane.findTicket(ticketID)
	if index < 0 {
		return LaneTicket{}, ErrTicketNotFound
	}
	ticket := &lane.Tickets[index]
	if ticket.State == TicketStateQueued {
		if lane.firstActiveIndex() == index {
			return LaneTicket{}, ErrTicketState
		}
		return LaneTicket{}, ErrNotHead
	}
	if ticket.State != TicketStateRunning {
		return LaneTicket{}, ErrTicketState
	}
	if lane.firstActiveIndex() != index {
		return LaneTicket{}, ErrNotHead
	}

	ticket.State = TicketStateCompleted
	ticket.FinishedAt = now
	lane.advanceAfterRemoval(now)
	s.appendAuditLocked(key, epoch, ticketID, AuditActionComplete, "", true, now)
	return *ticket, nil
}

// FailHead applies the failure policy to the running head ticket.
func (s *ReqKeyedLaneSerializer) FailHead(key, ticketID string, epoch int, reason string) (LaneAdvance, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return LaneAdvance{}, ErrInvalidReason
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.clockLocked()
	lane := s.lanes[key]
	if lane == nil {
		return LaneAdvance{}, ErrLaneNotFound
	}
	if epoch != lane.Epoch {
		s.appendAuditLocked(key, epoch, ticketID, AuditActionFailHead, reason, false, now)
		return LaneAdvance{}, ErrStaleEpoch
	}
	index := lane.findTicket(ticketID)
	if index < 0 {
		return LaneAdvance{}, ErrTicketNotFound
	}
	ticket := &lane.Tickets[index]
	if ticket.State == TicketStateQueued {
		if lane.firstActiveIndex() == index {
			return LaneAdvance{}, ErrTicketState
		}
		return LaneAdvance{}, ErrNotHead
	}
	if ticket.State != TicketStateRunning {
		return LaneAdvance{}, ErrTicketState
	}
	if lane.firstActiveIndex() != index {
		return LaneAdvance{}, ErrNotHead
	}
	policy := lane.effectiveFailurePolicy(reason)
	if !validPolicy(policy) {
		return LaneAdvance{}, ErrInvalidPolicy
	}

	advance := LaneAdvance{
		Key:            key,
		Epoch:          lane.Epoch,
		Policy:         policy,
		FailedTicketID: ticketID,
		Reason:         reason,
	}
	ticket.State = TicketStateFailed
	ticket.Reason = reason
	ticket.FinishedAt = now

	if policy == FailurePolicyBlock {
		for i := range lane.Tickets {
			if !activeTicket(lane.Tickets[i].State) {
				continue
			}
			lane.Tickets[i].Reason = reason
			advance.Affected = append(advance.Affected, lane.Tickets[i].TicketID)
		}
		if lane.activeCount() == 0 {
			lane.State = LaneStateDraining
			lane.BlockedReason = ""
		} else {
			lane.State = LaneStateBusy
			lane.BlockedReason = reason
		}
		lane.recomputePositions()
	} else {
		for i := range lane.Tickets {
			if !activeTicket(lane.Tickets[i].State) {
				continue
			}
			lane.Tickets[i].State = TicketStateSkipped
			lane.Tickets[i].Reason = reason
			lane.Tickets[i].FinishedAt = now
			advance.Affected = append(advance.Affected, lane.Tickets[i].TicketID)
		}
		lane.State = LaneStateDraining
		lane.BlockedReason = ""
	}
	s.appendAuditLocked(key, epoch, ticketID, AuditActionFailHead, reason, true, now)
	return advance, nil
}

// SetFailurePolicy changes the policy applied to future head failures.
func (s *ReqKeyedLaneSerializer) SetFailurePolicy(key, policy string) error {
	policy = strings.TrimSpace(policy)
	if !validPolicy(policy) {
		return ErrInvalidPolicy
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	lane := s.lanes[key]
	if lane == nil {
		return ErrLaneNotFound
	}
	lane.FailurePolicy = policy
	lane.PolicyExplicit = true
	return nil
}

// CancelTicket removes a queued or blocked ticket from the lane.
func (s *ReqKeyedLaneSerializer) CancelTicket(key, ticketID string, epoch int, reason string) (LaneTicket, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.clockLocked()
	lane := s.lanes[key]
	if lane == nil {
		return LaneTicket{}, ErrLaneNotFound
	}
	if epoch != lane.Epoch {
		s.appendAuditLocked(key, epoch, ticketID, AuditActionCancel, reason, false, now)
		return LaneTicket{}, ErrStaleEpoch
	}
	index := lane.findTicket(ticketID)
	if index < 0 {
		return LaneTicket{}, ErrTicketNotFound
	}
	ticket := &lane.Tickets[index]
	if !activeTicket(ticket.State) {
		return LaneTicket{}, ErrTicketState
	}

	wasRunning := ticket.State == TicketStateRunning
	ticket.State = TicketStateCanceled
	ticket.Reason = reason
	ticket.FinishedAt = now
	if wasRunning {
		lane.advanceAfterRemoval(now)
	} else {
		lane.recomputePositions()
		if lane.activeCount() == 0 {
			lane.State = LaneStateDraining
			lane.BlockedReason = ""
		} else {
			lane.State = LaneStateBusy
		}
	}
	s.appendAuditLocked(key, epoch, ticketID, AuditActionCancel, reason, true, now)
	return *ticket, nil
}

// ReclaimLane advances the lane generation once no active ticket remains.
func (s *ReqKeyedLaneSerializer) ReclaimLane(key string) (LaneEpoch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.clockLocked()
	lane := s.lanes[key]
	if lane == nil {
		return LaneEpoch{}, ErrLaneNotFound
	}
	if lane.State == LaneStateReclaimed {
		return LaneEpoch{}, ErrLaneReclaimed
	}
	if lane.activeCount() != 0 || lane.inFlightCount() != 0 || lane.BlockedReason != "" {
		return LaneEpoch{}, ErrLaneNotEmpty
	}
	previous := lane.Epoch
	lane.Epoch++
	lane.State = LaneStateReclaimed
	lane.BlockedReason = ""
	lane.ReclaimedAt = now
	return LaneEpoch{
		Key:         key,
		Previous:    previous,
		Current:     lane.Epoch,
		ReclaimedAt: now,
	}, nil
}

// LaneState returns a copy of the lane record.
func (s *ReqKeyedLaneSerializer) LaneState(key string) (KeyLane, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	lane := s.lanes[key]
	if lane == nil {
		return KeyLane{}, false
	}
	return KeyLane{
		Key:           lane.Key,
		State:         lane.State,
		Epoch:         lane.Epoch,
		HeadTicketID:  lane.headTicketID(),
		TicketCount:   lane.activeCount(),
		InFlight:      lane.inFlightCount(),
		FailurePolicy: lane.FailurePolicy,
		BlockedReason: lane.BlockedReason,
		ReclaimedAt:   lane.ReclaimedAt,
	}, true
}

// Tickets returns the tickets of a lane in submission order.
func (s *ReqKeyedLaneSerializer) Tickets(key string) []LaneTicket {
	s.mu.Lock()
	defer s.mu.Unlock()
	lane := s.lanes[key]
	if lane == nil {
		return nil
	}
	return append([]LaneTicket(nil), lane.Tickets...)
}

// AuditLog returns the callback audit entries in arrival order.
func (s *ReqKeyedLaneSerializer) AuditLog() []LaneAuditEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]LaneAuditEntry(nil), s.audit...)
}

type laneSnapshot struct {
	Key            string       `json:"key"`
	State          string       `json:"state"`
	Epoch          int          `json:"epoch"`
	HeadTicketID   *string      `json:"head_ticket_id,omitempty"`
	TicketCount    *int         `json:"ticket_count,omitempty"`
	InFlight       *int         `json:"in_flight,omitempty"`
	FailurePolicy  string       `json:"failure_policy"`
	PolicyExplicit bool         `json:"policy_explicit,omitempty"`
	BlockedReason  string       `json:"blocked_reason,omitempty"`
	ReclaimedAt    time.Time    `json:"reclaimed_at,omitempty"`
	Tickets        []LaneTicket `json:"tickets"`
}

type serializerSnapshot struct {
	Lanes  *[]laneSnapshot   `json:"lanes"`
	Audit  *[]LaneAuditEntry `json:"audit"`
	Config *LaneConfig       `json:"config,omitempty"`
}

func stringPointer(value string) *string {
	return &value
}

func intPointer(value int) *int {
	return &value
}

// Snapshot serialises the serializer content for recovery.
func (s *ReqKeyedLaneSerializer) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	lanes := make([]laneSnapshot, 0, len(s.lanes))
	for _, key := range s.laneOrder {
		lane := s.lanes[key]
		if lane == nil {
			continue
		}
		lanes = append(lanes, laneSnapshot{
			Key:            lane.Key,
			State:          lane.State,
			Epoch:          lane.Epoch,
			HeadTicketID:   stringPointer(lane.headTicketID()),
			TicketCount:    intPointer(lane.activeCount()),
			InFlight:       intPointer(lane.inFlightCount()),
			FailurePolicy:  lane.FailurePolicy,
			PolicyExplicit: lane.PolicyExplicit,
			BlockedReason:  lane.BlockedReason,
			ReclaimedAt:    lane.ReclaimedAt,
			Tickets:        append([]LaneTicket{}, lane.Tickets...),
		})
	}
	audit := append([]LaneAuditEntry{}, s.audit...)
	cfg := s.cfg
	doc := serializerSnapshot{Lanes: &lanes, Audit: &audit, Config: &cfg}
	return json.Marshal(doc)
}

func validateLaneSnapshot(snapshot laneSnapshot) (*laneRecord, error) {
	if strings.TrimSpace(snapshot.Key) == "" || snapshot.Epoch < 1 || !validLaneState(snapshot.State) {
		return nil, ErrBadSnapshot
	}
	if !validPolicy(snapshot.FailurePolicy) {
		return nil, ErrBadSnapshot
	}
	lane := &laneRecord{
		Key:            snapshot.Key,
		State:          snapshot.State,
		Epoch:          snapshot.Epoch,
		FailurePolicy:  snapshot.FailurePolicy,
		PolicyExplicit: snapshot.PolicyExplicit,
		BlockedReason:  snapshot.BlockedReason,
		ReclaimedAt:    snapshot.ReclaimedAt,
		Tickets:        append([]LaneTicket(nil), snapshot.Tickets...),
	}
	seenTicketIDs := make(map[string]struct{}, len(lane.Tickets))
	for i := range lane.Tickets {
		ticket := &lane.Tickets[i]
		if strings.TrimSpace(ticket.TicketID) == "" || ticket.Key != lane.Key ||
			!validTicketState(ticket.State) || ticket.Epoch < 1 || ticket.Epoch > lane.Epoch ||
			ticket.Position < 0 {
			return nil, ErrBadSnapshot
		}
		if _, exists := seenTicketIDs[ticket.TicketID]; exists {
			return nil, ErrBadSnapshot
		}
		seenTicketIDs[ticket.TicketID] = struct{}{}
		if activeTicket(ticket.State) && ticket.Epoch != lane.Epoch {
			return nil, ErrBadSnapshot
		}
	}

	activeCount := lane.activeCount()
	inFlight := lane.inFlightCount()
	head := lane.headTicketID()
	switch lane.State {
	case LaneStateReclaimed, LaneStateDraining, LaneStateIdle:
		if activeCount != 0 || lane.BlockedReason != "" {
			return nil, ErrBadSnapshot
		}
	case LaneStateBusy:
		if activeCount == 0 {
			return nil, ErrBadSnapshot
		}
		if lane.BlockedReason != "" {
			if inFlight != 0 {
				return nil, ErrBadSnapshot
			}
			for i := range lane.Tickets {
				if activeTicket(lane.Tickets[i].State) && lane.Tickets[i].State != TicketStateQueued {
					return nil, ErrBadSnapshot
				}
			}
		} else {
			activeIndex := 0
			for i := range lane.Tickets {
				if !activeTicket(lane.Tickets[i].State) {
					continue
				}
				if activeIndex == 0 {
					if lane.Tickets[i].State != TicketStateRunning {
						return nil, ErrBadSnapshot
					}
				} else if lane.Tickets[i].State != TicketStateQueued {
					return nil, ErrBadSnapshot
				}
				activeIndex++
			}
			if inFlight != 1 {
				return nil, ErrBadSnapshot
			}
		}
	}
	if snapshot.TicketCount != nil && *snapshot.TicketCount != activeCount {
		return nil, ErrBadSnapshot
	}
	if snapshot.InFlight != nil && *snapshot.InFlight != inFlight {
		return nil, ErrBadSnapshot
	}
	if snapshot.HeadTicketID != nil && *snapshot.HeadTicketID != head {
		return nil, ErrBadSnapshot
	}
	lane.recomputePositions()
	return lane, nil
}

func validateAuditEntry(entry LaneAuditEntry) bool {
	if strings.TrimSpace(entry.Key) == "" {
		return false
	}
	switch entry.Action {
	case AuditActionComplete, AuditActionFailHead, AuditActionCancel:
		return true
	default:
		return false
	}
}

// Restore replaces the serializer content with a snapshot payload.
func (s *ReqKeyedLaneSerializer) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	var doc serializerSnapshot
	if err := json.Unmarshal(data, &doc); err != nil || doc.Lanes == nil {
		return ErrBadSnapshot
	}
	cfg := s.cfg
	if doc.Config != nil {
		cfg = *doc.Config
		if cfg.MaxTicketsPerLane < 0 || cfg.MaxLanes < 0 {
			return ErrBadSnapshot
		}
		if cfg.DefaultFailurePolicy != "" && !validPolicy(cfg.DefaultFailurePolicy) {
			return ErrBadSnapshot
		}
	}
	lanes := make(map[string]*laneRecord, len(*doc.Lanes))
	order := make([]string, 0, len(*doc.Lanes))
	for _, encodedLane := range *doc.Lanes {
		lane, err := validateLaneSnapshot(encodedLane)
		if err != nil {
			return ErrBadSnapshot
		}
		if _, exists := lanes[lane.Key]; exists {
			return ErrBadSnapshot
		}
		lanes[lane.Key] = lane
		order = append(order, lane.Key)
	}
	if cfg.MaxLanes <= 0 && len(lanes) != 0 {
		return ErrBadSnapshot
	}
	if cfg.MaxLanes > 0 && len(lanes) > cfg.MaxLanes {
		return ErrBadSnapshot
	}
	for _, lane := range lanes {
		if cfg.MaxTicketsPerLane <= 0 && lane.activeCount() != 0 {
			return ErrBadSnapshot
		}
		if cfg.MaxTicketsPerLane > 0 && lane.activeCount() > cfg.MaxTicketsPerLane {
			return ErrBadSnapshot
		}
	}
	audit := make([]LaneAuditEntry, 0)
	if doc.Audit != nil {
		audit = append(audit, (*doc.Audit)...)
	}
	for _, entry := range audit {
		if !validateAuditEntry(entry) {
			return ErrBadSnapshot
		}
		if _, exists := lanes[entry.Key]; !exists {
			return ErrBadSnapshot
		}
	}

	s.cfg = cfg
	s.lanes = lanes
	s.laneOrder = order
	s.audit = audit
	return nil
}
