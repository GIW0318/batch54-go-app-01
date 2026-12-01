package task

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"sync"
	"time"
)

var (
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

const (
	hardMaxSubscriptionsPerTenant = 200
	hardMaxStagingCapacity        = 500
	hardMaxChallengeTTL           = 24 * time.Hour
	snapshotVersion               = 1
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

type subscriptionEntry struct {
	subscription Subscription
	revisions    []RevisionRecord
	challenge    *VerificationChallenge
	staged       []Event
	skipCount    int
}

// EventSubscriptionVerifier governs subscription revisions, challenges and delivery gates.
type EventSubscriptionVerifier struct {
	cfg SubscriptionConfig

	mu            sync.Mutex
	now           time.Time
	subscriptions map[string]*subscriptionEntry
	tenantCounts  map[string]int
	challengeSeq  uint64
}

// NewEventSubscriptionVerifier builds an empty verifier with the given limits.
func NewEventSubscriptionVerifier(cfg SubscriptionConfig) *EventSubscriptionVerifier {
	return &EventSubscriptionVerifier{
		cfg:           capConfig(cfg),
		now:           time.Now(),
		subscriptions: make(map[string]*subscriptionEntry),
		tenantCounts:  make(map[string]int),
	}
}

// Config returns the limits the verifier was built with.
func (v *EventSubscriptionVerifier) Config() SubscriptionConfig {
	return v.cfg
}

// SetNow moves the verifier clock used for challenge expiry.
func (v *EventSubscriptionVerifier) SetNow(now time.Time) {
	v.mu.Lock()
	v.now = now
	v.mu.Unlock()
}

// CreateSubscription creates a new subscription in pending verification state.
func (v *EventSubscriptionVerifier) CreateSubscription(spec SubscriptionSpec) (Subscription, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	id, tenantID, endpoint, err := validateSubscriptionSpec(spec)
	if err != nil {
		return Subscription{}, err
	}
	if _, ok := v.subscriptions[id]; ok {
		return Subscription{}, ErrSubscriptionExists
	}
	if v.tenantCounts[tenantID] >= v.cfg.MaxSubscriptionsPerTenant {
		return Subscription{}, ErrTenantLimit
	}

	sub := Subscription{
		ID:             id,
		TenantID:       tenantID,
		Endpoint:       endpoint,
		State:          SubStatePendingVerification,
		Revision:       1,
		ActiveRevision: 0,
		CreatedAt:      v.now,
	}
	entry := &subscriptionEntry{
		subscription: sub,
		revisions: []RevisionRecord{{
			Revision: 1,
			State:    RevisionStateCandidate,
		}},
	}
	v.subscriptions[id] = entry
	v.tenantCounts[tenantID]++
	return cloneSubscription(sub), nil
}

// InitiateVerification creates or returns the one-time challenge for the current revision.
func (v *EventSubscriptionVerifier) InitiateVerification(subID string) (VerificationChallenge, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.subscriptions[subID]
	if !ok {
		return VerificationChallenge{}, ErrSubscriptionNotFound
	}
	if entry.subscription.State == SubStateArchived {
		return VerificationChallenge{}, ErrArchived
	}
	if entry.subscription.State != SubStatePendingVerification && entry.subscription.State != SubStateVerifying {
		return VerificationChallenge{}, ErrStateConflict
	}

	entry.subscription.State = SubStateVerifying
	if entry.challenge != nil && !entry.challenge.Used && v.now.Before(entry.challenge.ExpiresAt) {
		return cloneChallenge(*entry.challenge), nil
	}

	revision := entry.subscription.Revision
	record := entry.revisionRecord(revision)
	if record == nil {
		return VerificationChallenge{}, ErrStateConflict
	}
	challenge := VerificationChallenge{
		ID:             v.nextChallengeID(subID, revision),
		SubscriptionID: subID,
		Revision:       revision,
		ExpiresAt:      v.now.Add(v.cfg.ChallengeTTL),
	}
	entry.challenge = &challenge
	record.ChallengeID = challenge.ID
	if record.State == RevisionStateVerified || record.State == RevisionStateActive {
		record.State = RevisionStateCandidate
	}
	return cloneChallenge(challenge), nil
}

// SubmitVerification applies a challenge result to the revision it was bound to.
func (v *EventSubscriptionVerifier) SubmitVerification(subID string, revision int, challengeID string, passed bool) (Subscription, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.subscriptions[subID]
	if !ok {
		return Subscription{}, ErrSubscriptionNotFound
	}
	if entry.subscription.State == SubStateArchived {
		return Subscription{}, ErrArchived
	}

	challenge := entry.challenge
	if challenge == nil || challenge.Used || challenge.ID != challengeID ||
		challenge.Revision != revision || entry.subscription.Revision != revision ||
		!v.now.Before(challenge.ExpiresAt) {
		return Subscription{}, ErrChallengeInvalid
	}
	record := entry.revisionRecord(revision)
	if record == nil {
		return Subscription{}, ErrChallengeInvalid
	}

	challenge.Used = true
	entry.challenge = nil
	if !passed {
		record.State = RevisionStateCandidate
		entry.subscription.State = SubStatePendingVerification
		return Subscription{}, ErrVerificationFailed
	}

	for i := range entry.revisions {
		switch entry.revisions[i].Revision {
		case revision:
			entry.revisions[i].State = RevisionStateActive
		default:
			if entry.revisions[i].State != RevisionStateSuperseded {
				entry.revisions[i].State = RevisionStateSuperseded
			}
		}
	}
	entry.subscription.State = SubStateActive
	entry.subscription.ActiveRevision = revision
	entry.subscription.PausedAt = time.Time{}
	return cloneSubscription(entry.subscription), nil
}

// UpdateFilter creates a new revision and invalidates the previous challenge.
func (v *EventSubscriptionVerifier) UpdateFilter(subID string, revision int, conditions []string) (Subscription, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.subscriptions[subID]
	if !ok {
		return Subscription{}, ErrSubscriptionNotFound
	}
	if entry.subscription.State == SubStateArchived {
		return Subscription{}, ErrArchived
	}
	if revision != entry.subscription.Revision {
		return Subscription{}, ErrRevisionStale
	}
	if len(conditions) > v.cfg.MaxConditions {
		return Subscription{}, ErrTooManyConditions
	}

	newRevision := entry.subscription.Revision + 1
	copiedConditions := cloneStrings(conditions)
	entry.revisions = append(entry.revisions, RevisionRecord{
		Revision:   newRevision,
		Conditions: copiedConditions,
		State:      RevisionStateCandidate,
	})
	entry.challenge = nil
	entry.subscription.Revision = newRevision
	entry.subscription.Conditions = copiedConditions
	entry.subscription.State = SubStatePendingVerification
	entry.subscription.PausedAt = time.Time{}
	return cloneSubscription(entry.subscription), nil
}

// Pause closes the delivery gate and starts staging events.
func (v *EventSubscriptionVerifier) Pause(subID string, revision int) (Subscription, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.subscriptions[subID]
	if !ok {
		return Subscription{}, ErrSubscriptionNotFound
	}
	if entry.subscription.State == SubStateArchived {
		return Subscription{}, ErrArchived
	}
	if entry.subscription.State != SubStateActive {
		return Subscription{}, ErrStateConflict
	}
	if revision != entry.subscription.Revision {
		return Subscription{}, ErrRevisionStale
	}

	entry.subscription.State = SubStatePaused
	entry.subscription.PausedAt = v.now
	return cloneSubscription(entry.subscription), nil
}

// Resume reopens the delivery gate and replays staged events in order.
func (v *EventSubscriptionVerifier) Resume(subID string, revision int) (ResumeResult, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.subscriptions[subID]
	if !ok {
		return ResumeResult{}, ErrSubscriptionNotFound
	}
	if entry.subscription.State == SubStateArchived {
		return ResumeResult{}, ErrArchived
	}
	if entry.subscription.State != SubStatePaused {
		return ResumeResult{}, ErrStateConflict
	}
	if revision != entry.subscription.Revision {
		return ResumeResult{}, ErrRevisionStale
	}

	replayed := cloneEvents(entry.staged)
	entry.staged = nil
	entry.subscription.State = SubStateActive
	entry.subscription.PausedAt = time.Time{}
	return ResumeResult{
		Subscription: cloneSubscription(entry.subscription),
		Replayed:     replayed,
	}, nil
}

// Archive moves a subscription into the terminal archived state.
func (v *EventSubscriptionVerifier) Archive(subID string) (Subscription, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.subscriptions[subID]
	if !ok {
		return Subscription{}, ErrSubscriptionNotFound
	}
	if entry.subscription.State == SubStateArchived {
		return Subscription{}, ErrArchived
	}

	entry.skipCount += len(entry.staged)
	entry.staged = nil
	entry.challenge = nil
	entry.subscription.State = SubStateArchived
	entry.subscription.ArchivedAt = v.now
	return cloneSubscription(entry.subscription), nil
}

// Deliver applies the delivery gate to one event.
func (v *EventSubscriptionVerifier) Deliver(subID string, event Event) (DeliveryDecision, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.subscriptions[subID]
	if !ok {
		return DeliveryDecision{}, ErrSubscriptionNotFound
	}
	if entry.subscription.State == SubStateArchived {
		return DeliveryDecision{}, ErrArchived
	}

	switch entry.subscription.State {
	case SubStateActive:
		return DeliveryDecision{
			Delivered: true,
			Revision:  entry.subscription.ActiveRevision,
			Reason:    "active",
		}, nil
	case SubStatePaused:
		capacity := v.cfg.StagingCapacity
		if capacity <= 0 {
			entry.skipCount++
			return DeliveryDecision{
				Revision: entry.subscription.ActiveRevision,
				Reason:   "paused_dropped",
			}, nil
		}
		for len(entry.staged) >= capacity {
			entry.staged = entry.staged[1:]
			entry.skipCount++
		}
		entry.staged = append(entry.staged, event)
		return DeliveryDecision{
			Staged:   true,
			Revision: entry.subscription.ActiveRevision,
			Reason:   "paused",
		}, nil
	default:
		return DeliveryDecision{}, ErrNotDeliverable
	}
}

// Deliverable reports the current delivery gate state and revision watermark.
func (v *EventSubscriptionVerifier) Deliverable(subID string) (DeliveryDecision, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.subscriptions[subID]
	if !ok {
		return DeliveryDecision{}, ErrSubscriptionNotFound
	}
	if entry.subscription.State == SubStateArchived {
		return DeliveryDecision{}, ErrArchived
	}

	switch entry.subscription.State {
	case SubStateActive:
		return DeliveryDecision{
			Delivered: true,
			Revision:  entry.subscription.ActiveRevision,
			Reason:    "active",
		}, nil
	case SubStatePaused:
		return DeliveryDecision{
			Staged:   true,
			Revision: entry.subscription.ActiveRevision,
			Reason:   "paused",
		}, nil
	default:
		return DeliveryDecision{}, ErrNotDeliverable
	}
}

// StagedEvents returns the paused-period events in arrival order.
func (v *EventSubscriptionVerifier) StagedEvents(subID string) []Event {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.subscriptions[subID]
	if !ok {
		return nil
	}
	return cloneEvents(entry.staged)
}

// SkipCount returns how many staged events were dropped because the staging area was full.
func (v *EventSubscriptionVerifier) SkipCount(subID string) int {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.subscriptions[subID]
	if !ok {
		return 0
	}
	return entry.skipCount
}

// SubscriptionState returns a copy of the subscription record.
func (v *EventSubscriptionVerifier) SubscriptionState(subID string) (Subscription, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.subscriptions[subID]
	if !ok {
		return Subscription{}, false
	}
	return cloneSubscription(entry.subscription), true
}

// Revisions returns the revision records in ascending revision order.
func (v *EventSubscriptionVerifier) Revisions(subID string) []RevisionRecord {
	v.mu.Lock()
	defer v.mu.Unlock()

	entry, ok := v.subscriptions[subID]
	if !ok {
		return nil
	}
	return cloneRevisions(entry.revisions)
}

type snapshotEnvelope struct {
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	State    json.RawMessage `json:"state"`
}

type snapshotState struct {
	Now           time.Time                       `json:"now"`
	ChallengeSeq  uint64                          `json:"challenge_seq"`
	Subscriptions map[string]snapshotSubscription `json:"subscriptions"`
}

type snapshotSubscription struct {
	Subscription Subscription           `json:"subscription"`
	Revisions    []RevisionRecord       `json:"revisions"`
	Challenge    *VerificationChallenge `json:"challenge,omitempty"`
	Staged       []Event                `json:"staged"`
	SkipCount    int                    `json:"skip_count"`
}

// Snapshot serialises the verifier for recovery.
func (v *EventSubscriptionVerifier) Snapshot() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	state := snapshotState{
		Now:           v.now,
		ChallengeSeq:  v.challengeSeq,
		Subscriptions: make(map[string]snapshotSubscription, len(v.subscriptions)),
	}
	for id, entry := range v.subscriptions {
		var challenge *VerificationChallenge
		if entry.challenge != nil {
			copied := cloneChallenge(*entry.challenge)
			challenge = &copied
		}
		state.Subscriptions[id] = snapshotSubscription{
			Subscription: cloneSubscription(entry.subscription),
			Revisions:    cloneRevisions(entry.revisions),
			Challenge:    challenge,
			Staged:       cloneEvents(entry.staged),
			SkipCount:    entry.skipCount,
		}
	}

	stateBytes, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(stateBytes)
	envelope := snapshotEnvelope{
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(sum[:]),
		State:    stateBytes,
	}
	return json.Marshal(envelope)
}

// Restore replaces the verifier content with a snapshot payload.
func (v *EventSubscriptionVerifier) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := decodeStrictJSON(data, &envelope); err != nil || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.State)
	expected, err := hex.DecodeString(envelope.Checksum)
	if err != nil || subtle.ConstantTimeCompare(expected, sum[:]) != 1 {
		return ErrBadSnapshot
	}

	var state snapshotState
	if err := decodeStrictJSON(envelope.State, &state); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshotState(state); err != nil {
		return ErrBadSnapshot
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	v.now = state.Now
	v.challengeSeq = state.ChallengeSeq
	v.subscriptions = make(map[string]*subscriptionEntry, len(state.Subscriptions))
	v.tenantCounts = make(map[string]int)
	for id, saved := range state.Subscriptions {
		var challenge *VerificationChallenge
		if saved.Challenge != nil {
			copied := cloneChallenge(*saved.Challenge)
			challenge = &copied
		}
		entry := &subscriptionEntry{
			subscription: cloneSubscription(saved.Subscription),
			revisions:    cloneRevisions(saved.Revisions),
			challenge:    challenge,
			staged:       cloneEvents(saved.Staged),
			skipCount:    saved.SkipCount,
		}
		v.subscriptions[id] = entry
		v.tenantCounts[entry.subscription.TenantID]++
	}
	return nil
}

