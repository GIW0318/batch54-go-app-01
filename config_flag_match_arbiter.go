package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidFlag     = errors.New("invalid flag definition")
	ErrRuleSetExists   = errors.New("flag rule set already exists")
	ErrRuleSetNotFound = errors.New("flag rule set not found")
	ErrTooManyRules    = errors.New("too many flag rules")
	ErrTooManyVariants = errors.New("too many flag variants")
	ErrUnknownVariant  = errors.New("variant is not declared")
	ErrVersionConflict = errors.New("flag rule set version conflict")
	ErrBadSnapshot     = errors.New("malformed flag snapshot")
)

// Condition operators.
const (
	OpEquals = "eq"
	OpIn     = "in"
)

const (
	maxRuleCount    = 256
	maxVariantCount = 16

	snapshotMagic    = "gsb/batch54-go-app-config-01"
	snapshotFormatV1 = 1
)

// FlagConfig declares the variant enum, default variant and rule limit.
type FlagConfig struct {
	Variants       []string
	DefaultVariant string
	MaxRules       int
}

// Condition is one label test inside a flag rule.
type Condition struct {
	Label  string
	Op     string
	Values []string
}

// FlagRule is one rule of a flag rule set.
type FlagRule struct {
	RuleNo     int
	Conditions []Condition
	Variant    string
}

// SubjectContext is the label map used to evaluate rules for one subject.
type SubjectContext struct {
	SubjectID string
	Labels    map[string]string
}

// RuleSet is one published version of a flag rule table.
type RuleSet struct {
	FlagKey        string
	Version        int
	Rules          []FlagRule
	DefaultVariant string
}

// Evaluation is the answer for one subject.
type Evaluation struct {
	FlagKey      string
	Variant      string
	MatchedRules []int
	UsedDefault  bool
	Version      int
}

// RuleHit names one matched rule and the variant it points at.
type RuleHit struct {
	RuleNo  int
	Variant string
}

// RuleConflict is one conflicting rule in an ambiguity report.
type RuleConflict struct {
	RuleNo  int
	Variant string
}

// Explanation is the audit-friendly form of one evaluation.
type Explanation struct {
	FlagKey      string
	Variant      string
	MatchedRules []RuleHit
	UsedDefault  bool
	Version      int
	Ambiguous    bool
	Conflicts    []RuleConflict
}

// AmbiguousVariantError reports that one subject matched rules pointing at several variants.
type AmbiguousVariantError struct {
	FlagKey   string
	Conflicts []RuleConflict
}

// Error implements the error interface and lists every conflicting rule so the
// message can be pasted straight into a support ticket.
func (e *AmbiguousVariantError) Error() string {
	var builder strings.Builder
	fmt.Fprintf(&builder, "ambiguous variant for flag %q: %d matched rule(s) point at different variants", e.FlagKey, len(e.Conflicts))
	for _, conflict := range e.Conflicts {
		fmt.Fprintf(&builder, " [rule #%d -> variant %s]", conflict.RuleNo, conflict.Variant)
	}
	return builder.String()
}

// String renders the explanation as a ticket-ready report: which rules matched,
// which variant each rule points at, and why a variant was issued or why the
// evaluation is ambiguous.
func (e Explanation) String() string {
	var builder strings.Builder
	fmt.Fprintf(&builder, "flag=%s version=%d ", e.FlagKey, e.Version)
	switch {
	case e.Ambiguous:
		builder.WriteString("result=ambiguous (matched rules point at multiple variants)\n")
	case e.UsedDefault:
		fmt.Fprintf(&builder, "result=default variant=%q (no rule matched)\n", e.Variant)
	default:
		fmt.Fprintf(&builder, "result=variant=%q\n", e.Variant)
	}
	for _, hit := range e.MatchedRules {
		fmt.Fprintf(&builder, "  matched rule #%d -> variant %s\n", hit.RuleNo, hit.Variant)
	}
	if e.Ambiguous {
		builder.WriteString("  conflict rules:\n")
		for _, conflict := range e.Conflicts {
			fmt.Fprintf(&builder, "    rule #%d -> variant %s\n", conflict.RuleNo, conflict.Variant)
		}
	}
	return strings.TrimRight(builder.String(), "\n")
}

// ruleTable is one immutable published version of a flag rule table. Pointers to
// it are safe to hand to evaluations while a replacement swaps the map entry
// atomically with copy-on-write.
type ruleTable struct {
	flagKey        string
	version        int
	defaultVariant string
	rules          []FlagRule
}

// ConfigFlagMatchArbiter evaluates flag rules and reports every match.
type ConfigFlagMatchArbiter struct {
	cfg    FlagConfig
	mu     sync.RWMutex
	tables map[string]*ruleTable
}

