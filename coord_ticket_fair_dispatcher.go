package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidTeamID     = errors.New("invalid team id")
	ErrInvalidTicketID   = errors.New("invalid ticket id")
	ErrInvalidSkill      = errors.New("invalid skill")
	ErrInvalidPriority   = errors.New("invalid ticket priority")
	ErrInvalidCapacity   = errors.New("invalid team capacity")
	ErrInvalidConclusion = errors.New("invalid conclusion")
	ErrTeamExists        = errors.New("team already registered")
	ErrTeamNotFound      = errors.New("team not found")
	ErrTeamLimit         = errors.New("team limit reached")
	ErrTeamSkillMismatch = errors.New("team does not cover the ticket skill")
	ErrTeamAtCapacity    = errors.New("team is at capacity")
	ErrTicketExists      = errors.New("ticket already submitted")
	ErrTicketNotFound    = errors.New("ticket not found")
	ErrTicketLimit       = errors.New("ticket limit reached")
	ErrTicketState       = errors.New("ticket state conflict")
	ErrTicketResolved    = errors.New("ticket already resolved")
	ErrSameTeam          = errors.New("ticket is already held by that team")
	ErrNoPendingTickets  = errors.New("no pending tickets")
	ErrNoEligibleTeam    = errors.New("no eligible team for the pending ticket")
	ErrBadSnapshot       = errors.New("malformed dispatcher snapshot")
)

// Team states reported by the dispatcher.
const (
	TeamStateNormal   = "normal"
	TeamStateIsolated = "isolated"
)

// Ticket states reported by the dispatcher.
const (
	TicketStatePending    = "pending"
	TicketStateAssigned   = "assigned"
	TicketStateProcessing = "processing"
	TicketStateResolved   = "resolved"
)

// Assignment states reported by the dispatcher.
const (
	AssignmentStateActive      = "active"
	AssignmentStateTransferred = "transferred"
	AssignmentStateReturned    = "returned"
	AssignmentStateResolved    = "resolved"
)

const snapshotVersion = 1

// DispatchConfig carries the registration budgets.
type DispatchConfig struct {
	MaxTeams       int
	MaxOpenTickets int
}

// TeamSpec is the registration payload of one team.
type TeamSpec struct {
	TeamID   string
	Skills   []string
	Capacity int
}

// Team is one dispatch destination.
type Team struct {
	TeamID    string
	Skills    []string
	Capacity  int
	OpenCount int
	State     string
}

// Ticket is one item waiting for or held by a team.
type Ticket struct {
	TicketID    string
	Skill       string
	Priority    int
	State       string
	TeamID      string
	AssignSeq   int
	Conclusion  string
	SubmittedAt time.Time
}

// Assignment is one dispatch episode of a ticket.
type Assignment struct {
	AssignmentID string
	TicketID     string
	TeamID       string
	Seq          int
	State        string
	AssignedAt   time.Time
	EndedAt      time.Time
}

type teamRecord struct {
	TeamID    string   `json:"team_id"`
	Skills    []string `json:"skills"`
	Capacity  int      `json:"capacity"`
	OpenCount int      `json:"open_count"`
	State     string   `json:"state"`
}

type ticketRecord struct {
	TicketID    string    `json:"ticket_id"`
	Skill       string    `json:"skill"`
	Priority    int       `json:"priority"`
	State       string    `json:"state"`
	TeamID      string    `json:"team_id"`
	AssignSeq   int       `json:"assign_seq"`
	Conclusion  string    `json:"conclusion"`
	SubmittedAt time.Time `json:"submitted_at"`
	SubmitOrder uint64    `json:"submit_order"`
}

type assignmentRecord struct {
	AssignmentID string    `json:"assignment_id"`
	TicketID     string    `json:"ticket_id"`
	TeamID       string    `json:"team_id"`
	Seq          int       `json:"seq"`
	State        string    `json:"state"`
	AssignedAt   time.Time `json:"assigned_at"`
	EndedAt      time.Time `json:"ended_at"`
}

