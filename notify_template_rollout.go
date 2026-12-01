package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
)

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

const (
	VariantStateDraft     = "draft"
	VariantStateValidated = "validated"
	VariantStateCanary    = "canary"
	VariantStateFull      = "full"
	VariantStateRetired   = "retired"
)

const (
	NotificationStateSent   = "sent"
	NotificationStateResent = "resent"
)

const snapshotFormatVersion = 1

var placeholderPattern = regexp.MustCompile(`\{\{\s*\.?\s*([A-Za-z_][A-Za-z0-9_]*)\s*\}\}`)

type RolloutConfig struct {
	MaxVariants int
}

type ChannelContract struct {
	Channel  string
	Required map[string]string
}

type VariantSpec struct {
	TemplateID string
	Channel    string
	VariantID  string
	Body       string
	Variables  map[string]string
}

type Variant struct {
	TemplateID string
	Channel    string
	VariantID  string
	Body       string
	Variables  map[string]string
	State      string
}

type ChannelRollout struct {
	TemplateID      string
	Channel         string
	ActiveVariant   string
	CanaryVariant   string
	CanaryPercent   int
	PreviousVariant string
}

type ContractReport struct {
	TemplateID string
	Channel    string
	VariantID  string
	Valid      bool
	Missing    []string
	Mismatched []string
}

type RenderResult struct {
	TemplateID string
	Channel    string
	VariantID  string
	Text       string
	Missing    []string
}

type TemplateSnapshot struct {
	VariantID string
	Body      string
	Variables map[string]any
	Text      string
}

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

type SendRequest struct {
	TemplateID string
	Channel    string
	Recipient  string
	Bucket     int
	Variables  map[string]any
}

type variantKey struct {
	templateID string
	channel    string
	variantID  string
}

type rolloutKey struct {
	templateID string
	channel    string
}

type snapshotDocument struct {
	Version       int                  `json:"version"`
	Contracts     []ChannelContract    `json:"contracts"`
	Variants      []Variant            `json:"variants"`
	Rollouts      []ChannelRollout     `json:"rollouts"`
	Notifications []NotificationRecord `json:"notifications"`
	Sequence      int                  `json:"notification_sequence"`
}

type NotifyTemplateRollout struct {
	mu              sync.Mutex
	cfg             RolloutConfig
	contracts       map[string]ChannelContract
	variants        map[variantKey]*Variant
	rollouts        map[rolloutKey]*ChannelRollout
	notifications   map[string]*NotificationRecord
	notificationSeq int
}

func NewNotifyTemplateRollout(cfg RolloutConfig) *NotifyTemplateRollout {
	return &NotifyTemplateRollout{
		cfg:           cfg,
		contracts:     make(map[string]ChannelContract),
		variants:      make(map[variantKey]*Variant),
		rollouts:      make(map[rolloutKey]*ChannelRollout),
		notifications: make(map[string]*NotificationRecord),
	}
}

