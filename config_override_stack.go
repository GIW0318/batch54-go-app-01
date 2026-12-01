package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidOverride  = errors.New("invalid config override")
	ErrInvalidTTL       = errors.New("invalid override ttl")
	ErrOverrideExists   = errors.New("config override already exists")
	ErrOverrideNotFound = errors.New("config override not found")
	ErrStackLimit       = errors.New("per-key override stack limit reached")
	ErrKeyNotFound      = errors.New("config key not found")
	ErrBadSnapshot      = errors.New("malformed override stack snapshot")
)

// Override scopes, from widest to narrowest.
const (
	ScopeGlobal = "global"
	ScopeTenant = "tenant"
	ScopeUser   = "user"
)

// Override lifecycle states.
const (
	OverrideStatePending = "pending"
	OverrideStateActive  = "active"
	OverrideStateExpired = "expired"
	OverrideStateRevoked = "revoked"
)

// Sources reported by an effective value.
const (
	EffectiveSourceOverride = "override"
	EffectiveSourceBase     = "base"
)

// OverrideConfig carries the per-key stack limit and the maximum lifetime.
type OverrideConfig struct {
	MaxLayersPerKey int
	MaxTTL          time.Duration
}

// Subject is the caller identity used to resolve the narrowest scope.
type Subject struct {
	TenantID string
	UserID   string
}

// OverrideSpec is the registration request of one temporary layer.
type OverrideSpec struct {
	OverrideID string
	Key        string
	Scope      string
	ScopeID    string
	Value      string
	TTL        time.Duration
	StartsAt   time.Time
}

// Override is one temporary layer in a key's scope stack.
type Override struct {
	OverrideID string
	Key        string
	Scope      string
	ScopeID    string
	Value      string
	State      string
	Seq        int
	StartsAt   time.Time
	ExpiresAt  time.Time
}

// BaseValue is the persistent value of one configuration key.
type BaseValue struct {
	Key      string
	Value    string
	Revision int
}

// EffectiveValue is the value one subject observes for one key.
type EffectiveValue struct {
	Key          string
	Value        string
	Source       string
	Scope        string
	ScopeID      string
	OverrideID   string
	BaseRevision int
}

// SourceExplanation describes how an effective value was chosen.
type SourceExplanation struct {
	Key    string
	Chosen string
	Value  string
	Layers []string
}

// ConfigOverrideStack owns base values and their temporary override stacks.
type ConfigOverrideStack struct {
	cfg OverrideConfig
}

// NewConfigOverrideStack builds an empty stack with the given limits.
func NewConfigOverrideStack(cfg OverrideConfig) *ConfigOverrideStack {
	return &ConfigOverrideStack{cfg: cfg}
}

// Config returns the limits the stack was built with.
func (s *ConfigOverrideStack) Config() OverrideConfig {
	return s.cfg
}

// SetNow moves the stack clock.
func (s *ConfigOverrideStack) SetNow(now time.Time) {
}

// SetBase writes the persistent value of one key.
func (s *ConfigOverrideStack) SetBase(key, value string) (BaseValue, error) {
	return BaseValue{}, errNotImplemented
}

// BaseValue returns the persistent value of one key.
func (s *ConfigOverrideStack) BaseValue(key string) (BaseValue, bool) {
	return BaseValue{}, false
}

// RegisterOverride pushes one temporary layer.
func (s *ConfigOverrideStack) RegisterOverride(spec OverrideSpec) (Override, error) {
	return Override{}, errNotImplemented
}

// RevokeOverride removes one layer explicitly.
func (s *ConfigOverrideStack) RevokeOverride(overrideID string) (Override, error) {
	return Override{}, errNotImplemented
}

// OverrideState returns a copy of one layer.
func (s *ConfigOverrideStack) OverrideState(overrideID string) (Override, bool) {
	return Override{}, false
}

// StackFor lists the non-terminal layers of one key in registration order.
func (s *ConfigOverrideStack) StackFor(key string) []Override {
	return nil
}

// Effective resolves the value one subject observes for one key.
func (s *ConfigOverrideStack) Effective(key string, subject Subject) (EffectiveValue, error) {
	return EffectiveValue{}, errNotImplemented
}

// ExplainSource reports which layer or base supplied the effective value.
func (s *ConfigOverrideStack) ExplainSource(key string, subject Subject) (SourceExplanation, error) {
	return SourceExplanation{}, errNotImplemented
}

// AdvanceDue activates starting layers and drops layers whose lifetime elapsed.
func (s *ConfigOverrideStack) AdvanceDue(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// Export serialises the stack for recovery.
func (s *ConfigOverrideStack) Export() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the stack content with an exported payload.
func (s *ConfigOverrideStack) Restore(data []byte) error {
	return errNotImplemented
}