type dispatcherSnapshot struct {
	Version         int                `json:"version"`
	NextSubmitOrder uint64             `json:"next_submit_order"`
	Teams           []teamRecord       `json:"teams"`
	Tickets         []ticketRecord     `json:"tickets"`
	Pending         []string           `json:"pending"`
	Assignments     []assignmentRecord `json:"assignments"`
}

type restoredState struct {
	teams           map[string]teamRecord
	tickets         map[string]ticketRecord
	pending         []string
	assignments     []assignmentRecord
	nextSubmitOrder uint64
}

// CoordTicketFairDispatcher assigns pending tickets to the least loaded team.
type CoordTicketFairDispatcher struct {
	mu              sync.Mutex
	cfg             DispatchConfig
	now             time.Time
	nextSubmitOrder uint64
	teams           map[string]teamRecord
	tickets         map[string]ticketRecord
	pending         []string
	assignments     []assignmentRecord
}

// NewCoordTicketFairDispatcher builds an empty dispatcher with the given budgets.
func NewCoordTicketFairDispatcher(cfg DispatchConfig) *CoordTicketFairDispatcher {
	return &CoordTicketFairDispatcher{
		cfg:             cfg,
		now:             time.Now(),
		nextSubmitOrder: 1,
		teams:           make(map[string]teamRecord),
		tickets:         make(map[string]ticketRecord),
		pending:         make([]string, 0),
	}
}

// Config returns the budgets the dispatcher was built with.
func (d *CoordTicketFairDispatcher) Config() DispatchConfig {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg
}

// SetNow moves the dispatcher clock used for submission and assignment times.
func (d *CoordTicketFairDispatcher) SetNow(now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.now = now
}

// RegisterTeam records a team's skills and open-ticket capacity.
func (d *CoordTicketFairDispatcher) RegisterTeam(spec TeamSpec) (Team, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	teamID := strings.TrimSpace(spec.TeamID)
	if teamID == "" {
		return Team{}, ErrInvalidTeamID
	}
	skills, ok := normalizeSkills(spec.Skills)
	if !ok {
		return Team{}, ErrInvalidSkill
	}
	if spec.Capacity <= 0 {
		return Team{}, ErrInvalidCapacity
	}
	if _, exists := d.teams[teamID]; exists {
		return Team{}, ErrTeamExists
	}
	if len(d.teams) >= d.cfg.MaxTeams {
		return Team{}, ErrTeamLimit
	}

	record := teamRecord{
		TeamID:   teamID,
		Skills:   skills,
		Capacity: spec.Capacity,
		State:    TeamStateNormal,
	}
	d.teams[teamID] = record
	return teamFromRecord(record), nil
}

// SubmitTicket puts one ticket into the pending pool.
func (d *CoordTicketFairDispatcher) SubmitTicket(ticketID, skill string, priority int) (Ticket, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	ticketID = strings.TrimSpace(ticketID)
	skill = strings.TrimSpace(skill)
	if ticketID == "" {
		return Ticket{}, ErrInvalidTicketID
	}
	if skill == "" {
		return Ticket{}, ErrInvalidSkill
	}
	if priority < 1 || priority > 3 {
		return Ticket{}, ErrInvalidPriority
	}
	if _, exists := d.tickets[ticketID]; exists {
		return Ticket{}, ErrTicketExists
	}
	if len(d.tickets) >= d.cfg.MaxOpenTickets {
		return Ticket{}, ErrTicketLimit
	}

	if d.nextSubmitOrder == 0 {
		d.nextSubmitOrder = 1
	}
	record := ticketRecord{
		TicketID:    ticketID,
		Skill:       skill,
		Priority:    priority,
		State:       TicketStatePending,
		SubmittedAt: d.now,
		SubmitOrder: d.nextSubmitOrder,
	}
	d.nextSubmitOrder++
	d.tickets[ticketID] = record
	d.pending = append(d.pending, ticketID)
	return ticketFromRecord(record), nil
}

// DispatchNext assigns the best pending ticket to the least loaded eligible team.
func (d *CoordTicketFairDispatcher) DispatchNext() (Assignment, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if len(d.pending) == 0 {
		return Assignment{}, ErrNoPendingTickets
	}
	pending := d.orderedPendingIDsLocked()
	if len(pending) == 0 {
		return Assignment{}, ErrNoPendingTickets
	}
	ticketID := pending[0]
	record, ok := d.tickets[ticketID]
	if !ok || record.State != TicketStatePending {
		d.removePendingLocked(ticketID)
		return Assignment{}, ErrTicketState
	}
	return d.dispatchPendingLocked(ticketID, record)
}

