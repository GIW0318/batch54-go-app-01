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
	ErrInvalidPublishID          = errors.New("invalid publish id")
	ErrInvalidVersion            = errors.New("invalid config version")
	ErrNoSubscribers             = errors.New("no subscribers registered")
	ErrTooManySubscribers        = errors.New("subscriber limit reached")
	ErrPublishExists             = errors.New("config publish already registered")
	ErrPublishNotFound           = errors.New("config publish not found")
	ErrGateFrozen                = errors.New("publish gate already frozen")
	ErrGateNotFrozen             = errors.New("publish gate not frozen")
	ErrStateConflict             = errors.New("publish gate state conflict")
	ErrNotSubscriber             = errors.New("subscriber not in frozen list")
	ErrMissingListRequired       = errors.New("manual commit requires a missing list")
	ErrInvalidMissingList        = errors.New("invalid missing subscriber list")
	ErrMissingListMismatch       = errors.New("missing list does not match pending acks")
	ErrMissingRequiredSubscriber = errors.New("required subscriber from previous version missing")
	ErrBadSnapshot               = errors.New("malformed publish barrier snapshot")
)

// Publish gate states.
const (
	GatePrepared     = "prepared"
	GateDistributing = "distributing"
	GateWaitingAck   = "waiting_ack"
	GateCommitted    = "committed"
	GateSuspended    = "suspended"
	GateAborted      = "aborted"
)

// Audit entry kinds.
const (
	AuditAck          = "ack"
	AuditLateAck      = "late_ack"
	AuditAutoCommit   = "auto_commit"
	AuditManualCommit = "manual_commit"
	AuditSuspend      = "suspend"
	AuditAbort        = "abort"
)

const (
	hardMaxSubscribers = 200
	hardAckWindow      = 10 * time.Minute
	snapshotFormatVer  = 1
)

// BarrierConfig carries the subscriber and acknowledgement budgets.
type BarrierConfig struct {
	MaxSubscribers int
	AckWindow      time.Duration
}

// Gate is the frozen state of one configuration publish.
type Gate struct {
	PublishID   string
	Version     string
	State       string
	Subscribers []string
	Acked       []string
	Missing     []string
	Frozen      bool
	AckDeadline time.Time
	CommittedAt time.Time
	MissingList []string
}

// AuditEntry is one append-only record of a publish gate.
type AuditEntry struct {
	PublishID    string
	Kind         string
	SubscriberID string
	At           time.Time
	Subscribers  []string
}

type publishRecord struct {
	publishID   string
	version     string
	state       string
	subscribers []string
	ackBitmap   []bool
	frozen      bool
	ackDeadline time.Time
	committedAt time.Time
	missingList []string
	audit       []AuditEntry
}

type snapshotPayload struct {
	FormatVersion int               `json:"format_version"`
	Required      []string          `json:"required_subscribers,omitempty"`
	Gates         []publishSnapshot `json:"gates"`
}

type publishSnapshot struct {
	PublishID   string       `json:"publish_id"`
	Version     string       `json:"version"`
	State       string       `json:"state"`
	Subscribers []string     `json:"subscribers"`
	AckBitmap   []bool       `json:"ack_bitmap"`
	Frozen      bool         `json:"frozen"`
	AckDeadline time.Time    `json:"ack_deadline"`
	CommittedAt time.Time    `json:"committed_at"`
	MissingList []string     `json:"missing_list"`
	Audit       []AuditEntry `json:"audit"`
}

// ConfigPublishAckBarrier gates configuration commits on subscriber acks.
type ConfigPublishAckBarrier struct {
	mu                  sync.Mutex
	cfg                 BarrierConfig
	now                 time.Time
	nowSet              bool
	publishes           map[string]*publishRecord
	requiredSubscribers []string
}

// NewConfigPublishAckBarrier builds an empty publish barrier.
func NewConfigPublishAckBarrier(cfg BarrierConfig) *ConfigPublishAckBarrier {
	return &ConfigPublishAckBarrier{
		cfg:       cfg,
		publishes: make(map[string]*publishRecord),
	}
}

