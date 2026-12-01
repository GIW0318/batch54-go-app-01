package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch54-go-app-config-01"
)

func newArbiter(t *testing.T, defaultVariant string) *impl.ConfigFlagMatchArbiter {
	t.Helper()
	return impl.NewConfigFlagMatchArbiter(impl.FlagConfig{
		Variants:       []string{"A", "B", "off"},
		DefaultVariant: defaultVariant,
		MaxRules:       256,
	})
}

func planRule(variant string) impl.FlagRule {
	return impl.FlagRule{
		Conditions: []impl.Condition{{Label: "plan", Op: impl.OpEquals, Values: []string{"pro"}}},
		Variant:    variant,
	}
}

func mustSubmitRules(t *testing.T, a *impl.ConfigFlagMatchArbiter, flagKey string, rules []impl.FlagRule) impl.RuleSet {
	t.Helper()
	set, err := a.SubmitRules(flagKey, rules)
	if err != nil {
		t.Fatalf("SubmitRules(%q) error: %v", flagKey, err)
	}
	return set
}

func TestSubmitRulesPublishesVersion(t *testing.T) {
	a := newArbiter(t, "off")
	rules := []impl.FlagRule{
		planRule("A"),
		{Conditions: []impl.Condition{{Label: "region", Op: impl.OpEquals, Values: []string{"us"}}}, Variant: "B"},
	}
	set := mustSubmitRules(t, a, "checkout", rules)
	if set.Version != 1 {
		t.Fatalf("rule set version = %d, want 1", set.Version)
	}
	if len(set.Rules) != 2 || set.Rules[0].RuleNo != 1 || set.Rules[1].RuleNo != 2 {
		t.Fatalf("published rules = %+v, want rule numbers 1 and 2", set.Rules)
	}
	if set.DefaultVariant != "off" {
		t.Fatalf("default variant = %q, want off", set.DefaultVariant)
	}
	def, err := a.DefaultVariant("checkout")
	if err != nil {
		t.Fatalf("DefaultVariant error: %v", err)
	}
	if def != "off" {
		t.Fatalf("DefaultVariant = %q, want off", def)
	}
	if listed, err := a.ListRules("checkout"); err != nil || len(listed) != 2 {
		t.Fatalf("ListRules = %+v err=%v, want two rules", listed, err)
	}
}

func TestDuplicateSubmitRejected(t *testing.T) {
	a := newArbiter(t, "off")
	mustSubmitRules(t, a, "checkout", []impl.FlagRule{planRule("A")})
	if _, err := a.SubmitRules("checkout", []impl.FlagRule{planRule("B")}); !errors.Is(err, impl.ErrRuleSetExists) {
		t.Fatalf("duplicate submit error = %v, want %v", err, impl.ErrRuleSetExists)
	}
}

func TestRuleCountLimit(t *testing.T) {
	a := newArbiter(t, "off")
	rules := make([]impl.FlagRule, 0, 257)
	for i := 0; i < 257; i++ {
		rules = append(rules, impl.FlagRule{Variant: "A"})
	}
	if _, err := a.SubmitRules("too-many", rules); !errors.Is(err, impl.ErrTooManyRules) {
		t.Fatalf("too many rules error = %v, want %v", err, impl.ErrTooManyRules)
	}
}

func TestUnknownRuleVariantRejected(t *testing.T) {
	a := newArbiter(t, "off")
	rules := []impl.FlagRule{{Conditions: []impl.Condition{{Label: "plan", Op: impl.OpEquals, Values: []string{"pro"}}}, Variant: "ghost"}}
	if _, err := a.SubmitRules("bad-variant", rules); !errors.Is(err, impl.ErrUnknownVariant) {
		t.Fatalf("unknown variant error = %v, want %v", err, impl.ErrUnknownVariant)
	}
}

func TestDefaultVariantMustBeDeclared(t *testing.T) {
	a := newArbiter(t, "ghost")
	if _, err := a.SubmitRules("bad-default", []impl.FlagRule{planRule("A")}); !errors.Is(err, impl.ErrUnknownVariant) {
		t.Fatalf("invalid default error = %v, want %v", err, impl.ErrUnknownVariant)
	}
}

func TestSameVariantHitsAreMerged(t *testing.T) {
	a := newArbiter(t, "off")
	rules := []impl.FlagRule{
		planRule("A"),
		{Conditions: []impl.Condition{{Label: "region", Op: impl.OpEquals, Values: []string{"us"}}}, Variant: "A"},
		{Conditions: []impl.Condition{{Label: "tier", Op: impl.OpIn, Values: []string{"gold", "silver"}}}, Variant: "A"},
	}
	mustSubmitRules(t, a, "checkout", rules)
	evaluation, err := a.Evaluate("checkout", impl.SubjectContext{SubjectID: "u1", Labels: map[string]string{"plan": "pro", "region": "us", "tier": "gold"}})
	if err != nil {
		t.Fatalf("Evaluate error: %v", err)
	}
	if evaluation.Variant != "A" {
		t.Fatalf("variant = %q, want A", evaluation.Variant)
	}
	if len(evaluation.MatchedRules) != 3 {
		t.Fatalf("matched rules = %v, want 3 entries", evaluation.MatchedRules)
	}
	for i, ruleNo := range evaluation.MatchedRules {
		if ruleNo != i+1 {
			t.Fatalf("matched rule %d = %d, want %d", i, ruleNo, i+1)
		}
	}
	if evaluation.UsedDefault {
		t.Fatalf("evaluation used default despite three hits")
	}
}

