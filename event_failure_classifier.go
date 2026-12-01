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
	errNotImplemented = errors.New("not implemented")

	ErrInvalidRule     = errors.New("invalid failure rule")
	ErrRuleExists      = errors.New("failure rule already exists")
	ErrRuleLimit       = errors.New("failure rule limit reached")
	ErrInvalidRuleSet  = errors.New("invalid failure rule set")
	ErrInvalidMsgID    = errors.New("invalid message id")
	ErrInvalidQueue    = errors.New("invalid queue")
	ErrRecordNotFound  = errors.New("classification record not found")
	ErrNoRuleMatch     = errors.New("no failure rule matched")
	ErrAlreadyRouted   = errors.New("failure already routed")
	ErrFinalized       = errors.New("classification already finalized")
	ErrInvalidCategory = errors.New("invalid failure category")
	ErrInvalidOverride = errors.New("invalid override")
	ErrInvalidOperator = errors.New("invalid operator")
	ErrInvalidReason   = errors.New("invalid reason")
	ErrRecordLimit     = errors.New("classification record limit reached")
	ErrBadSnapshot     = errors.New("malformed classifier snapshot")
)

// Failure categories produced by the rule set.
const (
	CategoryTransient = "transient"
	CategoryData      = "data"
	CategoryPolicy    = "policy"
)

// Routes selected from a failure category.
const (
	RouteRetry   = "retry"
	RouteReview  = "pending_review"
	RouteDiscard = "discard"
)

// Fields a failure rule can match.
const (
	RuleFieldCode      = "code"
	RuleFieldOperation = "operation"
)

const (
	classifierSnapshotSchema = 1
	defaultMaxRules          = 64
	defaultMaxRecords        = 3
)

var retryBackoffLadder = [...]time.Duration{
	time.Second,
	5 * time.Second,
	30 * time.Second,
	5 * time.Minute,
}

// ClassifierConfig carries the budgets of the classifier.
type ClassifierConfig struct {
	MaxRules             int
	MaxRecordsPerMessage int
}

// FailureRule is one versioned classification rule.
type FailureRule struct {
	RuleID     string
	MatchField string
	MatchValue string
	Category   string
	Reason     string
	Version    int
	Sequence   int
}

// FailureSignal is the failure report submitted by a consumer.
type FailureSignal struct {
	Code      string
	Operation string
}

// ClassificationRecord is one adjudication kept for explainability.
type ClassificationRecord struct {
	Seq          int
	Category     string
	RuleID       string
	Version      int
	MatchedField string
	Operator     string
	Reason       string
	At           time.Time
}

// Classification is the current classification of one message.
type Classification struct {
	MsgID         string
	Queue         string
	Category      string
	Route         string
	RuleID        string
	MatchedField  string
	RuleVersion   int
	Reason        string
	FailCount     int
	Confirmed     bool
	Overridden    bool
	Finalized     bool
	FirstFailedAt time.Time
	LastFailedAt  time.Time
	NextVisibleAt time.Time
	Records       []ClassificationRecord
}

// RouteResult is the routing view of a classification.
type RouteResult struct {
	MsgID         string
	Route         string
	Category      string
	RuleID        string
	RuleVersion   int
	Reason        string
	FailCount     int
	NextVisibleAt time.Time
}

// EventFailureClassifier classifies message failures and routes them.
type EventFailureClassifier struct {
	mu sync.RWMutex

	cfg ClassifierConfig

	rules              []FailureRule
	ruleVersion        int
	nextRuleSequence   int
	nextRecordSequence int

	records map[string]*Classification
	paused  map[string]bool
	now     time.Time
}

// NewEventFailureClassifier builds an empty classifier with the given budgets.
func NewEventFailureClassifier(cfg ClassifierConfig) *EventFailureClassifier {
	return &EventFailureClassifier{
		cfg:                cfg,
		ruleVersion:        1,
		nextRuleSequence:   1,
		nextRecordSequence: 1,
		records:            make(map[string]*Classification),
		paused:             make(map[string]bool),
		now:                time.Now(),
	}
}

// Config returns the budgets the classifier was built with.
func (c *EventFailureClassifier) Config() ClassifierConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cfg
}

// SetNow moves the classifier clock used for backoff and expiry checks.
func (c *EventFailureClassifier) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

