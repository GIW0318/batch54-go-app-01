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

type preferenceKey struct {
	userID   string
	category string
	channel  string
}

type requestPendingKey struct {
	requestID string
	channel   string
}

// NotifyUnsubscribeLedger owns preference cells, unsubscribe requests and propagation state.
type NotifyUnsubscribeLedger struct {
	mu sync.Mutex

	cfg NotifyConfig
	now time.Time

	preferences map[preferenceKey]bool
	// originals keeps the value before the first active unsubscribe covered a cell.
	// It is deliberately separate from preferences: applying a wider request after
	// an overlapping request must not snapshot an already-unsubscribed false value.
	originals map[preferenceKey]bool
	requests  map[string]*UnsubscribeRequest
	pending   map[requestPendingKey]string
	nextID    int64
}

// NewNotifyUnsubscribeLedger builds an empty ledger with the given limits.
func NewNotifyUnsubscribeLedger(cfg NotifyConfig) *NotifyUnsubscribeLedger {
	return &NotifyUnsubscribeLedger{
		cfg:         cfg,
		preferences: make(map[preferenceKey]bool),
		originals:   make(map[preferenceKey]bool),
		requests:    make(map[string]*UnsubscribeRequest),
		pending:     make(map[requestPendingKey]string),
	}
}

// Config returns the limits the ledger was built with.
func (l *NotifyUnsubscribeLedger) Config() NotifyConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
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
	if blank(userID) {
		return ErrInvalidUser
	}
	if blank(category) || blank(channel) {
		return ErrInvalidScope
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.preferences == nil {
		l.preferences = make(map[preferenceKey]bool)
	}
	if l.originals == nil {
		l.originals = make(map[preferenceKey]bool)
	}
	key := preferenceKey{userID: userID, category: category, channel: channel}
	// An explicit write is the value a later cover should restore. If another
	// request is currently effective for this cell, the unsubscribe still wins
	// in the visible matrix until that request is resubscribed.
	l.originals[key] = subscribed
	if l.coveredByOtherEffectiveLocked(userID, category, channel, "") {
		l.preferences[key] = false
	} else {
		l.preferences[key] = subscribed
	}
	return nil
}