// DispatchTicket assigns one specific ticket and is idempotent for a held ticket.
func (d *CoordTicketFairDispatcher) DispatchTicket(ticketID string) (Assignment, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	ticketID = strings.TrimSpace(ticketID)
	record, ok := d.tickets[ticketID]
	if !ok {
		return Assignment{}, ErrTicketNotFound
	}
	switch record.State {
	case TicketStateAssigned, TicketStateProcessing:
		index := d.currentAssignmentIndexLocked(record)
		if index < 0 {
			return Assignment{}, ErrTicketState
		}
		return assignmentFromRecord(d.assignments[index]), nil
	case TicketStatePending:
		return d.dispatchPendingLocked(ticketID, record)
	case TicketStateResolved:
		return Assignment{}, ErrTicketResolved
	default:
		return Assignment{}, ErrTicketState
	}
}

// StartWork moves an assigned ticket into processing.
func (d *CoordTicketFairDispatcher) StartWork(ticketID string) (Ticket, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	ticketID = strings.TrimSpace(ticketID)
	record, ok := d.tickets[ticketID]
	if !ok {
		return Ticket{}, ErrTicketNotFound
	}
	switch record.State {
	case TicketStateResolved:
		return Ticket{}, ErrTicketResolved
	case TicketStateAssigned:
		record.State = TicketStateProcessing
		d.tickets[ticketID] = record
		return ticketFromRecord(record), nil
	default:
		return Ticket{}, ErrTicketState
	}
}

// ResolveTicket closes a ticket and releases the team's load.
func (d *CoordTicketFairDispatcher) ResolveTicket(ticketID, conclusion string) (Ticket, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	ticketID = strings.TrimSpace(ticketID)
	record, ok := d.tickets[ticketID]
	if !ok {
		return Ticket{}, ErrTicketNotFound
	}
	if record.State == TicketStateResolved {
		return Ticket{}, ErrTicketResolved
	}
	if record.State != TicketStateAssigned && record.State != TicketStateProcessing {
		return Ticket{}, ErrTicketState
	}
	conclusion = strings.TrimSpace(conclusion)
	if conclusion == "" {
		return Ticket{}, ErrInvalidConclusion
	}
	index := d.currentAssignmentIndexLocked(record)
	if index < 0 {
		return Ticket{}, ErrTicketState
	}
	if _, ok := d.teams[record.TeamID]; !ok {
		return Ticket{}, ErrTicketState
	}

	record.State = TicketStateResolved
	record.Conclusion = conclusion
	assignment := d.assignments[index]
	assignment.State = AssignmentStateResolved
	assignment.EndedAt = d.now
	d.assignments[index] = assignment
	d.adjustTeamLoadLocked(record.TeamID, -1)
	d.tickets[ticketID] = record
	return ticketFromRecord(record), nil
}