// NewConfigFlagMatchArbiter builds an empty arbiter with the declared variants.
func NewConfigFlagMatchArbiter(cfg FlagConfig) *ConfigFlagMatchArbiter {
	cfg.Variants = append([]string(nil), cfg.Variants...)
	return &ConfigFlagMatchArbiter{
		cfg:    cfg,
		tables: make(map[string]*ruleTable),
	}
}

// Config returns the variant enum and default the arbiter was built with.
func (a *ConfigFlagMatchArbiter) Config() FlagConfig {
	return a.cfg
}

func (a *ConfigFlagMatchArbiter) declaredVariant(variant string) bool {
	for _, declared := range a.cfg.Variants {
		if declared == variant {
			return true
		}
	}
	return false
}

// effectiveRuleLimit honours the configured limit while never exceeding the
// hard cap of 256 rules.
func (a *ConfigFlagMatchArbiter) effectiveRuleLimit() int {
	limit := maxRuleCount
	if a.cfg.MaxRules > 0 && a.cfg.MaxRules < limit {
		limit = a.cfg.MaxRules
	}
	return limit
}

// validateTable checks the flag key, the variant enum, the declared default and
// the rule count before any table is published.
func (a *ConfigFlagMatchArbiter) validateTable(flagKey string, rules []FlagRule) error {
	if flagKey == "" {
		return fmt.Errorf("%w: flag key is required", ErrInvalidFlag)
	}
	if len(a.cfg.Variants) > maxVariantCount {
		return fmt.Errorf("%w: %d variants declared, maximum is %d", ErrTooManyVariants, len(a.cfg.Variants), maxVariantCount)
	}
	if !a.declaredVariant(a.cfg.DefaultVariant) {
		return fmt.Errorf("%w: default variant %q is not in the variant enum", ErrUnknownVariant, a.cfg.DefaultVariant)
	}
	limit := a.effectiveRuleLimit()
	if len(rules) > limit {
		return fmt.Errorf("%w: %d rules submitted, maximum is %d", ErrTooManyRules, len(rules), limit)
	}
	for index, rule := range rules {
		if !a.declaredVariant(rule.Variant) {
			return fmt.Errorf("%w: rule %d points at undeclared variant %q", ErrUnknownVariant, index+1, rule.Variant)
		}
	}
	return nil
}

func cloneConditions(conditions []Condition) []Condition {
	if len(conditions) == 0 {
		return nil
	}
	cloned := make([]Condition, len(conditions))
	for index, condition := range conditions {
		copied := condition
		if condition.Values != nil {
			copied.Values = append([]string(nil), condition.Values...)
		}
		cloned[index] = copied
	}
	return cloned
}

// normalizeRules assigns registration-order rule numbers starting at one and
// deep-copies every condition so the published table is immutable.
func normalizeRules(rules []FlagRule) []FlagRule {
	normalized := make([]FlagRule, len(rules))
	for index, rule := range rules {
		normalized[index] = FlagRule{
			RuleNo:     index + 1,
			Conditions: cloneConditions(rule.Conditions),
			Variant:    rule.Variant,
		}
	}
	return normalized
}

func cloneRules(rules []FlagRule) []FlagRule {
	cloned := make([]FlagRule, len(rules))
	for index, rule := range rules {
		cloned[index] = FlagRule{
			RuleNo:     rule.RuleNo,
			Conditions: cloneConditions(rule.Conditions),
			Variant:    rule.Variant,
		}
	}
	return cloned
}

func (table *ruleTable) publishedRuleSet() RuleSet {
	return RuleSet{
		FlagKey:        table.flagKey,
		Version:        table.version,
		Rules:          cloneRules(table.rules),
		DefaultVariant: table.defaultVariant,
	}
}

// currentTable returns the immutable table pointer currently published for the
// flag. The pointer stays valid even after a later replacement swaps the map
// entry, so one evaluation always reads a single complete version.
func (a *ConfigFlagMatchArbiter) currentTable(flagKey string) (*ruleTable, error) {
	a.mu.RLock()
	table := a.tables[flagKey]
	a.mu.RUnlock()
	if table == nil {
		return nil, fmt.Errorf("%w: flag %q", ErrRuleSetNotFound, flagKey)
	}
	return table, nil
}