// RegisterRule adds one rule to the current rule version.
func (c *EventFailureClassifier) RegisterRule(rule FailureRule) (FailureRule, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()

	normalized, err := normalizeRule(rule)
	if err != nil {
		return FailureRule{}, err
	}
	for _, existing := range c.rules {
		if existing.RuleID == normalized.RuleID {
			return FailureRule{}, ErrRuleExists
		}
	}
	if len(c.rules) >= c.maxRulesLocked() {
		return FailureRule{}, ErrRuleLimit
	}

	normalized.Version = c.ruleVersion
	normalized.Sequence = c.nextRuleSequence
	c.rules = append(c.rules, normalized)
	c.nextRuleSequence++
	return normalized, nil
}

// UpgradeRules replaces the rule set and advances the rule version.
func (c *EventFailureClassifier) UpgradeRules(rules []FailureRule) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()

	if len(rules) > c.maxRulesLocked() {
		return 0, fmt.Errorf("%w: %w", ErrInvalidRuleSet, ErrRuleLimit)
	}

	nextVersion := c.ruleVersion + 1
	upgraded := make([]FailureRule, 0, len(rules))
	seen := make(map[string]struct{}, len(rules))
	for i, rule := range rules {
		normalized, err := normalizeRule(rule)
		if err != nil {
			return 0, fmt.Errorf("%w: %w", ErrInvalidRuleSet, err)
		}
		if _, exists := seen[normalized.RuleID]; exists {
			return 0, fmt.Errorf("%w: %w", ErrInvalidRuleSet, ErrRuleExists)
		}
		seen[normalized.RuleID] = struct{}{}
		normalized.Version = nextVersion
		normalized.Sequence = i + 1
		upgraded = append(upgraded, normalized)
	}

	c.rules = upgraded
	c.ruleVersion = nextVersion
	c.nextRuleSequence = len(upgraded) + 1
	return c.ruleVersion, nil
}