func capConfig(cfg SubscriptionConfig) SubscriptionConfig {
	if cfg.MaxSubscriptionsPerTenant > hardMaxSubscriptionsPerTenant {
		cfg.MaxSubscriptionsPerTenant = hardMaxSubscriptionsPerTenant
	}
	if cfg.StagingCapacity > hardMaxStagingCapacity {
		cfg.StagingCapacity = hardMaxStagingCapacity
	}
	if cfg.ChallengeTTL > hardMaxChallengeTTL {
		cfg.ChallengeTTL = hardMaxChallengeTTL
	}
	return cfg
}

func validateSubscriptionSpec(spec SubscriptionSpec) (string, string, string, error) {
	id := strings.TrimSpace(spec.ID)
	tenantID := strings.TrimSpace(spec.TenantID)
	endpoint := strings.TrimSpace(spec.Endpoint)
	if id == "" || tenantID == "" || endpoint == "" {
		return "", "", "", ErrInvalidSubscription
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", "", "", ErrInvalidSubscription
	}
	return id, tenantID, endpoint, nil
}

func (v *EventSubscriptionVerifier) nextChallengeID(subID string, revision int) string {
	v.challengeSeq++
	var random [12]byte
	if _, err := rand.Read(random[:]); err == nil {
		return fmt.Sprintf("challenge-%d-%s", revision, hex.EncodeToString(random[:]))
	}
	return fmt.Sprintf("challenge-%d-%d", revision, v.challengeSeq)
}

