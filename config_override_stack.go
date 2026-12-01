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

const (
	hardMaxLayersPerKey = 8
	hardMaxTTL          = 24 * time.Hour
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
	mu        sync.Mutex
	cfg       OverrideConfig
	now       time.Time
	bases     map[string]BaseValue
	overrides map[string]*Override
	stacks    map[string][]*Override
	seqs      map[string]int
}

// NewConfigOverrideStack builds an empty stack with the given limits.
func NewConfigOverrideStack(cfg OverrideConfig) *ConfigOverrideStack {
	return &ConfigOverrideStack{
		cfg:       cfg,
		bases:     make(map[string]BaseValue),
		overrides: make(map[string]*Override),
		stacks:    make(map[string][]*Override),
		seqs:      make(map[string]int),
	}
}

// Config returns the limits the stack was built with.
func (s *ConfigOverrideStack) Config() OverrideConfig {
	return s.cfg
}

func (s *ConfigOverrideStack) maxLayers() int {
	limit := s.cfg.MaxLayersPerKey
	if limit <= 0 || limit > hardMaxLayersPerKey {
		limit = hardMaxLayersPerKey
	}
	return limit
}

func (s *ConfigOverrideStack) maxTTL() time.Duration {
	limit := s.cfg.MaxTTL
	if limit <= 0 || limit > hardMaxTTL {
		limit = hardMaxTTL
	}
	return limit
}

