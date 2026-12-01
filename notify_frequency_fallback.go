package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidRequest  = errors.New("invalid notify request")
	ErrUnknownCategory = errors.New("unknown notify category")
	ErrDecisionMissing = errors.New("notify decision not found")
	ErrStateConflict   = errors.New("notify decision state conflict")
	ErrDigestFull      = errors.New("digest capacity reached")
	ErrPreemptLimit    = errors.New("preemption ratio limit reached")
	ErrNoVictim        = errors.New("no normal notification to preempt")
	ErrBadSnapshot     = errors.New("malformed notify snapshot")
)

const (
	ActionSend     = "send"
	ActionFallback = "fallback"
	ActionDigest   = "digest"
	ActionDefer    = "defer"
	ActionAbandon  = "abandon"
)

const (
	StatusDecided   = "decided"
	StatusDelivered = "delivered"
	StatusAbandoned = "abandoned"
)

const (
	PriorityNormal = "normal"
	PriorityHigh   = "high"
)

const (
	reasonWithinLimit       = "category quota available"
	reasonLimitReached      = "category frequency limit reached"
	reasonChainExhausted    = "fallback chain exhausted"
	reasonDigestUnavailable = "digest disabled or full"
	reasonPreempted         = "preempted"
	reasonMaxDefer          = "maximum defer windows exceeded"
	reasonFallbackFailed    = "fallback delivery failed"
	reasonAbandoned         = "notification abandoned"
)

const defaultWindowSeconds = 60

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

type NotifyRequest struct {
	NotifyID    string
	RecipientID string
	Category    string
	Channel     string
	Priority    string
}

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

type DigestEntry struct {
	RecipientID string
	Window      int
	Items       []string
}

type DeferEntry struct {
	NotifyID    string
	RecipientID string
	Category    string
	Channel     string
	Window      int
	Reason      string
	DeferredAt  time.Time
}

type usageKey struct {
	recipientID string
	category    string
	window      int
}

type digestKey struct {
	recipientID string
	window      int
}

type channelWindowKey struct {
	channel string
	window  int
}

type deferTrack struct {
	FirstWindow int `json:"first_window"`
	Rounds      int `json:"rounds"`
}

type snapshotUsage struct {
	RecipientID string `json:"recipient_id"`
	Category    string `json:"category"`
	Window      int    `json:"window"`
	Count       int    `json:"count"`
}

type snapshotPreemptUsage struct {
	Channel string `json:"channel"`
	Window  int    `json:"window"`
	Count   int    `json:"count"`
}

type routerSnapshot struct {
	Version       int                      `json:"version"`
	Now           time.Time                `json:"now"`
	Decisions     []FallbackDecision       `json:"decisions"`
	DecisionOrder []string                 `json:"decision_order"`
	Requests      map[string]NotifyRequest `json:"requests"`
	Usage         []snapshotUsage          `json:"usage"`
	Digests       []DigestEntry            `json:"digests"`
	Deferred      []DeferEntry             `json:"deferred"`
	DeferredOrder []string                 `json:"deferred_order"`
	DeferTracks   map[string]deferTrack    `json:"defer_tracks"`
	PreemptUsage  []snapshotPreemptUsage   `json:"preempt_usage"`
	Preemptors    map[string][]DeferEntry  `json:"preemptors"`
}

type NotifyFrequencyFallback struct {
	mu sync.Mutex

	cfg NotifyConfig
	now time.Time

	decisions     map[string]FallbackDecision
	requests      map[string]NotifyRequest
	decisionOrder []string

	usage   map[usageKey]int
	digests map[digestKey]*DigestEntry

	deferred      map[string]DeferEntry
	deferredOrder []string
	deferTracks   map[string]deferTrack

	preemptUsage map[channelWindowKey]int
	preemptors   map[string][]DeferEntry
}

func NewNotifyFrequencyFallback(cfg NotifyConfig) *NotifyFrequencyFallback {
	return &NotifyFrequencyFallback{
		cfg:          cfg,
		decisions:    make(map[string]FallbackDecision),
		requests:     make(map[string]NotifyRequest),
		usage:        make(map[usageKey]int),
		digests:      make(map[digestKey]*DigestEntry),
		deferred:     make(map[string]DeferEntry),
		deferTracks:  make(map[string]deferTrack),
		preemptUsage: make(map[channelWindowKey]int),
		preemptors:   make(map[string][]DeferEntry),
	}
}

