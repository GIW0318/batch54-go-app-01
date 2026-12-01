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
	ErrInvalidNotify    = errors.New("invalid notification id")
	ErrInvalidChannel   = errors.New("invalid channel")
	ErrInvalidMessageID = errors.New("invalid channel message id")
	ErrInvalidAttemptID = errors.New("invalid attempt id")
	ErrAttemptExists    = errors.New("channel attempt already exists")
	ErrAttemptLimit     = errors.New("channel attempt limit reached")
	ErrMessageIDInUse   = errors.New("channel message id already bound")
	ErrInvalidReceipt   = errors.New("invalid receipt")
	ErrUnknownSource    = errors.New("unknown receipt source")
	ErrUnknownStatus    = errors.New("unknown receipt status")
	ErrNoEvidence       = errors.New("no evidence for channel message")
	ErrNoAttempts       = errors.New("no channel attempts for notification")
	ErrVerdictNotReady  = errors.New("notification verdict not ready to settle")
	ErrBadSnapshot      = errors.New("malformed reconciler snapshot")
)

// Receipt sources ordered from lowest to highest authority.
const (
	SourceCarrier = "carrier"
	SourceGateway = "gateway"
	SourceClient  = "client"
)

// Channel level receipt outcomes.
const (
	ReceiptDelivered = "delivered"
	ReceiptBounced   = "bounced"
	ReceiptFailed    = "failed"
)

// Notification level verdicts.
const (
	VerdictPending      = "pending"
	VerdictInsufficient = "insufficient_evidence"
	VerdictDelivered    = "delivered"
	VerdictFailed       = "failed"
	VerdictSettled      = "settled"
)

const (
	snapshotVersion               = 1
	queryReasonSettledLateReceipt = "settled_notification_late_authoritative_receipt"
)

// ReconcileConfig carries the per channel attempt limit.
type ReconcileConfig struct {
	MaxAttemptsPerChannel int
}

// ChannelAttempt is one delivery try of one notification on one channel.
type ChannelAttempt struct {
	NotifyID   string
	Channel    string
	AttemptID  string
	MessageID  string
	Token      string
	Superseded bool
	CreatedAt  time.Time
}

// Receipt is one channel receipt keyed by channel message id and event time.
type Receipt struct {
	NotifyID   string
	Channel    string
	MessageID  string
	AttemptID  string
	Source     string
	Status     string
	EventAt    time.Time
	ReceivedAt time.Time
	Attributed bool
}

// Evidence is one attributed receipt fact of a channel message.
type Evidence struct {
	NotifyID   string
	MessageID  string
	Source     string
	Status     string
	EventAt    time.Time
	ReceivedAt time.Time
}

// Resolution is the conflict decision outcome of one channel message.
type Resolution struct {
	NotifyID  string
	MessageID string
	Resolved  bool
	Status    string
	Source    string
	EventAt   time.Time
	Reason    string
}

// NotificationVerdict is the notification level conclusion recomputed from evidence.
type NotificationVerdict struct {
	NotifyID          string
	Status            string
	DeliveredChannels []string
	RetryChannels     []string
	Reason            string
	EvidenceCount     int
	Settled           bool
	ComputedAt        time.Time
}

// QueryTicket is a request for a human to settle an undecidable receipt conflict.
type QueryTicket struct {
	ID        string
	NotifyID  string
	MessageID string
	Reason    string
	OpenedAt  time.Time
}

type evidenceRecord struct {
	NotifyID   string
	Channel    string
	MessageID  string
	AttemptID  string
	Source     string
	Status     string
	EventAt    time.Time
	ReceivedAt time.Time
}

type snapshotPayload struct {
	Version  int                            `json:"version"`
	Clock    time.Time                      `json:"clock"`
	ClockSet bool                           `json:"clock_set"`
	Attempts []ChannelAttempt               `json:"attempts"`
	Receipts map[string][]Receipt           `json:"receipts"`
	Evidence []evidenceRecord               `json:"evidence"`
	Queries  []QueryTicket                  `json:"queries"`
	Verdicts map[string]NotificationVerdict `json:"verdicts"`
	QuerySeq int                            `json:"query_seq"`
}

