package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidVersion    = errors.New("invalid contract version")
	ErrVersionExists     = errors.New("contract version already registered")
	ErrVersionLimit      = errors.New("contract version limit reached")
	ErrInvalidWindow     = errors.New("invalid dual writing window")
	ErrMigrationActive   = errors.New("another migration is already active")
	ErrInvalidConsumerID = errors.New("invalid consumer id")
	ErrConsumerExists    = errors.New("consumer already registered")
	ErrConsumerLimit     = errors.New("consumer limit reached")
	ErrConsumerNotFound  = errors.New("consumer not registered")
	ErrConsumerBlocked   = errors.New("consumer is blocked")
	ErrInvalidReasonCode = errors.New("invalid block reason code")
	ErrStateConflict     = errors.New("migration state conflict")
	ErrWindowExpired     = errors.New("dual writing window expired")
	ErrNoWindow          = errors.New("dual writing window not open")
	ErrRetireBlocked     = errors.New("contract version retirement blocked")
	ErrBadSnapshot       = errors.New("malformed migration snapshot")
)

// Contract version states.
const (
	VersionCandidate   = "candidate"
	VersionDualWriting = "dual_writing"
	VersionSingleNew   = "single_new"
	VersionRetired     = "retired"
)

// Consumer adoption states.
const (
	ConsumerDualReceive      = "dual_receive"
	ConsumerSwitched         = "switched"
	ConsumerBlocked          = "blocked"
	ConsumerPendingMigration = "pending_migration"
)

// Retirement blocking reason codes.
const (
	ReasonConsumerBlocked  = "consumer_blocked"
	ReasonPendingMigration = "consumer_pending_migration"
)

// MigrationConfig carries the previous version and the hard limits.
type MigrationConfig struct {
	BaseVersion  string
	MaxConsumers int
	MaxVersions  int
	MaxWindow    time.Duration
}

// ContractVersion is one registered contract version under migration.
type ContractVersion struct {
	Version        string
	State          string
	WindowOpenedAt time.Time
	WindowDeadline time.Time
	ConsumerCount  int
}

// ConsumerAdoption records how one consumer follows the new version.
type ConsumerAdoption struct {
	ConsumerID string
	Version    string
	State      string
	ReasonCode string
	AdoptedAt  time.Time
	BlockedAt  time.Time
}

// RetireResult reports whether a version could be retired.
type RetireResult struct {
	Version     string
	Retired     bool
	ReasonCodes []string
	Pending     []string
}

// EventConsumerMigration coordinates contract upgrades through dual writing.
//
// Version records and the consumer adoption list live in the same critical
// section so every transition (switch, block, retire, expiry demotion) is
// decided against one consistent view of the coordinator.
type EventConsumerMigration struct {
	cfg MigrationConfig

	mu        sync.Mutex
	now       time.Time
	versions  map[string]*ContractVersion
	consumers map[string]*ConsumerAdoption
}

// snapshotPayload is the on-disk representation of a coordinator.
type snapshotPayload struct {
	Versions  []ContractVersion  `json:"versions"`
	Consumers []ConsumerAdoption `json:"consumers"`
}

// NewEventConsumerMigration builds an empty migration coordinator.
func NewEventConsumerMigration(cfg MigrationConfig) *EventConsumerMigration {
	return &EventConsumerMigration{
		cfg:       cfg,
		versions:  make(map[string]*ContractVersion),
		consumers: make(map[string]*ConsumerAdoption),
	}
}

// Config returns the coordinator budgets.
func (m *EventConsumerMigration) Config() MigrationConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// SetNow moves the coordinator clock used for window deadlines.
func (m *EventConsumerMigration) SetNow(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = now
}

// clock returns the current coordinator time, falling back to the wall clock.
func (m *EventConsumerMigration) clock() time.Time {
	if m.now.IsZero() {
		return time.Now()
	}
	return m.now
}

