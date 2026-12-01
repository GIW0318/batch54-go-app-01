package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidProposalID = errors.New("invalid proposal id")
	ErrInvalidResourceID = errors.New("invalid resource id")
	ErrInvalidTeamID     = errors.New("invalid team id")
	ErrInvalidWindow     = errors.New("invalid maintenance window")
	ErrInvalidPriority   = errors.New("invalid proposal priority")
	ErrProposalExists    = errors.New("proposal already exists")
	ErrProposalNotFound  = errors.New("proposal not found")
	ErrProposalState     = errors.New("proposal state conflict")
	ErrWindowAwarded     = errors.New("maintenance window already awarded")
	ErrProposalLimit     = errors.New("proposal limit reached for window")
	ErrNoProposals       = errors.New("no pending proposals for window")
	ErrBadSnapshot       = errors.New("malformed arbiter snapshot")
)

// Proposal lifecycle states.
const (
	ProposalStatePending   = "pending"
	ProposalStateApproved  = "approved"
	ProposalStateRejected  = "rejected"
	ProposalStateWithdrawn = "withdrawn"
	ProposalStateCompleted = "completed"
)

// Verdict reasons recorded on a losing proposal.
const (
	ReasonBlacklisted     = "blacklisted"
	ReasonLowerPriority   = "lower_priority"
	ReasonLaterSubmission = "later_submission"
)

// ArbiterConfig carries the hard limits of the arbiter.
type ArbiterConfig struct {
	MaxProposalsPerWindow int
	MaxWindowSpan         time.Duration
}

// Window is one maintenance interval of a shared resource.
type Window struct {
	Start time.Time
	End   time.Time
}

// Proposal is one team request to use a maintenance window.
type Proposal struct {
	ProposalID  string
	ResourceID  string
	TeamID      string
	Priority    int
	Window      Window
	State       string
	Reason      string
	Version     int
	Seq         uint64
	SubmittedAt time.Time
	DecidedAt   time.Time
}

// Rejection is one losing proposal inside a verdict.
type Rejection struct {
	ProposalID string
	Reason     string
}

// WindowVerdict is the single decision taken for one resource window.
type WindowVerdict struct {
	ResourceID string
	Window     Window
	WinnerID   string
	Rejected   []Rejection
	DecidedAt  time.Time
}

// WindowAward is the approved proposal of one resource window.
type WindowAward struct {
	ResourceID string
	Window     Window
	ProposalID string
	DecidedAt  time.Time
}

// CoordMaintenanceWindowArbiter arbitrates maintenance window proposals.
type CoordMaintenanceWindowArbiter struct {
	mu        sync.Mutex
	cfg       ArbiterConfig
	now       time.Time
	nextSeq   uint64
	proposals map[string]*Proposal
	blacklist map[string]map[string]bool
	verdicts  map[string]*WindowVerdict
}

// NewCoordMaintenanceWindowArbiter builds an empty arbiter.
func NewCoordMaintenanceWindowArbiter(cfg ArbiterConfig) *CoordMaintenanceWindowArbiter {
	return &CoordMaintenanceWindowArbiter{
		cfg:       cfg,
		nextSeq:   1,
		proposals: make(map[string]*Proposal),
		blacklist: make(map[string]map[string]bool),
		verdicts:  make(map[string]*WindowVerdict),
	}
}

// Config returns the limits the arbiter was built with.
func (a *CoordMaintenanceWindowArbiter) Config() ArbiterConfig {
	return a.cfg
}