type reconcilerState struct {
	clock          time.Time
	clockSet       bool
	attempts       []ChannelAttempt
	attemptIndex   map[string]int
	messageAttempt map[string]string
	receipts       map[string][]Receipt
	evidence       []evidenceRecord
	evidenceIndex  map[string][]int
	queries        []QueryTicket
	queryIndex     map[string]int
	querySeq       int
	verdicts       map[string]NotificationVerdict
}

// NotifyReceiptReconciler reconciles per channel receipts into one verdict.
type NotifyReceiptReconciler struct {
	mu    sync.Mutex
	cfg   ReconcileConfig
	state *reconcilerState
}

// NewNotifyReceiptReconciler builds an empty reconciler with the given limits.
func NewNotifyReceiptReconciler(cfg ReconcileConfig) *NotifyReceiptReconciler {
	return &NotifyReceiptReconciler{
		cfg:   cfg,
		state: newReconcilerState(),
	}
}

func newReconcilerState() *reconcilerState {
	return &reconcilerState{
		attemptIndex:   make(map[string]int),
		messageAttempt: make(map[string]string),
		receipts:       make(map[string][]Receipt),
		evidenceIndex:  make(map[string][]int),
		queryIndex:     make(map[string]int),
		verdicts:       make(map[string]NotificationVerdict),
	}
}

// Config returns the limits the reconciler was built with.
func (r *NotifyReceiptReconciler) Config() ReconcileConfig {
	return r.cfg
}

// SetNow moves the clock used for attempts, receipts and tickets.
func (r *NotifyReceiptReconciler) SetNow(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.state.clock = now
	r.state.clockSet = true
}

