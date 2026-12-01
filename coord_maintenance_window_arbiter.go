package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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
}

// RegisterBlacklistEntry bars one team from proposing on one resource.
func (a *CoordMaintenanceWindowArbiter) RegisterBlacklistEntry(resourceID, teamID string) error {
	return errNotImplemented
}

// SubmitProposal records one team request for a maintenance window.
func (a *CoordMaintenanceWindowArbiter) SubmitProposal(proposalID, resourceID, teamID string, priority int, window Window) (Proposal, error) {
	return Proposal{}, errNotImplemented
}

// Arbitrate decides which proposal wins one resource window.
func (a *CoordMaintenanceWindowArbiter) Arbitrate(resourceID string, window Window) (WindowVerdict, error) {
	return WindowVerdict{}, errNotImplemented
}

// RescheduleProposal moves a losing proposal to another window.
func (a *CoordMaintenanceWindowArbiter) RescheduleProposal(proposalID string, window Window) (Proposal, error) {
	return Proposal{}, errNotImplemented
}

// WithdrawProposal removes a proposal from further arbitration.
func (a *CoordMaintenanceWindowArbiter) WithdrawProposal(proposalID, reason string) (Proposal, error) {
	return Proposal{}, errNotImplemented
}

// CompleteProposal marks the approved proposal of a window as done.
func (a *CoordMaintenanceWindowArbiter) CompleteProposal(proposalID string) (Proposal, error) {
	return Proposal{}, errNotImplemented
}

// GetProposal returns one proposal record.
func (a *CoordMaintenanceWindowArbiter) GetProposal(proposalID string) (Proposal, bool) {
	return Proposal{}, false
}

// ProposalsFor lists the proposals of one resource window in submission order.
func (a *CoordMaintenanceWindowArbiter) ProposalsFor(resourceID string, window Window) []Proposal {
	return nil
}

// WindowState returns the awarded proposal of one resource window.
func (a *CoordMaintenanceWindowArbiter) WindowState(resourceID string, window Window) (WindowAward, bool) {
	return WindowAward{}, false
}

// Snapshot serialises the arbiter for recovery.
func (a *CoordMaintenanceWindowArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the arbiter content with a snapshot payload.
func (a *CoordMaintenanceWindowArbiter) Restore(data []byte) error {
	return errNotImplemented
}