func (e *subscriptionEntry) revisionRecord(revision int) *RevisionRecord {
	for i := range e.revisions {
		if e.revisions[i].Revision == revision {
			return &e.revisions[i]
		}
	}
	return nil
}

func cloneSubscription(sub Subscription) Subscription {
	sub.Conditions = cloneStrings(sub.Conditions)
	return sub
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	copied := make([]string, len(values))
	copy(copied, values)
	return copied
}

func cloneRevisions(revisions []RevisionRecord) []RevisionRecord {
	if revisions == nil {
		return nil
	}
	copied := make([]RevisionRecord, len(revisions))
	for i, record := range revisions {
		copied[i] = record
		copied[i].Conditions = cloneStrings(record.Conditions)
	}
	return copied
}

func cloneEvents(events []Event) []Event {
	if events == nil {
		return nil
	}
	copied := make([]Event, len(events))
	copy(copied, events)
	return copied
}

func cloneChallenge(challenge VerificationChallenge) VerificationChallenge {
	return challenge
}

func decodeStrictJSON(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return errors.New("snapshot has trailing data")
	}
	return nil
}

func validateSnapshotState(state snapshotState) error {
	if state.Subscriptions == nil {
		return errors.New("snapshot subscriptions are missing")
	}
	tenantCounts := make(map[string]int)
	for id, saved := range state.Subscriptions {
		sub := saved.Subscription
		if id == "" || sub.ID != id || sub.TenantID == "" || sub.Endpoint == "" {
			return errors.New("snapshot subscription identity is invalid")
		}
		if !validSubscriptionState(sub.State) || !validRevisionState(saved.Revisions) {
			return errors.New("snapshot subscription state is invalid")
		}
		if sub.Revision < 1 || sub.ActiveRevision < 0 || sub.ActiveRevision > sub.Revision {
			return errors.New("snapshot subscription revision is invalid")
		}
		if len(saved.Revisions) != sub.Revision {
			return errors.New("snapshot revision records do not match current revision")
		}
		for i, record := range saved.Revisions {
			if record.Revision != i+1 {
				return errors.New("snapshot revision order is invalid")
			}
		}
		if len(saved.Staged) > hardMaxStagingCapacity || saved.SkipCount < 0 {
			return errors.New("snapshot staging state is invalid")
		}
		if sub.State == SubStateActive && sub.ActiveRevision != sub.Revision {
			return errors.New("snapshot active watermark is invalid")
		}
		if sub.State == SubStatePaused && sub.ActiveRevision != sub.Revision {
			return errors.New("snapshot paused watermark is invalid")
		}
		if sub.State == SubStateArchived && len(saved.Staged) != 0 {
			return errors.New("snapshot archived subscription has staged events")
		}
		if saved.Challenge != nil {
			challenge := *saved.Challenge
			if challenge.ID == "" || challenge.SubscriptionID != id || challenge.Revision != sub.Revision ||
				challenge.Used || sub.State != SubStateVerifying {
				return errors.New("snapshot challenge is invalid")
			}
		} else if sub.State == SubStateVerifying {
			return errors.New("snapshot verifying subscription has no challenge")
		}
		tenantCounts[sub.TenantID]++
		if tenantCounts[sub.TenantID] > hardMaxSubscriptionsPerTenant {
			return errors.New("snapshot tenant limit is exceeded")
		}
	}
	return nil
}

func validSubscriptionState(state string) bool {
	switch state {
	case SubStatePendingVerification, SubStateVerifying, SubStateActive, SubStatePaused, SubStateArchived:
		return true
	default:
		return false
	}
}

func validRevisionState(revisions []RevisionRecord) bool {
	if len(revisions) == 0 {
		return false
	}
	for _, record := range revisions {
		switch record.State {
		case RevisionStateCandidate, RevisionStateVerified, RevisionStateActive, RevisionStateSuperseded:
		default:
			return false
		}
	}
	return true
}