// SetNow moves the arbiter clock used for submission and decision times.
func (a *CoordMaintenanceWindowArbiter) SetNow(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

// RegisterBlacklistEntry bars one team from proposing on one resource.
func (a *CoordMaintenanceWindowArbiter) RegisterBlacklistEntry(resourceID, teamID string) error {
	if strings.TrimSpace(resourceID) == "" {
		return ErrInvalidResourceID
	}
	if strings.TrimSpace(teamID) == "" {
		return ErrInvalidTeamID
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	teams, ok := a.blacklist[resourceID]
	if !ok {
		teams = make(map[string]bool)
		a.blacklist[resourceID] = teams
	}
	teams[teamID] = true
	return nil
}

// SubmitProposal records one team request for a maintenance window.
func (a *CoordMaintenanceWindowArbiter) SubmitProposal(proposalID, resourceID, teamID string, priority int, window Window) (Proposal, error) {
	if strings.TrimSpace(proposalID) == "" {
		return Proposal{}, ErrInvalidProposalID
	}
	if strings.TrimSpace(resourceID) == "" {
		return Proposal{}, ErrInvalidResourceID
	}
	if strings.TrimSpace(teamID) == "" {
		return Proposal{}, ErrInvalidTeamID
	}
	if err := a.validateWindow(window); err != nil {
		return Proposal{}, err
	}
	if priority < 0 {
		return Proposal{}, ErrInvalidPriority
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.proposals[proposalID]; ok {
		return Proposal{}, ErrProposalExists
	}
	key := windowKey(resourceID, window)
	if _, ok := a.verdicts[key]; ok {
		return Proposal{}, ErrWindowAwarded
	}
	if a.cfg.MaxProposalsPerWindow > 0 && a.countProposalsLocked(resourceID, window) >= a.cfg.MaxProposalsPerWindow {
		return Proposal{}, ErrProposalLimit
	}
	p := &Proposal{
		ProposalID:  proposalID,
		ResourceID:  resourceID,
		TeamID:      teamID,
		Priority:    priority,
		Window:      window,
		State:       ProposalStatePending,
		Version:     1,
		Seq:         a.nextSeq,
		SubmittedAt: a.now,
	}
	a.nextSeq++
	a.proposals[proposalID] = p
	return *p, nil
}

// Arbitrate decides which proposal wins one resource window.
func (a *CoordMaintenanceWindowArbiter) Arbitrate(resourceID string, window Window) (WindowVerdict, error) {
	if err := a.validateWindow(window); err != nil {
		return WindowVerdict{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	key := windowKey(resourceID, window)
	if verdict, ok := a.verdicts[key]; ok {
		return copyVerdict(verdict), nil
	}

	var pending []*Proposal
	for _, p := range a.proposals {
		if p.ResourceID == resourceID && sameWindow(p.Window, window) && p.State == ProposalStatePending {
			pending = append(pending, p)
		}
	}
	if len(pending) == 0 {
		return WindowVerdict{}, ErrNoProposals
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].Seq < pending[j].Seq })

	var eligible []*Proposal
	rejected := make([]Rejection, 0, len(pending)-1)
	for _, p := range pending {
		if a.blacklist[p.ResourceID][p.TeamID] {
			rejected = append(rejected, Rejection{ProposalID: p.ProposalID, Reason: ReasonBlacklisted})
			continue
		}
		eligible = append(eligible, p)
	}

	var winner *Proposal
	if len(eligible) > 0 {
		sort.Slice(eligible, func(i, j int) bool {
			if eligible[i].Priority != eligible[j].Priority {
				return eligible[i].Priority > eligible[j].Priority
			}
			if !eligible[i].SubmittedAt.Equal(eligible[j].SubmittedAt) {
				return eligible[i].SubmittedAt.Before(eligible[j].SubmittedAt)
			}
			return eligible[i].Seq < eligible[j].Seq
		})
		winner = eligible[0]
		for _, p := range eligible[1:] {
			reason := ReasonLaterSubmission
			if p.Priority < winner.Priority {
				reason = ReasonLowerPriority
			}
			rejected = append(rejected, Rejection{ProposalID: p.ProposalID, Reason: reason})
		}
	}
	sort.Slice(rejected, func(i, j int) bool {
		return a.proposals[rejected[i].ProposalID].Seq < a.proposals[rejected[j].ProposalID].Seq
	})

	decidedAt := a.now
	for _, rej := range rejected {
		p := a.proposals[rej.ProposalID]
		p.State = ProposalStateRejected
		p.Reason = rej.Reason
		p.DecidedAt = decidedAt
	}
	verdict := &WindowVerdict{
		ResourceID: resourceID,
		Window:     window,
		Rejected:   rejected,
		DecidedAt:  decidedAt,
	}
	if winner != nil {
		winner.State = ProposalStateApproved
		winner.DecidedAt = decidedAt
		verdict.WinnerID = winner.ProposalID
	}
	a.verdicts[key] = verdict
	return copyVerdict(verdict), nil
}

// RescheduleProposal moves a losing proposal to another window.
func (a *CoordMaintenanceWindowArbiter) RescheduleProposal(proposalID string, window Window) (Proposal, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p, ok := a.proposals[proposalID]
	if !ok {
		return Proposal{}, ErrProposalNotFound
	}
	if p.State != ProposalStateRejected {
		return Proposal{}, ErrProposalState
	}
	if err := a.validateWindow(window); err != nil {
		return Proposal{}, err
	}
	if _, ok := a.verdicts[windowKey(p.ResourceID, window)]; ok {
		return Proposal{}, ErrWindowAwarded
	}
	if a.cfg.MaxProposalsPerWindow > 0 && a.countProposalsLocked(p.ResourceID, window) >= a.cfg.MaxProposalsPerWindow {
		return Proposal{}, ErrProposalLimit
	}
	p.Window = window
	p.State = ProposalStatePending
	p.Reason = ""
	p.Version++
	p.Seq = a.nextSeq
	p.SubmittedAt = a.now
	p.DecidedAt = time.Time{}
	a.nextSeq++
	return *p, nil
}

// WithdrawProposal removes a proposal from further arbitration.
func (a *CoordMaintenanceWindowArbiter) WithdrawProposal(proposalID, reason string) (Proposal, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p, ok := a.proposals[proposalID]
	if !ok {
		return Proposal{}, ErrProposalNotFound
	}
	if p.State != ProposalStatePending && p.State != ProposalStateRejected {
		return Proposal{}, ErrProposalState
	}
	p.State = ProposalStateWithdrawn
	p.Reason = reason
	return *p, nil
}

// CompleteProposal marks the approved proposal of a window as done.
func (a *CoordMaintenanceWindowArbiter) CompleteProposal(proposalID string) (Proposal, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p, ok := a.proposals[proposalID]
	if !ok {
		return Proposal{}, ErrProposalNotFound
	}
	if p.State != ProposalStateApproved {
		return Proposal{}, ErrProposalState
	}
	p.State = ProposalStateCompleted
	return *p, nil
}

// GetProposal returns one proposal record.
func (a *CoordMaintenanceWindowArbiter) GetProposal(proposalID string) (Proposal, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p, ok := a.proposals[proposalID]
	if !ok {
		return Proposal{}, false
	}
	return *p, true
}

// ProposalsFor lists the proposals of one resource window in submission order.
func (a *CoordMaintenanceWindowArbiter) ProposalsFor(resourceID string, window Window) []Proposal {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []Proposal
	for _, p := range a.proposals {
		if p.ResourceID == resourceID && sameWindow(p.Window, window) {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

// WindowState returns the awarded proposal of one resource window.
func (a *CoordMaintenanceWindowArbiter) WindowState(resourceID string, window Window) (WindowAward, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	verdict, ok := a.verdicts[windowKey(resourceID, window)]
	if !ok {
		return WindowAward{}, false
	}
	return WindowAward{
		ResourceID: resourceID,
		Window:     window,
		ProposalID: verdict.WinnerID,
		DecidedAt:  verdict.DecidedAt,
	}, true
}

type snapshotBlacklistEntry struct {
	ResourceID string `json:"resource_id"`
	TeamID     string `json:"team_id"`
}

type snapshotData struct {
	Now       time.Time                `json:"now"`
	NextSeq   uint64                   `json:"next_seq"`
	Proposals []Proposal               `json:"proposals"`
	Blacklist []snapshotBlacklistEntry `json:"blacklist"`
	Verdicts  []WindowVerdict          `json:"verdicts"`
}

// Snapshot serialises the arbiter for recovery.
func (a *CoordMaintenanceWindowArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	data := snapshotData{
		Now:       a.now,
		NextSeq:   a.nextSeq,
		Proposals: make([]Proposal, 0, len(a.proposals)),
		Blacklist: make([]snapshotBlacklistEntry, 0),
		Verdicts:  make([]WindowVerdict, 0, len(a.verdicts)),
	}
	for _, p := range a.proposals {
		data.Proposals = append(data.Proposals, *p)
	}
	sort.Slice(data.Proposals, func(i, j int) bool { return data.Proposals[i].Seq < data.Proposals[j].Seq })
	for resourceID, teams := range a.blacklist {
		for teamID := range teams {
			data.Blacklist = append(data.Blacklist, snapshotBlacklistEntry{ResourceID: resourceID, TeamID: teamID})
		}
	}
	sort.Slice(data.Blacklist, func(i, j int) bool {
		if data.Blacklist[i].ResourceID != data.Blacklist[j].ResourceID {
			return data.Blacklist[i].ResourceID < data.Blacklist[j].ResourceID
		}
		return data.Blacklist[i].TeamID < data.Blacklist[j].TeamID
	})
	for _, verdict := range a.verdicts {
		data.Verdicts = append(data.Verdicts, copyVerdict(verdict))
	}
	sort.Slice(data.Verdicts, func(i, j int) bool {
		return windowKey(data.Verdicts[i].ResourceID, data.Verdicts[i].Window) < windowKey(data.Verdicts[j].ResourceID, data.Verdicts[j].Window)
	})
	return json.Marshal(data)
}

// Restore replaces the arbiter content with a snapshot payload.
func (a *CoordMaintenanceWindowArbiter) Restore(data []byte) error {
	var decoded snapshotData
	if err := json.Unmarshal(data, &decoded); err != nil {
		return ErrBadSnapshot
	}
	proposals := make(map[string]*Proposal, len(decoded.Proposals))
	for i := range decoded.Proposals {
		p := decoded.Proposals[i]
		if p.ProposalID == "" {
			return ErrBadSnapshot
		}
		if _, ok := proposals[p.ProposalID]; ok {
			return ErrBadSnapshot
		}
		proposals[p.ProposalID] = &p
	}
	blacklist := make(map[string]map[string]bool)
	for _, entry := range decoded.Blacklist {
		teams, ok := blacklist[entry.ResourceID]
		if !ok {
			teams = make(map[string]bool)
			blacklist[entry.ResourceID] = teams
		}
		teams[entry.TeamID] = true
	}
	verdicts := make(map[string]*WindowVerdict, len(decoded.Verdicts))
	for i := range decoded.Verdicts {
		verdict := decoded.Verdicts[i]
		key := windowKey(verdict.ResourceID, verdict.Window)
		if _, ok := verdicts[key]; ok {
			return ErrBadSnapshot
		}
		verdicts[key] = &verdict
	}
	nextSeq := decoded.NextSeq
	if nextSeq < 1 {
		nextSeq = 1
	}
	for _, p := range proposals {
		if p.Seq >= nextSeq {
			nextSeq = p.Seq + 1
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = decoded.Now
	a.nextSeq = nextSeq
	a.proposals = proposals
	a.blacklist = blacklist
	a.verdicts = verdicts
	return nil
}

func (a *CoordMaintenanceWindowArbiter) validateWindow(window Window) error {
	if window.Start.IsZero() || window.End.IsZero() || !window.Start.Before(window.End) {
		return ErrInvalidWindow
	}
	if a.cfg.MaxWindowSpan > 0 && window.End.Sub(window.Start) > a.cfg.MaxWindowSpan {
		return ErrInvalidWindow
	}
	return nil
}

func (a *CoordMaintenanceWindowArbiter) countProposalsLocked(resourceID string, window Window) int {
	count := 0
	for _, p := range a.proposals {
		if p.ResourceID == resourceID && sameWindow(p.Window, window) {
			count++
		}
	}
	return count
}

func windowKey(resourceID string, window Window) string {
	return resourceID + "\x00" + window.Start.UTC().Format(time.RFC3339Nano) + "\x00" + window.End.UTC().Format(time.RFC3339Nano)
}

func sameWindow(a, b Window) bool {
	return a.Start.Equal(b.Start) && a.End.Equal(b.End)
}

func copyVerdict(verdict *WindowVerdict) WindowVerdict {
	out := *verdict
	out.Rejected = append([]Rejection(nil), verdict.Rejected...)
	return out
}
