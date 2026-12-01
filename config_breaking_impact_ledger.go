package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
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
	Key      string   `json:"key"`
	Type     string   `json:"type"`
	Required bool     `json:"required"`
	Enum     []string `json:"enum,omitempty"`
}

// ConsumerDeclaration is the key set a consumer depends on.
type ConsumerDeclaration struct {
	ConsumerID   string           `json:"consumer_id"`
	Keys         []KeyDeclaration `json:"keys"`
	Revoked      bool             `json:"revoked,omitempty"`
	RegisteredAt time.Time        `json:"registered_at"`
}

// CandidateSchema is the full key set of a candidate release.
type CandidateSchema struct {
	Version string           `json:"version"`
	Keys    []KeyDeclaration `json:"keys"`
}

// ImpactItem is one breaking difference for one consumer.
type ImpactItem struct {
	ImpactID   string `json:"impact_id"`
	Key        string `json:"key"`
	ChangeType string `json:"change_type"`
	ConsumerID string `json:"consumer_id"`
	State      string `json:"state"`
	Detail     string `json:"detail"`
}

// Exemption binds to a single impact item until an absolute expiry time.
type Exemption struct {
	ExemptionID string    `json:"exemption_id"`
	ImpactID    string    `json:"impact_id"`
	Operator    string    `json:"operator"`
	GrantedAt   time.Time `json:"granted_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	Revoked     bool      `json:"revoked,omitempty"`
	RevokedAt   time.Time `json:"revoked_at,omitempty"`
}

// ReleaseDecision is the release gate result computed from current declarations.
type ReleaseDecision struct {
	Allowed       bool         `json:"allowed"`
	BlockedCount  int          `json:"blocked_count"`
	ExemptedCount int          `json:"exempted_count"`
	Blocking      []string     `json:"blocking,omitempty"`
	Items         []ImpactItem `json:"items"`
	DecidedAt     time.Time    `json:"decided_at"`
}

// ConfigBreakingImpactLedger owns declarations, impact items and exemptions.
type ConfigBreakingImpactLedger struct {
	mu sync.Mutex

	cfg LedgerConfig

	now        time.Time
	clockSet   bool
	clockFloor time.Time

	declarations map[string]ConsumerDeclaration

	impacts     []ImpactItem
	impactIndex map[string]int

	exemptions      []Exemption
	exemptionIndex  map[string]int
	nextExemptionID uint64
}

// NewConfigBreakingImpactLedger builds an empty ledger with the given budgets.
func NewConfigBreakingImpactLedger(cfg LedgerConfig) *ConfigBreakingImpactLedger {
	return &ConfigBreakingImpactLedger{
		cfg:             cfg,
		declarations:    make(map[string]ConsumerDeclaration),
		impactIndex:     make(map[string]int),
		exemptionIndex:  make(map[string]int),
		nextExemptionID: 1,
	}
}

// Config returns the budgets the ledger was built with.
func (l *ConfigBreakingImpactLedger) Config() LedgerConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// SetNow moves the ledger clock used for absolute exemption expiry. The ledger
// clock is monotonic: once set, moving it backwards cannot revive an exemption.
func (l *ConfigBreakingImpactLedger) SetNow(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Before(l.clockFloor) {
		now = l.clockFloor
	}
	if !l.clockSet || now.After(l.now) {
		l.now = now
		l.clockSet = true
	}
}

// RegisterDeclaration records the keys one consumer depends on.
func (l *ConfigBreakingImpactLedger) RegisterDeclaration(spec ConsumerDeclaration) (ConsumerDeclaration, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	normalized, err := normalizeDeclaration(spec, l.clockNowLocked(), time.Time{})
	if err != nil {
		return ConsumerDeclaration{}, err
	}
	if _, exists := l.declarations[normalized.ConsumerID]; exists {
		return ConsumerDeclaration{}, ErrDeclarationExists
	}
	if len(l.declarations) >= l.cfg.MaxDeclarations {
		return ConsumerDeclaration{}, ErrDeclarationLimit
	}
	if normalized.RegisteredAt.IsZero() {
		normalized.RegisteredAt = l.clockNowLocked()
	}

	l.declarations[normalized.ConsumerID] = normalized
	return cloneDeclaration(normalized), nil
}

// RevokeDeclaration explicitly removes one consumer declaration.
func (l *ConfigBreakingImpactLedger) RevokeDeclaration(consumerID string) (ConsumerDeclaration, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	consumerID = strings.TrimSpace(consumerID)
	declaration, ok := l.declarations[consumerID]
	if !ok {
		return ConsumerDeclaration{}, ErrDeclarationNotFound
	}
	if declaration.Revoked {
		return ConsumerDeclaration{}, ErrAlreadyRevoked
	}
	declaration.Revoked = true
	l.declarations[consumerID] = declaration
	l.removeConsumerImpactsLocked(consumerID)
	return cloneDeclaration(declaration), nil
}

// ComputeImpacts expands one candidate schema into impact items.
func (l *ConfigBreakingImpactLedger) ComputeImpacts(candidate CandidateSchema) ([]ImpactItem, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	items, err := l.computeImpactsLocked(candidate, l.clockNowLocked(), false)
	if err != nil {
		return nil, err
	}
	l.replaceImpactsLocked(items)
	return cloneImpactItems(items), nil
}

// GrantExemption binds one exemption to one impact item.
func (l *ConfigBreakingImpactLedger) GrantExemption(impactID, operator string, ttl time.Duration) (Exemption, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if _, ok := l.impactIndex[impactID]; !ok {
		return Exemption{}, ErrInvalidImpact
	}
	operator = strings.TrimSpace(operator)
	if operator == "" {
		return Exemption{}, ErrInvalidOperator
	}
	if ttl <= 0 || ttl > l.cfg.MaxExemptionTTL {
		return Exemption{}, ErrInvalidTTL
	}

	grantedAt := l.clockNowLocked()
	if _, ok := l.activeExemptionLocked(impactID, grantedAt); ok {
		return Exemption{}, ErrExemptionExists
	}

	exemptionID := l.nextExemptionIDLocked()
	exemption := Exemption{
		ExemptionID: exemptionID,
		ImpactID:    impactID,
		Operator:    operator,
		GrantedAt:   grantedAt,
		ExpiresAt:   grantedAt.Add(ttl),
	}
	l.exemptions = append(l.exemptions, exemption)
	l.exemptionIndex[exemptionID] = len(l.exemptions) - 1

	if index, ok := l.impactIndex[impactID]; ok && l.impacts[index].State != ImpactStateExempted {
		l.impacts[index].State = ImpactStateExempted
	}
	return exemption, nil
}

// RevokeExemption revokes one exemption immediately. The exemption record is
// retained even when its impact item no longer exists.
func (l *ConfigBreakingImpactLedger) RevokeExemption(exemptionID string) (Exemption, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	index, ok := l.exemptionIndex[exemptionID]
	if !ok {
		return Exemption{}, ErrExemptionNotFound
	}
	exemption := l.exemptions[index]
	if exemption.Revoked {
		return Exemption{}, ErrAlreadyRevoked
	}

	exemption.Revoked = true
	exemption.RevokedAt = l.clockNowLocked()
	l.exemptions[index] = exemption

	if impactIndex, ok := l.impactIndex[exemption.ImpactID]; ok {
		at := l.clockNowLocked()
		l.impacts[impactIndex].State = l.stateForImpactLocked(l.impacts[impactIndex], at, true)
	}
	return exemption, nil
}

// ReleaseDecision recomputes the gate from current declarations and clock.
func (l *ConfigBreakingImpactLedger) ReleaseDecision(candidate CandidateSchema) (ReleaseDecision, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	at := l.clockNowLocked()
	items, err := l.computeImpactsLocked(candidate, at, true)
	if err != nil {
		return ReleaseDecision{}, err
	}

	decision := ReleaseDecision{
		Allowed:   true,
		Items:     cloneImpactItems(items),
		DecidedAt: at,
	}
	for _, item := range items {
		if item.State == ImpactStateExempted {
			decision.ExemptedCount++
			continue
		}
		decision.Allowed = false
		decision.BlockedCount++
		decision.Blocking = append(decision.Blocking, item.ImpactID)
	}

	l.replaceImpactsLocked(items)
	return decision, nil
}

// Impacts returns the current impact items in stable order.
func (l *ConfigBreakingImpactLedger) Impacts() []ImpactItem {
	l.mu.Lock()
	defer l.mu.Unlock()

	at := l.clockNowLocked()
	for i := range l.impacts {
		l.impacts[i].State = l.stateForImpactLocked(l.impacts[i], at, false)
	}
	return cloneImpactItems(l.impacts)
}

// Exemption returns one exemption record.
func (l *ConfigBreakingImpactLedger) Exemption(exemptionID string) (Exemption, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	index, ok := l.exemptionIndex[exemptionID]
	if !ok {
		return Exemption{}, false
	}
	return l.exemptions[index], true
}

// Exemptions returns all exemption records in grant order.
func (l *ConfigBreakingImpactLedger) Exemptions() []Exemption {
	l.mu.Lock()
	defer l.mu.Unlock()

	result := make([]Exemption, len(l.exemptions))
	copy(result, l.exemptions)
	return result
}

// ConsumerState returns one consumer declaration.
func (l *ConfigBreakingImpactLedger) ConsumerState(consumerID string) (ConsumerDeclaration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	declaration, ok := l.declarations[strings.TrimSpace(consumerID)]
	if !ok {
		return ConsumerDeclaration{}, false
	}
	return cloneDeclaration(declaration), true
}

type ledgerSnapshot struct {
	Version         int                   `json:"version"`
	Now             time.Time             `json:"now"`
	ClockSet        bool                  `json:"clock_set"`
	NextExemptionID uint64                `json:"next_exemption_id"`
	Declarations    []ConsumerDeclaration `json:"declarations"`
	Impacts         []ImpactItem          `json:"impacts"`
	Exemptions      []Exemption           `json:"exemptions"`
}

// Snapshot serialises the ledger content for recovery.
func (l *ConfigBreakingImpactLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	declarations := make([]ConsumerDeclaration, 0, len(l.declarations))
	for _, declaration := range l.declarations {
		declarations = append(declarations, cloneDeclaration(declaration))
	}
	sort.Slice(declarations, func(i, j int) bool {
		return declarations[i].ConsumerID < declarations[j].ConsumerID
	})

	at := l.clockNowLocked()
	impacts := cloneImpactItems(l.impacts)
	for i := range impacts {
		impacts[i].State = l.stateForImpactLocked(impacts[i], at, false)
	}

	nextExemptionID := l.nextExemptionID
	if nextExemptionID == 0 {
		nextExemptionID = 1
	}
	payload := ledgerSnapshot{
		Version:         1,
		Now:             at,
		ClockSet:        true,
		NextExemptionID: nextExemptionID,
		Declarations:    declarations,
		Impacts:         impacts,
		Exemptions:      append(make([]Exemption, 0, len(l.exemptions)), l.exemptions...),
	}
	return json.Marshal(payload)
}

// Restore replaces the ledger content with a snapshot payload. Parsing and
// validation happen before any ledger field is changed.
func (l *ConfigBreakingImpactLedger) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	var payload ledgerSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return ErrBadSnapshot
	}
	if err := ensureEOF(decoder); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != 1 || payload.NextExemptionID == 0 {
		return ErrBadSnapshot
	}

	declarations := make(map[string]ConsumerDeclaration, len(payload.Declarations))
	for _, declaration := range payload.Declarations {
		normalized, err := normalizeDeclaration(declaration, payload.Now, declaration.RegisteredAt)
		if err != nil {
			return ErrBadSnapshot
		}
		if _, exists := declarations[normalized.ConsumerID]; exists {
			return ErrBadSnapshot
		}
		declarations[normalized.ConsumerID] = normalized
	}

	impacts := make([]ImpactItem, 0, len(payload.Impacts))
	impactIndex := make(map[string]int, len(payload.Impacts))
	for _, item := range payload.Impacts {
		if !validImpactItem(item) {
			return ErrBadSnapshot
		}
		if _, exists := impactIndex[item.ImpactID]; exists {
			return ErrBadSnapshot
		}
		impactIndex[item.ImpactID] = len(impacts)
		impacts = append(impacts, item)
	}
	sortImpactItems(impacts)
	impactIndex = make(map[string]int, len(impacts))
	for i := range impacts {
		impactIndex[impacts[i].ImpactID] = i
	}

	exemptions := make([]Exemption, 0, len(payload.Exemptions))
	exemptionIndex := make(map[string]int, len(payload.Exemptions))
	for _, exemption := range payload.Exemptions {
		if !validExemption(exemption) {
			return ErrBadSnapshot
		}
		if _, exists := exemptionIndex[exemption.ExemptionID]; exists {
			return ErrBadSnapshot
		}
		exemptionIndex[exemption.ExemptionID] = len(exemptions)
		exemptions = append(exemptions, exemption)
	}
	if !payload.ClockSet {
		return ErrBadSnapshot
	}
	if hasMultipleActiveExemptions(exemptions, payload.Now) {
		return ErrBadSnapshot
	}
	nextExemptionID := payload.NextExemptionID
	for nextExemptionID > 0 {
		if _, exists := exemptionIndex[fmt.Sprintf("exemption-%d", nextExemptionID)]; !exists {
			break
		}
		nextExemptionID++
	}

	l.declarations = declarations
	l.impacts = impacts
	l.impactIndex = impactIndex
	l.exemptions = exemptions
	l.exemptionIndex = exemptionIndex
	l.nextExemptionID = nextExemptionID
	if payload.Now.After(l.clockFloor) {
		l.clockFloor = payload.Now
	}
	if l.clockSet && l.now.Before(l.clockFloor) {
		l.now = l.clockFloor
	}
	return nil
}

func ensureEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	return errors.New("trailing JSON value")
}

func (l *ConfigBreakingImpactLedger) clockNowLocked() time.Time {
	if l.clockSet {
		if l.now.Before(l.clockFloor) {
			return l.clockFloor
		}
		return l.now
	}
	now := time.Now()
	if now.Before(l.clockFloor) {
		return l.clockFloor
	}
	return now
}

func (l *ConfigBreakingImpactLedger) computeImpactsLocked(candidate CandidateSchema, at time.Time, adjudicate bool) ([]ImpactItem, error) {
	if err := validateCandidate(candidate); err != nil {
		return nil, err
	}

	candidateKeys := make(map[string]KeyDeclaration, len(candidate.Keys))
	for _, key := range candidate.Keys {
		key.Key = strings.TrimSpace(key.Key)
		candidateKeys[key.Key] = key
	}

	consumerIDs := make([]string, 0, len(l.declarations))
	for consumerID := range l.declarations {
		consumerIDs = append(consumerIDs, consumerID)
	}
	sort.Strings(consumerIDs)

	items := make([]ImpactItem, 0)
	perKey := make(map[string]int)
	add := func(key, changeType, consumerID, detail string) error {
		perKey[key]++
		if perKey[key] > l.cfg.MaxImpactsPerKey {
			return ErrImpactLimit
		}
		items = append(items, ImpactItem{
			ImpactID:   deterministicImpactID(key, changeType, consumerID),
			Key:        key,
			ChangeType: changeType,
			ConsumerID: consumerID,
			State:      ImpactStatePending,
			Detail:     detail,
		})
		return nil
	}

	for _, consumerID := range consumerIDs {
		declaration := l.declarations[consumerID]
		if declaration.Revoked {
			continue
		}
		for _, declaredKey := range declaration.Keys {
			candidateKey, exists := candidateKeys[declaredKey.Key]
			if !exists {
				if err := add(declaredKey.Key, ChangeDeleted, consumerID,
					fmt.Sprintf("consumer %s declares key %s but candidate %s omits it", consumerID, declaredKey.Key, candidate.Version)); err != nil {
					return nil, err
				}
				continue
			}

			if typeNarrowed(declaredKey.Type, candidateKey.Type) {
				if err := add(declaredKey.Key, ChangeTypeNarrowing, consumerID,
					fmt.Sprintf("candidate type %s is narrower than or incompatible with declared type %s", candidateKey.Type, declaredKey.Type)); err != nil {
					return nil, err
				}
			}
			if !declaredKey.Required && candidateKey.Required {
				if err := add(declaredKey.Key, ChangeRequiredTightened, consumerID,
					fmt.Sprintf("candidate key %s changed from optional to required", declaredKey.Key)); err != nil {
					return nil, err
				}
			}
			if enumShrunk(declaredKey.Enum, candidateKey.Enum) {
				if err := add(declaredKey.Key, ChangeEnumShrunk, consumerID,
					fmt.Sprintf("candidate enum does not cover all declared values for key %s", declaredKey.Key)); err != nil {
					return nil, err
				}
			}
		}
	}

	sortImpactItems(items)
	for i := range items {
		items[i].State = l.stateForImpactLocked(items[i], at, adjudicate)
	}
	return items, nil
}

func (l *ConfigBreakingImpactLedger) replaceImpactsLocked(items []ImpactItem) {
	l.impacts = items
	l.impactIndex = make(map[string]int, len(items))
	for i := range items {
		l.impactIndex[items[i].ImpactID] = i
	}
}

func (l *ConfigBreakingImpactLedger) removeConsumerImpactsLocked(consumerID string) {
	remaining := make([]ImpactItem, 0, len(l.impacts))
	for _, item := range l.impacts {
		if item.ConsumerID != consumerID {
			remaining = append(remaining, item)
		}
	}
	l.replaceImpactsLocked(remaining)
}

func (l *ConfigBreakingImpactLedger) activeExemptionLocked(impactID string, at time.Time) (Exemption, bool) {
	for i := len(l.exemptions) - 1; i >= 0; i-- {
		exemption := l.exemptions[i]
		if exemption.ImpactID != impactID || exemption.Revoked {
			continue
		}
		if !at.Before(exemption.GrantedAt) && at.Before(exemption.ExpiresAt) {
			return exemption, true
		}
	}
	return Exemption{}, false
}

func (l *ConfigBreakingImpactLedger) latestExemptionLocked(impactID string) (Exemption, bool) {
	for i := len(l.exemptions) - 1; i >= 0; i-- {
		if l.exemptions[i].ImpactID == impactID {
			return l.exemptions[i], true
		}
	}
	return Exemption{}, false
}

func (l *ConfigBreakingImpactLedger) stateForImpactLocked(item ImpactItem, at time.Time, adjudicate bool) string {
	if _, ok := l.activeExemptionLocked(item.ImpactID, at); ok {
		return ImpactStateExempted
	}
	if exemption, ok := l.latestExemptionLocked(item.ImpactID); ok {
		if exemption.Revoked {
			return ImpactStateBlocking
		}
		if !at.Before(exemption.ExpiresAt) {
			return ImpactStateExpired
		}
	}
	if adjudicate {
		return ImpactStateBlocking
	}
	if item.State == ImpactStateExempted || item.State == ImpactStateExpired {
		return ImpactStatePending
	}
	return item.State
}

func (l *ConfigBreakingImpactLedger) nextExemptionIDLocked() string {
	if l.nextExemptionID == 0 {
		l.nextExemptionID = 1
	}
	for {
		id := fmt.Sprintf("exemption-%d", l.nextExemptionID)
		l.nextExemptionID++
		if _, exists := l.exemptionIndex[id]; !exists {
			return id
		}
	}
}

func normalizeDeclaration(spec ConsumerDeclaration, at, registeredAt time.Time) (ConsumerDeclaration, error) {
	consumerID := strings.TrimSpace(spec.ConsumerID)
	if consumerID == "" || len(spec.Keys) == 0 {
		return ConsumerDeclaration{}, ErrInvalidConsumer
	}

	keys := make([]KeyDeclaration, 0, len(spec.Keys))
	seen := make(map[string]struct{}, len(spec.Keys))
	for _, key := range spec.Keys {
		key.Key = strings.TrimSpace(key.Key)
		if key.Key == "" {
			return ConsumerDeclaration{}, ErrInvalidConsumer
		}
		if _, exists := seen[key.Key]; exists {
			return ConsumerDeclaration{}, ErrDuplicateKey
		}
		seen[key.Key] = struct{}{}

		key.Type = strings.TrimSpace(key.Type)
		if key.Type == "" {
			return ConsumerDeclaration{}, ErrInvalidType
		}
		enum, err := normalizeEnum(key.Enum)
		if err != nil {
			return ConsumerDeclaration{}, err
		}
		key.Enum = enum
		keys = append(keys, key)
	}

	if registeredAt.IsZero() {
		registeredAt = at
	}
	return ConsumerDeclaration{
		ConsumerID:   consumerID,
		Keys:         keys,
		Revoked:      spec.Revoked,
		RegisteredAt: registeredAt,
	}, nil
}

func validateCandidate(candidate CandidateSchema) error {
	seen := make(map[string]struct{}, len(candidate.Keys))
	for _, key := range candidate.Keys {
		key.Key = strings.TrimSpace(key.Key)
		key.Type = strings.TrimSpace(key.Type)
		if key.Key == "" {
			return ErrInvalidConsumer
		}
		if _, exists := seen[key.Key]; exists {
			return ErrDuplicateKey
		}
		seen[key.Key] = struct{}{}
		if key.Type == "" {
			return ErrInvalidType
		}
		if _, err := normalizeEnum(key.Enum); err != nil {
			return err
		}
	}
	return nil
}

func normalizeEnum(values []string) ([]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			return nil, ErrInvalidEnum
		}
		if _, exists := seen[value]; exists {
			return nil, ErrInvalidEnum
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result, nil
}

func typeNarrowed(declared, candidate string) bool {
	if declared == candidate {
		return false
	}
	declared = strings.ToLower(strings.TrimSpace(declared))
	candidate = strings.ToLower(strings.TrimSpace(candidate))
	if declared == candidate {
		return false
	}
	if candidate == "any" || candidate == "*" || candidate == "interface{}" {
		return false
	}
	if declared == "any" || declared == "*" || declared == "interface{}" {
		return true
	}

	declaredFamily, declaredRank := typeFamily(declared)
	candidateFamily, candidateRank := typeFamily(candidate)
	if declaredFamily != "" && declaredFamily == candidateFamily && candidateRank >= declaredRank {
		return false
	}
	return true
}

func typeFamily(value string) (string, int) {
	switch value {
	case "number", "numeric", "decimal":
		return "number", 50
	case "float", "float32", "float64", "double":
		return "number", 60
	case "int8", "uint8", "byte":
		return "number", 10
	case "int16", "uint16":
		return "number", 20
	case "int", "integer", "int32", "uint32":
		return "number", 30
	case "int64", "uint64", "uint":
		return "number", 40
	case "bool", "boolean":
		return "bool", 1
	case "string", "text":
		return "string", 1
	default:
		return "", 0
	}
}

func enumShrunk(declared, candidate []string) bool {
	if len(declared) == 0 || len(candidate) == 0 {
		return false
	}
	available := make(map[string]struct{}, len(candidate))
	for _, value := range candidate {
		available[strings.TrimSpace(value)] = struct{}{}
	}
	for _, value := range declared {
		if _, ok := available[strings.TrimSpace(value)]; !ok {
			return true
		}
	}
	return false
}

func deterministicImpactID(key, changeType, consumerID string) string {
	sum := sha256.Sum256([]byte(key + "\x00" + changeType + "\x00" + consumerID))
	return "impact-" + hex.EncodeToString(sum[:])
}

func sortImpactItems(items []ImpactItem) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Key != items[j].Key {
			return items[i].Key < items[j].Key
		}
		if items[i].ChangeType != items[j].ChangeType {
			return items[i].ChangeType < items[j].ChangeType
		}
		return items[i].ConsumerID < items[j].ConsumerID
	})
}

func cloneDeclaration(declaration ConsumerDeclaration) ConsumerDeclaration {
	result := declaration
	result.Keys = make([]KeyDeclaration, len(declaration.Keys))
	for i, key := range declaration.Keys {
		result.Keys[i] = key
		if len(key.Enum) > 0 {
			result.Keys[i].Enum = append([]string(nil), key.Enum...)
		}
	}
	return result
}

func cloneImpactItems(items []ImpactItem) []ImpactItem {
	cloned := make([]ImpactItem, len(items))
	copy(cloned, items)
	return cloned
}

func validImpactItem(item ImpactItem) bool {
	if item.ImpactID == "" || item.Key == "" || item.ConsumerID == "" || item.Detail == "" {
		return false
	}
	switch item.ChangeType {
	case ChangeDeleted, ChangeTypeNarrowing, ChangeRequiredTightened, ChangeEnumShrunk:
	default:
		return false
	}
	switch item.State {
	case ImpactStatePending, ImpactStateBlocking, ImpactStateExempted, ImpactStateExpired:
		return true
	default:
		return false
	}
}

func validExemption(exemption Exemption) bool {
	if exemption.ExemptionID == "" || exemption.ImpactID == "" || strings.TrimSpace(exemption.Operator) == "" {
		return false
	}
	if exemption.ExpiresAt.IsZero() || !exemption.ExpiresAt.After(exemption.GrantedAt) {
		return false
	}
	return true
}

func hasMultipleActiveExemptions(exemptions []Exemption, at time.Time) bool {
	active := make(map[string]struct{})
	for _, exemption := range exemptions {
		if exemption.Revoked {
			continue
		}
		if at.Before(exemption.GrantedAt) || !at.Before(exemption.ExpiresAt) {
			continue
		}
		if _, exists := active[exemption.ImpactID]; exists {
			return true
		}
		active[exemption.ImpactID] = struct{}{}
	}
	return false
}