// SetNow moves the stack clock.
func (s *ConfigOverrideStack) SetNow(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

// SetBase writes the persistent value of one key.
func (s *ConfigOverrideStack) SetBase(key, value string) (BaseValue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(key) == "" {
		return BaseValue{}, ErrInvalidOverride
	}
	base := s.bases[key]
	base.Key = key
	base.Value = value
	base.Revision++
	s.bases[key] = base
	return base, nil
}

// BaseValue returns the persistent value of one key.
func (s *ConfigOverrideStack) BaseValue(key string) (BaseValue, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	base, ok := s.bases[key]
	return base, ok
}

func validScope(scope string) bool {
	return scope == ScopeGlobal || scope == ScopeTenant || scope == ScopeUser
}

// RegisterOverride pushes one temporary layer.
func (s *ConfigOverrideStack) RegisterOverride(spec OverrideSpec) (Override, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(spec.OverrideID) == "" || strings.TrimSpace(spec.Key) == "" {
		return Override{}, ErrInvalidOverride
	}
	if !validScope(spec.Scope) {
		return Override{}, ErrInvalidOverride
	}
	if spec.Scope != ScopeGlobal && strings.TrimSpace(spec.ScopeID) == "" {
		return Override{}, ErrInvalidOverride
	}
	if spec.TTL <= 0 || spec.TTL > s.maxTTL() {
		return Override{}, ErrInvalidTTL
	}
	if _, exists := s.overrides[spec.OverrideID]; exists {
		return Override{}, ErrOverrideExists
	}
	if len(s.stacks[spec.Key]) >= s.maxLayers() {
		return Override{}, ErrStackLimit
	}

	startsAt := spec.StartsAt
	if startsAt.IsZero() {
		startsAt = s.now
	}
	state := OverrideStateActive
	if startsAt.After(s.now) {
		state = OverrideStatePending
	}

	s.seqs[spec.Key]++
	override := &Override{
		OverrideID: spec.OverrideID,
		Key:        spec.Key,
		Scope:      spec.Scope,
		ScopeID:    spec.ScopeID,
		Value:      spec.Value,
		State:      state,
		Seq:        s.seqs[spec.Key],
		StartsAt:   startsAt,
		ExpiresAt:  startsAt.Add(spec.TTL),
	}
	s.overrides[override.OverrideID] = override
	s.stacks[override.Key] = append(s.stacks[override.Key], override)
	return *override, nil
}

// RevokeOverride removes one layer explicitly.
func (s *ConfigOverrideStack) RevokeOverride(overrideID string) (Override, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	override, ok := s.overrides[overrideID]
	if !ok {
		return Override{}, ErrOverrideNotFound
	}
	if override.State == OverrideStateRevoked || override.State == OverrideStateExpired {
		return *override, nil
	}
	override.State = OverrideStateRevoked
	s.removeFromStack(override)
	return *override, nil
}

func (s *ConfigOverrideStack) removeFromStack(override *Override) {
	stack := s.stacks[override.Key]
	for i, layer := range stack {
		if layer.OverrideID == override.OverrideID {
			s.stacks[override.Key] = append(stack[:i], stack[i+1:]...)
			return
		}
	}
}

// OverrideState returns a copy of one layer.
func (s *ConfigOverrideStack) OverrideState(overrideID string) (Override, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	override, ok := s.overrides[overrideID]
	if !ok {
		return Override{}, false
	}
	return *override, true
}

// StackFor lists the non-terminal layers of one key in registration order.
func (s *ConfigOverrideStack) StackFor(key string) []Override {
	s.mu.Lock()
	defer s.mu.Unlock()
	stack := s.stacks[key]
	if len(stack) == 0 {
		return nil
	}
	out := make([]Override, len(stack))
	for i, layer := range stack {
		out[i] = *layer
	}
	return out
}

func scopeMatches(layer *Override, subject Subject) bool {
	switch layer.Scope {
	case ScopeGlobal:
		return true
	case ScopeTenant:
		return subject.TenantID != "" && subject.TenantID == layer.ScopeID
	case ScopeUser:
		return subject.UserID != "" && subject.UserID == layer.ScopeID
	}
	return false
}

// scopeRank orders scopes from narrowest to widest.
func scopeRank(scope string) int {
	switch scope {
	case ScopeUser:
		return 0
	case ScopeTenant:
		return 1
	case ScopeGlobal:
		return 2
	}
	return 3
}

// findEffective returns the top active layer of the narrowest matching scope.
func (s *ConfigOverrideStack) findEffective(key string, subject Subject) *Override {
	stack := s.stacks[key]
	for rank := 0; rank <= 2; rank++ {
		for i := len(stack) - 1; i >= 0; i-- {
			layer := stack[i]
			if layer.State != OverrideStateActive {
				continue
			}
			if scopeRank(layer.Scope) == rank && scopeMatches(layer, subject) {
				return layer
			}
		}
	}
	return nil
}

// Effective resolves the value one subject observes for one key.
func (s *ConfigOverrideStack) Effective(key string, subject Subject) (EffectiveValue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	base, hasBase := s.bases[key]
	if layer := s.findEffective(key, subject); layer != nil {
		value := EffectiveValue{
			Key:        key,
			Value:      layer.Value,
			Source:     EffectiveSourceOverride,
			Scope:      layer.Scope,
			ScopeID:    layer.ScopeID,
			OverrideID: layer.OverrideID,
		}
		if hasBase {
			value.BaseRevision = base.Revision
		}
		return value, nil
	}
	if !hasBase {
		return EffectiveValue{}, ErrKeyNotFound
	}
	return EffectiveValue{
		Key:          key,
		Value:        base.Value,
		Source:       EffectiveSourceBase,
		BaseRevision: base.Revision,
	}, nil
}

// ExplainSource reports which layer or base supplied the effective value.
func (s *ConfigOverrideStack) ExplainSource(key string, subject Subject) (SourceExplanation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	explanation := SourceExplanation{Key: key}
	stack := s.stacks[key]
	for rank := 0; rank <= 2; rank++ {
		for i := len(stack) - 1; i >= 0; i-- {
			layer := stack[i]
			if layer.State != OverrideStateActive {
				continue
			}
			if scopeRank(layer.Scope) == rank && scopeMatches(layer, subject) {
				explanation.Layers = append(explanation.Layers, layer.OverrideID)
			}
		}
	}

	base, hasBase := s.bases[key]
	if layer := s.findEffective(key, subject); layer != nil {
		explanation.Chosen = layer.OverrideID
		explanation.Value = layer.Value
		return explanation, nil
	}
	if !hasBase {
		return SourceExplanation{}, ErrKeyNotFound
	}
	explanation.Chosen = EffectiveSourceBase
	explanation.Value = base.Value
	return explanation, nil
}

// AdvanceDue activates starting layers and drops layers whose lifetime elapsed.
func (s *ConfigOverrideStack) AdvanceDue(now time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now

	keys := make([]string, 0, len(s.stacks))
	for key := range s.stacks {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	changed := 0
	for _, key := range keys {
		stack := s.stacks[key]
		kept := stack[:0]
		for _, layer := range stack {
			if layer.State == OverrideStatePending && !now.Before(layer.StartsAt) {
				layer.State = OverrideStateActive
				changed++
			}
			if layer.State == OverrideStateActive && !now.Before(layer.ExpiresAt) {
				layer.State = OverrideStateExpired
				changed++
				continue
			}
			kept = append(kept, layer)
		}
		s.stacks[key] = kept
	}
	return changed, nil
}

type snapshotBase struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Revision int    `json:"revision"`
}

type snapshotOverride struct {
	OverrideID string    `json:"override_id"`
	Key        string    `json:"key"`
	Scope      string    `json:"scope"`
	ScopeID    string    `json:"scope_id"`
	Value      string    `json:"value"`
	State      string    `json:"state"`
	Seq        int       `json:"seq"`
	StartsAt   time.Time `json:"starts_at"`
	ExpiresAt  time.Time `json:"expires_at"`
}

type snapshot struct {
	Now       time.Time          `json:"now"`
	Bases     []snapshotBase     `json:"bases"`
	Overrides []snapshotOverride `json:"overrides"`
	Seqs      map[string]int     `json:"seqs"`
}

// Export serialises the stack for recovery.
func (s *ConfigOverrideStack) Export() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	snap := snapshot{
		Now:  s.now,
		Seqs: make(map[string]int, len(s.seqs)),
	}
	for key, seq := range s.seqs {
		snap.Seqs[key] = seq
	}
	keys := make([]string, 0, len(s.bases))
	for key := range s.bases {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		base := s.bases[key]
		snap.Bases = append(snap.Bases, snapshotBase{
			Key:      base.Key,
			Value:    base.Value,
			Revision: base.Revision,
		})
	}
	ids := make([]string, 0, len(s.overrides))
	for id := range s.overrides {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		layer := s.overrides[id]
		snap.Overrides = append(snap.Overrides, snapshotOverride{
			OverrideID: layer.OverrideID,
			Key:        layer.Key,
			Scope:      layer.Scope,
			ScopeID:    layer.ScopeID,
			Value:      layer.Value,
			State:      layer.State,
			Seq:        layer.Seq,
			StartsAt:   layer.StartsAt,
			ExpiresAt:  layer.ExpiresAt,
		})
	}
	return json.Marshal(snap)
}