// SubmitRules publishes the first rule table for one flag.
func (a *ConfigFlagMatchArbiter) SubmitRules(flagKey string, rules []FlagRule) (RuleSet, error) {
	if err := a.validateTable(flagKey, rules); err != nil {
		return RuleSet{}, err
	}
	table := &ruleTable{
		flagKey:        flagKey,
		version:        1,
		defaultVariant: a.cfg.DefaultVariant,
		rules:          normalizeRules(rules),
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if _, exists := a.tables[flagKey]; exists {
		return RuleSet{}, fmt.Errorf("%w: flag %q", ErrRuleSetExists, flagKey)
	}
	a.tables[flagKey] = table
	return table.publishedRuleSet(), nil
}

// ReplaceRules atomically replaces a rule table at the expected version.
func (a *ConfigFlagMatchArbiter) ReplaceRules(flagKey string, expectedVersion int, rules []FlagRule) (RuleSet, error) {
	if err := a.validateTable(flagKey, rules); err != nil {
		return RuleSet{}, err
	}
	nextRules := normalizeRules(rules)

	a.mu.Lock()
	defer a.mu.Unlock()
	current := a.tables[flagKey]
	if current == nil {
		return RuleSet{}, fmt.Errorf("%w: flag %q", ErrRuleSetNotFound, flagKey)
	}
	if current.version != expectedVersion {
		return RuleSet{}, fmt.Errorf("%w: flag %q is at version %d, expected %d", ErrVersionConflict, flagKey, current.version, expectedVersion)
	}
	next := &ruleTable{
		flagKey:        flagKey,
		version:        current.version + 1,
		defaultVariant: current.defaultVariant,
		rules:          nextRules,
	}
	a.tables[flagKey] = next
	return next.publishedRuleSet(), nil
}

// conditionMatches reports whether one label test passes. A label absent from
// the subject is unknown and fails the condition instead of matching.
func conditionMatches(condition Condition, labels map[string]string) bool {
	value, present := labels[condition.Label]
	if !present {
		return false
	}
	switch condition.Op {
	case OpEquals, OpIn:
	default:
		return false
	}
	for _, expected := range condition.Values {
		if value == expected {
			return true
		}
	}
	return false
}

// ruleMatches requires every condition of a rule to pass; an empty condition
// list therefore matches unconditionally.
func ruleMatches(rule FlagRule, labels map[string]string) bool {
	for _, condition := range rule.Conditions {
		if !conditionMatches(condition, labels) {
			return false
		}
	}
	return true
}

// analyze expands every condition of every rule and collects all hits without
// short-circuiting. It merges hits by variant and reports ambiguity when the
// matched rules point at more than one variant.
func analyze(table *ruleTable, subject SubjectContext) Explanation {
	hits := make([]RuleHit, 0, len(table.rules))
	for _, rule := range table.rules {
		if ruleMatches(rule, subject.Labels) {
			hits = append(hits, RuleHit{RuleNo: rule.RuleNo, Variant: rule.Variant})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		return hits[i].RuleNo < hits[j].RuleNo
	})

	explanation := Explanation{
		FlagKey:      table.flagKey,
		Version:      table.version,
		MatchedRules: hits,
	}
	if len(hits) == 0 {
		explanation.Variant = table.defaultVariant
		explanation.UsedDefault = true
		return explanation
	}

	variantSet := make(map[string]struct{})
	for _, hit := range hits {
		variantSet[hit.Variant] = struct{}{}
	}
	if len(variantSet) == 1 {
		explanation.Variant = hits[0].Variant
		return explanation
	}

	explanation.Ambiguous = true
	conflicts := make([]RuleConflict, 0, len(hits))
	for _, hit := range hits {
		conflicts = append(conflicts, RuleConflict{RuleNo: hit.RuleNo, Variant: hit.Variant})
	}
	explanation.Conflicts = conflicts
	return explanation
}

func matchedRuleNumbers(hits []RuleHit) []int {
	matched := make([]int, 0, len(hits))
	for _, hit := range hits {
		matched = append(matched, hit.RuleNo)
	}
	return matched
}

// Evaluate returns the variant for one subject, or an ambiguity error carrying
// every conflicting rule and its variant.
func (a *ConfigFlagMatchArbiter) Evaluate(flagKey string, subject SubjectContext) (Evaluation, error) {
	table, err := a.currentTable(flagKey)
	if err != nil {
		return Evaluation{}, err
	}
	explanation := analyze(table, subject)
	if explanation.Ambiguous {
		return Evaluation{}, &AmbiguousVariantError{FlagKey: flagKey, Conflicts: explanation.Conflicts}
	}
	return Evaluation{
		FlagKey:      flagKey,
		Variant:      explanation.Variant,
		MatchedRules: matchedRuleNumbers(explanation.MatchedRules),
		UsedDefault:  explanation.UsedDefault,
		Version:      explanation.Version,
	}, nil
}

// EvaluateBatch evaluates every subject against one pinned table version, in
// input order. One ambiguous subject only blanks its own variant; the other
// results and the shared version are unaffected.
func (a *ConfigFlagMatchArbiter) EvaluateBatch(flagKey string, subjects []SubjectContext) ([]Evaluation, error) {
	table, err := a.currentTable(flagKey)
	if err != nil {
		return nil, err
	}
	results := make([]Evaluation, len(subjects))
	for index, subject := range subjects {
		explanation := analyze(table, subject)
		results[index] = Evaluation{
			FlagKey:      flagKey,
			Variant:      explanation.Variant,
			MatchedRules: matchedRuleNumbers(explanation.MatchedRules),
			UsedDefault:  explanation.UsedDefault,
			Version:      explanation.Version,
		}
	}
	return results, nil
}

// Explain returns every matched rule for one subject. On ambiguity it still
// returns the full conflict list with Ambiguous set; callers that need an
// error can use Evaluate.
func (a *ConfigFlagMatchArbiter) Explain(flagKey string, subject SubjectContext) (Explanation, error) {
	table, err := a.currentTable(flagKey)
	if err != nil {
		return Explanation{}, err
	}
	return analyze(table, subject), nil
}

// ListRules returns the published rules of one flag in rule-number order.
func (a *ConfigFlagMatchArbiter) ListRules(flagKey string) ([]FlagRule, error) {
	table, err := a.currentTable(flagKey)
	if err != nil {
		return nil, err
	}
	return cloneRules(table.rules), nil
}

// DefaultVariant returns the default variant saved with the flag's table.
func (a *ConfigFlagMatchArbiter) DefaultVariant(flagKey string) (string, error) {
	table, err := a.currentTable(flagKey)
	if err != nil {
		return "", err
	}
	return table.defaultVariant, nil
}

// RuleSetVersion returns the published version of one flag.
func (a *ConfigFlagMatchArbiter) RuleSetVersion(flagKey string) (int, bool) {
	a.mu.RLock()
	table := a.tables[flagKey]
	a.mu.RUnlock()
	if table == nil {
		return 0, false
	}
	return table.version, true
}

type snapshotFile struct {
	Magic  string          `json:"magic"`
	Format int             `json:"format"`
	Tables []snapshotTable `json:"tables"`
}

type snapshotTable struct {
	FlagKey        string     `json:"flagKey"`
	Version        int        `json:"version"`
	DefaultVariant string     `json:"defaultVariant"`
	Rules          []FlagRule `json:"rules"`
}

// Snapshot serialises every flag key, rule, default variant and version.
func (a *ConfigFlagMatchArbiter) Snapshot() ([]byte, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()

	keys := make([]string, 0, len(a.tables))
	for flagKey := range a.tables {
		keys = append(keys, flagKey)
	}
	sort.Strings(keys)

	payload := snapshotFile{
		Magic:  snapshotMagic,
		Format: snapshotFormatV1,
		Tables: make([]snapshotTable, 0, len(keys)),
	}
	for _, flagKey := range keys {
		table := a.tables[flagKey]
		payload.Tables = append(payload.Tables, snapshotTable{
			FlagKey:        table.flagKey,
			Version:        table.version,
			DefaultVariant: table.defaultVariant,
			Rules:          cloneRules(table.rules),
		})
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the arbiter content with a snapshot payload. The whole
// payload is decoded and validated first; any corruption returns ErrBadSnapshot
// and leaves the existing tables untouched.
func (a *ConfigFlagMatchArbiter) Restore(data []byte) error {
	var payload snapshotFile
	if len(data) == 0 {
		return fmt.Errorf("%w: empty payload", ErrBadSnapshot)
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if payload.Magic != snapshotMagic || payload.Format != snapshotFormatV1 {
		return fmt.Errorf("%w: unrecognized snapshot header", ErrBadSnapshot)
	}

	restored := make(map[string]*ruleTable, len(payload.Tables))
	for _, entry := range payload.Tables {
		if entry.FlagKey == "" || entry.Version < 1 || len(entry.Rules) > maxRuleCount {
			return fmt.Errorf("%w: invalid table entry", ErrBadSnapshot)
		}
		if _, duplicated := restored[entry.FlagKey]; duplicated {
			return fmt.Errorf("%w: duplicate flag key %q", ErrBadSnapshot, entry.FlagKey)
		}
		restored[entry.FlagKey] = &ruleTable{
			flagKey:        entry.FlagKey,
			version:        entry.Version,
			defaultVariant: entry.DefaultVariant,
			rules:          normalizeRules(entry.Rules),
		}
	}

	a.mu.Lock()
	a.tables = restored
	a.mu.Unlock()
	return nil
}
