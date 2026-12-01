package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidChannel       = errors.New("invalid channel")
	ErrInvalidContract      = errors.New("invalid channel contract")
	ErrUnknownChannel       = errors.New("channel contract is not registered")
	ErrInvalidVariant       = errors.New("invalid template variant")
	ErrVariantExists        = errors.New("template variant already exists")
	ErrVariantNotFound      = errors.New("template variant not found")
	ErrVariantLimit         = errors.New("template variant limit reached")
	ErrContractInvalid      = errors.New("variant does not satisfy the channel contract")
	ErrInvalidPercent       = errors.New("invalid canary percent")
	ErrStateConflict        = errors.New("variant state conflict")
	ErrNoActiveVariant      = errors.New("no active variant for channel")
	ErrNoRollbackTarget     = errors.New("no previous full variant to roll back to")
	ErrInvalidVariable      = errors.New("invalid variable name")
	ErrMissingVariable      = errors.New("required variable is missing")
	ErrVariableType         = errors.New("variable type mismatch")
	ErrInvalidBucket        = errors.New("invalid traffic bucket")
	ErrNotificationNotFound = errors.New("notification record not found")
	ErrBadSnapshot          = errors.New("malformed rollout snapshot")
)

// Template variant lifecycle states.
const (
	VariantStateDraft     = "draft"
	VariantStateValidated = "validated"
	VariantStateCanary    = "canary"
	VariantStateFull      = "full"
	VariantStateRetired   = "retired"
)

// Notification record states.
const (
	NotificationStateSent   = "sent"
	NotificationStateResent = "resent"
)

// RolloutConfig carries the hard limits of the rollout book.
type RolloutConfig struct {
	MaxVariants int
}

// ChannelContract is the required variable contract of one delivery channel.
type ChannelContract struct {
	Channel  string
	Required map[string]string
}

// VariantSpec is the draft payload of one template channel variant.
type VariantSpec struct {
	TemplateID string
	Channel    string
	VariantID  string
	Body       string
	Variables  map[string]string
}

// Variant is one channel-specific template variant.
type Variant struct {
	TemplateID string
	Channel    string
	VariantID  string
	Body       string
	Variables  map[string]string
	State      string
}

// ChannelRollout is the traffic pointer state of one template and channel.
type ChannelRollout struct {
	TemplateID      string
	Channel         string
	ActiveVariant   string
	CanaryVariant   string
	CanaryPercent   int
	PreviousVariant string
}

// ContractReport is the result of validating one variant contract.
type ContractReport struct {
	TemplateID string
	Channel    string
	VariantID  string
	Valid      bool
	Missing    []string
	Mismatched []string
}

// RenderResult is one rendered preview.
type RenderResult struct {
	TemplateID string
	Channel    string
	VariantID  string
	Text       string
	Missing    []string
}

// TemplateSnapshot is the template content bound to one notification.
type TemplateSnapshot struct {
	VariantID string
	Body      string
	Variables map[string]any
	Text      string
}

// NotificationRecord is one sent notification bound to its template snapshot.
type NotificationRecord struct {
	NotificationID string
	TemplateID     string
	Channel        string
	Recipient      string
	VariantID      string
	Text           string
	Snapshot       TemplateSnapshot
	State          string
}

// SendRequest is one notification send request.
type SendRequest struct {
	TemplateID string
	Channel    string
	Recipient  string
	Bucket     int
	Variables  map[string]any
}

// NotifyTemplateRollout owns channel variants, traffic pointers and notification snapshots.
type NotifyTemplateRollout struct {
	cfg RolloutConfig
}

// NewNotifyTemplateRollout builds an empty rollout book with the given limits.
func NewNotifyTemplateRollout(cfg RolloutConfig) *NotifyTemplateRollout {
	return &NotifyTemplateRollout{cfg: cfg}
}

// Config returns the limits the rollout book was built with.
func (r *NotifyTemplateRollout) Config() RolloutConfig {
	return r.cfg
}

// SetChannelContract registers the required variable contract of one channel.
func (r *NotifyTemplateRollout) SetChannelContract(channel string, required map[string]string) (ChannelContract, error) {
	return ChannelContract{}, errNotImplemented
}

// ChannelContract returns the registered contract of one channel.
func (r *NotifyTemplateRollout) ChannelContract(channel string) (ChannelContract, bool) {
	return ChannelContract{}, false
}

// DraftVariant adds one draft channel variant.
func (r *NotifyTemplateRollout) DraftVariant(spec VariantSpec) (Variant, error) {
	return Variant{}, errNotImplemented
}

// ValidateContract checks one variant against its channel contract.
func (r *NotifyTemplateRollout) ValidateContract(templateID, channel, variantID string) (ContractReport, error) {
	return ContractReport{}, errNotImplemented
}

// EnableCanary sends a share of one channel's traffic to a validated variant.
func (r *NotifyTemplateRollout) EnableCanary(templateID, channel, variantID string, percent int) (Variant, error) {
	return Variant{}, errNotImplemented
}

// Promote makes a canary variant the full-traffic variant of its channel.
func (r *NotifyTemplateRollout) Promote(templateID, channel, variantID string) (Variant, error) {
	return Variant{}, errNotImplemented
}

// Rollback moves future traffic back to the previous full variant.
func (r *NotifyTemplateRollout) Rollback(templateID, channel string) (Variant, error) {
	return Variant{}, errNotImplemented
}

// Retire takes one variant out of service.
func (r *NotifyTemplateRollout) Retire(templateID, channel, variantID string) error {
	return errNotImplemented
}

// RenderPreview renders one variant without changing any traffic pointer.
func (r *NotifyTemplateRollout) RenderPreview(templateID, channel, variantID string, vars map[string]any) (RenderResult, error) {
	return RenderResult{}, errNotImplemented
}

// Send renders the active variant and binds its snapshot to the notification record.
func (r *NotifyTemplateRollout) Send(req SendRequest) (NotificationRecord, error) {
	return NotificationRecord{}, errNotImplemented
}

// Resend re-renders one notification from its original template snapshot.
func (r *NotifyTemplateRollout) Resend(notificationID string) (NotificationRecord, error) {
	return NotificationRecord{}, errNotImplemented
}

// Variant returns one template channel variant.
func (r *NotifyTemplateRollout) Variant(templateID, channel, variantID string) (Variant, bool) {
	return Variant{}, false
}

// RolloutState returns the traffic pointer state of one template and channel.
func (r *NotifyTemplateRollout) RolloutState(templateID, channel string) (ChannelRollout, bool) {
	return ChannelRollout{}, false
}

// Notification returns one notification record.
func (r *NotifyTemplateRollout) Notification(notificationID string) (NotificationRecord, bool) {
	return NotificationRecord{}, false
}

// Snapshot serialises variants, pointers and notification snapshots for recovery.
func (r *NotifyTemplateRollout) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the rollout book with a snapshot payload.
func (r *NotifyTemplateRollout) Restore(data []byte) error {
	return errNotImplemented
}
