package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidSubscription  = errors.New("invalid subscription")
	ErrSubscriptionExists   = errors.New("subscription already exists")
	ErrTenantLimit          = errors.New("tenant subscription limit reached")
	ErrTooManyConditions    = errors.New("too many filter conditions")
	ErrSubscriptionNotFound = errors.New("subscription not found")
	ErrArchived             = errors.New("subscription is archived")
	ErrStateConflict        = errors.New("subscription state conflict")
	ErrRevisionStale        = errors.New("subscription revision is stale")
	ErrChallengeInvalid     = errors.New("verification challenge is invalid")
	ErrVerificationFailed   = errors.New("endpoint verification failed")
	ErrNotDeliverable       = errors.New("subscription is not deliverable")
	ErrBadSnapshot          = errors.New("malformed subscription snapshot")
)

// Subscription lifecycle states.
const (
	SubStatePendingVerification = "pending_verification"
	SubStateVerifying           = "verifying"
	SubStateActive              = "active"
	SubStatePaused              = "paused"
	SubStateArchived            = "archived"
)

// Revision lifecycle states.
const (
	RevisionStateCandidate  = "candidate"
	RevisionStateVerified   = "verified"
	RevisionStateActive     = "active"
	RevisionStateSuperseded = "superseded"
)

// SubscriptionConfig carries the governance limits.
type SubscriptionConfig struct {
	MaxSubscriptionsPerTenant int
	MaxConditions             int
	StagingCapacity           int
	ChallengeTTL              time.Duration
}

// SubscriptionSpec is the request to create one subscription.
type SubscriptionSpec struct {
	ID       string
	TenantID string
	Endpoint string
}

// Subscription is the visible subscription record.
type Subscription struct {
	ID             string
	TenantID       string
	Endpoint       string
	State          string
	Revision       int
	ActiveRevision int
	Conditions     []string
	CreatedAt      time.Time
	PausedAt       time.Time
	ArchivedAt     time.Time
}

// RevisionRecord is one filter revision and its verification state.
type RevisionRecord struct {
	Revision    int
	Conditions  []string
	State       string
	ChallengeID string
}

// VerificationChallenge is a one-time endpoint challenge bound to a revision.
type VerificationChallenge struct {
	ID             string
	SubscriptionID string
	Revision       int
	ExpiresAt      time.Time
	Used           bool
}

// Event is one inbound event with its original sequence number.
type Event struct {
	ID  string
	Seq int64
}

// DeliveryDecision reports whether an event was delivered or staged.
type DeliveryDecision struct {
	Delivered bool
	Staged    bool
	Revision  int
	Reason    string
}

// ResumeResult returns the subscription and the staged events replayed on resume.
type ResumeResult struct {
	Subscription Subscription
	Replayed     []Event
}

// EventSubscriptionVerifier governs subscription revisions, challenges and delivery gates.
type EventSubscriptionVerifier struct {
	cfg SubscriptionConfig
}

// NewEventSubscriptionVerifier builds an empty verifier with the given limits.
func NewEventSubscriptionVerifier(cfg SubscriptionConfig) *EventSubscriptionVerifier {
	return &EventSubscriptionVerifier{cfg: cfg}
}

// Config returns the limits the verifier was built with.
func (v *EventSubscriptionVerifier) Config() SubscriptionConfig {
	return v.cfg
}

// SetNow moves the verifier clock used for challenge expiry.
func (v *EventSubscriptionVerifier) SetNow(now time.Time) {
}

// CreateSubscription creates a new subscription in pending verification state.
func (v *EventSubscriptionVerifier) CreateSubscription(spec SubscriptionSpec) (Subscription, error) {
	return Subscription{}, errNotImplemented
}

// InitiateVerification creates or returns the one-time challenge for the current revision.
func (v *EventSubscriptionVerifier) InitiateVerification(subID string) (VerificationChallenge, error) {
	return VerificationChallenge{}, errNotImplemented
}

// SubmitVerification applies a challenge result to the revision it was bound to.
func (v *EventSubscriptionVerifier) SubmitVerification(subID string, revision int, challengeID string, passed bool) (Subscription, error) {
	return Subscription{}, errNotImplemented
}

// UpdateFilter creates a new revision and invalidates the previous challenge.
func (v *EventSubscriptionVerifier) UpdateFilter(subID string, revision int, conditions []string) (Subscription, error) {
	return Subscription{}, errNotImplemented
}

// Pause closes the delivery gate and starts staging events.
func (v *EventSubscriptionVerifier) Pause(subID string, revision int) (Subscription, error) {
	return Subscription{}, errNotImplemented
}

// Resume reopens the delivery gate and replays staged events in order.
func (v *EventSubscriptionVerifier) Resume(subID string, revision int) (ResumeResult, error) {
	return ResumeResult{}, errNotImplemented
}

// Archive moves a subscription into the terminal archived state.
func (v *EventSubscriptionVerifier) Archive(subID string) (Subscription, error) {
	return Subscription{}, errNotImplemented
}

// Deliver applies the delivery gate to one event.
func (v *EventSubscriptionVerifier) Deliver(subID string, event Event) (DeliveryDecision, error) {
	return DeliveryDecision{}, errNotImplemented
}

// Deliverable reports the current delivery gate state and revision watermark.
func (v *EventSubscriptionVerifier) Deliverable(subID string) (DeliveryDecision, error) {
	return DeliveryDecision{}, errNotImplemented
}

// StagedEvents returns the paused-period events in arrival order.
func (v *EventSubscriptionVerifier) StagedEvents(subID string) []Event {
	return nil
}

// SkipCount returns how many staged events were dropped because the staging area was full.
func (v *EventSubscriptionVerifier) SkipCount(subID string) int {
	return 0
}

// SubscriptionState returns a copy of the subscription record.
func (v *EventSubscriptionVerifier) SubscriptionState(subID string) (Subscription, bool) {
	return Subscription{}, false
}

// Revisions returns the revision records in ascending revision order.
func (v *EventSubscriptionVerifier) Revisions(subID string) []RevisionRecord {
	return nil
}

// Snapshot serialises the verifier for recovery.
func (v *EventSubscriptionVerifier) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the verifier content with a snapshot payload.
func (v *EventSubscriptionVerifier) Restore(data []byte) error {
	return errNotImplemented
}
