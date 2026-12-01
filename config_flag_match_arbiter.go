package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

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

// Error implements the error interface.
func (e *AmbiguousVariantError) Error() string {
	return "ambiguous variant for flag " + e.FlagKey
}

// ConfigFlagMatchArbiter evaluates flag rules and reports every match.
type ConfigFlagMatchArbiter struct {
	cfg FlagConfig
}

// NewConfigFlagMatchArbiter builds an empty arbiter with the declared variants.
func NewConfigFlagMatchArbiter(cfg FlagConfig) *ConfigFlagMatchArbiter {
	return &ConfigFlagMatchArbiter{cfg: cfg}
}

// Config returns the variant enum and default the arbiter was built with.
func (a *ConfigFlagMatchArbiter) Config() FlagConfig {
	return a.cfg
}

// SubmitRules publishes the first rule table for one flag.
func (a *ConfigFlagMatchArbiter) SubmitRules(flagKey string, rules []FlagRule) (RuleSet, error) {
	return RuleSet{}, errNotImplemented
}

// ReplaceRules atomically replaces a rule table at the expected version.
func (a *ConfigFlagMatchArbiter) ReplaceRules(flagKey string, expectedVersion int, rules []FlagRule) (RuleSet, error) {
	return RuleSet{}, errNotImplemented
}

// Evaluate returns the variant for one subject, or an ambiguity error.
func (a *ConfigFlagMatchArbiter) Evaluate(flagKey string, subject SubjectContext) (Evaluation, error) {
	return Evaluation{}, errNotImplemented
}

// EvaluateBatch evaluates subjects in input order.
func (a *ConfigFlagMatchArbiter) EvaluateBatch(flagKey string, subjects []SubjectContext) ([]Evaluation, error) {
	return nil, errNotImplemented
}

// Explain returns every matched rule for one subject.
func (a *ConfigFlagMatchArbiter) Explain(flagKey string, subject SubjectContext) (Explanation, error) {
	return Explanation{}, errNotImplemented
}

// ListRules returns the published rules of one flag in rule-number order.
func (a *ConfigFlagMatchArbiter) ListRules(flagKey string) ([]FlagRule, error) {
	return nil, errNotImplemented
}

// DefaultVariant returns the declared default variant of one flag.
func (a *ConfigFlagMatchArbiter) DefaultVariant(flagKey string) (string, error) {
	return "", errNotImplemented
}

// RuleSetVersion returns the published version of one flag.
func (a *ConfigFlagMatchArbiter) RuleSetVersion(flagKey string) (int, bool) {
	return 0, false
}

// Snapshot serialises the arbiter for recovery.
func (a *ConfigFlagMatchArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the arbiter content with a snapshot payload.
func (a *ConfigFlagMatchArbiter) Restore(data []byte) error {
	return errNotImplemented
}