func (s *reconcilerState) now() time.Time {
	if s.clockSet && !s.clock.IsZero() {
		return s.clock
	}
	return time.Now()
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func messageKey(notifyID, messageID string) string {
	return notifyID + "\x00" + messageID
}

func validSource(source string) bool {
	return source == SourceCarrier || source == SourceGateway || source == SourceClient
}

func validStatus(status string) bool {
	return status == ReceiptDelivered || status == ReceiptBounced || status == ReceiptFailed
}

func authoritativeSource(source string) bool {
	return source == SourceCarrier || source == SourceGateway
}

// sourceAuthority returns a total order. Carrier receipts are the strongest
// channel fact, gateway receipts are next, and client receipts are weakest.
func sourceAuthority(source string) int {
	switch source {
	case SourceCarrier:
		return 3
	case SourceGateway:
		return 2
	case SourceClient:
		return 1
	default:
		return 0
	}
}

func sortedChannelSet(channels map[string]struct{}) []string {
	result := make([]string, 0, len(channels))
	for channel := range channels {
		result = append(result, channel)
	}
	sort.Strings(result)
	return result
}

func cloneVerdict(verdict NotificationVerdict) NotificationVerdict {
	verdict.DeliveredChannels = append([]string(nil), verdict.DeliveredChannels...)
	verdict.RetryChannels = append([]string(nil), verdict.RetryChannels...)
	return verdict
}

func sameReceiptFact(first, second Receipt) bool {
	return first.NotifyID == second.NotifyID &&
		first.Channel == second.Channel &&
		first.MessageID == second.MessageID &&
		first.Source == second.Source &&
		first.Status == second.Status &&
		first.EventAt.Equal(second.EventAt)
}

func (s *reconcilerState) evidenceForMessage(key string) []evidenceRecord {
	indexes := s.evidenceIndex[key]
	result := make([]evidenceRecord, 0, len(indexes))
	for _, index := range indexes {
		result = append(result, s.evidence[index])
	}
	return result
}

func (s *reconcilerState) ensureQueryLocked(notifyID, messageID, reason string) QueryTicket {
	key := messageKey(notifyID, messageID)
	if index, exists := s.queryIndex[key]; exists {
		return s.queries[index]
	}

	s.querySeq++
	ticket := QueryTicket{
		ID:        fmt.Sprintf("query-%d", s.querySeq),
		NotifyID:  notifyID,
		MessageID: messageID,
		Reason:    reason,
		OpenedAt:  s.now(),
	}
	s.queries = append(s.queries, ticket)
	s.queryIndex[key] = len(s.queries) - 1
	return ticket
}

// RegisterAttempt binds one channel message id to a notification attempt.
func (r *NotifyReceiptReconciler) RegisterAttempt(notifyID, channel, attemptID, messageID, token string) (ChannelAttempt, error) {
	notifyID = strings.TrimSpace(notifyID)
	channel = strings.TrimSpace(channel)
	attemptID = strings.TrimSpace(attemptID)
	messageID = strings.TrimSpace(messageID)

	if notifyID == "" {
		return ChannelAttempt{}, ErrInvalidNotify
	}
	if channel == "" {
		return ChannelAttempt{}, ErrInvalidChannel
	}
	if attemptID == "" {
		return ChannelAttempt{}, ErrInvalidAttemptID
	}
	if messageID == "" {
		return ChannelAttempt{}, ErrInvalidMessageID
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	state := r.state
	if _, exists := state.attemptIndex[attemptID]; exists {
		return ChannelAttempt{}, ErrAttemptExists
	}

	messageBinding := messageKey(notifyID, messageID)
	if _, exists := state.messageAttempt[messageBinding]; exists {
		return ChannelAttempt{}, ErrMessageIDInUse
	}

	channelAttempts := 0
	for _, attempt := range state.attempts {
		if attempt.NotifyID == notifyID && attempt.Channel == channel {
			channelAttempts++
		}
	}
	if r.cfg.MaxAttemptsPerChannel <= 0 || channelAttempts >= r.cfg.MaxAttemptsPerChannel {
		return ChannelAttempt{}, ErrAttemptLimit
	}

	for index := range state.attempts {
		attempt := &state.attempts[index]
		if attempt.NotifyID == notifyID && attempt.Channel == channel {
			attempt.Superseded = true
		}
	}

	attempt := ChannelAttempt{
		NotifyID:  notifyID,
		Channel:   channel,
		AttemptID: attemptID,
		MessageID: messageID,
		Token:     token,
		CreatedAt: state.now(),
	}
	state.attempts = append(state.attempts, attempt)
	state.attemptIndex[attemptID] = len(state.attempts) - 1
	state.messageAttempt[messageBinding] = attemptID

	return attempt, nil
}

// SubmitReceipt records one receipt and attributes it by channel message id.
func (r *NotifyReceiptReconciler) SubmitReceipt(receipt Receipt) (Receipt, error) {
	if !validSource(receipt.Source) {
		return Receipt{}, ErrUnknownSource
	}
	if !validStatus(receipt.Status) {
		return Receipt{}, ErrUnknownStatus
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	state := r.state
	stored := receipt
	stored.NotifyID = strings.TrimSpace(receipt.NotifyID)
	stored.Channel = strings.TrimSpace(receipt.Channel)
	stored.MessageID = strings.TrimSpace(receipt.MessageID)
	stored.AttemptID = ""
	stored.Attributed = false
	if stored.ReceivedAt.IsZero() {
		stored.ReceivedAt = state.now()
	}

	existingReceipts := state.receipts[stored.NotifyID]
	for _, existing := range existingReceipts {
		if sameReceiptFact(existing, stored) {
			return existing, nil
		}
	}

	attemptID := ""
	attributed := false
	if boundAttemptID, exists := state.messageAttempt[messageKey(stored.NotifyID, stored.MessageID)]; exists {
		if attemptIndex, ok := state.attemptIndex[boundAttemptID]; ok {
			attempt := state.attempts[attemptIndex]
			if stored.Channel == "" || stored.Channel == attempt.Channel {
				attemptID = attempt.AttemptID
				attributed = true
				if stored.Channel == "" {
					stored.Channel = attempt.Channel
				}
			}
		}
	}

	stored.AttemptID = attemptID
	stored.Attributed = attributed
	state.receipts[stored.NotifyID] = append(existingReceipts, stored)

	if attributed {
		record := evidenceRecord{
			NotifyID:   stored.NotifyID,
			Channel:    stored.Channel,
			MessageID:  stored.MessageID,
			AttemptID:  stored.AttemptID,
			Source:     stored.Source,
			Status:     stored.Status,
			EventAt:    stored.EventAt,
			ReceivedAt: stored.ReceivedAt,
		}
		state.evidence = append(state.evidence, record)
		evidenceIndex := len(state.evidence) - 1
		messageIndexKey := messageKey(stored.NotifyID, stored.MessageID)
		state.evidenceIndex[messageIndexKey] = append(state.evidenceIndex[messageIndexKey], evidenceIndex)

		records := state.evidenceForMessage(messageIndexKey)
		if _, conflict := resolveMessageEvidence(stored.NotifyID, stored.MessageID, records); conflict {
			state.ensureQueryLocked(stored.NotifyID, stored.MessageID, VerdictInsufficient)
		}

		if settled, exists := state.verdicts[stored.NotifyID]; exists && settled.Settled && authoritativeSource(stored.Source) {
			state.ensureQueryLocked(stored.NotifyID, stored.MessageID, queryReasonSettledLateReceipt)
		}
	}

	return stored, nil
}

// Attempts lists the channel attempts of a notification.
func (r *NotifyReceiptReconciler) Attempts(notifyID string) ([]ChannelAttempt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	result := make([]ChannelAttempt, 0)
	for _, attempt := range r.state.attempts {
		if attempt.NotifyID == strings.TrimSpace(notifyID) {
			result = append(result, attempt)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Channel != result[j].Channel {
			return result[i].Channel < result[j].Channel
		}
		return result[i].AttemptID < result[j].AttemptID
	})
	return result, nil
}

// Receipts lists the submitted receipts of a notification in receipt order.
func (r *NotifyReceiptReconciler) Receipts(notifyID string) ([]Receipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	stored := r.state.receipts[strings.TrimSpace(notifyID)]
	result := make([]Receipt, len(stored))
	copy(result, stored)
	return result, nil
}

// resolveMessageEvidence applies source authority and earlier event time.
// A decisive authority/time slot containing opposite statuses is unresolved.
func resolveMessageEvidence(notifyID, messageID string, records []evidenceRecord) (Resolution, bool) {
	base := Resolution{NotifyID: notifyID, MessageID: messageID}
	if len(records) == 0 {
		return base, false
	}

	highestAuthority := 0
	for _, record := range records {
		if authority := sourceAuthority(record.Source); authority > highestAuthority {
			highestAuthority = authority
		}
	}

	topAuthority := make([]evidenceRecord, 0)
	for _, record := range records {
		if sourceAuthority(record.Source) == highestAuthority {
			topAuthority = append(topAuthority, record)
		}
	}

	earliestEvent := topAuthority[0].EventAt
	for _, record := range topAuthority[1:] {
		if record.EventAt.Before(earliestEvent) {
			earliestEvent = record.EventAt
		}
	}

	decisiveSlot := make([]evidenceRecord, 0)
	for _, record := range topAuthority {
		if record.EventAt.Equal(earliestEvent) {
			decisiveSlot = append(decisiveSlot, record)
		}
	}

	statuses := make(map[string]struct{})
	for _, record := range decisiveSlot {
		statuses[record.Status] = struct{}{}
	}
	if len(statuses) > 1 {
		base.Resolved = false
		base.Reason = VerdictInsufficient
		return base, true
	}

	winner := decisiveSlot[0]
	base.Resolved = true
	base.Status = winner.Status
	base.Source = winner.Source
	base.EventAt = winner.EventAt
	return base, false
}

// ResolveConflict decides one channel message from its evidence set.
func (r *NotifyReceiptReconciler) ResolveConflict(notifyID, messageID string) (Resolution, error) {
	notifyID = strings.TrimSpace(notifyID)
	messageID = strings.TrimSpace(messageID)
	if notifyID == "" {
		return Resolution{}, ErrInvalidNotify
	}
	if messageID == "" {
		return Resolution{}, ErrInvalidMessageID
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	key := messageKey(notifyID, messageID)
	records := r.state.evidenceForMessage(key)
	if len(records) == 0 {
		return Resolution{}, ErrNoEvidence
	}

	resolution, conflict := resolveMessageEvidence(notifyID, messageID, records)
	if conflict {
		r.state.ensureQueryLocked(notifyID, messageID, VerdictInsufficient)
	}
	return resolution, nil
}

func (r *NotifyReceiptReconciler) recomputeLocked(notifyID string) NotificationVerdict {
	state := r.state
	verdict := NotificationVerdict{
		NotifyID:          notifyID,
		DeliveredChannels: []string{},
		RetryChannels:     []string{},
		ComputedAt:        state.now(),
	}

	activeAttempts := make([]ChannelAttempt, 0)
	for _, attempt := range state.attempts {
		if attempt.NotifyID == notifyID && !attempt.Superseded {
			activeAttempts = append(activeAttempts, attempt)
		}
	}

	deliveredChannels := make(map[string]struct{})
	retryChannels := make(map[string]struct{})
	hasConflict := false
	activeEvidenceCount := 0
	allAttemptsFailed := len(activeAttempts) > 0

	for _, attempt := range activeAttempts {
		key := messageKey(notifyID, attempt.MessageID)
		allRecords := state.evidenceForMessage(key)
		records := make([]evidenceRecord, 0, len(allRecords))
		for _, record := range allRecords {
			if record.AttemptID == attempt.AttemptID {
				records = append(records, record)
			}
		}

		activeEvidenceCount += len(records)
		if len(records) == 0 {
			allAttemptsFailed = false
			continue
		}

		resolution, conflict := resolveMessageEvidence(notifyID, attempt.MessageID, records)
		if conflict {
			hasConflict = true
			allAttemptsFailed = false
			state.ensureQueryLocked(notifyID, attempt.MessageID, VerdictInsufficient)
			continue
		}

		if resolution.Status == ReceiptDelivered {
			deliveredChannels[attempt.Channel] = struct{}{}
		} else {
			retryChannels[attempt.Channel] = struct{}{}
		}
	}

	verdict.EvidenceCount = activeEvidenceCount
	verdict.DeliveredChannels = sortedChannelSet(deliveredChannels)
	verdict.RetryChannels = sortedChannelSet(retryChannels)

	if hasConflict {
		verdict.Status = VerdictInsufficient
		verdict.Reason = VerdictInsufficient
		return verdict
	}
	if activeEvidenceCount == 0 {
		verdict.Status = VerdictPending
		verdict.Reason = "awaiting_receipt"
		return verdict
	}
	if len(deliveredChannels) > 0 {
		verdict.Status = VerdictDelivered
		return verdict
	}
	if allAttemptsFailed {
		verdict.Status = VerdictFailed
		verdict.Reason = "all_active_attempts_failed"
		return verdict
	}

	verdict.Status = VerdictPending
	verdict.Reason = "awaiting_evidence"
	return verdict
}

// RecomputeVerdict derives the notification verdict from all channel evidence.
func (r *NotifyReceiptReconciler) RecomputeVerdict(notifyID string) (NotificationVerdict, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.recomputeLocked(strings.TrimSpace(notifyID)), nil
}

// OpenQuery opens a query ticket for an undecidable record.
func (r *NotifyReceiptReconciler) OpenQuery(notifyID, messageID, reason string) (QueryTicket, error) {
	notifyID = strings.TrimSpace(notifyID)
	messageID = strings.TrimSpace(messageID)
	if notifyID == "" {
		return QueryTicket{}, ErrInvalidNotify
	}
	if messageID == "" {
		return QueryTicket{}, ErrInvalidMessageID
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.ensureQueryLocked(notifyID, messageID, reason), nil
}

// Queries lists the opened query tickets.
func (r *NotifyReceiptReconciler) Queries() []QueryTicket {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]QueryTicket(nil), r.state.queries...)
}

// Reconcile settles a verdict that is ready and keeps it settled.
func (r *NotifyReceiptReconciler) Reconcile(notifyID string) (NotificationVerdict, error) {
	notifyID = strings.TrimSpace(notifyID)

	r.mu.Lock()
	defer r.mu.Unlock()

	state := r.state
	if settled, exists := state.verdicts[notifyID]; exists {
		return cloneVerdict(settled), nil
	}

	current := r.recomputeLocked(notifyID)
	if current.Status != VerdictDelivered && current.Status != VerdictFailed {
		return NotificationVerdict{}, ErrVerdictNotReady
	}

	settled := current
	settled.Status = VerdictSettled
	settled.Settled = true
	settled.ComputedAt = state.now()
	state.verdicts[notifyID] = settled

	return cloneVerdict(settled), nil
}

// GetVerdict returns the current verdict of a notification.
func (r *NotifyReceiptReconciler) GetVerdict(notifyID string) (NotificationVerdict, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	verdict, exists := r.state.verdicts[strings.TrimSpace(notifyID)]
	if !exists {
		return NotificationVerdict{}, false
	}
	return cloneVerdict(verdict), true
}

func (r *NotifyReceiptReconciler) snapshotPayloadLocked() snapshotPayload {
	state := r.state

	receipts := make(map[string][]Receipt, len(state.receipts))
	for notifyID, list := range state.receipts {
		receipts[notifyID] = append([]Receipt(nil), list...)
	}

	verdicts := make(map[string]NotificationVerdict, len(state.verdicts))
	for notifyID, verdict := range state.verdicts {
		verdicts[notifyID] = cloneVerdict(verdict)
	}

	return snapshotPayload{
		Version:  snapshotVersion,
		Clock:    state.clock,
		ClockSet: state.clockSet,
		Attempts: append([]ChannelAttempt(nil), state.attempts...),
		Receipts: receipts,
		Evidence: append([]evidenceRecord(nil), state.evidence...),
		Queries:  append([]QueryTicket(nil), state.queries...),
		Verdicts: verdicts,
		QuerySeq: state.querySeq,
	}
}

// Snapshot serialises the reconciler contents for recovery.
func (r *NotifyReceiptReconciler) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	payload := r.snapshotPayloadLocked()
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("%w: encode snapshot: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

func stateFromSnapshot(payload snapshotPayload) (*reconcilerState, error) {
	if payload.Version != snapshotVersion {
		return nil, errors.New("unsupported snapshot version")
	}

	state := newReconcilerState()
	state.clock = payload.Clock
	state.clockSet = payload.ClockSet
	state.querySeq = payload.QuerySeq
	state.attempts = append([]ChannelAttempt(nil), payload.Attempts...)

	for index, attempt := range state.attempts {
		if isBlank(attempt.NotifyID) || isBlank(attempt.Channel) || isBlank(attempt.AttemptID) || isBlank(attempt.MessageID) {
			return nil, errors.New("blank attempt identity")
		}
		if _, exists := state.attemptIndex[attempt.AttemptID]; exists {
			return nil, errors.New("duplicate attempt identity")
		}
		state.attemptIndex[attempt.AttemptID] = index

		binding := messageKey(attempt.NotifyID, attempt.MessageID)
		if _, exists := state.messageAttempt[binding]; exists {
			return nil, errors.New("duplicate message binding")
		}
		state.messageAttempt[binding] = attempt.AttemptID
	}

	for notifyID, list := range payload.Receipts {
		copied := make([]Receipt, 0, len(list))
		for _, receipt := range list {
			if !validSource(receipt.Source) || !validStatus(receipt.Status) {
				return nil, errors.New("invalid receipt source or status")
			}
			if receipt.NotifyID != notifyID {
				return nil, errors.New("receipt notification key mismatch")
			}
			if receipt.Attributed {
				attemptIndex, exists := state.attemptIndex[receipt.AttemptID]
				if !exists {
					return nil, errors.New("attributed receipt has unknown attempt")
				}
				attempt := state.attempts[attemptIndex]
				if attempt.NotifyID != receipt.NotifyID || attempt.MessageID != receipt.MessageID {
					return nil, errors.New("receipt attribution mismatch")
				}
			} else if receipt.AttemptID != "" {
				return nil, errors.New("unattributed receipt has attempt id")
			}
			copied = append(copied, receipt)
		}
		state.receipts[notifyID] = copied
	}

	evidenceIdentities := make(map[string]struct{})
	for index, record := range payload.Evidence {
		if isBlank(record.NotifyID) || isBlank(record.Channel) || isBlank(record.MessageID) || isBlank(record.AttemptID) {
			return nil, errors.New("blank evidence identity")
		}
		if !validSource(record.Source) || !validStatus(record.Status) {
			return nil, errors.New("invalid evidence source or status")
		}
		attemptIndex, exists := state.attemptIndex[record.AttemptID]
		if !exists {
			return nil, errors.New("evidence has unknown attempt")
		}
		attempt := state.attempts[attemptIndex]
		if attempt.NotifyID != record.NotifyID || attempt.Channel != record.Channel || attempt.MessageID != record.MessageID {
			return nil, errors.New("evidence attribution mismatch")
		}

		identity := strings.Join([]string{
			record.NotifyID,
			record.Channel,
			record.MessageID,
			record.AttemptID,
			record.Source,
			record.Status,
			record.EventAt.UTC().Format(time.RFC3339Nano),
		}, "\x00")
		if _, exists := evidenceIdentities[identity]; exists {
			return nil, errors.New("duplicate evidence identity")
		}
		evidenceIdentities[identity] = struct{}{}

		state.evidence = append(state.evidence, record)
		key := messageKey(record.NotifyID, record.MessageID)
		state.evidenceIndex[key] = append(state.evidenceIndex[key], index)
	}

	queryIDs := make(map[string]struct{})
	for index, ticket := range payload.Queries {
		if ticket.ID == "" || isBlank(ticket.NotifyID) || isBlank(ticket.MessageID) {
			return nil, errors.New("blank query identity")
		}
		if _, exists := queryIDs[ticket.ID]; exists {
			return nil, errors.New("duplicate query id")
		}
		queryIDs[ticket.ID] = struct{}{}

		key := messageKey(ticket.NotifyID, ticket.MessageID)
		if _, exists := state.queryIndex[key]; exists {
			return nil, errors.New("duplicate query for message")
		}
		state.queries = append(state.queries, ticket)
		state.queryIndex[key] = index
	}
	if state.querySeq < len(state.queries) {
		state.querySeq = len(state.queries)
	}

	for notifyID, verdict := range payload.Verdicts {
		if notifyID == "" || verdict.NotifyID != notifyID || !verdict.Settled || verdict.Status != VerdictSettled {
			return nil, errors.New("invalid settled verdict")
		}
		state.verdicts[notifyID] = cloneVerdict(verdict)
	}

	return state, nil
}

// Restore replaces the reconciler contents with a snapshot payload.
func (r *NotifyReceiptReconciler) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	restoredState, err := stateFromSnapshot(payload)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	r.mu.Lock()
	r.state = restoredState
	r.mu.Unlock()
	return nil
}