func (n *NotifyFrequencyFallback) Config() NotifyConfig {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg
}

func (n *NotifyFrequencyFallback) SetNow(now time.Time) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.now = now
}

func (n *NotifyFrequencyFallback) ensureLocked() {
	if n.decisions == nil {
		n.decisions = make(map[string]FallbackDecision)
	}
	if n.requests == nil {
		n.requests = make(map[string]NotifyRequest)
	}
	if n.usage == nil {
		n.usage = make(map[usageKey]int)
	}
	if n.digests == nil {
		n.digests = make(map[digestKey]*DigestEntry)
	}
	if n.deferred == nil {
		n.deferred = make(map[string]DeferEntry)
	}
	if n.deferTracks == nil {
		n.deferTracks = make(map[string]deferTrack)
	}
	if n.preemptUsage == nil {
		n.preemptUsage = make(map[channelWindowKey]int)
	}
	if n.preemptors == nil {
		n.preemptors = make(map[string][]DeferEntry)
	}
}

func (n *NotifyFrequencyFallback) clockLocked() time.Time {
	if n.now.IsZero() {
		return time.Now().UTC()
	}
	return n.now
}

func windowAt(now time.Time, windowSeconds int) int {
	if windowSeconds <= 0 {
		windowSeconds = defaultWindowSeconds
	}
	return int(now.Unix() / int64(windowSeconds))
}

func normalizeRequest(cfg NotifyConfig, req NotifyRequest) (NotifyRequest, error) {
	req.NotifyID = strings.TrimSpace(req.NotifyID)
	req.RecipientID = strings.TrimSpace(req.RecipientID)
	req.Category = strings.TrimSpace(req.Category)
	req.Channel = strings.TrimSpace(req.Channel)
	req.Priority = strings.TrimSpace(req.Priority)

	if req.NotifyID == "" || req.RecipientID == "" || req.Category == "" || req.Channel == "" {
		return req, ErrInvalidRequest
	}
	if _, ok := cfg.CategoryLimits[req.Category]; !ok {
		return req, ErrUnknownCategory
	}
	if req.Priority == "" {
		req.Priority = PriorityNormal
	}
	return req, nil
}