// Config returns the barrier budgets.
func (b *ConfigPublishAckBarrier) Config() BarrierConfig {
	return b.cfg
}

// SetNow moves the barrier clock used for acknowledgement deadlines.
func (b *ConfigPublishAckBarrier) SetNow(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now = now
	b.nowSet = true
}

func (b *ConfigPublishAckBarrier) nowLocked() time.Time {
	if b.nowSet {
		return b.now
	}
	return time.Now()
}

func (b *ConfigPublishAckBarrier) maxSubscribers() int {
	if b.cfg.MaxSubscribers > 0 && b.cfg.MaxSubscribers <= hardMaxSubscribers {
		return b.cfg.MaxSubscribers
	}
	return hardMaxSubscribers
}

func (b *ConfigPublishAckBarrier) ackWindow() time.Duration {
	if b.cfg.AckWindow > 0 && b.cfg.AckWindow <= hardAckWindow {
		return b.cfg.AckWindow
	}
	return hardAckWindow
}

func canonicalSubscribers(input []string) []string {
	result := dedupeSubscribersPreserve(input)
	sort.Strings(result)
	return result
}

func dedupeSubscribersPreserve(input []string) []string {
	seen := make(map[string]struct{}, len(input))
	result := make([]string, 0, len(input))
	for _, subscriber := range input {
		if _, exists := seen[subscriber]; exists {
			continue
		}
		seen[subscriber] = struct{}{}
		result = append(result, subscriber)
	}
	return result
}

func cloneStrings(input []string) []string {
	if input == nil {
		return nil
	}
	result := make([]string, len(input))
	copy(result, input)
	return result
}

func cloneBool(input []bool) []bool {
	if input == nil {
		return nil
	}
	result := make([]bool, len(input))
	copy(result, input)
	return result
}