func TestDifferentVariantsReportAmbiguity(t *testing.T) {
	a := newArbiter(t, "off")
	rules := []impl.FlagRule{
		planRule("A"),
		planRule("B"),
		{Conditions: []impl.Condition{{Label: "region", Op: impl.OpEquals, Values: []string{"us"}}}, Variant: "A"},
	}
	mustSubmitRules(t, a, "checkout", rules)
	evaluation, err := a.Evaluate("checkout", impl.SubjectContext{SubjectID: "u1", Labels: map[string]string{"plan": "pro", "region": "us"}})
	var ambiguous *impl.AmbiguousVariantError
	if !errors.As(err, &ambiguous) {
		t.Fatalf("Evaluate error = %v, want *AmbiguousVariantError", err)
	}
	if evaluation.Variant != "" {
		t.Fatalf("ambiguous evaluation variant = %q, want empty", evaluation.Variant)
	}
	if len(ambiguous.Conflicts) != 3 {
		t.Fatalf("conflict count = %d, want 3", len(ambiguous.Conflicts))
	}
	want := map[int]string{1: "A", 2: "B", 3: "A"}
	for _, conflict := range ambiguous.Conflicts {
		if want[conflict.RuleNo] != conflict.Variant {
			t.Fatalf("conflict = %+v, want variant %q", conflict, want[conflict.RuleNo])
		}
	}
}

func TestZeroHitsUseDefaultVariant(t *testing.T) {
	a := newArbiter(t, "off")
	mustSubmitRules(t, a, "checkout", []impl.FlagRule{planRule("A")})
	evaluation, err := a.Evaluate("checkout", impl.SubjectContext{SubjectID: "u1", Labels: map[string]string{"plan": "free"}})
	if err != nil {
		t.Fatalf("Evaluate error: %v", err)
	}
	if evaluation.Variant != "off" || !evaluation.UsedDefault {
		t.Fatalf("evaluation = %+v, want default off", evaluation)
	}
	if len(evaluation.MatchedRules) != 0 {
		t.Fatalf("matched rules = %v, want none", evaluation.MatchedRules)
	}
	if evaluation.Version != 1 {
		t.Fatalf("evaluation version = %d, want 1", evaluation.Version)
	}
}

func TestAllConditionsMustMatch(t *testing.T) {
	a := newArbiter(t, "off")
	rule := impl.FlagRule{
		Conditions: []impl.Condition{
			{Label: "plan", Op: impl.OpEquals, Values: []string{"pro"}},
			{Label: "region", Op: impl.OpEquals, Values: []string{"us"}},
		},
		Variant: "A",
	}
	mustSubmitRules(t, a, "checkout", []impl.FlagRule{rule})
	evaluation, err := a.Evaluate("checkout", impl.SubjectContext{SubjectID: "u1", Labels: map[string]string{"plan": "pro", "region": "eu"}})
	if err != nil {
		t.Fatalf("Evaluate error: %v", err)
	}
	if evaluation.Variant != "off" || !evaluation.UsedDefault {
		t.Fatalf("evaluation = %+v, want default off because region differs", evaluation)
	}
}

func TestExplainListsEveryMatchedRule(t *testing.T) {
	a := newArbiter(t, "off")
	rules := []impl.FlagRule{
		planRule("A"),
		{Conditions: []impl.Condition{{Label: "region", Op: impl.OpEquals, Values: []string{"us"}}}, Variant: "A"},
		{Conditions: []impl.Condition{{Label: "tier", Op: impl.OpIn, Values: []string{"gold"}}}, Variant: "A"},
	}
	mustSubmitRules(t, a, "checkout", rules)
	explanation, err := a.Explain("checkout", impl.SubjectContext{SubjectID: "u1", Labels: map[string]string{"plan": "pro", "region": "us", "tier": "gold"}})
	if err != nil {
		t.Fatalf("Explain error: %v", err)
	}
	if explanation.Variant != "A" || explanation.UsedDefault || explanation.Ambiguous {
		t.Fatalf("explanation = %+v, want single variant A without ambiguity", explanation)
	}
	if len(explanation.MatchedRules) != 3 {
		t.Fatalf("explanation hits = %d, want 3", len(explanation.MatchedRules))
	}
	for i, hit := range explanation.MatchedRules {
		if hit.RuleNo != i+1 || hit.Variant != "A" {
			t.Fatalf("hit %d = %+v, want rule %d variant A", i, hit, i+1)
		}
	}
}