func validState(state string) bool {
	switch state {
	case OverrideStatePending, OverrideStateActive, OverrideStateExpired, OverrideStateRevoked:
		return true
	}
	return false
}

// Restore replaces the stack content with an exported payload.
func (s *ConfigOverrideStack) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}

	bases := make(map[string]BaseValue, len(snap.Bases))
	for _, base := range snap.Bases {
		if strings.TrimSpace(base.Key) == "" || base.Revision <= 0 {
			return ErrBadSnapshot
		}
		if _, exists := bases[base.Key]; exists {
			return ErrBadSnapshot
		}
		bases[base.Key] = BaseValue{Key: base.Key, Value: base.Value, Revision: base.Revision}
	}

	overrides := make(map[string]*Override, len(snap.Overrides))
	stacks := make(map[string][]*Override)
	for _, entry := range snap.Overrides {
		if strings.TrimSpace(entry.OverrideID) == "" || strings.TrimSpace(entry.Key) == "" {
			return ErrBadSnapshot
		}
		if !validScope(entry.Scope) || !validState(entry.State) {
			return ErrBadSnapshot
		}
		if entry.Scope != ScopeGlobal && strings.TrimSpace(entry.ScopeID) == "" {
			return ErrBadSnapshot
		}
		if entry.Seq <= 0 || entry.ExpiresAt.Before(entry.StartsAt) {
			return ErrBadSnapshot
		}
		if _, exists := overrides[entry.OverrideID]; exists {
			return ErrBadSnapshot
		}
		layer := &Override{
			OverrideID: entry.OverrideID,
			Key:        entry.Key,
			Scope:      entry.Scope,
			ScopeID:    entry.ScopeID,
			Value:      entry.Value,
			State:      entry.State,
			Seq:        entry.Seq,
			StartsAt:   entry.StartsAt,
			ExpiresAt:  entry.ExpiresAt,
		}
		overrides[layer.OverrideID] = layer
		if layer.State == OverrideStatePending || layer.State == OverrideStateActive {
			stacks[layer.Key] = append(stacks[layer.Key], layer)
		}
	}

	seqs := make(map[string]int, len(snap.Seqs))
	for key, seq := range snap.Seqs {
		if seq < 0 {
			return ErrBadSnapshot
		}
		seqs[key] = seq
	}
	for key, stack := range stacks {
		sort.Slice(stack, func(i, j int) bool { return stack[i].Seq < stack[j].Seq })
		for i, layer := range stack {
			if i > 0 && layer.Seq == stack[i-1].Seq {
				return ErrBadSnapshot
			}
			if seqs[key] < layer.Seq {
				seqs[key] = layer.Seq
			}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = snap.Now
	s.bases = bases
	s.overrides = overrides
	s.stacks = stacks
	s.seqs = seqs
	return nil
}
