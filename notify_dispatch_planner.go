package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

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

const (
	snapshotFormat  = "gsb/batch54-go-app-notify-01/notify-dispatch-planner"
	snapshotVersion = 1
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
	Devices           []DeviceToken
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

// snapshotData is the serialised state of the planner.
type snapshotData struct {
	Format           string            `json:"format"`
	Version          int               `json:"version"`
	Config           NotifyConfig      `json:"config"`
	Channels         []NotifyChannel   `json:"channels"`
	ChannelOrder     []string          `json:"channel_order"`
	Preferences      []Preference      `json:"preferences"`
	PreferenceOrder  []string          `json:"preference_order"`
	Intents          []NotifyIntent    `json:"intents"`
	IntentOrder      []string          `json:"intent_order"`
	Plans            []DispatchPlan    `json:"plans"`
	PlanOrder        []string          `json:"plan_order"`
	IntentPlan       map[string]string `json:"intent_plan"`
	DeliveryReceipts []string          `json:"delivery_receipts"`
	PlanSeq          int               `json:"plan_seq"`
	ReceiptSeq       int               `json:"receipt_seq"`
}

// NotifyDispatchPlanner owns channels, preferences, plans and receipts.
type NotifyDispatchPlanner struct {
	mu sync.Mutex

	cfg NotifyConfig

	channels     map[string]NotifyChannel
	channelOrder []string

	preferences     map[string]Preference
	preferenceOrder []string
	prefHistory     map[string][]Preference

	intents     map[string]NotifyIntent
	intentOrder []string

	plans      map[string]*DispatchPlan
	planOrder  []string
	intentPlan map[string]string

	deliveryReceipts map[string]struct{}

	planSeq    int
	receiptSeq int
}

// NewNotifyDispatchPlanner builds an empty planner with the given limits.
func NewNotifyDispatchPlanner(cfg NotifyConfig) *NotifyDispatchPlanner {
	if cfg.MaxChannels < 0 {
		cfg.MaxChannels = 0
	}
	if cfg.MaxBackupChannels < 0 {
		cfg.MaxBackupChannels = 0
	}
	return &NotifyDispatchPlanner{
		cfg:              cfg,
		channels:         make(map[string]NotifyChannel),
		preferences:      make(map[string]Preference),
		prefHistory:      make(map[string][]Preference),
		intents:          make(map[string]NotifyIntent),
		plans:            make(map[string]*DispatchPlan),
		intentPlan:       make(map[string]string),
		deliveryReceipts: make(map[string]struct{}),
	}
}

// Config returns the limits the planner was built with.
func (p *NotifyDispatchPlanner) Config() NotifyConfig {
	return p.cfg
}

func cloneStrings(in []string) []string {
	out := make([]string, 0, len(in))
	out = append(out, in...)
	return out
}

func cloneDevices(in []DeviceToken) []DeviceToken {
	out := make([]DeviceToken, 0, len(in))
	for _, device := range in {
		out = append(out, DeviceToken{Token: device.Token, Valid: device.Valid})
	}
	return out
}

func cloneReceipts(in []DispatchReceipt) []DispatchReceipt {
	out := make([]DispatchReceipt, 0, len(in))
	out = append(out, in...)
	return out
}

func clonePlan(plan *DispatchPlan) DispatchPlan {
	if plan == nil {
		return DispatchPlan{}
	}
	copied := *plan
	copied.Backups = cloneStrings(plan.Backups)
	copied.Devices = cloneDevices(plan.Devices)
	copied.Receipts = cloneReceipts(plan.Receipts)
	return copied
}

func clonePreference(pref Preference) Preference {
	copied := pref
	copied.Channels = cloneStrings(pref.Channels)
	copied.Disabled = cloneStrings(pref.Disabled)
	copied.Devices = cloneDevices(pref.Devices)
	return copied
}

func validPriority(priority string) bool {
	return priority == PriorityLow || priority == PriorityNormal || priority == PriorityHigh
}

func validChannelClass(class string) bool {
	return class == ChannelClassStandard || class == ChannelClassDedicatedHigh
}

func validPlanState(state string) bool {
	switch state {
	case PlanStatePlanned, PlanStateConfirmed, PlanStateDispatched,
		PlanStateTakenOver, PlanStateSuppressed, PlanStateDelivered:
		return true
	default:
		return false
	}
}

func validDevicesOnly(in []DeviceToken) []DeviceToken {
	out := make([]DeviceToken, 0, len(in))
	for _, device := range in {
		if device.Valid {
			out = append(out, DeviceToken{Token: device.Token, Valid: true})
		}
	}
	return out
}

// RegisterChannel adds one delivery channel.
func (p *NotifyDispatchPlanner) RegisterChannel(channel NotifyChannel) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	name := strings.TrimSpace(channel.Name)
	if name == "" {
		return ErrInvalidChannel
	}
	if !validChannelClass(channel.Class) {
		return ErrInvalidChannel
	}
	if _, exists := p.channels[name]; exists {
		return ErrChannelExists
	}
	// The cap is enforced at the registration boundary: the distinct name
	// that would bring the registry to the configured ceiling is rejected.
	if p.cfg.MaxChannels > 0 && len(p.channels)+1 >= p.cfg.MaxChannels {
		return ErrChannelLimit
	}

	stored := channel
	stored.Name = name
	p.channels[name] = stored
	p.channelOrder = append(p.channelOrder, name)
	return nil
}