func cloneDigestEntry(entry DigestEntry) DigestEntry {
	if entry.Items != nil {
		entry.Items = append([]string(nil), entry.Items...)
	}
	return entry
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func (n *NotifyFrequencyFallback) digestContainsLocked(recipientID string, window int, notifyID string) bool {
	entry := n.digests[digestKey{recipientID: recipientID, window: window}]
	if entry == nil {
		return false
	}
	return containsString(entry.Items, notifyID)
}

func (n *NotifyFrequencyFallback) digestCountLocked(recipientID string, window int) int {
	entry := n.digests[digestKey{recipientID: recipientID, window: window}]
	if entry == nil {
		return 0
	}
	return len(entry.Items)
}

func (n *NotifyFrequencyFallback) digestAvailableLocked(recipientID string, window int, excludeNotifyID string) bool {
	if !n.cfg.DigestEnabled || n.cfg.DigestCapacity <= 0 {
		return false
	}

	count := n.digestCountLocked(recipientID, window)
	for notifyID, decision := range n.decisions {
		if notifyID == excludeNotifyID || decision.Action != ActionDigest || decision.Status == StatusAbandoned {
			continue
		}
		if decision.RecipientID != recipientID || decision.Window != window {
			continue
		}
		if n.digestContainsLocked(recipientID, window, notifyID) {
			continue
		}
		count++
	}
	return count < n.cfg.DigestCapacity
}

func (n *NotifyFrequencyFallback) addDigestItemLocked(recipientID string, window int, notifyID string) DigestEntry {
	key := digestKey{recipientID: recipientID, window: window}
	entry := n.digests[key]
	if entry == nil {
		entry = &DigestEntry{RecipientID: recipientID, Window: window}
		n.digests[key] = entry
	}
	if !containsString(entry.Items, notifyID) {
		entry.Items = append(entry.Items, notifyID)
	}
	return cloneDigestEntry(*entry)
}

func (n *NotifyFrequencyFallback) removeDigestItemLocked(recipientID string, window int, notifyID string) {
	key := digestKey{recipientID: recipientID, window: window}
	entry := n.digests[key]
	if entry == nil {
		return
	}
	filtered := make([]string, 0, len(entry.Items))
	for _, item := range entry.Items {
		if item != notifyID {
			filtered = append(filtered, item)
		}
	}
	entry.Items = filtered
	if len(entry.Items) == 0 {
		delete(n.digests, key)
	}
}

func (n *NotifyFrequencyFallback) dispositionLocked(req NotifyRequest, window int, decidedAt time.Time) FallbackDecision {
	decision := FallbackDecision{
		NotifyID:    req.NotifyID,
		RecipientID: req.RecipientID,
		Category:    req.Category,
		Channel:     req.Channel,
		Window:      window,
		Action:      ActionSend,
		Status:      StatusDecided,
		Reason:      reasonWithinLimit,
		Priority:    req.Priority,
		DecidedAt:   decidedAt,
	}

	limit := n.cfg.CategoryLimits[req.Category]
	used := n.usage[usageKey{recipientID: req.RecipientID, category: req.Category, window: window}]
	if used < limit {
		return decision
	}

	decision.Reason = fmt.Sprintf("%s: %s/%s window %d usage %d/%d", reasonLimitReached, req.RecipientID, req.Category, window, used, limit)
	for _, channel := range n.cfg.FallbackChains[req.Category] {
		candidate := strings.TrimSpace(channel)
		if candidate == "" || candidate == req.Channel {
			continue
		}
		decision.Action = ActionFallback
		decision.Channel = candidate
		decision.Reason = fmt.Sprintf("%s: skip original channel %s and choose %s", reasonLimitReached, req.Channel, candidate)
		return decision
	}

	digestAvailable := n.digestAvailableLocked(req.RecipientID, window, "")
	if digestAvailable && n.cfg.MaxDeferWindows != 1 {
		decision.Action = ActionDigest
		decision.Channel = ActionDigest
		decision.Reason = reasonChainExhausted + "; digest has capacity"
		return decision
	}

	decision.Action = ActionDefer
	decision.Channel = req.Channel
	if digestAvailable {
		decision.Reason = reasonChainExhausted + "; short defer horizon routes through deferred queue"
	} else {
		decision.Reason = reasonChainExhausted + "; " + reasonDigestUnavailable
	}
	return decision
}

func (n *NotifyFrequencyFallback) evaluateLocked(req NotifyRequest) FallbackDecision {
	if decision, ok := n.decisions[req.NotifyID]; ok {
		return decision
	}

	now := n.clockLocked()
	window := windowAt(now, n.cfg.WindowSeconds)
	decision := n.dispositionLocked(req, window, now)

	n.decisions[req.NotifyID] = decision
	n.requests[req.NotifyID] = req
	n.decisionOrder = append(n.decisionOrder, req.NotifyID)
	if decision.Action == ActionSend {
		key := usageKey{recipientID: req.RecipientID, category: req.Category, window: window}
		n.usage[key]++
	}
	return decision
}

func (n *NotifyFrequencyFallback) removeDeferredQueueLocked(notifyID string) {
	delete(n.deferred, notifyID)
	for index, queuedID := range n.deferredOrder {
		if queuedID == notifyID {
			n.deferredOrder = append(n.deferredOrder[:index], n.deferredOrder[index+1:]...)
			break
		}
	}
}

func (n *NotifyFrequencyFallback) enqueueDeferredLocked(decision FallbackDecision, reason string, deferredAt time.Time) DeferEntry {
	entry := DeferEntry{
		NotifyID:    decision.NotifyID,
		RecipientID: decision.RecipientID,
		Category:    decision.Category,
		Channel:     decision.Channel,
		Window:      decision.Window,
		Reason:      reason,
		DeferredAt:  deferredAt,
	}
	n.deferred[entry.NotifyID] = entry
	if !containsString(n.deferredOrder, entry.NotifyID) {
		n.deferredOrder = append(n.deferredOrder, entry.NotifyID)
	}
	return entry
}

func preemptLimit(channelBudget int, ratio float64) int {
	if channelBudget <= 0 || ratio <= 0 {
		return 0
	}
	return int(math.Floor(float64(channelBudget)*ratio + 1e-12))
}

func (n *NotifyFrequencyFallback) Evaluate(req NotifyRequest) (FallbackDecision, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.ensureLocked()

	normalized, err := normalizeRequest(n.cfg, req)
	if err != nil {
		return FallbackDecision{}, err
	}
	return n.evaluateLocked(normalized), nil
}

func (n *NotifyFrequencyFallback) ChooseFallback(req NotifyRequest) (FallbackDecision, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.ensureLocked()

	normalized, err := normalizeRequest(n.cfg, req)
	if err != nil {
		return FallbackDecision{}, err
	}
	return n.evaluateLocked(normalized), nil
}

func (n *NotifyFrequencyFallback) MergeIntoDigest(notifyID string) (DigestEntry, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.ensureLocked()

	decision, ok := n.decisions[notifyID]
	if !ok {
		return DigestEntry{}, ErrDecisionMissing
	}
	if decision.Action != ActionDigest || decision.Status == StatusAbandoned {
		return DigestEntry{}, ErrStateConflict
	}

	key := digestKey{recipientID: decision.RecipientID, window: decision.Window}
	entry := n.digests[key]
	if entry != nil && containsString(entry.Items, notifyID) {
		return cloneDigestEntry(*entry), nil
	}
	if n.cfg.DigestCapacity > 0 && entry != nil && len(entry.Items) >= n.cfg.DigestCapacity {
		return DigestEntry{}, ErrDigestFull
	}

	return n.addDigestItemLocked(decision.RecipientID, decision.Window, notifyID), nil
}

func (n *NotifyFrequencyFallback) Defer(notifyID string) (DeferEntry, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.ensureLocked()

	decision, ok := n.decisions[notifyID]
	if !ok {
		return DeferEntry{}, ErrDecisionMissing
	}
	if decision.Action != ActionDefer || decision.Status == StatusAbandoned {
		return DeferEntry{}, ErrStateConflict
	}
	if _, queued := n.deferred[notifyID]; queued {
		return DeferEntry{}, ErrStateConflict
	}

	entry := n.enqueueDeferredLocked(decision, decision.Reason, n.clockLocked())
	if _, tracked := n.deferTracks[notifyID]; !tracked {
		n.deferTracks[notifyID] = deferTrack{FirstWindow: decision.Window, Rounds: 1}
	}
	return entry, nil
}

func (n *NotifyFrequencyFallback) Preempt(notifyID string) ([]DeferEntry, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.ensureLocked()

	target, ok := n.decisions[notifyID]
	if !ok {
		return nil, ErrDecisionMissing
	}
	if target.Priority != PriorityHigh || target.Action != ActionSend || target.Status != StatusDecided {
		return nil, ErrStateConflict
	}

	if prior, ok := n.preemptors[notifyID]; ok && len(prior) > 0 {
		entries := make([]DeferEntry, len(prior))
		copy(entries, prior)
		return entries, nil
	}

	channel := strings.TrimSpace(target.Channel)
	key := channelWindowKey{channel: channel, window: target.Window}
	limit := preemptLimit(n.cfg.ChannelBudget[channel], n.cfg.PreemptRatio)
	if n.preemptUsage[key] >= limit {
		return nil, ErrPreemptLimit
	}

	var victimID string
	for _, candidateID := range n.decisionOrder {
		candidate := n.decisions[candidateID]
		if candidate.Action != ActionSend || candidate.Status != StatusDecided {
			continue
		}
		if candidate.Priority != PriorityNormal || candidate.Channel != channel || candidate.Window != target.Window {
			continue
		}
		victimID = candidateID
		break
	}
	if victimID == "" {
		return nil, ErrNoVictim
	}

	victim := n.decisions[victimID]
	victim.Action = ActionDefer
	victim.Status = StatusDecided
	victim.Reason = reasonPreempted
	n.decisions[victimID] = victim

	entry := n.enqueueDeferredLocked(victim, reasonPreempted, n.clockLocked())
	n.deferTracks[victimID] = deferTrack{FirstWindow: victim.Window, Rounds: 1}
	n.preemptUsage[key]++
	n.preemptors[notifyID] = []DeferEntry{entry}

	return []DeferEntry{entry}, nil
}

func (n *NotifyFrequencyFallback) ReevaluateDeferred(window int) ([]FallbackDecision, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.ensureLocked()

	queuedIDs := append([]string(nil), n.deferredOrder...)
	results := make([]FallbackDecision, 0, len(queuedIDs))
	now := n.clockLocked()

	for _, notifyID := range queuedIDs {
		entry, ok := n.deferred[notifyID]
		if !ok {
			continue
		}
		decision, ok := n.decisions[notifyID]
		if !ok {
			continue
		}

		request := n.requests[notifyID]
		if request.NotifyID == "" {
			request = NotifyRequest{
				NotifyID:    decision.NotifyID,
				RecipientID: decision.RecipientID,
				Category:    decision.Category,
				Channel:     decision.Channel,
				Priority:    decision.Priority,
			}
		}

		track, tracked := n.deferTracks[notifyID]
		if !tracked {
			track = deferTrack{FirstWindow: entry.Window, Rounds: 1}
		}

		n.removeDeferredQueueLocked(notifyID)
		age := window - track.FirstWindow
		expired := n.cfg.MaxDeferWindows >= 0 && age > n.cfg.MaxDeferWindows

		if expired {
			updated := decision
			updated.Window = window
			updated.DecidedAt = now
			if n.digestAvailableLocked(decision.RecipientID, window, notifyID) {
				updated.Action = ActionDigest
				updated.Channel = ActionDigest
				updated.Status = StatusDecided
				updated.Reason = fmt.Sprintf("%s after %d window(s); moved to digest", reasonMaxDefer, age)
				n.decisions[notifyID] = updated
				n.addDigestItemLocked(decision.RecipientID, window, notifyID)
			} else {
				updated.Action = ActionAbandon
				updated.Status = StatusAbandoned
				updated.Reason = fmt.Sprintf("%s after %d window(s); digest unavailable", reasonMaxDefer, age)
				n.decisions[notifyID] = updated
			}
			delete(n.deferTracks, notifyID)
			results = append(results, updated)
			continue
		}

		updated := n.dispositionLocked(request, window, now)
		if updated.Action == ActionSend {
			key := usageKey{recipientID: request.RecipientID, category: request.Category, window: window}
			n.usage[key]++
		}
		n.decisions[notifyID] = updated

		switch updated.Action {
		case ActionDefer:
			track.Rounds++
			n.deferTracks[notifyID] = track
			n.enqueueDeferredLocked(updated, updated.Reason, now)
		case ActionDigest:
			delete(n.deferTracks, notifyID)
			n.addDigestItemLocked(updated.RecipientID, updated.Window, notifyID)
		default:
			delete(n.deferTracks, notifyID)
		}

		results = append(results, updated)
	}

	return results, nil
}

func (n *NotifyFrequencyFallback) GetDecision(notifyID string) (FallbackDecision, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	decision, ok := n.decisions[notifyID]
	return decision, ok
}

func (n *NotifyFrequencyFallback) Usage(recipientID, category string, window int) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.usage[usageKey{recipientID: recipientID, category: category, window: window}]
}