// Preferences returns the preference cells of one user sorted by category and channel.
func (l *NotifyUnsubscribeLedger) Preferences(userID string) []PrefCell {
	if blank(userID) {
		return nil
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	cells := make([]PrefCell, 0)
	for key, subscribed := range l.preferences {
		if key.userID == userID {
			cells = append(cells, PrefCell{
				Category:   key.category,
				Channel:    key.channel,
				Subscribed: subscribed,
			})
		}
	}
	sortPrefCells(cells)
	return cells
}

// SubmitUnsubscribe opens or reuses one unsubscribe request.
func (l *NotifyUnsubscribeLedger) SubmitUnsubscribe(userID string, scope Scope) (UnsubscribeRequest, error) {
	if blank(userID) {
		return UnsubscribeRequest{}, ErrInvalidUser
	}
	if err := validateScope(scope); err != nil {
		return UnsubscribeRequest{}, err
	}
	scope = normalizedScope(scope)

	l.mu.Lock()
	defer l.mu.Unlock()

	// An exact active request is always reused, regardless of whether it has
	// already been applied.
	for _, request := range l.requests {
		if request.UserID == userID && request.State != RequestStateMerged && request.State != RequestStateRevoked &&
			sameScope(request.Scope, scope) {
			return cloneRequest(request), nil
		}
	}

	// A submitted global request already covers every narrower request that
	// arrives while it is being processed.
	if scope.Level != ScopeLevelGlobal {
		if global := l.findOpenRequestLocked(userID, Scope{Level: ScopeLevelGlobal}); global != nil &&
			global.State == RequestStateSubmitted {
			return cloneRequest(global), nil
		}
	}

	absorbed := make([]*UnsubscribeRequest, 0)
	if scope.Level == ScopeLevelGlobal {
		for _, request := range l.requests {
			if request.UserID == userID &&
				(request.State == RequestStateSubmitted || request.State == RequestStateEffective) &&
				(request.Scope.Level == ScopeLevelCategory || request.Scope.Level == ScopeLevelChannel) {
				absorbed = append(absorbed, request)
			}
		}
	}

	openCount := l.openRequestCountLocked(userID)
	resultingOpen := openCount + 1
	if scope.Level == ScopeLevelGlobal {
		resultingOpen -= len(absorbed)
	}
	if l.cfg.MaxOpenRequestsPerUser > 0 && resultingOpen > l.cfg.MaxOpenRequestsPerUser {
		return UnsubscribeRequest{}, ErrRequestLimit
	}

	request := &UnsubscribeRequest{
		ID:        l.newRequestIDLocked(),
		UserID:    userID,
		Scope:     scope,
		State:     RequestStateSubmitted,
		CreatedAt: l.currentTimeLocked(),
	}
	l.requests[request.ID] = request

	// Establishing a global request closes prior category/channel requests.
	// Pending channels are carried to the global request so a failed delivery
	// is not silently dropped while the ranges are merged.
	for _, old := range absorbed {
		old.State = RequestStateMerged
		for _, channel := range old.PendingChannels {
			l.addPendingLocked(request, channel, l.pending[requestPendingKey{requestID: old.ID, channel: channel}])
		}
		l.clearPendingLocked(old)
	}

	return cloneRequest(request), nil
}

// MergeScope returns the wider of two scopes.
func (l *NotifyUnsubscribeLedger) MergeScope(existing, incoming Scope) (Scope, error) {
	if err := validateScope(existing); err != nil {
		return Scope{}, err
	}
	if err := validateScope(incoming); err != nil {
		return Scope{}, err
	}

	existing = normalizedScope(existing)
	incoming = normalizedScope(incoming)
	existingRank := scopeRank(existing.Level)
	incomingRank := scopeRank(incoming.Level)
	switch {
	case existingRank > incomingRank:
		return existing, nil
	case incomingRank > existingRank:
		return incoming, nil
	}

	switch existing.Level {
	case ScopeLevelGlobal:
		return Scope{Level: ScopeLevelGlobal}, nil
	case ScopeLevelCategory:
		if existing.Category != incoming.Category {
			return Scope{}, ErrScopeConflict
		}
		return Scope{Level: ScopeLevelCategory, Category: existing.Category}, nil
	case ScopeLevelChannel:
		if existing.Channel != incoming.Channel {
			return Scope{}, ErrScopeConflict
		}
		return Scope{Level: ScopeLevelChannel, Channel: existing.Channel}, nil
	default:
		return Scope{}, ErrInvalidScope
	}
}

// ApplyToPreference writes one request into the preference matrix and records the previous values.
func (l *NotifyUnsubscribeLedger) ApplyToPreference(requestID string) ([]PrefCell, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	request := l.requests[requestID]
	if request == nil {
		return nil, ErrRequestNotFound
	}
	switch request.State {
	case RequestStateEffective:
		return cloneCells(request.PrefSnapshot), nil
	case RequestStateSubmitted:
		// Continue below.
	default:
		return nil, ErrRequestClosed
	}

	keys := l.coveredPreferenceKeysLocked(request.UserID, request.Scope)
	snapshot := make([]PrefCell, 0, len(keys))
	for _, key := range keys {
		original, ok := l.originals[key]
		if !ok {
			original = l.preferences[key]
			l.originals[key] = original
		}
		snapshot = append(snapshot, PrefCell{
			Category:   key.category,
			Channel:    key.channel,
			Subscribed: original,
		})
	}
	sortPrefCells(snapshot)

	request.PrefSnapshot = cloneCells(snapshot)
	request.State = RequestStateEffective
	request.EffectiveAt = l.currentTimeLocked()
	for _, key := range keys {
		l.preferences[key] = false
	}
	return cloneCells(snapshot), nil
}

// Propagate marks one channel as successfully told about an effective request.
func (l *NotifyUnsubscribeLedger) Propagate(requestID, channel string) (UnsubscribeRequest, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	request := l.requests[requestID]
	if request == nil {
		return UnsubscribeRequest{}, ErrRequestNotFound
	}
	if request.State != RequestStateEffective {
		return UnsubscribeRequest{}, ErrNotEffective
	}
	if blank(channel) {
		return UnsubscribeRequest{}, ErrInvalidChannel
	}

	request.DeliveredChannels = appendUniqueSorted(request.DeliveredChannels, channel)
	request.PendingChannels = removeString(request.PendingChannels, channel)
	delete(l.pending, requestPendingKey{requestID: requestID, channel: channel})
	return cloneRequest(request), nil
}

// MarkPending records that one channel still needs the unsubscribe.
func (l *NotifyUnsubscribeLedger) MarkPending(requestID, channel, reason string) (UnsubscribeRequest, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	request := l.requests[requestID]
	if request == nil {
		return UnsubscribeRequest{}, ErrRequestNotFound
	}
	if request.State != RequestStateEffective {
		return UnsubscribeRequest{}, ErrNotEffective
	}
	if blank(channel) {
		return UnsubscribeRequest{}, ErrInvalidChannel
	}

	request.DeliveredChannels = removeString(request.DeliveredChannels, channel)
	l.addPendingLocked(request, channel, reason)
	return cloneRequest(request), nil
}

// Resubscribe revokes one effective request and restores only the cells it covered.
func (l *NotifyUnsubscribeLedger) Resubscribe(userID, requestID string) (ResubscribeResult, error) {
	if blank(userID) {
		return ResubscribeResult{}, ErrInvalidUser
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	request := l.requests[requestID]
	if request == nil || request.UserID != userID {
		return ResubscribeResult{}, ErrRequestNotFound
	}
	switch request.State {
	case RequestStateRevoked, RequestStateMerged:
		return ResubscribeResult{}, ErrRequestClosed
	case RequestStateSubmitted:
		return ResubscribeResult{}, ErrNotEffective
	case RequestStateEffective:
		// Continue below.
	default:
		return ResubscribeResult{}, ErrRequestClosed
	}

	request.State = RequestStateRevoked
	request.PendingChannels = nil
	l.clearPendingLocked(request)

	restored := make([]PrefCell, 0, len(request.PrefSnapshot))
	for _, cell := range request.PrefSnapshot {
		key := preferenceKey{userID: request.UserID, category: cell.Category, channel: cell.Channel}
		if l.coveredByOtherEffectiveLocked(request.UserID, cell.Category, cell.Channel, request.ID) {
			// Another effective unsubscribe still owns this cell. Keep it off
			// and leave its original value for the eventual last resubscribe.
			l.preferences[key] = false
			continue
		}
		l.preferences[key] = cell.Subscribed
		l.originals[key] = cell.Subscribed
		restored = append(restored, cell)
	}
	sortPrefCells(restored)

	effective, err := l.effectiveScopeLocked(userID)
	if err != nil {
		return ResubscribeResult{}, err
	}
	return ResubscribeResult{
		Request:   cloneRequest(request),
		Restored:  restored,
		Effective: effective,
	}, nil
}

// GetEffectiveScope returns the widest effective unsubscribe range of one user.
func (l *NotifyUnsubscribeLedger) GetEffectiveScope(userID string) (EffectiveScope, error) {
	if blank(userID) {
		return EffectiveScope{}, ErrInvalidUser
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.effectiveScopeLocked(userID)
}

// PendingPropagations returns the channels still waiting for an unsubscribe propagation.
func (l *NotifyUnsubscribeLedger) PendingPropagations(userID string) []PendingPropagation {
	if blank(userID) {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	result := make([]PendingPropagation, 0)
	for _, request := range l.requests {
		if request.UserID != userID || request.State != RequestStateEffective {
			continue
		}
		for _, channel := range request.PendingChannels {
			result = append(result, PendingPropagation{
				RequestID: request.ID,
				UserID:    request.UserID,
				Channel:   channel,
				Reason:    l.pending[requestPendingKey{requestID: request.ID, channel: channel}],
			})
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].RequestID != result[j].RequestID {
			return result[i].RequestID < result[j].RequestID
		}
		return result[i].Channel < result[j].Channel
	})
	return result
}

// Requests returns every unsubscribe request of one user sorted by identifier.
func (l *NotifyUnsubscribeLedger) Requests(userID string) []UnsubscribeRequest {
	l.mu.Lock()
	defer l.mu.Unlock()

	requests := make([]UnsubscribeRequest, 0)
	for _, request := range l.requests {
		if request.UserID == userID {
			requests = append(requests, cloneRequest(request))
		}
	}
	sort.Slice(requests, func(i, j int) bool { return requests[i].ID < requests[j].ID })
	return requests
}

type snapshotPreference struct {
	UserID     string `json:"user_id"`
	Category   string `json:"category"`
	Channel    string `json:"channel"`
	Subscribed bool   `json:"subscribed"`
}

type snapshotPending struct {
	RequestID string `json:"request_id"`
	Channel   string `json:"channel"`
	Reason    string `json:"reason"`
}

type ledgerSnapshot struct {
	Version     int                  `json:"version"`
	Now         time.Time            `json:"now"`
	NextID      int64                `json:"next_id"`
	Preferences []snapshotPreference `json:"preferences"`
	Originals   []snapshotPreference `json:"originals"`
	Requests    []UnsubscribeRequest `json:"requests"`
	Pending     []snapshotPending    `json:"pending"`
}

// Snapshot serialises preference cells, requests and pending propagations for recovery.
func (l *NotifyUnsubscribeLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	snapshot := ledgerSnapshot{
		Version:     1,
		Now:         l.now,
		NextID:      l.nextID,
		Preferences: l.snapshotPreferencesLocked(l.preferences),
		Originals:   l.snapshotPreferencesLocked(l.originals),
		Requests:    make([]UnsubscribeRequest, 0, len(l.requests)),
		Pending:     make([]snapshotPending, 0, len(l.pending)),
	}
	for _, request := range l.requests {
		snapshot.Requests = append(snapshot.Requests, cloneRequest(request))
	}
	sort.Slice(snapshot.Requests, func(i, j int) bool { return snapshot.Requests[i].ID < snapshot.Requests[j].ID })
	for key, reason := range l.pending {
		snapshot.Pending = append(snapshot.Pending, snapshotPending{
			RequestID: key.requestID,
			Channel:   key.channel,
			Reason:    reason,
		})
	}
	sort.Slice(snapshot.Pending, func(i, j int) bool {
		if snapshot.Pending[i].RequestID != snapshot.Pending[j].RequestID {
			return snapshot.Pending[i].RequestID < snapshot.Pending[j].RequestID
		}
		return snapshot.Pending[i].Channel < snapshot.Pending[j].Channel
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces ledger content with a snapshot payload.
func (l *NotifyUnsubscribeLedger) Restore(data []byte) error {
	var snapshot ledgerSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot.Version != 1 {
		return ErrBadSnapshot
	}

	preferences := make(map[preferenceKey]bool, len(snapshot.Preferences))
	for _, cell := range snapshot.Preferences {
		if blank(cell.UserID) || blank(cell.Category) || blank(cell.Channel) {
			return ErrBadSnapshot
		}
		key := preferenceKey{userID: cell.UserID, category: cell.Category, channel: cell.Channel}
		if _, exists := preferences[key]; exists {
			return ErrBadSnapshot
		}
		preferences[key] = cell.Subscribed
	}

	originals := make(map[preferenceKey]bool, len(snapshot.Originals))
	for _, cell := range snapshot.Originals {
		if blank(cell.UserID) || blank(cell.Category) || blank(cell.Channel) {
			return ErrBadSnapshot
		}
		key := preferenceKey{userID: cell.UserID, category: cell.Category, channel: cell.Channel}
		if _, exists := originals[key]; exists {
			return ErrBadSnapshot
		}
		if _, exists := preferences[key]; !exists {
			return ErrBadSnapshot
		}
		originals[key] = cell.Subscribed
	}

	requests := make(map[string]*UnsubscribeRequest, len(snapshot.Requests))
	openScopes := make(map[string]struct{})
	for _, stored := range snapshot.Requests {
		if blank(stored.ID) || blank(stored.UserID) || validateScope(stored.Scope) != nil {
			return ErrBadSnapshot
		}
		if _, exists := requests[stored.ID]; exists {
			return ErrBadSnapshot
		}
		if !validRequestState(stored.State) {
			return ErrBadSnapshot
		}
		if stored.State == RequestStateSubmitted || stored.State == RequestStateEffective {
			scopeKey := scopeIdentity(stored.UserID, stored.Scope)
			if _, exists := openScopes[scopeKey]; exists {
				return ErrBadSnapshot
			}
			openScopes[scopeKey] = struct{}{}
		}
		if !validChannels(stored.DeliveredChannels) || !validChannels(stored.PendingChannels) {
			return ErrBadSnapshot
		}
		if duplicateString(stored.DeliveredChannels) || duplicateString(stored.PendingChannels) {
			return ErrBadSnapshot
		}
		if overlapStrings(stored.DeliveredChannels, stored.PendingChannels) {
			return ErrBadSnapshot
		}
		if !validCells(stored.PrefSnapshot) {
			return ErrBadSnapshot
		}
		request := cloneRequest(&stored)
		request.Scope = normalizedScope(request.Scope)
		requests[request.ID] = &request
	}

	// An effective unsubscribe and its matrix cells are one state. A valid JSON
	// payload that claims a cell is still subscribed is still a bad snapshot.
	for _, request := range requests {
		if request.State != RequestStateEffective {
			continue
		}
		for _, cell := range request.PrefSnapshot {
			key := preferenceKey{userID: request.UserID, category: cell.Category, channel: cell.Channel}
			subscribed, exists := preferences[key]
			if !exists || subscribed {
				return ErrBadSnapshot
			}
		}
		for key, subscribed := range preferences {
			if subscribed && key.userID == request.UserID && scopeCoversCell(request.Scope, key.category, key.channel) {
				return ErrBadSnapshot
			}
		}
	}

	pending := make(map[requestPendingKey]string, len(snapshot.Pending))
	for _, item := range snapshot.Pending {
		request := requests[item.RequestID]
		if request == nil || (request.State != RequestStateSubmitted && request.State != RequestStateEffective) || blank(item.Channel) {
			return ErrBadSnapshot
		}
		key := requestPendingKey{requestID: item.RequestID, channel: item.Channel}
		if _, exists := pending[key]; exists {
			return ErrBadSnapshot
		}
		if !containsString(request.PendingChannels, item.Channel) {
			return ErrBadSnapshot
		}
		pending[key] = item.Reason
	}
	for _, request := range requests {
		for _, channel := range request.PendingChannels {
			if _, exists := pending[requestPendingKey{requestID: request.ID, channel: channel}]; !exists {
				pending[requestPendingKey{requestID: request.ID, channel: channel}] = ""
			}
		}
	}

	if snapshot.NextID < 0 {
		return ErrBadSnapshot
	}
	nextID := snapshot.NextID
	for requests[requestIDFromSequence(nextID)] != nil {
		nextID++
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.now = snapshot.Now
	l.nextID = nextID
	l.preferences = preferences
	l.originals = originals
	l.requests = requests
	l.pending = pending
	return nil
}

func blank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validateScope(scope Scope) error {
	switch scope.Level {
	case ScopeLevelGlobal:
		if scope.Category != "" || scope.Channel != "" {
			return ErrInvalidScope
		}
	case ScopeLevelCategory:
		if blank(scope.Category) || scope.Channel != "" {
			return ErrInvalidScope
		}
	case ScopeLevelChannel:
		if blank(scope.Channel) || scope.Category != "" {
			return ErrInvalidScope
		}
	default:
		return ErrInvalidScope
	}
	return nil
}

func normalizedScope(scope Scope) Scope {
	switch scope.Level {
	case ScopeLevelGlobal:
		return Scope{Level: ScopeLevelGlobal}
	case ScopeLevelCategory:
		return Scope{Level: ScopeLevelCategory, Category: scope.Category}
	case ScopeLevelChannel:
		return Scope{Level: ScopeLevelChannel, Channel: scope.Channel}
	default:
		return scope
	}
}

func sameScope(a, b Scope) bool {
	a = normalizedScope(a)
	b = normalizedScope(b)
	return a.Level == b.Level && a.Category == b.Category && a.Channel == b.Channel
}

func scopeRank(level string) int {
	switch level {
	case ScopeLevelGlobal:
		return 3
	case ScopeLevelCategory:
		return 2
	case ScopeLevelChannel:
		return 1
	default:
		return 0
	}
}

func scopeIdentity(userID string, scope Scope) string {
	scope = normalizedScope(scope)
	return userID + "\x00" + scope.Level + "\x00" + scope.Category + "\x00" + scope.Channel
}

func validRequestState(state string) bool {
	switch state {
	case RequestStateSubmitted, RequestStateEffective, RequestStateRevoked, RequestStateMerged:
		return true
	default:
		return false
	}
}

func (l *NotifyUnsubscribeLedger) currentTimeLocked() time.Time {
	if l.now.IsZero() {
		return time.Now().UTC()
	}
	return l.now
}

func (l *NotifyUnsubscribeLedger) newRequestIDLocked() string {
	if l.nextID < 0 {
		l.nextID = 0
	}
	for {
		l.nextID++
		id := requestIDFromSequence(l.nextID)
		if l.requests[id] == nil {
			return id
		}
	}
}

func requestIDFromSequence(sequence int64) string {
	return fmt.Sprintf("ur-%08d", sequence)
}

func (l *NotifyUnsubscribeLedger) openRequestCountLocked(userID string) int {
	count := 0
	for _, request := range l.requests {
		if request.UserID == userID &&
			(request.State == RequestStateSubmitted || request.State == RequestStateEffective) {
			count++
		}
	}
	return count
}

func (l *NotifyUnsubscribeLedger) findOpenRequestLocked(userID string, scope Scope) *UnsubscribeRequest {
	for _, request := range l.requests {
		if request.UserID == userID && request.State != RequestStateMerged && request.State != RequestStateRevoked &&
			sameScope(request.Scope, scope) {
			return request
		}
	}
	return nil
}

func (l *NotifyUnsubscribeLedger) coveredPreferenceKeysLocked(userID string, scope Scope) []preferenceKey {
	keys := make([]preferenceKey, 0)
	for key := range l.preferences {
		if key.userID != userID {
			continue
		}
		switch scope.Level {
		case ScopeLevelGlobal:
			keys = append(keys, key)
		case ScopeLevelCategory:
			if key.category == scope.Category {
				keys = append(keys, key)
			}
		case ScopeLevelChannel:
			if key.channel == scope.Channel {
				keys = append(keys, key)
			}
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].category != keys[j].category {
			return keys[i].category < keys[j].category
		}
		return keys[i].channel < keys[j].channel
	})
	return keys
}

func (l *NotifyUnsubscribeLedger) coveredByOtherEffectiveLocked(userID, category, channel, exceptRequestID string) bool {
	for _, request := range l.requests {
		if request.ID == exceptRequestID || request.UserID != userID || request.State != RequestStateEffective {
			continue
		}
		switch request.Scope.Level {
		case ScopeLevelGlobal:
			return true
		case ScopeLevelCategory:
			if request.Scope.Category == category {
				return true
			}
		case ScopeLevelChannel:
			if request.Scope.Channel == channel {
				return true
			}
		}
	}
	return false
}

func (l *NotifyUnsubscribeLedger) effectiveScopeLocked(userID string) (EffectiveScope, error) {
	effectiveRequests := make([]*UnsubscribeRequest, 0)
	for _, request := range l.requests {
		if request.UserID == userID && request.State == RequestStateEffective {
			effectiveRequests = append(effectiveRequests, request)
		}
	}
	sort.Slice(effectiveRequests, func(i, j int) bool { return effectiveRequests[i].ID < effectiveRequests[j].ID })

	result := EffectiveScope{UserID: userID}
	for _, request := range effectiveRequests {
		if request.Scope.Level == ScopeLevelGlobal {
			result.Global = true
			result.OpenRequestIDs = append(result.OpenRequestIDs, request.ID)
		}
	}
	if result.Global {
		sort.Strings(result.OpenRequestIDs)
		return result, nil
	}

	categorySet := make(map[string]struct{})
	channelSet := make(map[string]struct{})
	for _, request := range effectiveRequests {
		result.OpenRequestIDs = append(result.OpenRequestIDs, request.ID)
		switch request.Scope.Level {
		case ScopeLevelCategory:
			categorySet[request.Scope.Category] = struct{}{}
		case ScopeLevelChannel:
			channelSet[request.Scope.Channel] = struct{}{}
		}
	}
	if len(result.OpenRequestIDs) == 0 {
		result.OpenRequestIDs = nil
	}
	for category := range categorySet {
		result.Categories = append(result.Categories, category)
	}
	for channel := range channelSet {
		result.Channels = append(result.Channels, channel)
	}
	sort.Strings(result.Categories)
	sort.Strings(result.Channels)
	sort.Strings(result.OpenRequestIDs)
	return result, nil
}

func (l *NotifyUnsubscribeLedger) addPendingLocked(request *UnsubscribeRequest, channel, reason string) {
	request.PendingChannels = appendUniqueSorted(request.PendingChannels, channel)
	l.pending[requestPendingKey{requestID: request.ID, channel: channel}] = reason
}

func (l *NotifyUnsubscribeLedger) clearPendingLocked(request *UnsubscribeRequest) {
	for _, channel := range request.PendingChannels {
		delete(l.pending, requestPendingKey{requestID: request.ID, channel: channel})
	}
	request.PendingChannels = nil
}

func (l *NotifyUnsubscribeLedger) snapshotPreferencesLocked(values map[preferenceKey]bool) []snapshotPreference {
	result := make([]snapshotPreference, 0, len(values))
	for key, subscribed := range values {
		result = append(result, snapshotPreference{
			UserID:     key.userID,
			Category:   key.category,
			Channel:    key.channel,
			Subscribed: subscribed,
		})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].UserID != result[j].UserID {
			return result[i].UserID < result[j].UserID
		}
		if result[i].Category != result[j].Category {
			return result[i].Category < result[j].Category
		}
		return result[i].Channel < result[j].Channel
	})
	return result
}

func cloneRequest(request *UnsubscribeRequest) UnsubscribeRequest {
	if request == nil {
		return UnsubscribeRequest{}
	}
	cloned := *request
	cloned.PrefSnapshot = cloneCells(request.PrefSnapshot)
	cloned.DeliveredChannels = cloneStrings(request.DeliveredChannels)
	cloned.PendingChannels = cloneStrings(request.PendingChannels)
	return cloned
}

func cloneCells(cells []PrefCell) []PrefCell {
	if cells == nil {
		return nil
	}
	return append([]PrefCell(nil), cells...)
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string(nil), values...)
}

func sortPrefCells(cells []PrefCell) {
	sort.Slice(cells, func(i, j int) bool {
		if cells[i].Category != cells[j].Category {
			return cells[i].Category < cells[j].Category
		}
		return cells[i].Channel < cells[j].Channel
	})
}

func appendUniqueSorted(values []string, value string) []string {
	if containsString(values, value) {
		return values
	}
	values = append(values, value)
	sort.Strings(values)
	return values
}

func removeString(values []string, value string) []string {
	if len(values) == 0 {
		return values
	}
	result := values[:0]
	for _, current := range values {
		if current != value {
			result = append(result, current)
		}
	}
	if len(result) == 0 {
		return nil
	}
	sort.Strings(result)
	return result
}

func containsString(values []string, value string) bool {
	for _, current := range values {
		if current == value {
			return true
		}
	}
	return false
}

func duplicateString(values []string) bool {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if _, exists := seen[value]; exists {
			return true
		}
		seen[value] = struct{}{}
	}
	return false
}

func overlapStrings(a, b []string) bool {
	for _, value := range a {
		if containsString(b, value) {
			return true
		}
	}
	return false
}

func validChannels(values []string) bool {
	for _, value := range values {
		if blank(value) {
			return false
		}
	}
	return true
}

func validCells(cells []PrefCell) bool {
	seen := make(map[[2]string]struct{}, len(cells))
	for _, cell := range cells {
		if blank(cell.Category) || blank(cell.Channel) {
			return false
		}
		key := [2]string{cell.Category, cell.Channel}
		if _, exists := seen[key]; exists {
			return false
		}
		seen[key] = struct{}{}
	}
	return true
}

func scopeCoversCell(scope Scope, category, channel string) bool {
	switch scope.Level {
	case ScopeLevelGlobal:
		return true
	case ScopeLevelCategory:
		return scope.Category == category
	case ScopeLevelChannel:
		return scope.Channel == channel
	default:
		return false
	}
}