func (r *NotifyTemplateRollout) Config() RolloutConfig {
	return r.cfg
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func isValidVariableType(typeName string) bool {
	switch typeName {
	case "string", "number", "bool":
		return true
	default:
		return false
	}
}

func cloneStringMap(input map[string]string) map[string]string {
	if input == nil {
		return nil
	}
	output := make(map[string]string, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}

func cloneAnyMap(input map[string]any) map[string]any {
	if input == nil {
		return nil
	}
	output := make(map[string]any, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}

func cloneContract(contract ChannelContract) ChannelContract {
	contract.Required = cloneStringMap(contract.Required)
	return contract
}

func cloneVariant(variant *Variant) Variant {
	if variant == nil {
		return Variant{}
	}
	return Variant{
		TemplateID: variant.TemplateID,
		Channel:    variant.Channel,
		VariantID:  variant.VariantID,
		Body:       variant.Body,
		Variables:  cloneStringMap(variant.Variables),
		State:      variant.State,
	}
}

func cloneNotification(record *NotificationRecord) NotificationRecord {
	if record == nil {
		return NotificationRecord{}
	}
	output := *record
	output.Snapshot.Variables = cloneAnyMap(record.Snapshot.Variables)
	return output
}

func validateDeclaredTypes(variables map[string]string) error {
	for name, typeName := range variables {
		if isBlank(name) || !isValidVariableType(typeName) {
			return ErrInvalidContract
		}
	}
	return nil
}

func variableValueMatchesType(typeName string, value any) bool {
	if value == nil {
		return false
	}
	if number, ok := value.(json.Number); ok {
		return typeName == "number" && number != ""
	}
	switch typeName {
	case "string":
		_, ok := value.(string)
		return ok
	case "bool":
		_, ok := value.(bool)
		return ok
	case "number":
		kind := reflect.TypeOf(value).Kind()
		switch kind {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
			reflect.Float32, reflect.Float64:
			return true
		default:
			return false
		}
	default:
		return false
	}
}

func validateCallVariables(declarations map[string]string, values map[string]any) (missing []string, mismatched []string) {
	missing = make([]string, 0)
	mismatched = make([]string, 0)
	for name, typeName := range declarations {
		value, exists := values[name]
		if !exists {
			missing = append(missing, name)
			continue
		}
		if !variableValueMatchesType(typeName, value) {
			mismatched = append(mismatched, name)
		}
	}
	sort.Strings(missing)
	sort.Strings(mismatched)
	return missing, mismatched
}

func formatVariableValue(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	if number, ok := value.(json.Number); ok {
		return number.String()
	}
	return fmt.Sprint(value)
}

func renderBody(body string, values map[string]any) string {
	return placeholderPattern.ReplaceAllStringFunc(body, func(placeholder string) string {
		matches := placeholderPattern.FindStringSubmatch(placeholder)
		if len(matches) < 2 {
			return placeholder
		}
		name := matches[1]
		value, exists := values[name]
		if !exists {
			return placeholder
		}
		return formatVariableValue(value)
	})
}

func snapshotCorrupt() error {
	return fmt.Errorf("%w: inconsistent rollout snapshot", ErrBadSnapshot)
}

func isValidVariantState(state string) bool {
	switch state {
	case VariantStateDraft, VariantStateValidated, VariantStateCanary, VariantStateFull, VariantStateRetired:
		return true
	default:
		return false
	}
}

func (r *NotifyTemplateRollout) SetChannelContract(channel string, required map[string]string) (ChannelContract, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if isBlank(channel) {
		return ChannelContract{}, ErrInvalidChannel
	}
	if len(required) == 0 {
		return ChannelContract{}, ErrInvalidContract
	}
	copiedRequired := make(map[string]string, len(required))
	for name, typeName := range required {
		if isBlank(name) || !isValidVariableType(typeName) {
			return ChannelContract{}, ErrInvalidContract
		}
		copiedRequired[name] = typeName
	}
	contract := ChannelContract{Channel: channel, Required: copiedRequired}
	r.contracts[channel] = cloneContract(contract)
	return cloneContract(contract), nil
}

func (r *NotifyTemplateRollout) ChannelContract(channel string) (ChannelContract, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	contract, ok := r.contracts[channel]
	if !ok {
		return ChannelContract{}, false
	}
	return cloneContract(contract), true
}

func (r *NotifyTemplateRollout) DraftVariant(spec VariantSpec) (Variant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if isBlank(spec.TemplateID) || isBlank(spec.Channel) || isBlank(spec.VariantID) || isBlank(spec.Body) {
		return Variant{}, ErrInvalidVariant
	}
	if _, ok := r.contracts[spec.Channel]; !ok {
		return Variant{}, ErrUnknownChannel
	}
	if err := validateDeclaredTypes(spec.Variables); err != nil {
		return Variant{}, err
	}
	key := variantKey{
		templateID: spec.TemplateID,
		channel:    spec.Channel,
		variantID:  spec.VariantID,
	}
	if _, exists := r.variants[key]; exists {
		return Variant{}, ErrVariantExists
	}
	if len(r.variants) >= r.cfg.MaxVariants {
		return Variant{}, ErrVariantLimit
	}
	variant := &Variant{
		TemplateID: spec.TemplateID,
		Channel:    spec.Channel,
		VariantID:  spec.VariantID,
		Body:       spec.Body,
		Variables:  cloneStringMap(spec.Variables),
		State:      VariantStateDraft,
	}
	r.variants[key] = variant
	return cloneVariant(variant), nil
}

func (r *NotifyTemplateRollout) ValidateContract(templateID, channel, variantID string) (ContractReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	key := variantKey{templateID: templateID, channel: channel, variantID: variantID}
	variant, ok := r.variants[key]
	if !ok {
		return ContractReport{TemplateID: templateID, Channel: channel, VariantID: variantID}, ErrVariantNotFound
	}
	contract, ok := r.contracts[channel]
	if !ok {
		return ContractReport{TemplateID: templateID, Channel: channel, VariantID: variantID}, ErrUnknownChannel
	}

	missing := make([]string, 0)
	mismatched := make([]string, 0)
	requiredNames := make([]string, 0, len(contract.Required))
	for name := range contract.Required {
		requiredNames = append(requiredNames, name)
	}
	sort.Strings(requiredNames)
	for _, name := range requiredNames {
		declaredType, declared := variant.Variables[name]
		if !declared {
			missing = append(missing, name)
			continue
		}
		if declaredType != contract.Required[name] {
			mismatched = append(mismatched, name)
		}
	}

	report := ContractReport{
		TemplateID: templateID,
		Channel:    channel,
		VariantID:  variantID,
		Valid:      len(missing) == 0 && len(mismatched) == 0,
		Missing:    missing,
		Mismatched: mismatched,
	}
	if !report.Valid {
		return report, fmt.Errorf("%w: missing [%s], mismatched [%s]", ErrContractInvalid, strings.Join(missing, ","), strings.Join(mismatched, ","))
	}
	if variant.State == VariantStateDraft {
		variant.State = VariantStateValidated
	}
	return report, nil
}

func (r *NotifyTemplateRollout) EnableCanary(templateID, channel, variantID string, percent int) (Variant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if percent < 1 || percent > 99 {
		return Variant{}, ErrInvalidPercent
	}
	key := variantKey{templateID: templateID, channel: channel, variantID: variantID}
	variant, ok := r.variants[key]
	if !ok {
		return Variant{}, ErrVariantNotFound
	}
	pointerKey := rolloutKey{templateID: templateID, channel: channel}
	rollout := r.rollouts[pointerKey]

	if variant.State == VariantStateCanary && rollout != nil && rollout.CanaryVariant == variantID {
		rollout.CanaryPercent = percent
		return cloneVariant(variant), nil
	}
	if variant.State != VariantStateValidated {
		return Variant{}, ErrStateConflict
	}
	if rollout != nil && rollout.CanaryVariant != "" && rollout.CanaryVariant != variantID {
		return Variant{}, ErrStateConflict
	}
	if rollout == nil {
		rollout = &ChannelRollout{TemplateID: templateID, Channel: channel}
		r.rollouts[pointerKey] = rollout
	}
	rollout.CanaryVariant = variantID
	rollout.CanaryPercent = percent
	variant.State = VariantStateCanary
	return cloneVariant(variant), nil
}

func (r *NotifyTemplateRollout) Promote(templateID, channel, variantID string) (Variant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	key := variantKey{templateID: templateID, channel: channel, variantID: variantID}
	variant, ok := r.variants[key]
	if !ok {
		return Variant{}, ErrVariantNotFound
	}
	pointerKey := rolloutKey{templateID: templateID, channel: channel}
	rollout := r.rollouts[pointerKey]
	if rollout == nil || variant.State != VariantStateCanary || rollout.CanaryVariant != variantID {
		return Variant{}, ErrStateConflict
	}

	previousActiveID := rollout.ActiveVariant
	if previousActiveID != "" {
		previousActive, ok := r.variants[variantKey{templateID: templateID, channel: channel, variantID: previousActiveID}]
		if !ok || previousActive.State != VariantStateFull {
			return Variant{}, ErrStateConflict
		}
		previousActive.State = VariantStateRetired
		rollout.PreviousVariant = previousActiveID
	}

	variant.State = VariantStateFull
	rollout.ActiveVariant = variantID
	rollout.CanaryVariant = ""
	rollout.CanaryPercent = 0
	return cloneVariant(variant), nil
}

func (r *NotifyTemplateRollout) Rollback(templateID, channel string) (Variant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	pointerKey := rolloutKey{templateID: templateID, channel: channel}
	rollout, ok := r.rollouts[pointerKey]
	if !ok || isBlank(rollout.PreviousVariant) {
		return Variant{}, ErrNoRollbackTarget
	}
	target, ok := r.variants[variantKey{templateID: templateID, channel: channel, variantID: rollout.PreviousVariant}]
	if !ok || target.State != VariantStateRetired {
		return Variant{}, ErrNoRollbackTarget
	}

	currentID := rollout.ActiveVariant
	if currentID == rollout.PreviousVariant {
		return Variant{}, ErrStateConflict
	}
	var current *Variant
	if currentID != "" {
		current, ok = r.variants[variantKey{templateID: templateID, channel: channel, variantID: currentID}]
		if !ok || current.State != VariantStateFull {
			return Variant{}, ErrStateConflict
		}
	}

	if current != nil {
		current.State = VariantStateRetired
	}
	target.State = VariantStateFull
	rollout.ActiveVariant = rollout.PreviousVariant
	rollout.PreviousVariant = ""
	rollout.CanaryVariant = ""
	rollout.CanaryPercent = 0
	return cloneVariant(target), nil
}

func (r *NotifyTemplateRollout) Retire(templateID, channel, variantID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	key := variantKey{templateID: templateID, channel: channel, variantID: variantID}
	variant, ok := r.variants[key]
	if !ok {
		return ErrVariantNotFound
	}
	switch variant.State {
	case VariantStateDraft, VariantStateValidated, VariantStateCanary:
		wasCanary := variant.State == VariantStateCanary
		variant.State = VariantStateRetired
		if wasCanary {
			pointerKey := rolloutKey{templateID: templateID, channel: channel}
			if rollout := r.rollouts[pointerKey]; rollout != nil && rollout.CanaryVariant == variantID {
				rollout.CanaryVariant = ""
				rollout.CanaryPercent = 0
			}
		}
		return nil
	case VariantStateFull, VariantStateRetired:
		return ErrStateConflict
	default:
		return ErrStateConflict
	}
}

func (r *NotifyTemplateRollout) RenderPreview(templateID, channel, variantID string, variables map[string]any) (RenderResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	key := variantKey{templateID: templateID, channel: channel, variantID: variantID}
	variant, ok := r.variants[key]
	if !ok {
		return RenderResult{TemplateID: templateID, Channel: channel, VariantID: variantID}, ErrVariantNotFound
	}
	missing, mismatched := validateCallVariables(variant.Variables, variables)
	result := RenderResult{
		TemplateID: templateID,
		Channel:    channel,
		VariantID:  variantID,
		Missing:    []string{},
	}
	if len(missing) > 0 {
		result.Missing = missing
		return result, fmt.Errorf("%w: %s", ErrMissingVariable, strings.Join(missing, ","))
	}
	if len(mismatched) > 0 {
		return result, fmt.Errorf("%w: %s", ErrVariableType, strings.Join(mismatched, ","))
	}
	result.Text = renderBody(variant.Body, variables)
	return result, nil
}

func (r *NotifyTemplateRollout) selectVariant(req SendRequest) (*Variant, error) {
	if req.Bucket < 0 || req.Bucket > 99 {
		return nil, ErrInvalidBucket
	}
	pointerKey := rolloutKey{templateID: req.TemplateID, channel: req.Channel}
	rollout := r.rollouts[pointerKey]
	if rollout != nil && rollout.CanaryVariant != "" && req.Bucket < rollout.CanaryPercent {
		canary, ok := r.variants[variantKey{
			templateID: req.TemplateID,
			channel:    req.Channel,
			variantID:  rollout.CanaryVariant,
		}]
		if !ok || canary.State != VariantStateCanary {
			return nil, ErrNoActiveVariant
		}
		return canary, nil
	}
	if rollout != nil && rollout.ActiveVariant != "" {
		active, ok := r.variants[variantKey{
			templateID: req.TemplateID,
			channel:    req.Channel,
			variantID:  rollout.ActiveVariant,
		}]
		if ok && active.State == VariantStateFull {
			return active, nil
		}
	}
	return nil, ErrNoActiveVariant
}

func (r *NotifyTemplateRollout) Send(req SendRequest) (NotificationRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	selected, err := r.selectVariant(req)
	if err != nil {
		return NotificationRecord{}, err
	}
	missing, mismatched := validateCallVariables(selected.Variables, req.Variables)
	if len(missing) > 0 {
		return NotificationRecord{}, fmt.Errorf("%w: %s", ErrMissingVariable, strings.Join(missing, ","))
	}
	if len(mismatched) > 0 {
		return NotificationRecord{}, fmt.Errorf("%w: %s", ErrVariableType, strings.Join(mismatched, ","))
	}

	text := renderBody(selected.Body, req.Variables)
	r.notificationSeq++
	notificationID := fmt.Sprintf("notification-%d", r.notificationSeq)
	snapshot := TemplateSnapshot{
		VariantID: selected.VariantID,
		Body:      selected.Body,
		Variables: cloneAnyMap(req.Variables),
		Text:      text,
	}
	record := NotificationRecord{
		NotificationID: notificationID,
		TemplateID:     req.TemplateID,
		Channel:        req.Channel,
		Recipient:      req.Recipient,
		VariantID:      selected.VariantID,
		Text:           text,
		Snapshot:       snapshot,
		State:          NotificationStateSent,
	}
	r.notifications[notificationID] = &record
	return cloneNotification(&record), nil
}

func (r *NotifyTemplateRollout) Resend(notificationID string) (NotificationRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	original, ok := r.notifications[notificationID]
	if !ok {
		return NotificationRecord{}, ErrNotificationNotFound
	}
	r.notificationSeq++
	resent := cloneNotification(original)
	resent.NotificationID = fmt.Sprintf("notification-%d", r.notificationSeq)
	resent.State = NotificationStateResent
	r.notifications[resent.NotificationID] = &resent
	return cloneNotification(&resent), nil
}

func (r *NotifyTemplateRollout) Variant(templateID, channel, variantID string) (Variant, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := variantKey{templateID: templateID, channel: channel, variantID: variantID}
	variant, ok := r.variants[key]
	if !ok {
		return Variant{}, false
	}
	return cloneVariant(variant), true
}

func (r *NotifyTemplateRollout) RolloutState(templateID, channel string) (ChannelRollout, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := rolloutKey{templateID: templateID, channel: channel}
	rollout, ok := r.rollouts[key]
	if !ok {
		return ChannelRollout{}, false
	}
	return *rollout, true
}

func (r *NotifyTemplateRollout) Notification(notificationID string) (NotificationRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	record, ok := r.notifications[notificationID]
	if !ok {
		return NotificationRecord{}, false
	}
	return cloneNotification(record), true
}

func (r *NotifyTemplateRollout) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	document := snapshotDocument{Version: snapshotFormatVersion}
	for _, contract := range r.contracts {
		document.Contracts = append(document.Contracts, cloneContract(contract))
	}
	for _, variant := range r.variants {
		document.Variants = append(document.Variants, cloneVariant(variant))
	}
	for _, rollout := range r.rollouts {
		document.Rollouts = append(document.Rollouts, *rollout)
	}
	for _, record := range r.notifications {
		document.Notifications = append(document.Notifications, cloneNotification(record))
	}
	document.Sequence = r.notificationSeq

	data, err := json.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

func (r *NotifyTemplateRollout) Restore(data []byte) error {
	var document snapshotDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return fmt.Errorf("%w: %w", ErrBadSnapshot, err)
	}

	contracts := make(map[string]ChannelContract, len(document.Contracts))
	for _, contract := range document.Contracts {
		if isBlank(contract.Channel) || len(contract.Required) == 0 {
			return snapshotCorrupt()
		}
		required := make(map[string]string, len(contract.Required))
		for name, typeName := range contract.Required {
			if isBlank(name) || !isValidVariableType(typeName) {
				return snapshotCorrupt()
			}
			required[name] = typeName
		}
		contracts[contract.Channel] = ChannelContract{Channel: contract.Channel, Required: required}
	}

	variants := make(map[variantKey]*Variant, len(document.Variants))
	for _, item := range document.Variants {
		if isBlank(item.TemplateID) || isBlank(item.Channel) || isBlank(item.VariantID) || isBlank(item.Body) {
			return snapshotCorrupt()
		}
		if _, ok := contracts[item.Channel]; !ok {
			return snapshotCorrupt()
		}
		if !isValidVariantState(item.State) || validateDeclaredTypes(item.Variables) != nil {
			return snapshotCorrupt()
		}
		key := variantKey{templateID: item.TemplateID, channel: item.Channel, variantID: item.VariantID}
		if _, exists := variants[key]; exists {
			return snapshotCorrupt()
		}
		stored := item
		stored.Variables = cloneStringMap(item.Variables)
		variants[key] = &stored
	}

	rollouts := make(map[rolloutKey]*ChannelRollout, len(document.Rollouts))
	for _, item := range document.Rollouts {
		if isBlank(item.TemplateID) || isBlank(item.Channel) {
			return snapshotCorrupt()
		}
		key := rolloutKey{templateID: item.TemplateID, channel: item.Channel}
		if _, exists := rollouts[key]; exists {
			return snapshotCorrupt()
		}
		if item.CanaryPercent != 0 && (item.CanaryPercent < 1 || item.CanaryPercent > 99) {
			return snapshotCorrupt()
		}
		if item.ActiveVariant != "" {
			active, ok := variants[variantKey{templateID: item.TemplateID, channel: item.Channel, variantID: item.ActiveVariant}]
			if !ok || active.State != VariantStateFull {
				return snapshotCorrupt()
			}
		}
		if item.CanaryVariant != "" {
			canary, ok := variants[variantKey{templateID: item.TemplateID, channel: item.Channel, variantID: item.CanaryVariant}]
			if !ok || canary.State != VariantStateCanary || item.CanaryPercent < 1 {
				return snapshotCorrupt()
			}
		}
		if item.PreviousVariant != "" {
			if _, ok := variants[variantKey{templateID: item.TemplateID, channel: item.Channel, variantID: item.PreviousVariant}]; !ok {
				return snapshotCorrupt()
			}
		}
		if item.ActiveVariant != "" && item.ActiveVariant == item.CanaryVariant {
			return snapshotCorrupt()
		}
		stored := item
		rollouts[key] = &stored
	}

	for key, variant := range variants {
		switch variant.State {
		case VariantStateFull:
			rollout := rollouts[rolloutKey{templateID: key.templateID, channel: key.channel}]
			if rollout == nil || rollout.ActiveVariant != key.variantID {
				return snapshotCorrupt()
			}
		case VariantStateCanary:
			rollout := rollouts[rolloutKey{templateID: key.templateID, channel: key.channel}]
			if rollout == nil || rollout.CanaryVariant != key.variantID || rollout.CanaryPercent < 1 {
				return snapshotCorrupt()
			}
		}
	}

	notifications := make(map[string]*NotificationRecord, len(document.Notifications))
	for _, item := range document.Notifications {
		if item.NotificationID == "" || item.TemplateID == "" || item.Channel == "" || item.VariantID == "" {
			return snapshotCorrupt()
		}
		if _, exists := notifications[item.NotificationID]; exists {
			return snapshotCorrupt()
		}
		if item.VariantID != item.Snapshot.VariantID {
			return snapshotCorrupt()
		}
		if _, ok := variants[variantKey{templateID: item.TemplateID, channel: item.Channel, variantID: item.VariantID}]; !ok {
			return snapshotCorrupt()
		}
		if item.State != NotificationStateSent && item.State != NotificationStateResent {
			return snapshotCorrupt()
		}
		stored := item
		stored.Snapshot.Variables = cloneAnyMap(item.Snapshot.Variables)
		notifications[item.NotificationID] = &stored
	}

	sequence := document.Sequence
	if sequence < len(notifications) {
		sequence = len(notifications)
	}

	r.mu.Lock()
	r.contracts = contracts
	r.variants = variants
	r.rollouts = rollouts
	r.notifications = notifications
	r.notificationSeq = sequence
	r.mu.Unlock()
	return nil
}