func (n *NotifyFrequencyFallback) Digest(recipientID string, window int) DigestEntry {
	n.mu.Lock()
	defer n.mu.Unlock()
	entry := n.digests[digestKey{recipientID: recipientID, window: window}]
	if entry == nil {
		return DigestEntry{RecipientID: recipientID, Window: window}
	}
	return cloneDigestEntry(*entry)
}

func (n *NotifyFrequencyFallback) Deferred(window int) []DeferEntry {
	n.mu.Lock()
	defer n.mu.Unlock()

	entries := make([]DeferEntry, 0)
	for _, notifyID := range n.deferredOrder {
		entry, ok := n.deferred[notifyID]
		if !ok || entry.Window != window {
			continue
		}
		entries = append(entries, entry)
	}
	return entries
}

func (n *NotifyFrequencyFallback) Deliver(notifyID string) (FallbackDecision, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	decision, ok := n.decisions[notifyID]
	if !ok {
		return FallbackDecision{}, ErrDecisionMissing
	}
	if decision.Action != ActionSend && decision.Action != ActionFallback {
		return FallbackDecision{}, ErrStateConflict
	}
	if decision.Status == StatusDelivered || decision.Status == StatusAbandoned {
		return FallbackDecision{}, ErrStateConflict
	}

	decision.Status = StatusDelivered
	n.decisions[notifyID] = decision
	return decision, nil
}