// TransferTicket moves a ticket to another team with lower load.
func (d *CoordTicketFairDispatcher) TransferTicket(ticketID, targetTeam string) (Assignment, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	ticketID = strings.TrimSpace(ticketID)
	record, ok := d.tickets[ticketID]
	if !ok {
		return Assignment{}, ErrTicketNotFound
	}
	if record.State == TicketStateResolved {
		return Assignment{}, ErrTicketResolved
	}
	if record.State != TicketStateAssigned && record.State != TicketStateProcessing {
		return Assignment{}, ErrTicketState
	}

	targetTeam = strings.TrimSpace(targetTeam)
	target, ok := d.teams[targetTeam]
	if !ok {
		return Assignment{}, ErrTeamNotFound
	}
	if targetTeam == record.TeamID {
		return Assignment{}, ErrSameTeam
	}
	if !teamCoversSkill(target.Skills, record.Skill) {
		return Assignment{}, ErrTeamSkillMismatch
	}
	if target.State != TeamStateNormal || target.OpenCount >= target.Capacity {
		return Assignment{}, ErrTeamAtCapacity
	}
	if _, ok := d.teams[record.TeamID]; !ok {
		return Assignment{}, ErrTicketState
	}
	index := d.currentAssignmentIndexLocked(record)
	if index < 0 {
		return Assignment{}, ErrTicketState
	}

	old := d.assignments[index]
	old.State = AssignmentStateTransferred
	old.EndedAt = d.now
	d.assignments[index] = old

	d.adjustTeamLoadLocked(record.TeamID, -1)
	record.State = TicketStateAssigned
	record.TeamID = targetTeam
	record.AssignSeq++
	record.Conclusion = ""
	d.tickets[ticketID] = record
	d.adjustTeamLoadLocked(targetTeam, 1)

	newAssignment := assignmentRecord{
		AssignmentID: assignmentID(ticketID, record.AssignSeq),
		TicketID:     ticketID,
		TeamID:       targetTeam,
		Seq:          record.AssignSeq,
		State:        AssignmentStateActive,
		AssignedAt:   d.now,
	}
	d.assignments = append(d.assignments, newAssignment)
	return assignmentFromRecord(newAssignment), nil
}

// ReturnTicket puts a held ticket back into the pending pool.
func (d *CoordTicketFairDispatcher) ReturnTicket(ticketID, reason string) (Ticket, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	ticketID = strings.TrimSpace(ticketID)
	record, ok := d.tickets[ticketID]
	if !ok {
		return Ticket{}, ErrTicketNotFound
	}
	if record.State == TicketStateResolved {
		return Ticket{}, ErrTicketResolved
	}
	if record.State != TicketStateAssigned && record.State != TicketStateProcessing {
		return Ticket{}, ErrTicketState
	}
	index := d.currentAssignmentIndexLocked(record)
	if index < 0 {
		return Ticket{}, ErrTicketState
	}
	if _, ok := d.teams[record.TeamID]; !ok {
		return Ticket{}, ErrTicketState
	}

	assignment := d.assignments[index]
	assignment.State = AssignmentStateReturned
	assignment.EndedAt = d.now
	d.assignments[index] = assignment

	d.adjustTeamLoadLocked(record.TeamID, -1)
	record.State = TicketStatePending
	record.TeamID = ""
	record.Conclusion = ""
	d.tickets[ticketID] = record
	d.pending = append(d.pending, ticketID)
	return ticketFromRecord(record), nil
}

// TeamState returns one team record.
func (d *CoordTicketFairDispatcher) TeamState(teamID string) (Team, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	teamID = strings.TrimSpace(teamID)
	record, ok := d.teams[teamID]
	if !ok {
		return Team{}, false
	}
	return teamFromRecord(record), true
}

// TicketState returns one ticket record.
func (d *CoordTicketFairDispatcher) TicketState(ticketID string) (Ticket, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()

	ticketID = strings.TrimSpace(ticketID)
	record, ok := d.tickets[ticketID]
	if !ok {
		return Ticket{}, false
	}
	return ticketFromRecord(record), true
}

// PendingTickets lists the pending pool in dispatch order.
func (d *CoordTicketFairDispatcher) PendingTickets() []Ticket {
	d.mu.Lock()
	defer d.mu.Unlock()

	ids := d.orderedPendingIDsLocked()
	result := make([]Ticket, 0, len(ids))
	for _, ticketID := range ids {
		if record, ok := d.tickets[ticketID]; ok && record.State == TicketStatePending {
			result = append(result, ticketFromRecord(record))
		}
	}
	return result
}

// Teams lists the registered teams.
func (d *CoordTicketFairDispatcher) Teams() []Team {
	d.mu.Lock()
	defer d.mu.Unlock()

	ids := make([]string, 0, len(d.teams))
	for teamID := range d.teams {
		ids = append(ids, teamID)
	}
	sort.Strings(ids)
	result := make([]Team, 0, len(ids))
	for _, teamID := range ids {
		result = append(result, teamFromRecord(d.teams[teamID]))
	}
	return result
}

