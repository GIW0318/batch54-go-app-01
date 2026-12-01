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

// subscriptionState is the internal mutable record of one subscription.
type subscriptionState struct {
	view    Subscription
	nextSeq int
	count   int
}

// CoordSubscriptionChangeArbiter serialises change proposals per subscription.
// All mutations and reads happen under one critical section guarded by mu.
type CoordSubscriptionChangeArbiter struct {
	mu            sync.Mutex
	cfg           ArbiterConfig
	now           time.Time
	subscriptions map[string]*subscriptionState
	proposals     map[string]*SubscriptionChangeProposal
	totalProps    int
}

// NewCoordSubscriptionChangeArbiter builds an empty arbiter with the given limits.
func NewCoordSubscriptionChangeArbiter(cfg ArbiterConfig) *CoordSubscriptionChangeArbiter {
	return &CoordSubscriptionChangeArbiter{
		cfg:           cfg,
		now:           time.Now(),
		subscriptions: make(map[string]*subscriptionState),
		proposals:     make(map[string]*SubscriptionChangeProposal),
	}
}

// Config returns the limits the arbiter was built with.
func (a *CoordSubscriptionChangeArbiter) Config() ArbiterConfig {
	return a.cfg
}

// SetNow sets the clock used for confirmations and effective boundaries.
func (a *CoordSubscriptionChangeArbiter) SetNow(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

// RegisterSubscription records the current plan of a subscription.
func (a *CoordSubscriptionChangeArbiter) RegisterSubscription(subscriptionID, plan string) (Subscription, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	id := strings.TrimSpace(subscriptionID)
	p := strings.TrimSpace(plan)
	if id == "" || p == "" {
		return Subscription{}, ErrInvalidSubscription
	}
	if _, ok := a.subscriptions[id]; ok {
		return Subscription{}, ErrSubscriptionExists
	}
	sub := Subscription{
		SubscriptionID: id,
		Plan:           p,
		State:          SubscriptionStateCurrent,
	}
	a.subscriptions[id] = &subscriptionState{view: sub, nextSeq: 1}
	return sub, nil
}

func validRole(role string) bool {
	switch role {
	case RoleCustomer, RoleSales, RoleBilling:
		return true
	}
	return false
}

// Propose queues a change proposal for one subscription.
func (a *CoordSubscriptionChangeArbiter) Propose(spec ProposalSpec) (SubscriptionChangeProposal, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	proposalID := strings.TrimSpace(spec.ProposalID)
	subscriptionID := strings.TrimSpace(spec.SubscriptionID)
	targetPlan := strings.TrimSpace(spec.TargetPlan)
	if proposalID == "" || subscriptionID == "" || targetPlan == "" {
		return SubscriptionChangeProposal{}, ErrInvalidProposal
	}
	if !validRole(spec.Proposer) {
		return SubscriptionChangeProposal{}, ErrInvalidRole
	}
	sub, ok := a.subscriptions[subscriptionID]
	if !ok {
		return SubscriptionChangeProposal{}, ErrSubscriptionMissed
	}
	if targetPlan == sub.view.Plan {
		return SubscriptionChangeProposal{}, ErrInvalidProposal
	}
	if _, dup := a.proposals[proposalID]; dup {
		return SubscriptionChangeProposal{}, ErrProposalExists
	}
	if sub.view.PendingProposalID != "" {
		placeholder, ok := a.proposals[sub.view.PendingProposalID]
		if !ok {
			return SubscriptionChangeProposal{}, ErrProposalPending
		}
		return *placeholder, ErrProposalPending
	}
	if a.cfg.MaxProposalsPerSubscription > 0 && sub.count >= a.cfg.MaxProposalsPerSubscription {
		return SubscriptionChangeProposal{}, ErrProposalLimit
	}
	if a.cfg.MaxTotalProposals > 0 && a.totalProps >= a.cfg.MaxTotalProposals {
		return SubscriptionChangeProposal{}, ErrProposalLimit
	}

	proposal := &SubscriptionChangeProposal{
		ProposalID:     proposalID,
		SubscriptionID: subscriptionID,
		Sequence:       sub.nextSeq,
		Proposer:       spec.Proposer,
		FromPlan:       sub.view.Plan,
		TargetPlan:     targetPlan,
		State:          ProposalStatePending,
		EffectiveAt:    spec.EffectiveAt,
		StateChangedAt: a.now,
	}
	a.proposals[proposalID] = proposal
	a.totalProps++
	sub.nextSeq++
	sub.count++
	sub.view.PendingProposalID = proposal.ProposalID
	sub.view.PendingSequence = proposal.Sequence
	return *proposal, nil
}

// CustomerConfirm records the customer side confirmation.
func (a *CoordSubscriptionChangeArbiter) CustomerConfirm(proposalID string) (SubscriptionChangeProposal, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	proposal, ok := a.proposals[strings.TrimSpace(proposalID)]
	if !ok {
		return SubscriptionChangeProposal{}, ErrProposalNotFound
	}
	if proposal.State != ProposalStatePending {
		return SubscriptionChangeProposal{}, ErrStateConflict
	}
	if !proposal.Approvals.Customer {
		proposal.Approvals.Customer = true
		proposal.Approvals.CustomerAt = a.now
	}
	return *proposal, nil
}

// BillingConfirm records the billing side confirmation.
func (a *CoordSubscriptionChangeArbiter) BillingConfirm(proposalID string) (SubscriptionChangeProposal, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	proposal, ok := a.proposals[strings.TrimSpace(proposalID)]
	if !ok {
		return SubscriptionChangeProposal{}, ErrProposalNotFound
	}
	if proposal.State != ProposalStatePending {
		return SubscriptionChangeProposal{}, ErrStateConflict
	}
	if !proposal.Approvals.Billing {
		proposal.Approvals.Billing = true
		proposal.Approvals.BillingAt = a.now
	}
	return *proposal, nil
}

// Schedule places a fully approved proposal on the effective boundary.
func (a *CoordSubscriptionChangeArbiter) Schedule(proposalID string, effectiveAt time.Time) (SubscriptionChangeProposal, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	proposal, ok := a.proposals[strings.TrimSpace(proposalID)]
	if !ok {
		return SubscriptionChangeProposal{}, ErrProposalNotFound
	}
	if proposal.State != ProposalStatePending {
		return SubscriptionChangeProposal{}, ErrStateConflict
	}
	if !proposal.Approvals.Customer || !proposal.Approvals.Billing {
		return SubscriptionChangeProposal{}, ErrApprovalMissing
	}
	if !effectiveAt.After(a.now) {
		return SubscriptionChangeProposal{}, ErrInvalidEffective
	}

	proposal.State = ProposalStateScheduled
	proposal.EffectiveAt = effectiveAt
	proposal.StateChangedAt = a.now
	sub := a.subscriptions[proposal.SubscriptionID]
	sub.view.State = SubscriptionStateScheduled
	sub.view.PendingProposalID = proposal.ProposalID
	sub.view.PendingSequence = proposal.Sequence
	return *proposal, nil
}

// Withdraw cancels a proposal that has not taken effect.
func (a *CoordSubscriptionChangeArbiter) Withdraw(proposalID, reason string) (SubscriptionChangeProposal, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	proposal, ok := a.proposals[strings.TrimSpace(proposalID)]
	if !ok {
		return SubscriptionChangeProposal{}, ErrProposalNotFound
	}
	if proposal.State != ProposalStatePending && proposal.State != ProposalStateScheduled {
		return SubscriptionChangeProposal{}, ErrStateConflict
	}

	proposal.State = ProposalStateWithdrawn
	proposal.WithdrawReason = reason
	proposal.StateChangedAt = a.now
	sub := a.subscriptions[proposal.SubscriptionID]
	sub.view.State = SubscriptionStateCurrent
	sub.view.PendingProposalID = ""
	sub.view.PendingSequence = 0
	return *proposal, nil
}

// ApplyDue applies every scheduled proposal whose boundary has been reached.
// The approval set and the plan switch commit inside the same critical section.
func (a *CoordSubscriptionChangeArbiter) ApplyDue(now time.Time) ([]AppliedChange, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if now.After(a.now) {
		a.now = now
	}
	var due []*SubscriptionChangeProposal
	for _, proposal := range a.proposals {
		if proposal.State != ProposalStateScheduled || proposal.EffectiveAt.After(now) {
			continue
		}
		if !proposal.Approvals.Customer || !proposal.Approvals.Billing {
			continue
		}
		sub, ok := a.subscriptions[proposal.SubscriptionID]
		if !ok || sub.view.PendingProposalID != proposal.ProposalID || sub.view.PendingSequence != proposal.Sequence {
			continue
		}
		due = append(due, proposal)
	}
	sort.Slice(due, func(i, j int) bool {
		if due[i].SubscriptionID != due[j].SubscriptionID {
			return due[i].SubscriptionID < due[j].SubscriptionID
		}
		return due[i].Sequence < due[j].Sequence
	})

	var changes []AppliedChange
	for _, proposal := range due {
		sub := a.subscriptions[proposal.SubscriptionID]
		fromPlan := sub.view.Plan
		sub.view.Plan = proposal.TargetPlan
		sub.view.State = SubscriptionStateCurrent
		sub.view.PendingProposalID = ""
		sub.view.PendingSequence = 0
		proposal.State = ProposalStateApplied
		proposal.AppliedAt = now
		proposal.StateChangedAt = now
		changes = append(changes, AppliedChange{
			SubscriptionID: proposal.SubscriptionID,
			ProposalID:     proposal.ProposalID,
			Sequence:       proposal.Sequence,
			FromPlan:       fromPlan,
			ToPlan:         proposal.TargetPlan,
			AppliedAt:      now,
		})
	}
	return changes, nil
}

// ProposalState returns one proposal by identifier.
func (a *CoordSubscriptionChangeArbiter) ProposalState(proposalID string) (SubscriptionChangeProposal, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	proposal, ok := a.proposals[strings.TrimSpace(proposalID)]
	if !ok {
		return SubscriptionChangeProposal{}, false
	}
	return *proposal, true
}

// Proposals returns every proposal of a subscription in sequence order.
func (a *CoordSubscriptionChangeArbiter) Proposals(subscriptionID string) []SubscriptionChangeProposal {
	a.mu.Lock()
	defer a.mu.Unlock()

	var out []SubscriptionChangeProposal
	for _, proposal := range a.proposals {
		if proposal.SubscriptionID == subscriptionID {
			out = append(out, *proposal)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Sequence < out[j].Sequence })
	return out
}

// SubscriptionPlan returns the current plan view of a subscription.
func (a *CoordSubscriptionChangeArbiter) SubscriptionPlan(subscriptionID string) (Subscription, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	sub, ok := a.subscriptions[subscriptionID]
	if !ok {
		return Subscription{}, false
	}
	return sub.view, true
}

// Approvals returns the confirmation set of one proposal.
func (a *CoordSubscriptionChangeArbiter) Approvals(proposalID string) (ChangeApprovalSet, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	proposal, ok := a.proposals[strings.TrimSpace(proposalID)]
	if !ok {
		return ChangeApprovalSet{}, false
	}
	return proposal.Approvals, true
}

// snapshotPayload is the durable form of the whole arbiter.
type snapshotPayload struct {
	Now           time.Time                    `json:"now"`
	Subscriptions []snapshotSubscription       `json:"subscriptions"`
	Proposals     []SubscriptionChangeProposal `json:"proposals"`
}

type snapshotSubscription struct {
	Subscription Subscription `json:"subscription"`
	NextSeq      int          `json:"next_seq"`
}

// Snapshot serialises subscriptions, proposals and boundary state.
// The payload is built under the lock, so it never exposes a half-updated table.
func (a *CoordSubscriptionChangeArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	payload := snapshotPayload{Now: a.now}
	for _, sub := range a.subscriptions {
		payload.Subscriptions = append(payload.Subscriptions, snapshotSubscription{
			Subscription: sub.view,
			NextSeq:      sub.nextSeq,
		})
	}
	sort.Slice(payload.Subscriptions, func(i, j int) bool {
		return payload.Subscriptions[i].Subscription.SubscriptionID < payload.Subscriptions[j].Subscription.SubscriptionID
	})
	for _, proposal := range a.proposals {
		payload.Proposals = append(payload.Proposals, *proposal)
	}
	sort.Slice(payload.Proposals, func(i, j int) bool {
		if payload.Proposals[i].SubscriptionID != payload.Proposals[j].SubscriptionID {
			return payload.Proposals[i].SubscriptionID < payload.Proposals[j].SubscriptionID
		}
		return payload.Proposals[i].Sequence < payload.Proposals[j].Sequence
	})
	return json.Marshal(payload)
}

// Restore replaces the arbiter content with a snapshot payload.
// The swap is all-or-nothing: a malformed payload leaves the current content intact.
func (a *CoordSubscriptionChangeArbiter) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}

	subscriptions := make(map[string]*subscriptionState, len(payload.Subscriptions))
	for _, entry := range payload.Subscriptions {
		id := entry.Subscription.SubscriptionID
		if strings.TrimSpace(id) == "" || entry.NextSeq < 1 {
			return ErrBadSnapshot
		}
		if _, dup := subscriptions[id]; dup {
			return ErrBadSnapshot
		}
		subscriptions[id] = &subscriptionState{view: entry.Subscription, nextSeq: entry.NextSeq}
	}

	proposals := make(map[string]*SubscriptionChangeProposal, len(payload.Proposals))
	for _, stored := range payload.Proposals {
		proposal := stored
		if strings.TrimSpace(proposal.ProposalID) == "" || proposal.Sequence < 1 {
			return ErrBadSnapshot
		}
		sub, ok := subscriptions[proposal.SubscriptionID]
		if !ok {
			return ErrBadSnapshot
		}
		if _, dup := proposals[proposal.ProposalID]; dup {
			return ErrBadSnapshot
		}
		proposals[proposal.ProposalID] = &proposal
		sub.count++
		if proposal.Sequence >= sub.nextSeq {
			sub.nextSeq = proposal.Sequence + 1
		}
	}

	a.subscriptions = subscriptions
	a.proposals = proposals
	a.totalProps = len(proposals)
	a.now = payload.Now
	return nil
}
