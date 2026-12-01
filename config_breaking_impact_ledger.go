package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidConsumer     = errors.New("invalid consumer declaration")
	ErrDeclarationExists   = errors.New("consumer declaration already exists")
	ErrDeclarationNotFound = errors.New("consumer declaration not found")
	ErrDeclarationLimit    = errors.New("consumer declaration limit reached")
	ErrDuplicateKey        = errors.New("duplicate key in declaration")
	ErrInvalidType         = errors.New("invalid key type")
	ErrInvalidEnum         = errors.New("invalid enum values")
	ErrInvalidReason       = errors.New("invalid reason")
	ErrImpactLimit         = errors.New("impact limit reached for key")
	ErrInvalidImpact       = errors.New("invalid impact item")
	ErrExemptionExists     = errors.New("active exemption already exists")
	ErrInvalidOperator     = errors.New("invalid operator")
	ErrInvalidTTL          = errors.New("invalid exemption ttl")
	ErrExemptionNotFound   = errors.New("exemption not found")
	ErrAlreadyRevoked      = errors.New("record already revoked")
	ErrBadSnapshot         = errors.New("malformed impact ledger snapshot")
)

// Breaking change types expanded into impact items.
const (
	ChangeDeleted           = "deleted"
	ChangeTypeNarrowing     = "type_narrowing"
	ChangeRequiredTightened = "required_tightened"
	ChangeEnumShrunk        = "enum_shrunk"
)

// Impact item states.
const (
	ImpactStatePending  = "pending"
	ImpactStateBlocking = "blocking"
	ImpactStateExempted = "exempted"
	ImpactStateExpired  = "expired"
)

// LedgerConfig carries the hard budgets of the ledger.
type LedgerConfig struct {
	MaxImpactsPerKey int
	MaxExemptionTTL  time.Duration
	MaxDeclarations  int
}

// KeyDeclaration is one key declared by a consumer or by a candidate release.
type KeyDeclaration struct {
	Key      string
	Type     string
	Required bool
	Enum     []string
}

// ConsumerDeclaration is the key set a consumer depends on.
type ConsumerDeclaration struct {
	ConsumerID   string
	Keys         []KeyDeclaration
	Revoked      bool
	RegisteredAt time.Time
}

// CandidateSchema is the full key set of a candidate release.
type CandidateSchema struct {
	Version string
	Keys    []KeyDeclaration
}

// ImpactItem is one breaking difference for one consumer.
type ImpactItem struct {
	ImpactID   string
	Key        string
	ChangeType string
	ConsumerID string
	State      string
	Detail     string
}

// Exemption binds to a single impact item until an absolute expiry time.
type Exemption struct {
	ExemptionID string
	ImpactID    string
	Operator    string
	GrantedAt   time.Time
	ExpiresAt   time.Time
	Revoked     bool
	RevokedAt   time.Time
}

// ReleaseDecision is the release gate result computed from current declarations.
type ReleaseDecision struct {
	Allowed       bool
	BlockedCount  int
	ExemptedCount int
	Blocking      []string
	Items         []ImpactItem
	DecidedAt     time.Time
}

// ConfigBreakingImpactLedger owns declarations, impact items and exemptions.
type ConfigBreakingImpactLedger struct {
	cfg LedgerConfig
}

// NewConfigBreakingImpactLedger builds an empty ledger with the given budgets.
func NewConfigBreakingImpactLedger(cfg LedgerConfig) *ConfigBreakingImpactLedger {
	return &ConfigBreakingImpactLedger{cfg: cfg}
}

// Config returns the budgets the ledger was built with.
func (l *ConfigBreakingImpactLedger) Config() LedgerConfig {
	return l.cfg
}

// SetNow moves the ledger clock used for absolute exemption expiry.
func (l *ConfigBreakingImpactLedger) SetNow(now time.Time) {
}

// RegisterDeclaration records the keys one consumer depends on.
func (l *ConfigBreakingImpactLedger) RegisterDeclaration(spec ConsumerDeclaration) (ConsumerDeclaration, error) {
	return ConsumerDeclaration{}, errNotImplemented
}

// RevokeDeclaration explicitly removes one consumer declaration.
func (l *ConfigBreakingImpactLedger) RevokeDeclaration(consumerID string) (ConsumerDeclaration, error) {
	return ConsumerDeclaration{}, errNotImplemented
}

// ComputeImpacts expands one candidate schema into impact items.
func (l *ConfigBreakingImpactLedger) ComputeImpacts(candidate CandidateSchema) ([]ImpactItem, error) {
	return nil, errNotImplemented
}

// GrantExemption binds one exemption to one impact item.
func (l *ConfigBreakingImpactLedger) GrantExemption(impactID, operator string, ttl time.Duration) (Exemption, error) {
	return Exemption{}, errNotImplemented
}

// RevokeExemption revokes one exemption immediately.
func (l *ConfigBreakingImpactLedger) RevokeExemption(exemptionID string) (Exemption, error) {
	return Exemption{}, errNotImplemented
}

// ReleaseDecision recomputes the gate from current declarations and clock.
func (l *ConfigBreakingImpactLedger) ReleaseDecision(candidate CandidateSchema) (ReleaseDecision, error) {
	return ReleaseDecision{}, errNotImplemented
}

// Impacts returns the current impact items in stable order.
func (l *ConfigBreakingImpactLedger) Impacts() []ImpactItem {
	return nil
}

// Exemption returns one exemption record.
func (l *ConfigBreakingImpactLedger) Exemption(exemptionID string) (Exemption, bool) {
	return Exemption{}, false
}

// Exemptions returns all exemption records in grant order.
func (l *ConfigBreakingImpactLedger) Exemptions() []Exemption {
	return nil
}

// ConsumerState returns one consumer declaration.
func (l *ConfigBreakingImpactLedger) ConsumerState(consumerID string) (ConsumerDeclaration, bool) {
	return ConsumerDeclaration{}, false
}

// Snapshot serialises the ledger content for recovery.
func (l *ConfigBreakingImpactLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the ledger content with a snapshot payload.
func (l *ConfigBreakingImpactLedger) Restore(data []byte) error {
	return errNotImplemented
}