// Assignments lists the assignment history of one team.
func (d *CoordTicketFairDispatcher) Assignments(teamID string) []Assignment {
	d.mu.Lock()
	defer d.mu.Unlock()

	teamID = strings.TrimSpace(teamID)
	result := make([]Assignment, 0)
	for _, record := range d.assignments {
		if record.TeamID == teamID {
			result = append(result, assignmentFromRecord(record))
		}
	}
	return result
}

// Snapshot serialises the dispatcher for recovery.
func (d *CoordTicketFairDispatcher) Snapshot() ([]byte, error) {
	d.mu.Lock()

	teamIDs := make([]string, 0, len(d.teams))
	for teamID := range d.teams {
		teamIDs = append(teamIDs, teamID)
	}
	sort.Strings(teamIDs)
	teams := make([]teamRecord, 0, len(teamIDs))
	for _, teamID := range teamIDs {
		teams = append(teams, cloneTeamRecord(d.teams[teamID]))
	}

	ticketIDs := make([]string, 0, len(d.tickets))
	for ticketID := range d.tickets {
		ticketIDs = append(ticketIDs, ticketID)
	}
	sort.Strings(ticketIDs)
	tickets := make([]ticketRecord, 0, len(ticketIDs))
	for _, ticketID := range ticketIDs {
		tickets = append(tickets, cloneTicketRecord(d.tickets[ticketID]))
	}

	pending := d.orderedPendingIDsLocked()
	assignments := make([]assignmentRecord, 0, len(d.assignments))
	for _, record := range d.assignments {
		assignments = append(assignments, record)
	}
	nextSubmitOrder := d.nextSubmitOrder
	d.mu.Unlock()

	snapshot := dispatcherSnapshot{
		Version:         snapshotVersion,
		NextSubmitOrder: nextSubmitOrder,
		Teams:           teams,
		Tickets:         tickets,
		Pending:         pending,
		Assignments:     assignments,
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the dispatcher content with a snapshot payload.
func (d *CoordTicketFairDispatcher) Restore(data []byte) error {
	d.mu.Lock()
	cfg := d.cfg
	d.mu.Unlock()

	state, err := parseDispatcherSnapshot(data, cfg)
	if err != nil {
		return ErrBadSnapshot
	}

	d.mu.Lock()
	d.teams = state.teams
	d.tickets = state.tickets
	d.pending = state.pending
	d.assignments = state.assignments
	d.nextSubmitOrder = state.nextSubmitOrder
	d.mu.Unlock()
	return nil
}

func (d *CoordTicketFairDispatcher) dispatchPendingLocked(ticketID string, record ticketRecord) (Assignment, error) {
	teamID, ok := d.chooseTeamLocked(record.Skill)
	if !ok {
		return Assignment{}, ErrNoEligibleTeam
	}

	d.removePendingLocked(ticketID)
	record.State = TicketStateAssigned
	record.TeamID = teamID
	record.AssignSeq++
	record.Conclusion = ""
	d.tickets[ticketID] = record
	d.adjustTeamLoadLocked(teamID, 1)

	assignment := assignmentRecord{
		AssignmentID: assignmentID(ticketID, record.AssignSeq),
		TicketID:     ticketID,
		TeamID:       teamID,
		Seq:          record.AssignSeq,
		State:        AssignmentStateActive,
		AssignedAt:   d.now,
	}
	d.assignments = append(d.assignments, assignment)
	return assignmentFromRecord(assignment), nil
}

func (d *CoordTicketFairDispatcher) chooseTeamLocked(skill string) (string, bool) {
	bestID := ""
	bestOpen := 0
	for teamID, record := range d.teams {
		if record.State != TeamStateNormal || record.OpenCount >= record.Capacity {
			continue
		}
		if !teamCoversSkill(record.Skills, skill) {
			continue
		}
		if bestID == "" || record.OpenCount < bestOpen || (record.OpenCount == bestOpen && teamID < bestID) {
			bestID = teamID
			bestOpen = record.OpenCount
		}
	}
	return bestID, bestID != ""
}

func (d *CoordTicketFairDispatcher) currentAssignmentIndexLocked(ticket ticketRecord) int {
	for index := len(d.assignments) - 1; index >= 0; index-- {
		record := d.assignments[index]
		if record.TicketID == ticket.TicketID &&
			record.TeamID == ticket.TeamID &&
			record.Seq == ticket.AssignSeq &&
			record.State == AssignmentStateActive {
			return index
		}
	}
	return -1
}

func (d *CoordTicketFairDispatcher) adjustTeamLoadLocked(teamID string, delta int) {
	record, ok := d.teams[teamID]
	if !ok {
		return
	}
	record.OpenCount += delta
	if record.OpenCount < 0 {
		record.OpenCount = 0
	}
	record.State = stateForLoad(record.OpenCount, record.Capacity)
	d.teams[teamID] = record
}

func (d *CoordTicketFairDispatcher) orderedPendingIDsLocked() []string {
	ids := make([]string, 0, len(d.pending))
	for _, ticketID := range d.pending {
		if record, ok := d.tickets[ticketID]; ok && record.State == TicketStatePending {
			ids = append(ids, ticketID)
		}
	}
	sort.SliceStable(ids, func(i, j int) bool {
		left := d.tickets[ids[i]]
		right := d.tickets[ids[j]]
		if left.Priority != right.Priority {
			return left.Priority > right.Priority
		}
		if left.SubmitOrder != right.SubmitOrder {
			return left.SubmitOrder < right.SubmitOrder
		}
		return left.SubmittedAt.Before(right.SubmittedAt)
	})
	return ids
}

func (d *CoordTicketFairDispatcher) removePendingLocked(ticketID string) {
	filtered := d.pending[:0]
	for _, candidate := range d.pending {
		if candidate != ticketID {
			filtered = append(filtered, candidate)
		}
	}
	d.pending = filtered
}

func normalizeSkills(skills []string) ([]string, bool) {
	result := make([]string, 0, len(skills))
	seen := make(map[string]struct{}, len(skills))
	for _, skill := range skills {
		skill = strings.TrimSpace(skill)
		if skill == "" {
			continue
		}
		if _, exists := seen[skill]; exists {
			continue
		}
		seen[skill] = struct{}{}
		result = append(result, skill)
	}
	return result, len(result) > 0
}

func teamCoversSkill(skills []string, wanted string) bool {
	for _, skill := range skills {
		if skill == wanted {
			return true
		}
	}
	return false
}

func stateForLoad(openCount, capacity int) string {
	if openCount >= capacity {
		return TeamStateIsolated
	}
	return TeamStateNormal
}

func assignmentID(ticketID string, seq int) string {
	return fmt.Sprintf("%s:%d", ticketID, seq)
}

func cloneTeamRecord(record teamRecord) teamRecord {
	record.Skills = append([]string(nil), record.Skills...)
	return record
}

func cloneTicketRecord(record ticketRecord) ticketRecord {
	return record
}

func teamFromRecord(record teamRecord) Team {
	return Team{
		TeamID:    record.TeamID,
		Skills:    append([]string(nil), record.Skills...),
		Capacity:  record.Capacity,
		OpenCount: record.OpenCount,
		State:     record.State,
	}
}

func ticketFromRecord(record ticketRecord) Ticket {
	return Ticket{
		TicketID:    record.TicketID,
		Skill:       record.Skill,
		Priority:    record.Priority,
		State:       record.State,
		TeamID:      record.TeamID,
		AssignSeq:   record.AssignSeq,
		Conclusion:  record.Conclusion,
		SubmittedAt: record.SubmittedAt,
	}
}

func assignmentFromRecord(record assignmentRecord) Assignment {
	return Assignment{
		AssignmentID: record.AssignmentID,
		TicketID:     record.TicketID,
		TeamID:       record.TeamID,
		Seq:          record.Seq,
		State:        record.State,
		AssignedAt:   record.AssignedAt,
		EndedAt:      record.EndedAt,
	}
}

func parseDispatcherSnapshot(data []byte, cfg DispatchConfig) (*restoredState, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return nil, ErrBadSnapshot
	}
	required := []string{"version", "next_submit_order", "teams", "tickets", "pending", "assignments"}
	for _, field := range required {
		if _, ok := fields[field]; !ok {
			return nil, ErrBadSnapshot
		}
	}

	var snapshot dispatcherSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}
	if len(snapshot.Teams) > cfg.MaxTeams || len(snapshot.Tickets) > cfg.MaxOpenTickets {
		return nil, ErrBadSnapshot
	}

	teams := make(map[string]teamRecord, len(snapshot.Teams))
	for _, record := range snapshot.Teams {
		teamID := strings.TrimSpace(record.TeamID)
		skills, ok := normalizeSkills(record.Skills)
		if teamID == "" || !ok || record.Capacity <= 0 || record.OpenCount < 0 || record.OpenCount > record.Capacity {
			return nil, ErrBadSnapshot
		}
		if record.State != TeamStateNormal && record.State != TeamStateIsolated {
			return nil, ErrBadSnapshot
		}
		expectedState := stateForLoad(record.OpenCount, record.Capacity)
		if record.State != expectedState {
			return nil, ErrBadSnapshot
		}
		if _, exists := teams[teamID]; exists {
			return nil, ErrBadSnapshot
		}
		record.TeamID = teamID
		record.Skills = skills
		teams[teamID] = record
	}

	tickets := make(map[string]ticketRecord, len(snapshot.Tickets))
	submitOrders := make(map[uint64]struct{}, len(snapshot.Tickets))
	maxSubmitOrder := uint64(0)
	for _, record := range snapshot.Tickets {
		ticketID := strings.TrimSpace(record.TicketID)
		skill := strings.TrimSpace(record.Skill)
		if ticketID == "" || skill == "" || record.Priority < 1 || record.Priority > 3 {
			return nil, ErrBadSnapshot
		}
		if record.SubmitOrder == 0 || record.AssignSeq < 0 {
			return nil, ErrBadSnapshot
		}
		if _, exists := submitOrders[record.SubmitOrder]; exists {
			return nil, ErrBadSnapshot
		}
		if _, exists := tickets[ticketID]; exists {
			return nil, ErrBadSnapshot
		}
		switch record.State {
		case TicketStatePending:
			if record.TeamID != "" {
				return nil, ErrBadSnapshot
			}
		case TicketStateAssigned, TicketStateProcessing:
			if record.TeamID == "" || record.AssignSeq == 0 {
				return nil, ErrBadSnapshot
			}
			if _, ok := teams[record.TeamID]; !ok {
				return nil, ErrBadSnapshot
			}
		case TicketStateResolved:
			if record.AssignSeq == 0 || strings.TrimSpace(record.Conclusion) == "" {
				return nil, ErrBadSnapshot
			}
			if record.TeamID != "" {
				if _, ok := teams[record.TeamID]; !ok {
					return nil, ErrBadSnapshot
				}
			}
		default:
			return nil, ErrBadSnapshot
		}
		record.TicketID = ticketID
		record.Skill = skill
		record.Conclusion = strings.TrimSpace(record.Conclusion)
		tickets[ticketID] = record
		submitOrders[record.SubmitOrder] = struct{}{}
		if record.SubmitOrder > maxSubmitOrder {
			maxSubmitOrder = record.SubmitOrder
		}
	}

	pendingIDs := make(map[string]struct{}, len(snapshot.Pending))
	for _, rawID := range snapshot.Pending {
		ticketID := strings.TrimSpace(rawID)
		record, ok := tickets[ticketID]
		if ticketID == "" || !ok || record.State != TicketStatePending {
			return nil, ErrBadSnapshot
		}
		if _, exists := pendingIDs[ticketID]; exists {
			return nil, ErrBadSnapshot
		}
		pendingIDs[ticketID] = struct{}{}
	}
	for ticketID, record := range tickets {
		if record.State == TicketStatePending {
			if _, ok := pendingIDs[ticketID]; !ok {
				return nil, ErrBadSnapshot
			}
		}
	}

	actualLoads := make(map[string]int, len(teams))
	for _, record := range tickets {
		if record.State == TicketStateAssigned || record.State == TicketStateProcessing {
			actualLoads[record.TeamID]++
		}
	}
	for teamID, record := range teams {
		if record.OpenCount != actualLoads[teamID] {
			return nil, ErrBadSnapshot
		}
	}

	assignmentIDs := make(map[string]struct{}, len(snapshot.Assignments))
	assignmentSeqs := make(map[string]map[int]struct{}, len(snapshot.Assignments))
	activeAssignments := make(map[string]assignmentRecord, len(tickets))
	lastAssignment := make(map[string]assignmentRecord, len(tickets))
	maxAssignSeq := make(map[string]int, len(tickets))
	assignments := make([]assignmentRecord, 0, len(snapshot.Assignments))
	for _, record := range snapshot.Assignments {
		record.AssignmentID = strings.TrimSpace(record.AssignmentID)
		record.TicketID = strings.TrimSpace(record.TicketID)
		record.TeamID = strings.TrimSpace(record.TeamID)
		if record.AssignmentID == "" || record.TicketID == "" || record.TeamID == "" || record.Seq <= 0 {
			return nil, ErrBadSnapshot
		}
		if _, ok := tickets[record.TicketID]; !ok {
			return nil, ErrBadSnapshot
		}
		if _, ok := teams[record.TeamID]; !ok {
			return nil, ErrBadSnapshot
		}
		switch record.State {
		case AssignmentStateActive, AssignmentStateTransferred, AssignmentStateReturned, AssignmentStateResolved:
		default:
			return nil, ErrBadSnapshot
		}
		if _, exists := assignmentIDs[record.AssignmentID]; exists {
			return nil, ErrBadSnapshot
		}
		if assignmentSeqs[record.TicketID] == nil {
			assignmentSeqs[record.TicketID] = make(map[int]struct{})
		}
		if _, exists := assignmentSeqs[record.TicketID][record.Seq]; exists {
			return nil, ErrBadSnapshot
		}
		assignmentIDs[record.AssignmentID] = struct{}{}
		assignmentSeqs[record.TicketID][record.Seq] = struct{}{}
		if record.Seq > maxAssignSeq[record.TicketID] {
			maxAssignSeq[record.TicketID] = record.Seq
		}
		if record.State == AssignmentStateActive {
			if _, exists := activeAssignments[record.TicketID]; exists {
				return nil, ErrBadSnapshot
			}
			activeAssignments[record.TicketID] = record
		}
		lastAssignment[record.TicketID] = record
		assignments = append(assignments, record)
	}

	for ticketID, record := range tickets {
		if record.AssignSeq != maxAssignSeq[ticketID] {
			return nil, ErrBadSnapshot
		}
		active, hasActive := activeAssignments[ticketID]
		switch record.State {
		case TicketStatePending:
			if hasActive {
				return nil, ErrBadSnapshot
			}
		case TicketStateAssigned, TicketStateProcessing:
			if !hasActive || active.TeamID != record.TeamID || active.Seq != record.AssignSeq {
				return nil, ErrBadSnapshot
			}
		case TicketStateResolved:
			if hasActive {
				return nil, ErrBadSnapshot
			}
			last, ok := lastAssignment[ticketID]
			if !ok || last.Seq != record.AssignSeq || last.State != AssignmentStateResolved {
				return nil, ErrBadSnapshot
			}
			if record.TeamID != "" && last.TeamID != record.TeamID {
				return nil, ErrBadSnapshot
			}
		}
	}

	if snapshot.NextSubmitOrder < maxSubmitOrder+1 {
		return nil, ErrBadSnapshot
	}
	pending := orderTicketIDs(snapshot.Pending, tickets)
	return &restoredState{
		teams:           teams,
		tickets:         tickets,
		pending:         pending,
		assignments:     assignments,
		nextSubmitOrder: snapshot.NextSubmitOrder,
	}, nil
}

func orderTicketIDs(ids []string, tickets map[string]ticketRecord) []string {
	result := make([]string, 0, len(ids))
	for _, rawID := range ids {
		result = append(result, strings.TrimSpace(rawID))
	}
	sort.SliceStable(result, func(i, j int) bool {
		left := tickets[result[i]]
		right := tickets[result[j]]
		if left.Priority != right.Priority {
			return left.Priority > right.Priority
		}
		if left.SubmitOrder != right.SubmitOrder {
			return left.SubmitOrder < right.SubmitOrder
		}
		return left.SubmittedAt.Before(right.SubmittedAt)
	})
	return result
}
