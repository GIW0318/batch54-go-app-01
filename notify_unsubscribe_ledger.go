package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidUser     = errors.New("invalid user")
	ErrInvalidScope    = errors.New("invalid unsubscribe scope")
	ErrScopeConflict   = errors.New("unsubscribe scopes cannot be merged")
	ErrRequestNotFound = errors.New("unsubscribe request not found")
	ErrRequestLimit    = errors.New("open unsubscribe request limit reached")
	ErrNotEffective    = errors.New("unsubscribe request is not effective")
	ErrRequestClosed   = errors.New("unsubscribe request is closed")
	ErrInvalidChannel  = errors.New("invalid notification channel")
	ErrStateConflict   = errors.New("state conflict")
	ErrBadSnapshot     = errors.New("malformed unsubscribe snapshot")
)

// Unsubscribe scope levels.
const (
	ScopeLevelGlobal   = "global"
	ScopeLevelCategory = "category"
	ScopeLevelChannel  = "channel"
)

// Unsubscribe request states.
const (
	RequestStateSubmitted = "submitted"
	RequestStateEffective = "effective"
	RequestStateRevoked   = "revoked"
	RequestStateMerged    = "merged"
)

// NotifyConfig carries the hard limits of one preference ledger.
type NotifyConfig struct {
	MaxOpenRequestsPerUser int
}

// Scope is the range covered by one unsubscribe request.
type Scope struct {
	Level    string
	Category string
	Channel  string
}

// PrefCell is one category/channel subscription cell.
type PrefCell struct {
	Category   string
	Channel    string
	Subscribed bool
}

// UnsubscribeRequest records one level of unsubscribe and its propagation state.
type UnsubscribeRequest struct {
	ID                string
	UserID            string
	Scope             Scope
	State             string
	CreatedAt         time.Time
	EffectiveAt       time.Time
	PrefSnapshot      []PrefCell
	DeliveredChannels []string
	PendingChannels   []string
}

// EffectiveScope is the widest currently effective unsubscribe range of one user.
type EffectiveScope struct {
	UserID         string
	Global         bool
	Categories     []string
	Channels       []string
	OpenRequestIDs []string
}

// PendingPropagation is one channel that still has to be told about an unsubscribe.
type PendingPropagation struct {
	RequestID string
	UserID    string
	Channel   string
	Reason    string
}

// ResubscribeResult reports what one resubscribe restored.
type ResubscribeResult struct {
	Request   UnsubscribeRequest
	Restored  []PrefCell
	Effective EffectiveScope
}

// NotifyUnsubscribeLedger owns preference cells, unsubscribe requests and propagation state.
type NotifyUnsubscribeLedger struct {
	mu  sync.Mutex
	cfg NotifyConfig
	now time.Time
}

// NewNotifyUnsubscribeLedger builds an empty ledger with the given limits.
func NewNotifyUnsubscribeLedger(cfg NotifyConfig) *NotifyUnsubscribeLedger {
	return &NotifyUnsubscribeLedger{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (l *NotifyUnsubscribeLedger) Config() NotifyConfig {
	return l.cfg
}

// SetNow sets the ledger clock.
func (l *NotifyUnsubscribeLedger) SetNow(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now = now
}

// SetPreference seeds or changes one preference cell.
func (l *NotifyUnsubscribeLedger) SetPreference(userID, category, channel string, subscribed bool) error {
	return errNotImplemented
}

// Preferences returns the preference cells of one user sorted by category and channel.
func (l *NotifyUnsubscribeLedger) Preferences(userID string) []PrefCell {
	return nil
}

// SubmitUnsubscribe opens or reuses one unsubscribe request.
func (l *NotifyUnsubscribeLedger) SubmitUnsubscribe(userID string, scope Scope) (UnsubscribeRequest, error) {
	return UnsubscribeRequest{}, errNotImplemented
}

// MergeScope returns the wider of two scopes.
func (l *NotifyUnsubscribeLedger) MergeScope(existing, incoming Scope) (Scope, error) {
	return Scope{}, errNotImplemented
}

// ApplyToPreference writes one request into the preference matrix and records the previous values.
func (l *NotifyUnsubscribeLedger) ApplyToPreference(requestID string) ([]PrefCell, error) {
	return nil, errNotImplemented
}

// Propagate marks one channel as successfully told about an effective request.
func (l *NotifyUnsubscribeLedger) Propagate(requestID, channel string) (UnsubscribeRequest, error) {
	return UnsubscribeRequest{}, errNotImplemented
}

// MarkPending records that one channel still needs the unsubscribe.
func (l *NotifyUnsubscribeLedger) MarkPending(requestID, channel, reason string) (UnsubscribeRequest, error) {
	return UnsubscribeRequest{}, errNotImplemented
}

// Resubscribe revokes one effective request and restores only the cells it covered.
func (l *NotifyUnsubscribeLedger) Resubscribe(userID, requestID string) (ResubscribeResult, error) {
	return ResubscribeResult{}, errNotImplemented
}

// GetEffectiveScope returns the widest effective unsubscribe range of one user.
func (l *NotifyUnsubscribeLedger) GetEffectiveScope(userID string) (EffectiveScope, error) {
	return EffectiveScope{}, errNotImplemented
}

// PendingPropagations returns the channels still waiting for an unsubscribe propagation.
func (l *NotifyUnsubscribeLedger) PendingPropagations(userID string) []PendingPropagation {
	return nil
}

// Requests returns every unsubscribe request of one user sorted by identifier.
func (l *NotifyUnsubscribeLedger) Requests(userID string) []UnsubscribeRequest {
	return nil
}

// Snapshot serialises preference cells, requests and pending propagations for recovery.
func (l *NotifyUnsubscribeLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces ledger content with a snapshot payload.
func (l *NotifyUnsubscribeLedger) Restore(data []byte) error {
	return errNotImplemented
}