func (n *NotifyFrequencyFallback) ReportDelivery(notifyID, reason string) (FallbackDecision, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	decision, ok := n.decisions[notifyID]
	if !ok {
		return FallbackDecision{}, ErrDecisionMissing
	}
	if decision.Action != ActionFallback || decision.Status == StatusDelivered || decision.Status == StatusAbandoned {
		return FallbackDecision{}, ErrStateConflict
	}

	failureReason := strings.TrimSpace(reason)
	if failureReason == "" {
		failureReason = "delivery failed"
	}

	failedChannel := decision.Channel
	request := n.requests[notifyID]
	if n.digestAvailableLocked(decision.RecipientID, decision.Window, notifyID) {
		decision.Action = ActionDigest
		decision.Channel = ActionDigest
		decision.Status = StatusDecided
		decision.Reason = fmt.Sprintf("%s on %s: %s; routed to digest", reasonFallbackFailed, failedChannel, failureReason)
	} else {
		decision.Action = ActionDefer
		if request.NotifyID != "" {
			decision.Channel = request.Channel
		}
		decision.Status = StatusDecided
		decision.Reason = fmt.Sprintf("%s on %s: %s; routed to defer", reasonFallbackFailed, failedChannel, failureReason)
	}

	n.decisions[notifyID] = decision
	return decision, nil
}