func cloneAuditEntries(input []AuditEntry) []AuditEntry {
	if input == nil {
		return nil
	}
	result := make([]AuditEntry, len(input))
	for index, entry := range input {
		entry.Subscribers = cloneStrings(entry.Subscribers)
		result[index] = entry
	}
	return result
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func subscriberIndex(subscribers []string, wanted string) int {
	for index, subscriber := range subscribers {
		if subscriber == wanted {
			return index
		}
	}
	return -1
}

func sameStringSet(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	seen := make(map[string]int, len(left))
	for _, value := range left {
		seen[value]++
	}
	for _, value := range right {
		seen[value]--
		if seen[value] < 0 {
			return false
		}
	}
	return true
}

func sortedPublishIDs(publishes map[string]*publishRecord) []string {
	ids := make([]string, 0, len(publishes))
	for publishID := range publishes {
		ids = append(ids, publishID)
	}
	sort.Strings(ids)
	return ids
}

func (r *publishRecord) missingIDs() []string {
	missing := make([]string, 0)
	if !r.frozen || len(r.ackBitmap) != len(r.subscribers) {
		return missing
	}
	for index, subscriber := range r.subscribers {
		if !r.ackBitmap[index] {
			missing = append(missing, subscriber)
		}
	}
	return missing
}

func (r *publishRecord) gate() Gate {
	acked := make([]string, 0)
	missing := make([]string, 0)
	if r.frozen && len(r.ackBitmap) == len(r.subscribers) {
		for index, subscriber := range r.subscribers {
			if r.ackBitmap[index] {
				acked = append(acked, subscriber)
			} else {
				missing = append(missing, subscriber)
			}
		}
	}
	return Gate{
		PublishID:   r.publishID,
		Version:     r.version,
		State:       r.state,
		Subscribers: cloneStrings(r.subscribers),
		Acked:       acked,
		Missing:     missing,
		Frozen:      r.frozen,
		AckDeadline: r.ackDeadline,
		CommittedAt: r.committedAt,
		MissingList: cloneStrings(r.missingList),
	}
}

func appendAudit(r *publishRecord, kind, subscriberID string, at time.Time, subscribers []string) {
	r.audit = append(r.audit, AuditEntry{
		PublishID:    r.publishID,
		Kind:         kind,
		SubscriberID: subscriberID,
		At:           at,
		Subscribers:  cloneStrings(subscribers),
	})
}

func validGateState(state string) bool {
	switch state {
	case GatePrepared, GateDistributing, GateWaitingAck, GateCommitted, GateSuspended, GateAborted:
		return true
	default:
		return false
	}
}

func badSnapshot(message string) error {
	return fmt.Errorf("%w: %s", ErrBadSnapshot, message)
}

// RegisterPublish prepares one configuration publish with its subscribers.
func (b *ConfigPublishAckBarrier) RegisterPublish(publishID, version string, subscribers []string) (Gate, error) {
	if strings.TrimSpace(publishID) == "" {
		return Gate{}, ErrInvalidPublishID
	}
	if strings.TrimSpace(version) == "" {
		return Gate{}, ErrInvalidVersion
	}

	canonical := dedupeSubscribersPreserve(subscribers)
	if len(canonical) == 0 {
		return Gate{}, ErrNoSubscribers
	}
	if len(canonical) > b.maxSubscribers() {
		return Gate{}, ErrTooManySubscribers
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if _, exists := b.publishes[publishID]; exists {
		return Gate{}, ErrPublishExists
	}
	for _, required := range b.requiredSubscribers {
		if !containsString(canonical, required) {
			return Gate{}, ErrMissingRequiredSubscriber
		}
	}

	record := &publishRecord{
		publishID:   publishID,
		version:     version,
		state:       GatePrepared,
		subscribers: canonical,
		audit:       make([]AuditEntry, 0),
	}
	b.publishes[publishID] = record
	b.requiredSubscribers = nil
	return record.gate(), nil
}

// JoinSubscriber adds one subscriber before the gate is frozen.
func (b *ConfigPublishAckBarrier) JoinSubscriber(publishID, subscriberID string) (Gate, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record, exists := b.publishes[publishID]
	if !exists {
		return Gate{}, ErrPublishNotFound
	}

	if record.state == GatePrepared && !containsString(record.subscribers, subscriberID) {
		if len(record.subscribers) >= b.maxSubscribers() {
			return Gate{}, ErrTooManySubscribers
		}
		record.subscribers = append(record.subscribers, subscriberID)
	}
	return record.gate(), nil
}

// LeaveSubscriber removes one subscriber before the gate is frozen.
func (b *ConfigPublishAckBarrier) LeaveSubscriber(publishID, subscriberID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	record, exists := b.publishes[publishID]
	if !exists {
		return ErrPublishNotFound
	}

	if record.state == GatePrepared {
		index := subscriberIndex(record.subscribers, subscriberID)
		if index >= 0 {
			record.subscribers = append(record.subscribers[:index], record.subscribers[index+1:]...)
		}
	}
	return nil
}

// Freeze fixes the subscriber list and acknowledgement bitmap.
func (b *ConfigPublishAckBarrier) Freeze(publishID string) (Gate, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record, exists := b.publishes[publishID]
	if !exists {
		return Gate{}, ErrPublishNotFound
	}
	if record.frozen || record.state != GatePrepared {
		return Gate{}, ErrStateConflict
	}

	canonical := canonicalSubscribers(record.subscribers)
	if len(canonical) == 0 {
		return Gate{}, ErrNoSubscribers
	}
	if len(canonical) > b.maxSubscribers() {
		return Gate{}, ErrTooManySubscribers
	}

	record.subscribers = canonical
	record.ackBitmap = make([]bool, len(canonical))
	record.frozen = true
	record.state = GateDistributing
	return record.gate(), nil
}

// Distribute moves a frozen publish to the acknowledgement wait.
func (b *ConfigPublishAckBarrier) Distribute(publishID string) (Gate, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record, exists := b.publishes[publishID]
	if !exists {
		return Gate{}, ErrPublishNotFound
	}
	if !record.frozen || record.state != GateDistributing {
		return Gate{}, ErrStateConflict
	}

	record.state = GateWaitingAck
	record.ackDeadline = b.nowLocked().Add(b.ackWindow())
	return record.gate(), nil
}

// Ack records one subscriber acknowledgement.
func (b *ConfigPublishAckBarrier) Ack(publishID, subscriberID string) (Gate, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record, exists := b.publishes[publishID]
	if !exists {
		return Gate{}, ErrPublishNotFound
	}

	index := subscriberIndex(record.subscribers, subscriberID)
	if record.state == GatePrepared || record.state == GateDistributing {
		return Gate{}, ErrStateConflict
	}
	if index < 0 {
		return Gate{}, ErrNotSubscriber
	}

	now := b.nowLocked()
	switch record.state {
	case GateWaitingAck:
		if record.ackBitmap[index] {
			return record.gate(), nil
		}

		record.ackBitmap[index] = true
		appendAudit(record, AuditAck, subscriberID, now, nil)

		if len(record.missingIDs()) == 0 {
			record.state = GateCommitted
			record.committedAt = now
			appendAudit(record, AuditAutoCommit, "", now, nil)
		}
		return record.gate(), nil

	case GateSuspended, GateCommitted, GateAborted:
		appendAudit(record, AuditLateAck, subscriberID, now, nil)
		return record.gate(), nil

	default:
		return Gate{}, ErrStateConflict
	}
}

// ExpireDue suspends waiting publishes whose acknowledgement window ended.
func (b *ConfigPublishAckBarrier) ExpireDue(now time.Time) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	expired := 0
	for _, publishID := range sortedPublishIDs(b.publishes) {
		record := b.publishes[publishID]
		if record.state != GateWaitingAck || now.Before(record.ackDeadline) {
			continue
		}

		missing := record.missingIDs()
		if len(missing) == 0 {
			continue
		}

		record.state = GateSuspended
		appendAudit(record, AuditSuspend, "", now, missing)
		expired++
	}
	return expired, nil
}

// ManualCommit commits a suspended publish with its missing list.
func (b *ConfigPublishAckBarrier) ManualCommit(publishID string, missing []string) (Gate, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record, exists := b.publishes[publishID]
	if !exists {
		return Gate{}, ErrPublishNotFound
	}
	if record.state != GateSuspended {
		return Gate{}, ErrStateConflict
	}

	canonicalMissing := canonicalSubscribers(missing)
	if len(canonicalMissing) == 0 {
		return Gate{}, ErrMissingListRequired
	}
	for _, subscriber := range canonicalMissing {
		if subscriberIndex(record.subscribers, subscriber) < 0 {
			return Gate{}, ErrInvalidMissingList
		}
	}

	currentMissing := record.missingIDs()
	if !sameStringSet(canonicalMissing, currentMissing) {
		return Gate{}, ErrMissingListMismatch
	}

	now := b.nowLocked()
	record.state = GateCommitted
	record.missingList = cloneStrings(canonicalMissing)
	record.committedAt = now
	appendAudit(record, AuditManualCommit, "", now, canonicalMissing)

	required := make(map[string]struct{}, len(b.requiredSubscribers)+len(canonicalMissing))
	for _, subscriber := range b.requiredSubscribers {
		required[subscriber] = struct{}{}
	}
	for _, subscriber := range canonicalMissing {
		required[subscriber] = struct{}{}
	}
	b.requiredSubscribers = canonicalSubscribers(keysOfSet(required))

	return record.gate(), nil
}

func keysOfSet(set map[string]struct{}) []string {
	result := make([]string, 0, len(set))
	for value := range set {
		result = append(result, value)
	}
	return result
}

// Abort aborts a publish that has not reached a terminal state.
func (b *ConfigPublishAckBarrier) Abort(publishID string) (Gate, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record, exists := b.publishes[publishID]
	if !exists {
		return Gate{}, ErrPublishNotFound
	}
	if record.state == GateCommitted || record.state == GateAborted {
		return Gate{}, ErrStateConflict
	}

	record.state = GateAborted
	appendAudit(record, AuditAbort, "", b.nowLocked(), record.missingIDs())
	return record.gate(), nil
}

// GateState returns a copy of one publish gate.
func (b *ConfigPublishAckBarrier) GateState(publishID string) (Gate, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record, exists := b.publishes[publishID]
	if !exists {
		return Gate{}, false
	}
	return record.gate(), true
}

// Audit returns the append-only audit trail of one publish.
func (b *ConfigPublishAckBarrier) Audit(publishID string) []AuditEntry {
	b.mu.Lock()
	defer b.mu.Unlock()

	record, exists := b.publishes[publishID]
	if !exists {
		return nil
	}
	return cloneAuditEntries(record.audit)
}

// Snapshot serialises gates, bitmaps, missing lists and audit entries.
func (b *ConfigPublishAckBarrier) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	payload := snapshotPayload{
		FormatVersion: snapshotFormatVer,
		Required:      cloneStrings(b.requiredSubscribers),
		Gates:         make([]publishSnapshot, 0, len(b.publishes)),
	}

	for _, publishID := range sortedPublishIDs(b.publishes) {
		record := b.publishes[publishID]
		payload.Gates = append(payload.Gates, publishSnapshot{
			PublishID:   record.publishID,
			Version:     record.version,
			State:       record.state,
			Subscribers: cloneStrings(record.subscribers),
			AckBitmap:   cloneBool(record.ackBitmap),
			Frozen:      record.frozen,
			AckDeadline: record.ackDeadline,
			CommittedAt: record.committedAt,
			MissingList: cloneStrings(record.missingList),
			Audit:       cloneAuditEntries(record.audit),
		})
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode publish barrier snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the barrier content with a snapshot payload.
func (b *ConfigPublishAckBarrier) Restore(data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: %s", ErrBadSnapshot, err.Error())
	}
	if payload.FormatVersion != snapshotFormatVer {
		return badSnapshot("unsupported snapshot format version")
	}

	restored := make(map[string]*publishRecord, len(payload.Gates))
	for _, item := range payload.Gates {
		if strings.TrimSpace(item.PublishID) == "" || strings.TrimSpace(item.Version) == "" {
			return badSnapshot("snapshot contains an invalid publish identity")
		}
		if _, duplicate := restored[item.PublishID]; duplicate {
			return badSnapshot("snapshot contains a duplicate publish")
		}
		if !validGateState(item.State) {
			return badSnapshot("snapshot contains an unknown gate state")
		}

		subscribers := dedupeSubscribersPreserve(item.Subscribers)
		if len(subscribers) == 0 || len(subscribers) > hardMaxSubscribers {
			return badSnapshot("snapshot contains an invalid subscriber list")
		}

		var bitmap []bool
		if item.Frozen {
			if len(item.AckBitmap) != len(subscribers) {
				return badSnapshot("snapshot ack bitmap does not match subscribers")
			}
			bitmap = cloneBool(item.AckBitmap)
		} else if len(item.AckBitmap) != 0 {
			return badSnapshot("unfrozen snapshot has an ack bitmap")
		}

		switch item.State {
		case GatePrepared:
			if item.Frozen {
				return badSnapshot("prepared snapshot gate is frozen")
			}
		default:
			if !item.Frozen {
				return badSnapshot("non-prepared snapshot gate is not frozen")
			}
		}
		if item.State == GateWaitingAck && item.AckDeadline.IsZero() {
			return badSnapshot("waiting snapshot gate has no deadline")
		}

		missingList := canonicalSubscribers(item.MissingList)
		for _, subscriber := range missingList {
			if subscriberIndex(subscribers, subscriber) < 0 {
				return badSnapshot("snapshot missing list contains an unknown subscriber")
			}
		}

		restored[item.PublishID] = &publishRecord{
			publishID:   item.PublishID,
			version:     item.Version,
			state:       item.State,
			subscribers: subscribers,
			ackBitmap:   bitmap,
			frozen:      item.Frozen,
			ackDeadline: item.AckDeadline,
			committedAt: item.CommittedAt,
			missingList: missingList,
			audit:       cloneAuditEntries(item.Audit),
		}
	}

	b.publishes = restored
	b.requiredSubscribers = canonicalSubscribers(payload.Required)
	return nil
}
