package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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
type EventConsumerMigration struct {
	cfg MigrationConfig
}

// NewEventConsumerMigration builds an empty migration coordinator.
func NewEventConsumerMigration(cfg MigrationConfig) *EventConsumerMigration {
	return &EventConsumerMigration{cfg: cfg}
}

// Config returns the coordinator budgets.
func (m *EventConsumerMigration) Config() MigrationConfig {
	return m.cfg
}

// SetNow moves the coordinator clock used for window deadlines.
func (m *EventConsumerMigration) SetNow(now time.Time) {
}

// RegisterVersion adds a candidate contract version.
func (m *EventConsumerMigration) RegisterVersion(version string) (ContractVersion, error) {
	return ContractVersion{}, errNotImplemented
}

// OpenDualWindow starts dual writing for a candidate version.
func (m *EventConsumerMigration) OpenDualWindow(version string, window time.Duration) (ContractVersion, error) {
	return ContractVersion{}, errNotImplemented
}

// VersionState returns a copy of one contract version record.
func (m *EventConsumerMigration) VersionState(version string) (ContractVersion, bool) {
	return ContractVersion{}, false
}

// RegisterConsumer adds one consumer to the adoption list of a version.
func (m *EventConsumerMigration) RegisterConsumer(consumerID, version string) (ConsumerAdoption, error) {
	return ConsumerAdoption{}, errNotImplemented
}

// RemoveConsumer removes one consumer from the adoption list.
func (m *EventConsumerMigration) RemoveConsumer(consumerID string) error {
	return errNotImplemented
}

// MarkBlocked puts one registered consumer into the blocked state.
func (m *EventConsumerMigration) MarkBlocked(consumerID, version, reasonCode string) (ConsumerAdoption, error) {
	return ConsumerAdoption{}, errNotImplemented
}

// SwitchConsumer moves one consumer to the new version only.
func (m *EventConsumerMigration) SwitchConsumer(consumerID, version string) (ConsumerAdoption, error) {
	return ConsumerAdoption{}, errNotImplemented
}

// AdoptionList returns the consumers registered for a version.
func (m *EventConsumerMigration) AdoptionList(version string) []ConsumerAdoption {
	return nil
}

// DeliveryVersions reports which contract versions one consumer receives.
func (m *EventConsumerMigration) DeliveryVersions(consumerID string) ([]string, error) {
	return nil, errNotImplemented
}

// RetireVersion retires a version when no consumer blocks it.
func (m *EventConsumerMigration) RetireVersion(version string) (RetireResult, error) {
	return RetireResult{}, errNotImplemented
}

// WindowRemaining reports how long the dual writing window still runs.
func (m *EventConsumerMigration) WindowRemaining(version string) (time.Duration, error) {
	return 0, errNotImplemented
}

// ExpireDue demotes unswitched consumers of expired windows.
func (m *EventConsumerMigration) ExpireDue(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// Snapshot serialises versions, adoptions and window deadlines.
func (m *EventConsumerMigration) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the coordinator content with a snapshot payload.
func (m *EventConsumerMigration) Restore(data []byte) error {
	return errNotImplemented
}