func (n *NotifyFrequencyFallback) Abandon(notifyID, reason string) (FallbackDecision, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	decision, ok := n.decisions[notifyID]
	if !ok {
		return FallbackDecision{}, ErrDecisionMissing
	}
	if decision.Action != ActionDefer && decision.Action != ActionDigest {
		return FallbackDecision{}, ErrStateConflict
	}
	if decision.Status == StatusDelivered || decision.Status == StatusAbandoned {
		return FallbackDecision{}, ErrStateConflict
	}

	abandonReason := strings.TrimSpace(reason)
	if abandonReason == "" {
		abandonReason = reasonAbandoned
	}

	if decision.Action == ActionDefer {
		n.removeDeferredQueueLocked(notifyID)
		delete(n.deferTracks, notifyID)
	}
	if decision.Action == ActionDigest {
		n.removeDigestItemLocked(decision.RecipientID, decision.Window, notifyID)
	}

	decision.Action = ActionAbandon
	decision.Status = StatusAbandoned
	decision.Reason = abandonReason
	n.decisions[notifyID] = decision
	return decision, nil
}

func (n *NotifyFrequencyFallback) buildSnapshotLocked() routerSnapshot {
	snapshot := routerSnapshot{
		Version:       1,
		Now:           n.now,
		DecisionOrder: append([]string(nil), n.decisionOrder...),
		Requests:      make(map[string]NotifyRequest, len(n.requests)),
		DeferredOrder: append([]string(nil), n.deferredOrder...),
		DeferTracks:   make(map[string]deferTrack, len(n.deferTracks)),
		Preemptors:    make(map[string][]DeferEntry, len(n.preemptors)),
	}

	seenDecisions := make(map[string]bool, len(n.decisions))
	for _, notifyID := range n.decisionOrder {
		decision, ok := n.decisions[notifyID]
		if !ok {
			continue
		}
		snapshot.Decisions = append(snapshot.Decisions, decision)
		seenDecisions[notifyID] = true
	}
	for notifyID, decision := range n.decisions {
		if seenDecisions[notifyID] {
			continue
		}
		snapshot.Decisions = append(snapshot.Decisions, decision)
	}

	for notifyID, request := range n.requests {
		snapshot.Requests[notifyID] = request
	}
	for key, count := range n.usage {
		snapshot.Usage = append(snapshot.Usage, snapshotUsage{
			RecipientID: key.recipientID,
			Category:    key.category,
			Window:      key.window,
			Count:       count,
		})
	}
	for _, entry := range n.digests {
		snapshot.Digests = append(snapshot.Digests, cloneDigestEntry(*entry))
	}
	for _, notifyID := range n.deferredOrder {
		if entry, ok := n.deferred[notifyID]; ok {
			snapshot.Deferred = append(snapshot.Deferred, entry)
		}
	}
	if len(snapshot.Deferred) == 0 {
		for _, entry := range n.deferred {
			snapshot.Deferred = append(snapshot.Deferred, entry)
		}
	}
	for notifyID, track := range n.deferTracks {
		snapshot.DeferTracks[notifyID] = track
	}
	for key, count := range n.preemptUsage {
		snapshot.PreemptUsage = append(snapshot.PreemptUsage, snapshotPreemptUsage{
			Channel: key.channel,
			Window:  key.window,
			Count:   count,
		})
	}
	for notifyID, entries := range n.preemptors {
		copied := make([]DeferEntry, len(entries))
		copy(copied, entries)
		snapshot.Preemptors[notifyID] = copied
	}

	return snapshot
}