// RegisterVersion adds a candidate contract version.
func (m *EventConsumerMigration) RegisterVersion(version string) (ContractVersion, error) {
	if strings.TrimSpace(version) == "" {
		return ContractVersion{}, ErrInvalidVersion
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.versions[version]; exists {
		return ContractVersion{}, ErrVersionExists
	}
	if m.cfg.MaxVersions > 0 && len(m.versions) >= m.cfg.MaxVersions {
		return ContractVersion{}, ErrVersionLimit
	}

	record := &ContractVersion{
		Version:       version,
		State:         VersionCandidate,
		ConsumerCount: 0,
	}
	m.versions[version] = record
	return *record, nil
}

// OpenDualWindow starts dual writing for a candidate version.
func (m *EventConsumerMigration) OpenDualWindow(version string, window time.Duration) (ContractVersion, error) {
	if window <= 0 || (m.cfg.MaxWindow > 0 && window > m.cfg.MaxWindow) {
		return ContractVersion{}, ErrInvalidWindow
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	record, ok := m.versions[version]
	if !ok {
		return ContractVersion{}, ErrStateConflict
	}
	if record.State != VersionCandidate {
		return ContractVersion{}, ErrStateConflict
	}
	for _, other := range m.versions {
		if other.State == VersionDualWriting || other.State == VersionSingleNew {
			return ContractVersion{}, ErrMigrationActive
		}
	}

	openedAt := m.clock()
	record.WindowOpenedAt = openedAt
	record.WindowDeadline = openedAt.Add(window)
	record.State = VersionDualWriting
	return *record, nil
}

// VersionState returns a copy of one contract version record.
func (m *EventConsumerMigration) VersionState(version string) (ContractVersion, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, ok := m.versions[version]
	if !ok {
		return ContractVersion{}, false
	}
	return *record, true
}

// RegisterConsumer adds one consumer to the adoption list of a version.
// Re-registering the same consumer returns the existing adoption record.
func (m *EventConsumerMigration) RegisterConsumer(consumerID, version string) (ConsumerAdoption, error) {
	if strings.TrimSpace(consumerID) == "" {
		return ConsumerAdoption{}, ErrInvalidConsumerID
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	record, ok := m.versions[version]
	if !ok || record.State != VersionDualWriting {
		return ConsumerAdoption{}, ErrStateConflict
	}
	if !record.WindowDeadline.IsZero() && !m.clock().Before(record.WindowDeadline) {
		return ConsumerAdoption{}, ErrWindowExpired
	}
	if existing, ok := m.consumers[consumerID]; ok {
		return *existing, nil
	}
	if m.cfg.MaxConsumers > 0 && record.ConsumerCount >= m.cfg.MaxConsumers {
		return ConsumerAdoption{}, ErrConsumerLimit
	}

	adoption := &ConsumerAdoption{
		ConsumerID: consumerID,
		Version:    version,
		State:      ConsumerDualReceive,
		AdoptedAt:  m.clock(),
	}
	m.consumers[consumerID] = adoption
	record.ConsumerCount++
	return *adoption, nil
}

// RemoveConsumer removes one consumer from the adoption list. Records already
// counted (including switched ones) stay reflected in the version counts.
func (m *EventConsumerMigration) RemoveConsumer(consumerID string) error {
	if strings.TrimSpace(consumerID) == "" {
		return ErrInvalidConsumerID
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.consumers[consumerID]; !ok {
		return ErrConsumerNotFound
	}
	delete(m.consumers, consumerID)
	return nil
}

// MarkBlocked puts one dual-receiving consumer into the blocked state.
func (m *EventConsumerMigration) MarkBlocked(consumerID, version, reasonCode string) (ConsumerAdoption, error) {
	if strings.TrimSpace(reasonCode) == "" {
		return ConsumerAdoption{}, ErrInvalidReasonCode
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	record, ok := m.versions[version]
	if !ok || record.State == VersionCandidate || record.State == VersionRetired {
		return ConsumerAdoption{}, ErrStateConflict
	}
	adoption, ok := m.consumers[consumerID]
	if !ok || adoption.Version != version {
		return ConsumerAdoption{}, ErrConsumerNotFound
	}
	if adoption.State != ConsumerDualReceive {
		return ConsumerAdoption{}, ErrStateConflict
	}

	adoption.State = ConsumerBlocked
	adoption.ReasonCode = reasonCode
	adoption.BlockedAt = m.clock()
	return *adoption, nil
}

// SwitchConsumer moves one consumer to the new version only. When every
// remaining consumer has switched, the version enters single-new delivery.
func (m *EventConsumerMigration) SwitchConsumer(consumerID, version string) (ConsumerAdoption, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	record, ok := m.versions[version]
	if !ok || record.State == VersionCandidate || record.State == VersionRetired {
		return ConsumerAdoption{}, ErrStateConflict
	}
	adoption, ok := m.consumers[consumerID]
	if !ok || adoption.Version != version {
		return ConsumerAdoption{}, ErrConsumerNotFound
	}
	if adoption.State == ConsumerBlocked {
		return ConsumerAdoption{}, ErrConsumerBlocked
	}
	if adoption.State != ConsumerDualReceive {
		return ConsumerAdoption{}, ErrStateConflict
	}
	if !record.WindowDeadline.IsZero() && !m.clock().Before(record.WindowDeadline) {
		return ConsumerAdoption{}, ErrWindowExpired
	}

	adoption.State = ConsumerSwitched

	if record.State == VersionDualWriting {
		allSwitched := true
		for _, other := range m.consumers {
			if other.Version == version && other.State != ConsumerSwitched {
				allSwitched = false
				break
			}
		}
		if allSwitched {
			record.State = VersionSingleNew
		}
	}
	return *adoption, nil
}

// AdoptionList returns the consumers registered for a version, sorted by id.
func (m *EventConsumerMigration) AdoptionList(version string) []ConsumerAdoption {
	m.mu.Lock()
	defer m.mu.Unlock()

	list := make([]ConsumerAdoption, 0)
	for _, adoption := range m.consumers {
		if adoption.Version == version {
			list = append(list, *adoption)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].ConsumerID < list[j].ConsumerID
	})
	return list
}

// DeliveryVersions reports which contract versions one consumer receives.
func (m *EventConsumerMigration) DeliveryVersions(consumerID string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	adoption, ok := m.consumers[consumerID]
	if !ok {
		return []string{m.cfg.BaseVersion}, nil
	}

	switch adoption.State {
	case ConsumerDualReceive:
		return []string{m.cfg.BaseVersion, adoption.Version}, nil
	case ConsumerSwitched:
		return []string{adoption.Version}, nil
	default:
		return []string{m.cfg.BaseVersion}, nil
	}
}

// RetireVersion retires a version when no consumer blocks it.
func (m *EventConsumerMigration) RetireVersion(version string) (RetireResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	record, ok := m.versions[version]
	if !ok || (record.State != VersionDualWriting && record.State != VersionSingleNew) {
		return RetireResult{}, ErrStateConflict
	}

	result := RetireResult{Version: version}
	reasonSet := make(map[string]struct{})
	for _, adoption := range m.sortedConsumers() {
		if adoption.Version != version {
			continue
		}
		switch adoption.State {
		case ConsumerBlocked:
			reasonSet[ReasonConsumerBlocked] = struct{}{}
			result.Pending = append(result.Pending, adoption.ConsumerID)
		case ConsumerPendingMigration:
			reasonSet[ReasonPendingMigration] = struct{}{}
			result.Pending = append(result.Pending, adoption.ConsumerID)
		}
	}
	if len(result.Pending) > 0 {
		result.ReasonCodes = sortedKeys(reasonSet)
		return result, ErrRetireBlocked
	}

	record.State = VersionRetired
	result.Retired = true
	return result, nil
}

// WindowRemaining reports how long the dual writing window still runs.
func (m *EventConsumerMigration) WindowRemaining(version string) (time.Duration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	record, ok := m.versions[version]
	if !ok {
		return 0, ErrStateConflict
	}
	if record.WindowDeadline.IsZero() {
		return 0, ErrNoWindow
	}
	remaining := record.WindowDeadline.Sub(m.clock())
	if remaining < 0 {
		return 0, nil
	}
	return remaining, nil
}

// ExpireDue demotes unswitched consumers of expired windows to pending
// migration and stops dual delivery for them. It never forces a switch.
func (m *EventConsumerMigration) ExpireDue(now time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.now = now

	demoted := 0
	for _, record := range m.versions {
		if record.State != VersionDualWriting || record.WindowDeadline.IsZero() {
			continue
		}
		if now.Before(record.WindowDeadline) {
			continue
		}
		for _, adoption := range m.consumers {
			if adoption.Version == record.Version && adoption.State == ConsumerDualReceive {
				adoption.State = ConsumerPendingMigration
				demoted++
			}
		}
	}
	return demoted, nil
}

// Snapshot serialises versions, adoptions and window deadlines.
func (m *EventConsumerMigration) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	payload := snapshotPayload{
		Versions:  make([]ContractVersion, 0, len(m.versions)),
		Consumers: make([]ConsumerAdoption, 0, len(m.consumers)),
	}
	for _, record := range m.versions {
		payload.Versions = append(payload.Versions, *record)
	}
	sort.Slice(payload.Versions, func(i, j int) bool {
		return payload.Versions[i].Version < payload.Versions[j].Version
	})
	for _, adoption := range m.consumers {
		payload.Consumers = append(payload.Consumers, *adoption)
	}
	sort.Slice(payload.Consumers, func(i, j int) bool {
		return payload.Consumers[i].ConsumerID < payload.Consumers[j].ConsumerID
	})

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the coordinator content with a snapshot payload. A
// malformed payload leaves the current coordinator untouched.
func (m *EventConsumerMigration) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}

	versions := make(map[string]*ContractVersion, len(payload.Versions))
	for i := range payload.Versions {
		record := payload.Versions[i]
		if strings.TrimSpace(record.Version) == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := versions[record.Version]; duplicate {
			return ErrBadSnapshot
		}
		versions[record.Version] = &record
	}

	consumers := make(map[string]*ConsumerAdoption, len(payload.Consumers))
	for i := range payload.Consumers {
		adoption := payload.Consumers[i]
		if strings.TrimSpace(adoption.ConsumerID) == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := consumers[adoption.ConsumerID]; duplicate {
			return ErrBadSnapshot
		}
		consumers[adoption.ConsumerID] = &adoption
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.versions = versions
	m.consumers = consumers
	return nil
}

// sortedConsumers returns adoption records ordered by consumer id.
func (m *EventConsumerMigration) sortedConsumers() []ConsumerAdoption {
	list := make([]ConsumerAdoption, 0, len(m.consumers))
	for _, adoption := range m.consumers {
		list = append(list, *adoption)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].ConsumerID < list[j].ConsumerID
	})
	return list
}

// sortedKeys returns the keys of a set in ascending order.
func sortedKeys(set map[string]struct{}) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