// SubmitFailure classifies a failure report for a message.
func (c *EventFailureClassifier) SubmitFailure(msgID, queue string, signal FailureSignal) (Classification, error) {
	msgID = strings.TrimSpace(msgID)
	queue = strings.TrimSpace(queue)
	if msgID == "" {
		return Classification{}, ErrInvalidMsgID
	}
	if queue == "" {
		return Classification{}, ErrInvalidQueue
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()

	if existing := c.records[msgID]; existing != nil {
		if existing.Finalized {
			return Classification{}, ErrFinalized
		}
		if existing.Route != RouteRetry {
			return Classification{}, ErrAlreadyRouted
		}

		existing.FailCount++
		existing.LastFailedAt = c.now
		existing.NextVisibleAt = c.now.Add(backoffFor(existing.FailCount))
		return cloneClassification(*existing), nil
	}

	rule, matcher, ok := c.matchRuleLocked(signal)
	if !ok {
		return Classification{}, ErrNoRuleMatch
	}

	route := routeForCategory(rule.Category)
	classification := &Classification{
		MsgID:         msgID,
		Queue:         queue,
		Category:      rule.Category,
		Route:         route,
		RuleID:        rule.RuleID,
		MatchedField:  rule.MatchField,
		RuleVersion:   rule.Version,
		Reason:        rule.Reason,
		FailCount:     1,
		FirstFailedAt: c.now,
		LastFailedAt:  c.now,
	}
	if route == RouteRetry {
		classification.NextVisibleAt = c.now.Add(backoffFor(1))
	}
	classification.Records = []ClassificationRecord{{
		Seq:          c.takeRecordSequenceLocked(),
		Category:     rule.Category,
		RuleID:       rule.RuleID,
		Version:      rule.Version,
		MatchedField: matcher,
		Reason:       rule.Reason,
		At:           c.now,
	}}
	c.records[msgID] = classification
	return cloneClassification(*classification), nil
}

// Classify returns the current classification of a message.
func (c *EventFailureClassifier) Classify(msgID string) (Classification, bool) {
	msgID = strings.TrimSpace(msgID)
	c.mu.RLock()
	defer c.mu.RUnlock()

	classification := c.records[msgID]
	if classification == nil {
		return Classification{}, false
	}
	return cloneClassification(*classification), true
}

// Confirm records a manual confirmation of an automatic classification.
func (c *EventFailureClassifier) Confirm(msgID, operator, reason string) (Classification, error) {
	msgID = strings.TrimSpace(msgID)
	operator = strings.TrimSpace(operator)
	reason = strings.TrimSpace(reason)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()

	classification := c.records[msgID]
	if classification == nil {
		return Classification{}, ErrRecordNotFound
	}
	if classification.Finalized {
		return Classification{}, ErrFinalized
	}
	if operator == "" {
		return Classification{}, ErrInvalidOperator
	}
	if reason == "" {
		return Classification{}, ErrInvalidReason
	}
	if len(classification.Records) >= c.maxRecordsLocked() {
		return Classification{}, ErrRecordLimit
	}

	classification.Confirmed = true
	classification.Records = append(classification.Records, ClassificationRecord{
		Seq:          c.takeRecordSequenceLocked(),
		Category:     classification.Category,
		RuleID:       classification.RuleID,
		Version:      classification.RuleVersion,
		MatchedField: classification.MatchedField,
		Operator:     operator,
		Reason:       reason,
		At:           c.now,
	})
	return cloneClassification(*classification), nil
}

// Override replaces the automatic route of a non-finalized classification.
func (c *EventFailureClassifier) Override(msgID, category, operator, reason string) (Classification, error) {
	msgID = strings.TrimSpace(msgID)
	category = strings.TrimSpace(category)
	operator = strings.TrimSpace(operator)
	reason = strings.TrimSpace(reason)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()

	classification := c.records[msgID]
	if classification == nil {
		return Classification{}, ErrRecordNotFound
	}
	if classification.Finalized {
		return Classification{}, ErrFinalized
	}
	if category != CategoryData && category != CategoryPolicy {
		return Classification{}, ErrInvalidCategory
	}
	if operator == "" {
		return Classification{}, ErrInvalidOperator
	}
	if reason == "" {
		return Classification{}, ErrInvalidReason
	}
	if len(classification.Records) >= c.maxRecordsLocked() {
		return Classification{}, ErrRecordLimit
	}

	classification.Category = category
	classification.Route = routeForCategory(category)
	classification.Reason = reason
	classification.Overridden = true
	classification.NextVisibleAt = time.Time{}
	classification.Records = append(classification.Records, ClassificationRecord{
		Seq:          c.takeRecordSequenceLocked(),
		Category:     category,
		RuleID:       classification.RuleID,
		Version:      classification.RuleVersion,
		MatchedField: classification.MatchedField,
		Operator:     operator,
		Reason:       reason,
		At:           c.now,
	})
	return cloneClassification(*classification), nil
}

// Reclassify re-adjudicates a message with the current rule version.
func (c *EventFailureClassifier) Reclassify(msgID string, signal FailureSignal) (Classification, error) {
	msgID = strings.TrimSpace(msgID)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()

	classification := c.records[msgID]
	if classification == nil {
		return Classification{}, ErrRecordNotFound
	}
	if classification.Finalized {
		return Classification{}, ErrFinalized
	}

	rule, matcher, ok := c.matchRuleLocked(signal)
	if !ok {
		return Classification{}, ErrNoRuleMatch
	}
	if len(classification.Records) >= c.maxRecordsLocked() {
		return Classification{}, ErrRecordLimit
	}

	classification.Category = rule.Category
	classification.Route = routeForCategory(rule.Category)
	classification.RuleID = rule.RuleID
	classification.RuleVersion = rule.Version
	classification.MatchedField = matcher
	classification.Reason = rule.Reason
	classification.Overridden = false
	classification.Confirmed = false
	if classification.Route == RouteRetry {
		classification.NextVisibleAt = c.now.Add(backoffFor(classification.FailCount))
	} else {
		classification.NextVisibleAt = time.Time{}
	}
	classification.Records = append(classification.Records, ClassificationRecord{
		Seq:          c.takeRecordSequenceLocked(),
		Category:     rule.Category,
		RuleID:       rule.RuleID,
		Version:      rule.Version,
		MatchedField: matcher,
		Reason:       rule.Reason,
		At:           c.now,
	})
	return cloneClassification(*classification), nil
}

// RouteResult returns the routing view of a message.
func (c *EventFailureClassifier) RouteResult(msgID string) (RouteResult, bool) {
	msgID = strings.TrimSpace(msgID)
	c.mu.RLock()
	defer c.mu.RUnlock()

	classification := c.records[msgID]
	if classification == nil {
		return RouteResult{}, false
	}
	return RouteResult{
		MsgID:         classification.MsgID,
		Route:         classification.Route,
		Category:      classification.Category,
		RuleID:        classification.RuleID,
		RuleVersion:   classification.RuleVersion,
		Reason:        classification.Reason,
		FailCount:     classification.FailCount,
		NextVisibleAt: classification.NextVisibleAt,
	}, true
}

// NextVisibleAt reports when a retrying message becomes visible again.
func (c *EventFailureClassifier) NextVisibleAt(msgID string) (time.Time, error) {
	msgID = strings.TrimSpace(msgID)
	c.mu.RLock()
	defer c.mu.RUnlock()

	classification := c.records[msgID]
	if classification == nil {
		return time.Time{}, ErrRecordNotFound
	}
	return classification.NextVisibleAt, nil
}

// PendingPoison lists review-routed messages of a queue by first failure time.
func (c *EventFailureClassifier) PendingPoison(queue string) []Classification {
	queue = strings.TrimSpace(queue)
	c.mu.RLock()
	defer c.mu.RUnlock()

	pending := make([]Classification, 0)
	for _, classification := range c.records {
		if classification.Queue != queue || classification.Route != RouteReview || classification.Finalized {
			continue
		}
		pending = append(pending, cloneClassification(*classification))
	}
	sort.Slice(pending, func(i, j int) bool {
		if !pending[i].FirstFailedAt.Equal(pending[j].FirstFailedAt) {
			return pending[i].FirstFailedAt.Before(pending[j].FirstFailedAt)
		}
		return pending[i].MsgID < pending[j].MsgID
	})
	return pending
}

// NextRetry returns the next visible retry candidate of a queue.
func (c *EventFailureClassifier) NextRetry(queue string) (Classification, bool) {
	queue = strings.TrimSpace(queue)
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.paused[queue] {
		return Classification{}, false
	}

	candidates := make([]Classification, 0)
	for _, classification := range c.records {
		if classification.Queue != queue || classification.Route != RouteRetry || classification.Finalized {
			continue
		}
		if classification.NextVisibleAt.IsZero() || c.now.Before(classification.NextVisibleAt) {
			continue
		}
		candidates = append(candidates, *classification)
	}
	sort.Slice(candidates, func(i, j int) bool {
		if !candidates[i].NextVisibleAt.Equal(candidates[j].NextVisibleAt) {
			return candidates[i].NextVisibleAt.Before(candidates[j].NextVisibleAt)
		}
		if !candidates[i].FirstFailedAt.Equal(candidates[j].FirstFailedAt) {
			return candidates[i].FirstFailedAt.Before(candidates[j].FirstFailedAt)
		}
		return candidates[i].MsgID < candidates[j].MsgID
	})
	if len(candidates) == 0 {
		return Classification{}, false
	}
	return cloneClassification(candidates[0]), true
}

// Finalize closes a classification record.
func (c *EventFailureClassifier) Finalize(msgID string) (Classification, error) {
	msgID = strings.TrimSpace(msgID)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()

	classification := c.records[msgID]
	if classification == nil {
		return Classification{}, ErrRecordNotFound
	}
	if classification.Finalized {
		return Classification{}, ErrFinalized
	}

	classification.Finalized = true
	classification.NextVisibleAt = time.Time{}
	return cloneClassification(*classification), nil
}

// PauseQueue stops handing out retry candidates for a queue.
func (c *EventFailureClassifier) PauseQueue(queue string) error {
	queue = strings.TrimSpace(queue)
	if queue == "" {
		return ErrInvalidQueue
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	c.paused[queue] = true
	return nil
}

// ResumeQueue re-enables retry candidates for a queue.
func (c *EventFailureClassifier) ResumeQueue(queue string) error {
	queue = strings.TrimSpace(queue)
	if queue == "" {
		return ErrInvalidQueue
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	delete(c.paused, queue)
	return nil
}

type classifierSnapshot struct {
	Schema             int              `json:"schema"`
	Config             ClassifierConfig `json:"config"`
	Rules              []FailureRule    `json:"rules"`
	RuleVersion        int              `json:"rule_version"`
	NextRuleSequence   int              `json:"next_rule_sequence"`
	NextRecordSequence int              `json:"next_record_sequence"`
	Classifications    []Classification `json:"classifications"`
	PausedQueues       []string         `json:"paused_queues,omitempty"`
	Now                time.Time        `json:"now"`
}

// Snapshot serialises the classifier content for recovery.
func (c *EventFailureClassifier) Snapshot() ([]byte, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	snapshot := classifierSnapshot{
		Schema:             classifierSnapshotSchema,
		Config:             c.cfg,
		RuleVersion:        c.ruleVersion,
		NextRuleSequence:   c.nextRuleSequence,
		NextRecordSequence: c.nextRecordSequence,
		Now:                c.now,
	}
	if snapshot.RuleVersion <= 0 {
		snapshot.RuleVersion = 1
	}
	if snapshot.NextRuleSequence <= 0 {
		snapshot.NextRuleSequence = len(c.rules) + 1
	}
	if snapshot.NextRecordSequence <= 0 {
		snapshot.NextRecordSequence = 1
	}

	snapshot.Rules = append([]FailureRule(nil), c.rules...)

	ids := make([]string, 0, len(c.records))
	for id := range c.records {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if classification := c.records[id]; classification != nil {
			snapshot.Classifications = append(snapshot.Classifications, cloneClassification(*classification))
		}
	}

	for queue, paused := range c.paused {
		if paused {
			snapshot.PausedQueues = append(snapshot.PausedQueues, queue)
		}
	}
	sort.Strings(snapshot.PausedQueues)

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the classifier content with a snapshot payload.
func (c *EventFailureClassifier) Restore(data []byte) error {
	var snapshot classifierSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot.Schema != classifierSnapshotSchema {
		return ErrBadSnapshot
	}
	if snapshot.RuleVersion <= 0 || snapshot.NextRuleSequence <= 0 || snapshot.NextRecordSequence <= 0 {
		return ErrBadSnapshot
	}

	cfg := snapshot.Config
	maxRecords := effectiveMaxRecords(cfg)

	rules := make([]FailureRule, 0, len(snapshot.Rules))
	seenRules := make(map[string]struct{}, len(snapshot.Rules))
	for i := range snapshot.Rules {
		rule, err := normalizeRule(snapshot.Rules[i])
		if err != nil || rule.Version != snapshot.RuleVersion || rule.Sequence != i+1 {
			return ErrBadSnapshot
		}
		if _, exists := seenRules[rule.RuleID]; exists {
			return ErrBadSnapshot
		}
		seenRules[rule.RuleID] = struct{}{}
		rules = append(rules, rule)
	}
	if len(rules) > effectiveMaxRules(cfg) || snapshot.NextRuleSequence <= len(rules) {
		return ErrBadSnapshot
	}

	records := make(map[string]*Classification, len(snapshot.Classifications))
	maxRecordSeq := 0
	seenRecordSeq := make(map[int]struct{})
	for i := range snapshot.Classifications {
		item := cloneClassification(snapshot.Classifications[i])
		if strings.TrimSpace(item.MsgID) == "" || strings.TrimSpace(item.Queue) == "" || item.MsgID != strings.TrimSpace(item.MsgID) {
			return ErrBadSnapshot
		}
		if _, exists := records[item.MsgID]; exists {
			return ErrBadSnapshot
		}
		if !validCategory(item.Category) || routeForCategory(item.Category) != item.Route {
			return ErrBadSnapshot
		}
		if item.FailCount < 1 || len(item.Records) == 0 || len(item.Records) > maxRecords {
			return ErrBadSnapshot
		}
		if item.Finalized && !item.NextVisibleAt.IsZero() {
			return ErrBadSnapshot
		}
		if !item.Finalized && item.Route != RouteRetry && !item.NextVisibleAt.IsZero() {
			return ErrBadSnapshot
		}
		if !item.Finalized && item.Route == RouteRetry && item.NextVisibleAt.IsZero() {
			return ErrBadSnapshot
		}
		last := item.Records[len(item.Records)-1]
		if last.Category != item.Category || last.RuleID != item.RuleID ||
			last.Version != item.RuleVersion || last.MatchedField != item.MatchedField {
			return ErrBadSnapshot
		}
		for j := range item.Records {
			record := item.Records[j]
			if !validCategory(record.Category) || record.Seq <= 0 || record.RuleID == "" ||
				record.Version <= 0 || !validMatchField(record.MatchedField) {
				return ErrBadSnapshot
			}
			if _, exists := seenRecordSeq[record.Seq]; exists {
				return ErrBadSnapshot
			}
			seenRecordSeq[record.Seq] = struct{}{}
			if record.Seq > maxRecordSeq {
				maxRecordSeq = record.Seq
			}
		}
		records[item.MsgID] = &item
	}
	if snapshot.NextRecordSequence <= maxRecordSeq {
		return ErrBadSnapshot
	}

	paused := make(map[string]bool, len(snapshot.PausedQueues))
	for _, queue := range snapshot.PausedQueues {
		queue = strings.TrimSpace(queue)
		if queue == "" {
			return ErrBadSnapshot
		}
		if paused[queue] {
			return ErrBadSnapshot
		}
		paused[queue] = true
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = cfg
	c.rules = rules
	c.ruleVersion = snapshot.RuleVersion
	c.nextRuleSequence = snapshot.NextRuleSequence
	c.nextRecordSequence = snapshot.NextRecordSequence
	c.records = records
	c.paused = paused
	c.now = snapshot.Now
	return nil
}

func (c *EventFailureClassifier) initLocked() {
	if c.ruleVersion <= 0 {
		c.ruleVersion = 1
	}
	if c.nextRuleSequence <= 0 {
		c.nextRuleSequence = 1
	}
	if c.nextRecordSequence <= 0 {
		c.nextRecordSequence = 1
	}
	if c.records == nil {
		c.records = make(map[string]*Classification)
	}
	if c.paused == nil {
		c.paused = make(map[string]bool)
	}
}

func (c *EventFailureClassifier) maxRulesLocked() int {
	return effectiveMaxRules(c.cfg)
}

func (c *EventFailureClassifier) maxRecordsLocked() int {
	return effectiveMaxRecords(c.cfg)
}

func effectiveMaxRules(cfg ClassifierConfig) int {
	if cfg.MaxRules <= 0 {
		return defaultMaxRules
	}
	return cfg.MaxRules
}

func effectiveMaxRecords(cfg ClassifierConfig) int {
	limit := cfg.MaxRecordsPerMessage
	if limit <= 0 || limit > defaultMaxRecords {
		return defaultMaxRecords
	}
	return limit
}

func (c *EventFailureClassifier) takeRecordSequenceLocked() int {
	seq := c.nextRecordSequence
	c.nextRecordSequence++
	return seq
}

func (c *EventFailureClassifier) matchRuleLocked(signal FailureSignal) (FailureRule, string, bool) {
	for _, rule := range c.rules {
		var value string
		switch rule.MatchField {
		case RuleFieldCode:
			value = signal.Code
		case RuleFieldOperation:
			value = signal.Operation
		}
		if value == rule.MatchValue {
			return rule, rule.MatchField, true
		}
	}
	return FailureRule{}, "", false
}

func normalizeRule(rule FailureRule) (FailureRule, error) {
	rule.RuleID = strings.TrimSpace(rule.RuleID)
	rule.MatchField = strings.TrimSpace(rule.MatchField)
	rule.MatchValue = strings.TrimSpace(rule.MatchValue)
	rule.Category = strings.TrimSpace(rule.Category)
	rule.Reason = strings.TrimSpace(rule.Reason)

	if rule.RuleID == "" || rule.MatchValue == "" || rule.Reason == "" {
		return FailureRule{}, ErrInvalidRule
	}
	if !validMatchField(rule.MatchField) {
		return FailureRule{}, ErrInvalidRule
	}
	if !validCategory(rule.Category) {
		return FailureRule{}, ErrInvalidRule
	}
	return rule, nil
}

func validMatchField(field string) bool {
	return field == RuleFieldCode || field == RuleFieldOperation
}

func validCategory(category string) bool {
	return category == CategoryTransient || category == CategoryData || category == CategoryPolicy
}

func routeForCategory(category string) string {
	switch category {
	case CategoryTransient:
		return RouteRetry
	case CategoryData:
		return RouteReview
	case CategoryPolicy:
		return RouteDiscard
	default:
		return ""
	}
}

func backoffFor(failCount int) time.Duration {
	if failCount < 1 {
		failCount = 1
	}
	index := failCount - 1
	if index >= len(retryBackoffLadder) {
		index = len(retryBackoffLadder) - 1
	}
	return retryBackoffLadder[index]
}

func cloneClassification(classification Classification) Classification {
	classification.Records = append([]ClassificationRecord(nil), classification.Records...)
	return classification
}