func (n *NotifyFrequencyFallback) Snapshot() ([]byte, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.ensureLocked()

	data, err := json.Marshal(n.buildSnapshotLocked())
	if err != nil {
		return nil, fmt.Errorf("encode notify snapshot: %w", err)
	}
	return data, nil
}

func badSnapshot(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadSnapshot, fmt.Sprintf(format, args...))
}

func (n *NotifyFrequencyFallback) Restore(data []byte) error {
	var snapshot routerSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if snapshot.Version != 1 {
		return badSnapshot("unsupported version %d", snapshot.Version)
	}

	decisions := make(map[string]FallbackDecision, len(snapshot.Decisions))
	for _, decision := range snapshot.Decisions {
		if strings.TrimSpace(decision.NotifyID) == "" {
			return badSnapshot("decision has empty notify id")
		}
		if _, exists := decisions[decision.NotifyID]; exists {
			return badSnapshot("duplicate decision %s", decision.NotifyID)
		}
		decisions[decision.NotifyID] = decision
	}

	decisionOrder := append([]string(nil), snapshot.DecisionOrder...)
	if len(decisionOrder) == 0 {
		for _, decision := range snapshot.Decisions {
			decisionOrder = append(decisionOrder, decision.NotifyID)
		}
	}
	seenDecisionOrder := make(map[string]bool, len(decisionOrder))
	for _, notifyID := range decisionOrder {
		if _, ok := decisions[notifyID]; !ok {
			return badSnapshot("decision order references missing decision %s", notifyID)
		}
		if seenDecisionOrder[notifyID] {
			return badSnapshot("duplicate decision order %s", notifyID)
		}
		seenDecisionOrder[notifyID] = true
	}
	for notifyID := range decisions {
		if !seenDecisionOrder[notifyID] {
			decisionOrder = append(decisionOrder, notifyID)
		}
	}

	requests := make(map[string]NotifyRequest, len(snapshot.Requests))
	for notifyID, request := range snapshot.Requests {
		if _, ok := decisions[notifyID]; !ok {
			return badSnapshot("request references missing decision %s", notifyID)
		}
		requests[notifyID] = request
	}
	for notifyID, decision := range decisions {
		if _, ok := requests[notifyID]; ok {
			continue
		}
		requests[notifyID] = NotifyRequest{
			NotifyID:    decision.NotifyID,
			RecipientID: decision.RecipientID,
			Category:    decision.Category,
			Channel:     decision.Channel,
			Priority:    decision.Priority,
		}
	}

	usage := make(map[usageKey]int, len(snapshot.Usage))
	for _, item := range snapshot.Usage {
		if item.RecipientID == "" || item.Category == "" || item.Count < 0 {
			return badSnapshot("invalid usage record")
		}
		usage[usageKey{recipientID: item.RecipientID, category: item.Category, window: item.Window}] = item.Count
	}

	digests := make(map[digestKey]*DigestEntry, len(snapshot.Digests))
	for _, entry := range snapshot.Digests {
		if entry.RecipientID == "" {
			return badSnapshot("digest has empty recipient")
		}
		key := digestKey{recipientID: entry.RecipientID, window: entry.Window}
		if _, exists := digests[key]; exists {
			return badSnapshot("duplicate digest for %s window %d", entry.RecipientID, entry.Window)
		}
		items := append([]string(nil), entry.Items...)
		seenItems := make(map[string]bool, len(items))
		for _, notifyID := range items {
			if notifyID == "" {
				return badSnapshot("digest contains empty notify id")
			}
			if _, ok := decisions[notifyID]; !ok {
				return badSnapshot("digest item references missing decision %s", notifyID)
			}
			if seenItems[notifyID] {
				return badSnapshot("duplicate digest item %s", notifyID)
			}
			seenItems[notifyID] = true
		}
		digests[key] = &DigestEntry{RecipientID: entry.RecipientID, Window: entry.Window, Items: items}
	}

	deferred := make(map[string]DeferEntry, len(snapshot.Deferred))
	for _, entry := range snapshot.Deferred {
		if _, ok := decisions[entry.NotifyID]; !ok {
			return badSnapshot("deferred entry references missing decision %s", entry.NotifyID)
		}
		if _, exists := deferred[entry.NotifyID]; exists {
			return badSnapshot("duplicate deferred entry %s", entry.NotifyID)
		}
		deferred[entry.NotifyID] = entry
	}

	deferredOrder := append([]string(nil), snapshot.DeferredOrder...)
	if len(deferredOrder) == 0 {
		for _, entry := range snapshot.Deferred {
			deferredOrder = append(deferredOrder, entry.NotifyID)
		}
	}
	seenDeferredOrder := make(map[string]bool, len(deferredOrder))
	for _, notifyID := range deferredOrder {
		if _, ok := deferred[notifyID]; !ok {
			return badSnapshot("deferred order references missing entry %s", notifyID)
		}
		if seenDeferredOrder[notifyID] {
			return badSnapshot("duplicate deferred order %s", notifyID)
		}
		seenDeferredOrder[notifyID] = true
	}
	for notifyID := range deferred {
		if !seenDeferredOrder[notifyID] {
			deferredOrder = append(deferredOrder, notifyID)
		}
	}

	deferTracks := make(map[string]deferTrack, len(snapshot.DeferTracks))
	for notifyID, track := range snapshot.DeferTracks {
		if _, ok := deferred[notifyID]; !ok {
			return badSnapshot("defer track references missing queue entry %s", notifyID)
		}
		deferTracks[notifyID] = track
	}

	preemptUsage := make(map[channelWindowKey]int, len(snapshot.PreemptUsage))
	for _, item := range snapshot.PreemptUsage {
		if item.Channel == "" || item.Count < 0 {
			return badSnapshot("invalid preempt usage record")
		}
		preemptUsage[channelWindowKey{channel: item.Channel, window: item.Window}] = item.Count
	}

	preemptors := make(map[string][]DeferEntry, len(snapshot.Preemptors))
	for notifyID, entries := range snapshot.Preemptors {
		if _, ok := decisions[notifyID]; !ok {
			return badSnapshot("preemptor references missing decision %s", notifyID)
		}
		copied := make([]DeferEntry, len(entries))
		copy(copied, entries)
		preemptors[notifyID] = copied
	}

	n.mu.Lock()
	defer n.mu.Unlock()
	n.now = snapshot.Now
	n.decisions = decisions
	n.requests = requests
	n.decisionOrder = decisionOrder
	n.usage = usage
	n.digests = digests
	n.deferred = deferred
	n.deferredOrder = deferredOrder
	n.deferTracks = deferTracks
	n.preemptUsage = preemptUsage
	n.preemptors = preemptors
	return nil
}
