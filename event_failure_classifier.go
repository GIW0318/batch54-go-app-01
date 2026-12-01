package task

import (
	"errors"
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
	cfg ClassifierConfig
}

// NewEventFailureClassifier builds an empty classifier with the given budgets.
func NewEventFailureClassifier(cfg ClassifierConfig) *EventFailureClassifier {
	return &EventFailureClassifier{cfg: cfg}
}

// Config returns the budgets the classifier was built with.
func (c *EventFailureClassifier) Config() ClassifierConfig {
	return c.cfg
}

// SetNow moves the classifier clock used for backoff and expiry checks.
func (c *EventFailureClassifier) SetNow(now time.Time) {
}

// RegisterRule adds one rule to the current rule version.
func (c *EventFailureClassifier) RegisterRule(rule FailureRule) (FailureRule, error) {
	return FailureRule{}, errNotImplemented
}

// UpgradeRules replaces the rule set and advances the rule version.
func (c *EventFailureClassifier) UpgradeRules(rules []FailureRule) (int, error) {
	return 0, errNotImplemented
}

// SubmitFailure classifies a failure report for a message.
func (c *EventFailureClassifier) SubmitFailure(msgID, queue string, signal FailureSignal) (Classification, error) {
	return Classification{}, errNotImplemented
}

// Classify returns the current classification of a message.
func (c *EventFailureClassifier) Classify(msgID string) (Classification, bool) {
	return Classification{}, false
}

// Confirm records a manual confirmation of an automatic classification.
func (c *EventFailureClassifier) Confirm(msgID, operator, reason string) (Classification, error) {
	return Classification{}, errNotImplemented
}

// Override replaces the automatic route of a non-finalized classification.
func (c *EventFailureClassifier) Override(msgID, category, operator, reason string) (Classification, error) {
	return Classification{}, errNotImplemented
}

// Reclassify re-adjudicates a message with the current rule version.
func (c *EventFailureClassifier) Reclassify(msgID string, signal FailureSignal) (Classification, error) {
	return Classification{}, errNotImplemented
}

// RouteResult returns the routing view of a message.
func (c *EventFailureClassifier) RouteResult(msgID string) (RouteResult, bool) {
	return RouteResult{}, false
}

// NextVisibleAt reports when a retrying message becomes visible again.
func (c *EventFailureClassifier) NextVisibleAt(msgID string) (time.Time, error) {
	return time.Time{}, errNotImplemented
}

// PendingPoison lists review-routed messages of a queue by first failure time.
func (c *EventFailureClassifier) PendingPoison(queue string) []Classification {
	return nil
}

// NextRetry returns the next visible retry candidate of a queue.
func (c *EventFailureClassifier) NextRetry(queue string) (Classification, bool) {
	return Classification{}, false
}

// Finalize closes a classification record.
func (c *EventFailureClassifier) Finalize(msgID string) (Classification, error) {
	return Classification{}, errNotImplemented
}

// PauseQueue stops handing out retry candidates for a queue.
func (c *EventFailureClassifier) PauseQueue(queue string) error {
	return errNotImplemented
}

// ResumeQueue re-enables retry candidates for a queue.
func (c *EventFailureClassifier) ResumeQueue(queue string) error {
	return errNotImplemented
}

// Snapshot serialises the classifier content for recovery.
func (c *EventFailureClassifier) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the classifier content with a snapshot payload.
func (c *EventFailureClassifier) Restore(data []byte) error {
	return errNotImplemented
}
