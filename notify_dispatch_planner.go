package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidChannel     = errors.New("invalid channel")
	ErrChannelExists      = errors.New("channel already registered")
	ErrChannelLimit       = errors.New("channel limit reached")
	ErrUnknownChannel     = errors.New("unknown channel")
	ErrChannelUnavailable = errors.New("channel unavailable")
	ErrInvalidPreference  = errors.New("invalid preference")
	ErrPreferenceNotFound = errors.New("preference not found")
	ErrPreferenceVersion  = errors.New("stale preference version")
	ErrInvalidIntent      = errors.New("invalid intent")
	ErrIntentNotFound     = errors.New("intent not found")
	ErrInvalidPriority    = errors.New("invalid priority")
	ErrNoEligibleChannel  = errors.New("no eligible channel")
	ErrPlanNotFound       = errors.New("plan not found")
	ErrStateConflict      = errors.New("plan state conflict")
	ErrAlreadyDispatched  = errors.New("plan already dispatched")
	ErrNotDispatched      = errors.New("plan not dispatched")
	ErrPrimaryDelivered   = errors.New("primary channel already delivered")
	ErrFailoverExhausted  = errors.New("failover already used")
	ErrNoBackupChannel    = errors.New("no backup channel available")
	ErrPlanSuppressed     = errors.New("plan suppressed")
	ErrReceiptConflict    = errors.New("duplicate delivery receipt")
	ErrBadSnapshot        = errors.New("malformed notify snapshot")
)

// Notification priorities.
const (
	PriorityLow    = "low"
	PriorityNormal = "normal"
	PriorityHigh   = "high"
)

// Channel classes.
const (
	ChannelClassStandard      = "standard"
	ChannelClassDedicatedHigh = "dedicated_high"
)

// Plan states.
const (
	PlanStatePlanned    = "planned"
	PlanStateConfirmed  = "confirmed"
	PlanStateDispatched = "dispatched"
	PlanStateTakenOver  = "taken_over"
	PlanStateSuppressed = "suppressed"
	PlanStateDelivered  = "delivered"
)

// Receipt kinds.
const (
	ReceiptKindPrimary = "primary"
	ReceiptKindBackup  = "backup"
)

// NotifyConfig carries the hard limits of the planner.
type NotifyConfig struct {
	MaxChannels       int
	MaxBackupChannels int
}

// NotifyChannel is one registered delivery channel.
type NotifyChannel struct {
	Name      string
	Class     string
	Available bool
}

// DeviceToken is one device push token of a recipient.
type DeviceToken struct {
	Token string
	Valid bool
}

// Preference is one immutable preference snapshot of a recipient.
type Preference struct {
	Version   int
	Recipient string
	Channels  []string
	Disabled  []string
	Devices   []DeviceToken
}

// NotifyIntent is one notification request for one recipient.
type NotifyIntent struct {
	IntentID  string
	Recipient string
	Priority  string
	Duplicate bool
}

// DispatchReceipt is one channel attempt recorded on a plan.
type DispatchReceipt struct {
	ReceiptID string
	Channel   string
	Kind      string
	Attempt   int
	Delivered bool
}

// DispatchPlan is the frozen channel chain of one notification.
type DispatchPlan struct {
	PlanID            string
	IntentID          string
	Recipient         string
	Priority          string
	PreferenceVersion int
	Primary           string
	Backups           []string
	Devices           []string
	State             string
	Degraded          bool
	Failovers         int
	Receipts          []DispatchReceipt
	Duplicate         bool
	SuppressReason    string
	DuplicateTouches  int
}

// FailoverEvidence is what the caller knows about the primary attempt.
type FailoverEvidence struct {
	Reason           string
	PrimaryDelivered bool
}

// NotifyDispatchPlanner owns channels, preferences, plans and receipts.
type NotifyDispatchPlanner struct {
	cfg NotifyConfig
}

// NewNotifyDispatchPlanner builds an empty planner with the given limits.
func NewNotifyDispatchPlanner(cfg NotifyConfig) *NotifyDispatchPlanner {
	return &NotifyDispatchPlanner{cfg: cfg}
}

// Config returns the limits the planner was built with.
func (p *NotifyDispatchPlanner) Config() NotifyConfig {
	return p.cfg
}

// RegisterChannel adds one delivery channel.
func (p *NotifyDispatchPlanner) RegisterChannel(channel NotifyChannel) error {
	return errNotImplemented
}

// SetPreference stores a new preference version for one recipient.
func (p *NotifyDispatchPlanner) SetPreference(pref Preference) (Preference, error) {
	return Preference{}, errNotImplemented
}

// PreferenceFor returns the current preference of one recipient.
func (p *NotifyDispatchPlanner) PreferenceFor(recipient string) (Preference, bool) {
	return Preference{}, false
}

// CreateIntent records one notification request for one recipient.
func (p *NotifyDispatchPlanner) CreateIntent(intentID, recipient, priority string) (NotifyIntent, error) {
	return NotifyIntent{}, errNotImplemented
}

// Plan builds the channel chain of one intent from the current preference.
func (p *NotifyDispatchPlanner) Plan(intentID string) (DispatchPlan, error) {
	return DispatchPlan{}, errNotImplemented
}

// Confirm freezes the channel chain of one plan.
func (p *NotifyDispatchPlanner) Confirm(planID string) (DispatchPlan, error) {
	return DispatchPlan{}, errNotImplemented
}

// Dispatch sends the primary channel of a confirmed plan.
func (p *NotifyDispatchPlanner) Dispatch(planID string) (DispatchReceipt, error) {
	return DispatchReceipt{}, errNotImplemented
}

// RecordDelivery records one delivery receipt against a dispatched plan.
func (p *NotifyDispatchPlanner) RecordDelivery(planID, channel, receiptID string) (DispatchPlan, error) {
	return DispatchPlan{}, errNotImplemented
}

// Failover hands the plan to the next backup channel once.
func (p *NotifyDispatchPlanner) Failover(planID string, evidence FailoverEvidence) (DispatchReceipt, error) {
	return DispatchReceipt{}, errNotImplemented
}

// MarkSuppressed suppresses a plan before it is dispatched.
func (p *NotifyDispatchPlanner) MarkSuppressed(planID, reason string) (DispatchPlan, error) {
	return DispatchPlan{}, errNotImplemented
}

// GetPlan returns a copy of one plan.
func (p *NotifyDispatchPlanner) GetPlan(planID string) (DispatchPlan, bool) {
	return DispatchPlan{}, false
}

// Snapshot serialises channels, preferences, plans and receipts.
func (p *NotifyDispatchPlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the planner content with a snapshot payload.
func (p *NotifyDispatchPlanner) Restore(data []byte) error {
	return errNotImplemented
}
