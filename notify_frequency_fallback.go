package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidRequest  = errors.New("invalid notify request")
	ErrUnknownCategory = errors.New("unknown notify category")
	ErrDecisionMissing = errors.New("notify decision not found")
	ErrStateConflict   = errors.New("notify decision state conflict")
	ErrDigestFull      = errors.New("digest capacity reached")
	ErrPreemptLimit    = errors.New("preemption ratio limit reached")
	ErrNoVictim        = errors.New("no normal notification to preempt")
	ErrBadSnapshot     = errors.New("malformed notify snapshot")
)

// Decide actions.
const (
	ActionSend     = "send"
	ActionFallback = "fallback"
	ActionDigest   = "digest"
	ActionDefer    = "defer"
	ActionAbandon  = "abandon"
)

// Decision statuses.
const (
	StatusDecided   = "decided"
	StatusDelivered = "delivered"
	StatusAbandoned = "abandoned"
)

// Priorities.
const (
	PriorityNormal = "normal"
	PriorityHigh   = "high"
)

// NotifyConfig carries per-category limits, fallback chains and preemption budgets.
type NotifyConfig struct {
	WindowSeconds   int
	CategoryLimits  map[string]int
	FallbackChains  map[string][]string
	DigestEnabled   bool
	DigestCapacity  int
	MaxDeferWindows int
	ChannelBudget   map[string]int
	PreemptRatio    float64
}

// NotifyRequest is one notification evaluated against the frequency limit.
type NotifyRequest struct {
	NotifyID    string
	RecipientID string
	Category    string
	Channel     string
	Priority    string
}

// FallbackDecision is the single disposition of one notification in one window.
type FallbackDecision struct {
	NotifyID    string
	RecipientID string
	Category    string
	Channel     string
	Window      int
	Action      string
	Status      string
	Reason      string
	Priority    string
	DecidedAt   time.Time
}

// DigestEntry collects notifications merged into one low-cost digest.
type DigestEntry struct {
	RecipientID string
	Window      int
	Items       []string
}

// DeferEntry is one notification postponed to a later window.
type DeferEntry struct {
	NotifyID    string
	RecipientID string
	Category    string
	Channel     string
	Window      int
	Reason      string
	DeferredAt  time.Time
}

// NotifyFrequencyFallback routes over-limit notifications to fallback channels,
// digests or the deferred queue instead of dropping them.
type NotifyFrequencyFallback struct {
	cfg NotifyConfig
	now time.Time
}

// NewNotifyFrequencyFallback builds an empty router with the given budgets.
func NewNotifyFrequencyFallback(cfg NotifyConfig) *NotifyFrequencyFallback {
	return &NotifyFrequencyFallback{cfg: cfg}
}

// Config returns the budgets the router was built with.
func (n *NotifyFrequencyFallback) Config() NotifyConfig {
	return n.cfg
}

// SetNow moves the router clock that selects the frequency window.
func (n *NotifyFrequencyFallback) SetNow(now time.Time) {
}

// Evaluate admits one notification or routes it through the fallback path.
func (n *NotifyFrequencyFallback) Evaluate(req NotifyRequest) (FallbackDecision, error) {
	return FallbackDecision{}, errNotImplemented
}

// ChooseFallback returns the single fallback decision of one notification.
func (n *NotifyFrequencyFallback) ChooseFallback(req NotifyRequest) (FallbackDecision, error) {
	return FallbackDecision{}, errNotImplemented
}

// MergeIntoDigest folds a digest-bound notification into its recipient digest.
func (n *NotifyFrequencyFallback) MergeIntoDigest(notifyID string) (DigestEntry, error) {
	return DigestEntry{}, errNotImplemented
}

// Defer moves a defer-bound notification into the deferred queue.
func (n *NotifyFrequencyFallback) Defer(notifyID string) (DeferEntry, error) {
	return DeferEntry{}, errNotImplemented
}

// Preempt lets a high priority notification consume normal channel budget.
func (n *NotifyFrequencyFallback) Preempt(notifyID string) ([]DeferEntry, error) {
	return nil, errNotImplemented
}

// ReevaluateDeferred retries deferred notifications in a later window.
func (n *NotifyFrequencyFallback) ReevaluateDeferred(window int) ([]FallbackDecision, error) {
	return nil, errNotImplemented
}

// GetDecision returns the recorded decision of one notification.
func (n *NotifyFrequencyFallback) GetDecision(notifyID string) (FallbackDecision, bool) {
	return FallbackDecision{}, false
}

// Usage counts direct sends of one recipient category in one window.
func (n *NotifyFrequencyFallback) Usage(recipientID, category string, window int) int {
	return 0
}

// Digest returns the digest entry of one recipient in one window.
func (n *NotifyFrequencyFallback) Digest(recipientID string, window int) DigestEntry {
	return DigestEntry{}
}

// Deferred returns the deferred notifications queued for one window.
func (n *NotifyFrequencyFallback) Deferred(window int) []DeferEntry {
	return nil
}

// Deliver records a successful delivery for a send or fallback decision.
func (n *NotifyFrequencyFallback) Deliver(notifyID string) (FallbackDecision, error) {
	return FallbackDecision{}, errNotImplemented
}

// ReportDelivery records a failed delivery of a fallback decision.
func (n *NotifyFrequencyFallback) ReportDelivery(notifyID, reason string) (FallbackDecision, error) {
	return FallbackDecision{}, errNotImplemented
}

// Abandon closes a deferred or digest decision with an explicit reason.
func (n *NotifyFrequencyFallback) Abandon(notifyID, reason string) (FallbackDecision, error) {
	return FallbackDecision{}, errNotImplemented
}

// Snapshot serialises decisions, usage, digests and the deferred queue.
func (n *NotifyFrequencyFallback) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the router content with a snapshot payload.
func (n *NotifyFrequencyFallback) Restore(data []byte) error {
	return errNotImplemented
}