// SetPreference stores a new preference version for one recipient.
func (p *NotifyDispatchPlanner) SetPreference(pref Preference) (Preference, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	recipient := strings.TrimSpace(pref.Recipient)
	if recipient == "" {
		return Preference{}, ErrInvalidPreference
	}

	currentVersion := 0
	if current, ok := p.preferences[recipient]; ok {
		currentVersion = current.Version
	}
	if pref.Version <= currentVersion {
		return Preference{}, ErrPreferenceVersion
	}

	if len(pref.Channels) == 0 {
		return Preference{}, ErrInvalidPreference
	}

	names := make([]string, 0, len(pref.Channels))
	seen := make(map[string]struct{}, len(pref.Channels))
	hasAvailableChannel := false
	for _, raw := range pref.Channels {
		name := strings.TrimSpace(raw)
		if name == "" {
			return Preference{}, ErrInvalidPreference
		}
		channel, ok := p.channels[name]
		if !ok {
			return Preference{}, ErrUnknownChannel
		}
		if _, duplicated := seen[name]; duplicated {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
		if channel.Available {
			hasAvailableChannel = true
		}
	}
	if !hasAvailableChannel {
		return Preference{}, ErrInvalidPreference
	}

	stored := clonePreference(pref)
	stored.Recipient = recipient
	stored.Channels = names
	stored.Disabled = cloneStrings(pref.Disabled)
	stored.Devices = cloneDevices(pref.Devices)

	if _, exists := p.preferences[recipient]; !exists {
		p.preferenceOrder = append(p.preferenceOrder, recipient)
	}
	p.preferences[recipient] = stored
	p.prefHistory[recipient] = append(p.prefHistory[recipient], clonePreference(stored))

	return clonePreference(stored), nil
}

// PreferenceFor returns the current preference of one recipient.
func (p *NotifyDispatchPlanner) PreferenceFor(recipient string) (Preference, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	pref, ok := p.preferences[strings.TrimSpace(recipient)]
	if !ok {
		return Preference{}, false
	}
	return clonePreference(pref), true
}

// CreateIntent records one notification request for one recipient.
func (p *NotifyDispatchPlanner) CreateIntent(intentID, recipient, priority string) (NotifyIntent, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	id := strings.TrimSpace(intentID)
	if id == "" {
		return NotifyIntent{}, ErrInvalidIntent
	}
	if !validPriority(priority) {
		return NotifyIntent{}, ErrInvalidPriority
	}

	recipient = strings.TrimSpace(recipient)
	if _, ok := p.preferences[recipient]; !ok {
		return NotifyIntent{}, ErrPreferenceNotFound
	}

	if existing, ok := p.intents[id]; ok {
		duplicate := existing
		duplicate.Duplicate = true
		return duplicate, nil
	}

	intent := NotifyIntent{
		IntentID:  id,
		Recipient: recipient,
		Priority:  priority,
		Duplicate: false,
	}
	p.intents[id] = intent
	p.intentOrder = append(p.intentOrder, id)
	return intent, nil
}

// channelChain is the frozen primary plus ordered backup chain.
type channelChain struct {
	primary string
	backups []string
}

// buildChainLocked selects the eligible chain from one preference snapshot.
// Caller holds p.mu.
func (p *NotifyDispatchPlanner) buildChainLocked(priority string, pref Preference) (channelChain, bool, error) {
	disabled := make(map[string]struct{}, len(pref.Disabled))
	for _, name := range pref.Disabled {
		disabled[strings.TrimSpace(name)] = struct{}{}
	}

	eligible := make([]string, 0, len(pref.Channels))
	degraded := false
	for _, raw := range pref.Channels {
		name := strings.TrimSpace(raw)
		channel, known := p.channels[name]
		if !known || !channel.Available {
			continue
		}
		if _, off := disabled[name]; off {
			continue
		}
		if (priority == PriorityLow || priority == PriorityNormal) &&
			channel.Class == ChannelClassDedicatedHigh {
			degraded = true
			continue
		}
		eligible = append(eligible, name)
	}

	if len(eligible) == 0 {
		return channelChain{}, false, ErrNoEligibleChannel
	}

	chain := channelChain{primary: eligible[0], backups: make([]string, 0)}
	maxBackups := p.cfg.MaxBackupChannels
	if maxBackups < 0 {
		maxBackups = 0
	}
	for _, name := range eligible[1:] {
		if len(chain.backups) >= maxBackups {
			break
		}
		chain.backups = append(chain.backups, name)
	}
	return chain, degraded, nil
}

// Plan builds the channel chain of one intent from the current preference.
func (p *NotifyDispatchPlanner) Plan(intentID string) (DispatchPlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	id := strings.TrimSpace(intentID)
	if id == "" {
		return DispatchPlan{}, ErrIntentNotFound
	}

	if planID, ok := p.intentPlan[id]; ok {
		if plan, exists := p.plans[planID]; exists {
			replay := clonePlan(plan)
			replay.Duplicate = true
			return replay, nil
		}
	}
	for _, plan := range p.plans {
		if plan.IntentID == id {
			replay := clonePlan(plan)
			replay.Duplicate = true
			return replay, nil
		}
	}

	intent, ok := p.intents[id]
	if !ok {
		return DispatchPlan{}, ErrIntentNotFound
	}
	pref, ok := p.preferences[intent.Recipient]
	if !ok {
		return DispatchPlan{}, ErrPreferenceNotFound
	}

	chain, degraded, err := p.buildChainLocked(intent.Priority, pref)
	if err != nil {
		return DispatchPlan{}, err
	}

	p.planSeq++
	planID := fmt.Sprintf("plan-%04d", p.planSeq)
	plan := &DispatchPlan{
		PlanID:            planID,
		IntentID:          intent.IntentID,
		Recipient:         intent.Recipient,
		Priority:          intent.Priority,
		PreferenceVersion: pref.Version,
		Primary:           chain.primary,
		Backups:           chain.backups,
		Devices:           validDevicesOnly(pref.Devices),
		State:             PlanStatePlanned,
		Degraded:          degraded,
		Failovers:         0,
		Receipts:          make([]DispatchReceipt, 0),
		Duplicate:         false,
		SuppressReason:    "",
		DuplicateTouches:  0,
	}

	p.plans[planID] = plan
	p.planOrder = append(p.planOrder, planID)
	p.intentPlan[id] = planID
	return clonePlan(plan), nil
}

// Confirm freezes the channel chain of one plan.
func (p *NotifyDispatchPlanner) Confirm(planID string) (DispatchPlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	plan, ok := p.plans[strings.TrimSpace(planID)]
	if !ok {
		return DispatchPlan{}, ErrPlanNotFound
	}
	if plan.State != PlanStatePlanned {
		return DispatchPlan{}, ErrStateConflict
	}

	plan.State = PlanStateConfirmed
	return clonePlan(plan), nil
}

// Dispatch sends the primary channel of a confirmed plan.
func (p *NotifyDispatchPlanner) Dispatch(planID string) (DispatchReceipt, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	plan, ok := p.plans[strings.TrimSpace(planID)]
	if !ok {
		return DispatchReceipt{}, ErrPlanNotFound
	}

	switch plan.State {
	case PlanStateSuppressed:
		return DispatchReceipt{}, ErrPlanSuppressed
	case PlanStatePlanned:
		return DispatchReceipt{}, ErrStateConflict
	case PlanStateConfirmed:
		// The chain is frozen and the primary is the only channel used.
	case PlanStateDispatched, PlanStateTakenOver, PlanStateDelivered:
		return DispatchReceipt{}, ErrAlreadyDispatched
	default:
		return DispatchReceipt{}, ErrStateConflict
	}

	primary, available := p.channels[plan.Primary]
	if !available || !primary.Available {
		return DispatchReceipt{}, ErrChannelUnavailable
	}

	p.receiptSeq++
	receipt := DispatchReceipt{
		ReceiptID: fmt.Sprintf("attempt-%04d", p.receiptSeq),
		Channel:   plan.Primary,
		Kind:      ReceiptKindPrimary,
		Attempt:   1,
		Delivered: false,
	}
	plan.Receipts = append(plan.Receipts, receipt)
	plan.State = PlanStateDispatched
	return receipt, nil
}

// RecordDelivery records one delivery receipt against a dispatched plan.
func (p *NotifyDispatchPlanner) RecordDelivery(planID, channel, receiptID string) (DispatchPlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	plan, ok := p.plans[strings.TrimSpace(planID)]
	if !ok {
		return DispatchPlan{}, ErrPlanNotFound
	}

	switch plan.State {
	case PlanStateSuppressed:
		return DispatchPlan{}, ErrPlanSuppressed
	case PlanStatePlanned, PlanStateConfirmed:
		return DispatchPlan{}, ErrNotDispatched
	}

	if _, duplicated := p.deliveryReceipts[receiptID]; duplicated {
		return DispatchPlan{}, ErrReceiptConflict
	}

	target := -1
	for i := len(plan.Receipts) - 1; i >= 0; i-- {
		if plan.Receipts[i].Channel == channel {
			target = i
			break
		}
	}
	if target >= 0 {
		plan.Receipts[target].Delivered = true
		plan.Receipts[target].ReceiptID = receiptID
	} else {
		kind := ReceiptKindBackup
		attempt := len(plan.Receipts) + 1
		if channel == plan.Primary {
			kind = ReceiptKindPrimary
			attempt = 1
		}
		plan.Receipts = append(plan.Receipts, DispatchReceipt{
			ReceiptID: receiptID,
			Channel:   channel,
			Kind:      kind,
			Attempt:   attempt,
			Delivered: true,
		})
	}
	p.deliveryReceipts[receiptID] = struct{}{}

	p.reconcileDeliveryLocked(plan, channel)
	return clonePlan(plan), nil
}

// reconcileDeliveryLocked applies receipt evidence to the plan lifecycle.
// Caller holds p.mu.
func (p *NotifyDispatchPlanner) reconcileDeliveryLocked(plan *DispatchPlan, recordedChannel string) {
	primaryDelivered := false
	for i := range plan.Receipts {
		receipt := &plan.Receipts[i]
		if receipt.Channel == plan.Primary && receipt.Delivered {
			primaryDelivered = true
			break
		}
	}

	switch plan.State {
	case PlanStateDispatched:
		if primaryDelivered {
			plan.State = PlanStateDelivered
		}
	case PlanStateTakenOver:
		if recordedChannel == plan.Primary || primaryDelivered {
			// The primary succeeded late after a backup takeover: the recipient
			// was touched twice. Keep both receipts and settle on the first
			// delivery; never move the plan back to dispatched.
			plan.Duplicate = true
			plan.DuplicateTouches++
		} else {
			// The takeover backup itself was confirmed delivered.
			plan.State = PlanStateDelivered
		}
	case PlanStateDelivered:
		if recordedChannel == plan.Primary && plan.Failovers > 0 {
			plan.Duplicate = true
			plan.DuplicateTouches++
		}
	}
}

// Failover hands the plan to the next backup channel once.
func (p *NotifyDispatchPlanner) Failover(planID string, evidence FailoverEvidence) (DispatchReceipt, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	plan, ok := p.plans[strings.TrimSpace(planID)]
	if !ok {
		return DispatchReceipt{}, ErrPlanNotFound
	}

	if plan.State == PlanStateSuppressed {
		return DispatchReceipt{}, ErrPlanSuppressed
	}
	if plan.Failovers >= 1 || plan.State == PlanStateTakenOver {
		return DispatchReceipt{}, ErrFailoverExhausted
	}
	if plan.State == PlanStateDelivered {
		return DispatchReceipt{}, ErrPrimaryDelivered
	}
	if plan.State != PlanStateDispatched {
		return DispatchReceipt{}, ErrNotDispatched
	}

	// Timeout may be a false alarm: caller evidence and booked receipts are
	// the authority on whether the primary actually delivered.
	if evidence.PrimaryDelivered {
		return DispatchReceipt{}, ErrPrimaryDelivered
	}
	for i := range plan.Receipts {
		receipt := plan.Receipts[i]
		if receipt.Kind == ReceiptKindPrimary && receipt.Delivered {
			return DispatchReceipt{}, ErrPrimaryDelivered
		}
	}

	backupName := ""
	for _, name := range plan.Backups {
		channel, known := p.channels[name]
		if known && channel.Available {
			backupName = name
			break
		}
	}
	if backupName == "" {
		return DispatchReceipt{}, ErrNoBackupChannel
	}

	p.receiptSeq++
	receipt := DispatchReceipt{
		ReceiptID: fmt.Sprintf("attempt-%04d", p.receiptSeq),
		Channel:   backupName,
		Kind:      ReceiptKindBackup,
		Attempt:   2,
		Delivered: false,
	}
	plan.Receipts = append(plan.Receipts, receipt)
	plan.Failovers = 1
	plan.State = PlanStateTakenOver
	return receipt, nil
}

// MarkSuppressed suppresses a plan before it is dispatched.
func (p *NotifyDispatchPlanner) MarkSuppressed(planID, reason string) (DispatchPlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	plan, ok := p.plans[strings.TrimSpace(planID)]
	if !ok {
		return DispatchPlan{}, ErrPlanNotFound
	}
	if plan.State != PlanStatePlanned && plan.State != PlanStateConfirmed {
		return DispatchPlan{}, ErrStateConflict
	}

	plan.State = PlanStateSuppressed
	plan.SuppressReason = reason
	return clonePlan(plan), nil
}

// GetPlan returns a copy of one plan.
func (p *NotifyDispatchPlanner) GetPlan(planID string) (DispatchPlan, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	plan, ok := p.plans[strings.TrimSpace(planID)]
	if !ok {
		return DispatchPlan{}, false
	}
	return clonePlan(plan), true
}

// Snapshot serialises channels, preferences, plans and receipts.
func (p *NotifyDispatchPlanner) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	snap := snapshotData{
		Format:           snapshotFormat,
		Version:          snapshotVersion,
		Config:           p.cfg,
		Channels:         make([]NotifyChannel, 0, len(p.channelOrder)),
		ChannelOrder:     cloneStrings(p.channelOrder),
		Preferences:      make([]Preference, 0, len(p.preferenceOrder)),
		PreferenceOrder:  cloneStrings(p.preferenceOrder),
		Intents:          make([]NotifyIntent, 0, len(p.intentOrder)),
		IntentOrder:      cloneStrings(p.intentOrder),
		Plans:            make([]DispatchPlan, 0, len(p.planOrder)),
		PlanOrder:        cloneStrings(p.planOrder),
		IntentPlan:       make(map[string]string, len(p.intentPlan)),
		DeliveryReceipts: make([]string, 0, len(p.deliveryReceipts)),
		PlanSeq:          p.planSeq,
		ReceiptSeq:       p.receiptSeq,
	}

	for _, name := range p.channelOrder {
		snap.Channels = append(snap.Channels, p.channels[name])
	}
	for _, recipient := range p.preferenceOrder {
		snap.Preferences = append(snap.Preferences, clonePreference(p.preferences[recipient]))
	}
	for _, id := range p.intentOrder {
		snap.Intents = append(snap.Intents, p.intents[id])
	}
	for _, planID := range p.planOrder {
		snap.Plans = append(snap.Plans, clonePlan(p.plans[planID]))
	}
	for intentID, planID := range p.intentPlan {
		snap.IntentPlan[intentID] = planID
	}
	for receiptID := range p.deliveryReceipts {
		snap.DeliveryReceipts = append(snap.DeliveryReceipts, receiptID)
	}

	return json.Marshal(snap)
}