func TestReplaceRulesVersionGuard(t *testing.T) {
	a := newArbiter(t, "off")
	mustSubmitRules(t, a, "checkout", []impl.FlagRule{planRule("A")})
	replaced, err := a.ReplaceRules("checkout", 1, []impl.FlagRule{planRule("B")})
	if err != nil {
		t.Fatalf("ReplaceRules error: %v", err)
	}
	if replaced.Version != 2 || replaced.Rules[0].Variant != "B" {
		t.Fatalf("replaced rule set = %+v, want version 2 with variant B", replaced)
	}
	if _, err := a.ReplaceRules("checkout", 1, []impl.FlagRule{planRule("A")}); !errors.Is(err, impl.ErrVersionConflict) {
		t.Fatalf("stale replace error = %v, want %v", err, impl.ErrVersionConflict)
	}
	if version, ok := a.RuleSetVersion("checkout"); !ok || version != 2 {
		t.Fatalf("RuleSetVersion = %d ok=%v, want 2", version, ok)
	}
}

func TestConcurrentEvaluateSeesWholeTable(t *testing.T) {
	a := newArbiter(t, "off")
	mustSubmitRules(t, a, "checkout", []impl.FlagRule{planRule("A")})

	const workers = 32
	start := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	variants := map[string]int{}
	failures := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			evaluation, err := a.Evaluate("checkout", impl.SubjectContext{SubjectID: "u1", Labels: map[string]string{"plan": "pro"}})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failures++
				return
			}
			variants[evaluation.Variant]++
		}()
	}
	replaceDone := make(chan error, 1)
	go func() {
		<-start
		_, err := a.ReplaceRules("checkout", 1, []impl.FlagRule{planRule("B")})
		replaceDone <- err
	}()
	close(start)
	wg.Wait()
	if err := <-replaceDone; err != nil {
		t.Fatalf("concurrent ReplaceRules error: %v", err)
	}

	if failures != 0 {
		t.Fatalf("concurrent evaluations failed: %d", failures)
	}
	if variants["A"]+variants["B"] != workers {
		t.Fatalf("variant counts = %+v, want only A and B", variants)
	}
	if version, ok := a.RuleSetVersion("checkout"); !ok || version != 2 {
		t.Fatalf("final version = %d ok=%v, want 2", version, ok)
	}
}

func TestBatchEvaluationKeepsOrder(t *testing.T) {
	a := newArbiter(t, "off")
	mustSubmitRules(t, a, "checkout", []impl.FlagRule{planRule("A")})
	subjects := []impl.SubjectContext{
		{SubjectID: "u1", Labels: map[string]string{"plan": "pro"}},
		{SubjectID: "u2", Labels: map[string]string{"plan": "free"}},
		{SubjectID: "u3", Labels: map[string]string{"plan": "pro"}},
	}
	results, err := a.EvaluateBatch("checkout", subjects)
	if err != nil {
		t.Fatalf("EvaluateBatch error: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("batch result count = %d, want 3", len(results))
	}
	wantVariants := []string{"A", "off", "A"}
	wantDefault := []bool{false, true, false}
	for i, result := range results {
		if result.Variant != wantVariants[i] || result.UsedDefault != wantDefault[i] {
			t.Fatalf("batch[%d] = %+v, want variant %q default %v", i, result, wantVariants[i], wantDefault[i])
		}
		if result.Version != 1 {
			t.Fatalf("batch[%d] version = %d, want 1", i, result.Version)
		}
	}
}

func TestSnapshotRestoreKeepsRules(t *testing.T) {
	a := newArbiter(t, "off")
	mustSubmitRules(t, a, "checkout", []impl.FlagRule{planRule("A")})
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot error: %v", err)
	}
	restored := newArbiter(t, "off")
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore error: %v", err)
	}
	if version, ok := restored.RuleSetVersion("checkout"); !ok || version != 1 {
		t.Fatalf("restored version = %d ok=%v, want 1", version, ok)
	}
	if rules, err := restored.ListRules("checkout"); err != nil || len(rules) != 1 {
		t.Fatalf("restored rules = %+v err=%v, want one rule", rules, err)
	}
	evaluation, err := restored.Evaluate("checkout", impl.SubjectContext{SubjectID: "u1", Labels: map[string]string{"plan": "pro"}})
	if err != nil {
		t.Fatalf("restored Evaluate error: %v", err)
	}
	if evaluation.Variant != "A" {
		t.Fatalf("restored evaluation variant = %q, want A", evaluation.Variant)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	a := newArbiter(t, "off")
	mustSubmitRules(t, a, "checkout", []impl.FlagRule{planRule("A")})
	if _, err := a.Snapshot(); err != nil {
		t.Fatalf("Snapshot error: %v", err)
	}
	if err := a.Restore([]byte("not-a-flag-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore corrupt error = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if rules, err := a.ListRules("checkout"); err != nil || len(rules) != 1 {
		t.Fatalf("rules after rejected restore = %+v err=%v, want one rule", rules, err)
	}
}
