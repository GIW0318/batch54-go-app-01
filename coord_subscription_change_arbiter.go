package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidSubscription = errors.New("invalid subscription")
	ErrSubscriptionExists  = errors.New("subscription already registered")
	ErrSubscriptionMissed  = errors.New("subscription not found")
	ErrInvalidProposal     = errors.New("invalid change proposal")
	ErrInvalidRole         = errors.New("invalid proposer role")
	ErrProposalExists      = errors.New("change proposal already exists")
	ErrProposalNotFound    = errors.New("change proposal not found")
	ErrProposalPending     = errors.New("another change proposal is already pending")
	ErrProposalLimit       = errors.New("proposal limit reached")
	ErrApprovalMissing     = errors.New("change approval set incomplete")
	ErrInvalidEffective    = errors.New("invalid effective time")
	ErrStateConflict       = errors.New("proposal state conflict")
	ErrBadSnapshot         = errors.New("malformed arbiter snapshot")
)

// Proposal states.
const (
	ProposalStatePending   = "pending_confirm"
	ProposalStateScheduled = "scheduled"
	ProposalStateApplied   = "applied"
	ProposalStateWithdrawn = "withdrawn"
)

// Subscription states.
const (
	SubscriptionStateCurrent   = "current"
	SubscriptionStateScheduled = "change_scheduled"
)

// Proposer roles.
const (
	RoleCustomer = "customer"
	RoleSales    = "sales"
	RoleBilling  = "billing"
)

// ArbiterConfig carries the hard limits of the arbiter.
type ArbiterConfig struct {
	MaxProposalsPerSubscription int
	MaxTotalProposals           int
	MinLeadTime                 time.Duration
}

// ProposalSpec is the payload of one subscription change proposal.
type ProposalSpec struct {
	ProposalID     string
	SubscriptionID string
	Proposer       string
	TargetPlan     string
	EffectiveAt    time.Time
	Reason         string
}

// ChangeApprovalSet records the two independent confirmations.
type ChangeApprovalSet struct {
	Customer   bool
	Billing    bool
	CustomerAt time.Time
	BillingAt  time.Time
}

// SubscriptionChangeProposal is one queued change of a subscription.
type SubscriptionChangeProposal struct {
	ProposalID     string
	SubscriptionID string
	Sequence       int
	Proposer       string
	FromPlan       string
	TargetPlan     string
	State          string
	EffectiveAt    time.Time
	Approvals      ChangeApprovalSet
	WithdrawReason string
	AppliedAt      time.Time
	StateChangedAt time.Time
}

// Subscription is the current billed plan of one customer.
type Subscription struct {
	SubscriptionID    string
	Plan              string
	State             string
	PendingProposalID string
	PendingSequence   int
}

// AppliedChange is one plan switch performed at an effective boundary.
type AppliedChange struct {
	SubscriptionID string
	ProposalID     string
	Sequence       int
	FromPlan       string
	ToPlan         string
	AppliedAt      time.Time
}

// CoordSubscriptionChangeArbiter serialises change proposals per subscription.
type CoordSubscriptionChangeArbiter struct {
	cfg ArbiterConfig
}

// NewCoordSubscriptionChangeArbiter builds an empty arbiter with the given limits.
func NewCoordSubscriptionChangeArbiter(cfg ArbiterConfig) *CoordSubscriptionChangeArbiter {
	return &CoordSubscriptionChangeArbiter{cfg: cfg}
}

// Config returns the limits the arbiter was built with.
func (a *CoordSubscriptionChangeArbiter) Config() ArbiterConfig {
	return a.cfg
}

// SetNow sets the clock used for confirmations and effective boundaries.
func (a *CoordSubscriptionChangeArbiter) SetNow(now time.Time) {
}

// RegisterSubscription records the current plan of a subscription.
func (a *CoordSubscriptionChangeArbiter) RegisterSubscription(subscriptionID, plan string) (Subscription, error) {
	return Subscription{}, errNotImplemented
}

// Propose queues a change proposal for one subscription.
func (a *CoordSubscriptionChangeArbiter) Propose(spec ProposalSpec) (SubscriptionChangeProposal, error) {
	return SubscriptionChangeProposal{}, errNotImplemented
}

// CustomerConfirm records the customer side confirmation.
func (a *CoordSubscriptionChangeArbiter) CustomerConfirm(proposalID string) (SubscriptionChangeProposal, error) {
	return SubscriptionChangeProposal{}, errNotImplemented
}

// BillingConfirm records the billing side confirmation.
func (a *CoordSubscriptionChangeArbiter) BillingConfirm(proposalID string) (SubscriptionChangeProposal, error) {
	return SubscriptionChangeProposal{}, errNotImplemented
}

// Schedule places a fully approved proposal on the effective boundary.
func (a *CoordSubscriptionChangeArbiter) Schedule(proposalID string, effectiveAt time.Time) (SubscriptionChangeProposal, error) {
	return SubscriptionChangeProposal{}, errNotImplemented
}

// Withdraw cancels a proposal that has not taken effect.
func (a *CoordSubscriptionChangeArbiter) Withdraw(proposalID, reason string) (SubscriptionChangeProposal, error) {
	return SubscriptionChangeProposal{}, errNotImplemented
}

// ApplyDue applies every scheduled proposal whose boundary has been reached.
func (a *CoordSubscriptionChangeArbiter) ApplyDue(now time.Time) ([]AppliedChange, error) {
	return nil, errNotImplemented
}

// ProposalState returns one proposal by identifier.
func (a *CoordSubscriptionChangeArbiter) ProposalState(proposalID string) (SubscriptionChangeProposal, bool) {
	return SubscriptionChangeProposal{}, false
}

// Proposals returns every proposal of a subscription in sequence order.
func (a *CoordSubscriptionChangeArbiter) Proposals(subscriptionID string) []SubscriptionChangeProposal {
	return nil
}

// SubscriptionPlan returns the current plan view of a subscription.
func (a *CoordSubscriptionChangeArbiter) SubscriptionPlan(subscriptionID string) (Subscription, bool) {
	return Subscription{}, false
}

// Approvals returns the confirmation set of one proposal.
func (a *CoordSubscriptionChangeArbiter) Approvals(proposalID string) (ChangeApprovalSet, bool) {
	return ChangeApprovalSet{}, false
}

// Snapshot serialises subscriptions, proposals and boundary state.
func (a *CoordSubscriptionChangeArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the arbiter content with a snapshot payload.
func (a *CoordSubscriptionChangeArbiter) Restore(data []byte) error {
	return errNotImplemented
}