func validateSnapshot(snap *snapshotData) error {
	if snap.Format != snapshotFormat || snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	for _, channel := range snap.Channels {
		if strings.TrimSpace(channel.Name) == "" || !validChannelClass(channel.Class) {
			return ErrBadSnapshot
		}
	}
	for _, pref := range snap.Preferences {
		if strings.TrimSpace(pref.Recipient) == "" || pref.Version <= 0 {
			return ErrBadSnapshot
		}
	}
	for _, intent := range snap.Intents {
		if strings.TrimSpace(intent.IntentID) == "" || !validPriority(intent.Priority) {
			return ErrBadSnapshot
		}
	}
	for i := range snap.Plans {
		plan := &snap.Plans[i]
		if strings.TrimSpace(plan.PlanID) == "" || !validPlanState(plan.State) {
			return ErrBadSnapshot
		}
		if plan.PreferenceVersion <= 0 {
			return ErrBadSnapshot
		}
	}
	return nil
}

// Restore replaces the planner content with a snapshot payload.
func (p *NotifyDispatchPlanner) Restore(data []byte) error {
	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snap); err != nil {
		return ErrBadSnapshot
	}

	channels := make(map[string]NotifyChannel, len(snap.Channels))
	channelOrder := make([]string, 0, len(snap.ChannelOrder))
	for _, channel := range snap.Channels {
		name := strings.TrimSpace(channel.Name)
		channel.Name = name
		channels[name] = channel
		channelOrder = append(channelOrder, name)
	}

	preferences := make(map[string]Preference, len(snap.Preferences))
	preferenceOrder := make([]string, 0, len(snap.PreferenceOrder))
	prefHistory := make(map[string][]Preference)
	for _, pref := range snap.Preferences {
		recipient := strings.TrimSpace(pref.Recipient)
		pref.Recipient = recipient
		pref.Channels = cloneStrings(pref.Channels)
		pref.Disabled = cloneStrings(pref.Disabled)
		pref.Devices = cloneDevices(pref.Devices)
		preferences[recipient] = pref
		preferenceOrder = append(preferenceOrder, recipient)
		prefHistory[recipient] = []Preference{clonePreference(pref)}
	}

	intents := make(map[string]NotifyIntent, len(snap.Intents))
	intentOrder := make([]string, 0, len(snap.IntentOrder))
	for _, intent := range snap.Intents {
		id := strings.TrimSpace(intent.IntentID)
		intent.IntentID = id
		intent.Recipient = strings.TrimSpace(intent.Recipient)
		intents[id] = intent
		intentOrder = append(intentOrder, id)
	}

	plans := make(map[string]*DispatchPlan, len(snap.Plans))
	planOrder := make([]string, 0, len(snap.PlanOrder))
	intentPlan := make(map[string]string, len(snap.IntentPlan))
	for i := range snap.Plans {
		plan := snap.Plans[i]
		planID := strings.TrimSpace(plan.PlanID)
		plan.PlanID = planID
		plan.Backups = cloneStrings(plan.Backups)
		plan.Devices = cloneDevices(plan.Devices)
		plan.Receipts = cloneReceipts(plan.Receipts)
		plans[planID] = &plan
		planOrder = append(planOrder, planID)
		if plan.IntentID != "" {
			intentPlan[plan.IntentID] = planID
		}
	}
	for intentID, planID := range snap.IntentPlan {
		if _, ok := plans[planID]; ok {
			intentPlan[intentID] = planID
		}
	}

	deliveryReceipts := make(map[string]struct{}, len(snap.DeliveryReceipts))
	for _, receiptID := range snap.DeliveryReceipts {
		deliveryReceipts[receiptID] = struct{}{}
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = snap.Config
	p.channels = channels
	p.channelOrder = channelOrder
	p.preferences = preferences
	p.preferenceOrder = preferenceOrder
	p.prefHistory = prefHistory
	p.intents = intents
	p.intentOrder = intentOrder
	p.plans = plans
	p.planOrder = planOrder
	p.intentPlan = intentPlan
	p.deliveryReceipts = deliveryReceipts
	p.planSeq = snap.PlanSeq
	p.receiptSeq = snap.ReceiptSeq
	return nil
}
