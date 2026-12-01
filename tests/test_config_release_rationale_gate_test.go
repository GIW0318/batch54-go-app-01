package task

import (
	"errors"
	"fmt"
	"testing"
	"time"

	impl "gsb/batch54-go-app-config-08"
)

var rationaleBase = time.Date(2026, 3, 6, 10, 0, 0, 0, time.UTC)

func newRationaleGate() *impl.ConfigReleaseRationaleGate {
	return impl.NewConfigReleaseRationaleGate(impl.GateConfig{
		MaxEntries:  200,
		MaxDiffKeys: 200,
	})
}

func setGateConfig(t *testing.T, g *impl.ConfigReleaseRationaleGate, key, value string) {
	t.Helper()
	if err := g.SetConfig(key, value); err != nil {
		t.Fatalf("SetConfig(%q,%q) failed: %v", key, value, err)
	}
}

func prepareGateRelease(t *testing.T, g *impl.ConfigReleaseRationaleGate, releaseID string, candidate map[string]string) impl.Release {
	t.Helper()
	release, err := g.PrepareRelease(releaseID, candidate)
	if err != nil {
		t.Fatalf("PrepareRelease(%q) failed: %v", releaseID, err)
	}
	return release
}

func reasonEntry(key, changeType, before, after string) impl.RationaleEntry {
	return impl.RationaleEntry{
		Key:        key,
		ChangeType: changeType,
		Before:     before,
		After:      after,
		Impact:     "impact-" + key,
	}
}

func registerGateRationale(t *testing.T, g *impl.ConfigReleaseRationaleGate, releaseID string, entries []impl.RationaleEntry) impl.Rationale {
	t.Helper()
	rationale, err := g.RegisterRationale(releaseID, entries)
	if err != nil {
		t.Fatalf("RegisterRationale(%q) failed: %v", releaseID, err)
	}
	return rationale
}

func TestPrepareReleaseValidatesCandidate(t *testing.T) {
	g := newRationaleGate()
	g.SetNow(rationaleBase)
	setGateConfig(t, g, "a", "1")

	if _, err := g.PrepareRelease("  ", map[string]string{"a": "1"}); !errors.Is(err, impl.ErrInvalidRelease) {
		t.Fatalf("blank PrepareRelease error = %v, want ErrInvalidRelease", err)
	}
	if _, err := g.PrepareRelease("r-1", nil); !errors.Is(err, impl.ErrEmptyCandidate) {
		t.Fatalf("nil candidate error = %v, want ErrEmptyCandidate", err)
	}
	if _, err := g.PrepareRelease("r-1", map[string]string{}); !errors.Is(err, impl.ErrEmptyCandidate) {
		t.Fatalf("empty candidate error = %v, want ErrEmptyCandidate", err)
	}
	release := prepareGateRelease(t, g, "r-1", map[string]string{"a": "2"})
	if release.ReleaseID != "r-1" || release.State != impl.ReleaseStateDraft {
		t.Fatalf("prepared release = %+v, want r-1 draft", release)
	}
	if !release.CreatedAt.Equal(rationaleBase) {
		t.Fatalf("release created at = %v, want %v", release.CreatedAt, rationaleBase)
	}
	if _, err := g.PrepareRelease("r-1", map[string]string{"a": "3"}); !errors.Is(err, impl.ErrReleaseExists) {
		t.Fatalf("duplicate PrepareRelease error = %v, want ErrReleaseExists", err)
	}
	if _, err := g.ListDiffKeys("r-404"); !errors.Is(err, impl.ErrReleaseNotFound) {
		t.Fatalf("diff of unknown release error = %v, want ErrReleaseNotFound", err)
	}
}

func TestSetAndDeleteConfig(t *testing.T) {
	g := newRationaleGate()
	setGateConfig(t, g, "a", "1")
	setGateConfig(t, g, "b", "2")
	current := g.CurrentConfig()
	if len(current) != 2 || current["a"] != "1" || current["b"] != "2" {
		t.Fatalf("current config = %+v, want a=1 b=2", current)
	}
	current["a"] = "mutated"
	if fresh := g.CurrentConfig(); fresh["a"] != "1" {
		t.Fatalf("CurrentConfig did not return a copy, a = %q", fresh["a"])
	}
	if err := g.SetConfig("  ", "x"); !errors.Is(err, impl.ErrInvalidConfigKey) {
		t.Fatalf("blank config key error = %v, want ErrInvalidConfigKey", err)
	}
	if err := g.DeleteConfig("a"); err != nil {
		t.Fatalf("DeleteConfig(a) failed: %v", err)
	}
	if _, ok := g.CurrentConfig()["a"]; ok {
		t.Fatal("config key a still present after delete")
	}
	if err := g.DeleteConfig("a"); !errors.Is(err, impl.ErrConfigKeyNotFound) {
		t.Fatalf("second DeleteConfig error = %v, want ErrConfigKeyNotFound", err)
	}
}

func TestListDiffKeysComputesChanges(t *testing.T) {
	g := newRationaleGate()
	g.SetNow(rationaleBase)
	setGateConfig(t, g, "a", "1")
	setGateConfig(t, g, "b", "2")
	prepareGateRelease(t, g, "r-1", map[string]string{"b": "3", "c": "4"})

	diffs, err := g.ListDiffKeys("r-1")
	if err != nil {
		t.Fatalf("ListDiffKeys failed: %v", err)
	}
	if len(diffs) != 3 {
		t.Fatalf("diff count = %d, want 3", len(diffs))
	}
	want := []impl.ConfigDiff{
		{Key: "a", ChangeType: impl.ChangeTypeRemoved, Before: "1", After: ""},
		{Key: "b", ChangeType: impl.ChangeTypeChanged, Before: "2", After: "3"},
		{Key: "c", ChangeType: impl.ChangeTypeAdded, Before: "", After: "4"},
	}
	for i := range want {
		if diffs[i] != want[i] {
			t.Fatalf("diff %d = %+v, want %+v", i, diffs[i], want[i])
		}
	}
	report, err := g.RebuildDiff("r-1")
	if err != nil {
		t.Fatalf("RebuildDiff failed: %v", err)
	}
	if report.Count != 3 || report.Empty {
		t.Fatalf("diff report = %+v, want count 3 and not empty", report)
	}
	if len(report.Keys) != 3 || report.Keys[0] != "a" || report.Keys[2] != "c" {
		t.Fatalf("report keys = %v, want [a b c]", report.Keys)
	}
	if !report.ComputedAt.Equal(rationaleBase) {
		t.Fatalf("report computed at = %v, want %v", report.ComputedAt, rationaleBase)
	}

	prepareGateRelease(t, g, "r-2", map[string]string{"a": "1", "b": "2"})
	empty, err := g.RebuildDiff("r-2")
	if err != nil {
		t.Fatalf("RebuildDiff(r-2) failed: %v", err)
	}
	if !empty.Empty || empty.Count != 0 || len(empty.Keys) != 0 {
		t.Fatalf("empty diff report = %+v, want empty", empty)
	}
}

func TestDiffLimitRejectsLargeCandidate(t *testing.T) {
	g := newRationaleGate()
	g.SetNow(rationaleBase)
	candidate := make(map[string]string, 201)
	for i := 0; i <= 200; i++ {
		candidate[fmt.Sprintf("k-%03d", i)] = "v"
	}
	prepareGateRelease(t, g, "r-1", candidate)

	if _, err := g.ListDiffKeys("r-1"); !errors.Is(err, impl.ErrDiffLimit) {
		t.Fatalf("ListDiffKeys over limit error = %v, want ErrDiffLimit", err)
	}
	if _, err := g.RebuildDiff("r-1"); !errors.Is(err, impl.ErrDiffLimit) {
		t.Fatalf("RebuildDiff over limit error = %v, want ErrDiffLimit", err)
	}
}

func TestRegisterRationaleValidatesEntries(t *testing.T) {
	g := newRationaleGate()
	g.SetNow(rationaleBase)
	setGateConfig(t, g, "a", "1")
	prepareGateRelease(t, g, "r-1", map[string]string{"a": "2"})

	bad := reasonEntry("", impl.ChangeTypeChanged, "1", "2")
	if _, err := g.RegisterRationale("r-1", []impl.RationaleEntry{bad}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("blank entry key error = %v, want ErrInvalidEntry", err)
	}
	bad = reasonEntry("a", "touch", "1", "2")
	if _, err := g.RegisterRationale("r-1", []impl.RationaleEntry{bad}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("invalid change type error = %v, want ErrInvalidEntry", err)
	}
	bad = reasonEntry("a", impl.ChangeTypeChanged, "1", "2")
	bad.Impact = "   "
	if _, err := g.RegisterRationale("r-1", []impl.RationaleEntry{bad}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("blank impact error = %v, want ErrInvalidEntry", err)
	}
	if _, err := g.RegisterRationale("r-404", []impl.RationaleEntry{reasonEntry("a", impl.ChangeTypeChanged, "1", "2")}); !errors.Is(err, impl.ErrReleaseNotFound) {
		t.Fatalf("unknown release register error = %v, want ErrReleaseNotFound", err)
	}
	rationale := registerGateRationale(t, g, "r-1", []impl.RationaleEntry{reasonEntry("a", impl.ChangeTypeChanged, "1", "2")})
	if rationale.State != impl.ReleaseStateSubmitted || len(rationale.Entries) != 1 {
		t.Fatalf("rationale = %+v, want submitted with one entry", rationale)
	}
	if !rationale.SubmittedAt.Equal(rationaleBase) {
		t.Fatalf("rationale submitted at = %v, want %v", rationale.SubmittedAt, rationaleBase)
	}
	replaced := registerGateRationale(t, g, "r-1", []impl.RationaleEntry{reasonEntry("a", impl.ChangeTypeChanged, "1", "2")})
	if len(replaced.Entries) != 1 {
		t.Fatalf("re-registered rationale = %+v, want one entry", replaced)
	}
}

func TestRegisterRationaleEntryLimit(t *testing.T) {
	g := newRationaleGate()
	g.SetNow(rationaleBase)
	setGateConfig(t, g, "a", "1")
	prepareGateRelease(t, g, "r-1", map[string]string{"a": "2"})

	entries := make([]impl.RationaleEntry, 0, 201)
	for i := 0; i <= 200; i++ {
		entries = append(entries, reasonEntry(fmt.Sprintf("k-%03d", i), impl.ChangeTypeChanged, "1", "2"))
	}
	if _, err := g.RegisterRationale("r-1", entries); !errors.Is(err, impl.ErrEntryLimit) {
		t.Fatalf("entry limit error = %v, want ErrEntryLimit", err)
	}
	registerGateRationale(t, g, "r-1", []impl.RationaleEntry{reasonEntry("a", impl.ChangeTypeChanged, "1", "2")})
}

func TestJudgePassesExactCoverage(t *testing.T) {
	g := newRationaleGate()
	g.SetNow(rationaleBase)
	setGateConfig(t, g, "a", "1")
	setGateConfig(t, g, "b", "2")
	prepareGateRelease(t, g, "r-1", map[string]string{"a": "9", "c": "3"})
	registerGateRationale(t, g, "r-1", []impl.RationaleEntry{
		reasonEntry("a", impl.ChangeTypeChanged, "1", "9"),
		reasonEntry("b", impl.ChangeTypeRemoved, "2", ""),
		reasonEntry("c", impl.ChangeTypeAdded, "", "3"),
	})

	verdict, err := g.Judge("r-1")
	if err != nil {
		t.Fatalf("Judge failed: %v", err)
	}
	if !verdict.Passed || verdict.Code != impl.VerdictCodePassed {
		t.Fatalf("verdict = %+v, want passed", verdict)
	}
	if len(verdict.Missing) != 0 || len(verdict.Extra) != 0 || len(verdict.Mismatched) != 0 || len(verdict.Duplicates) != 0 {
		t.Fatalf("verdict lists = %+v, want all empty", verdict)
	}
	if !verdict.EvaluatedAt.Equal(rationaleBase) {
		t.Fatalf("verdict evaluated at = %v, want %v", verdict.EvaluatedAt, rationaleBase)
	}
	stored, ok := g.Verdict("r-1")
	if !ok || stored.Code != impl.VerdictCodePassed {
		t.Fatalf("stored verdict = %+v ok=%v, want passed", stored, ok)
	}
}

func TestJudgeBlocksMissingKeys(t *testing.T) {
	g := newRationaleGate()
	g.SetNow(rationaleBase)
	setGateConfig(t, g, "a", "1")
	setGateConfig(t, g, "b", "2")
	prepareGateRelease(t, g, "r-1", map[string]string{"a": "9", "c": "3"})
	registerGateRationale(t, g, "r-1", []impl.RationaleEntry{
		reasonEntry("a", impl.ChangeTypeChanged, "1", "9"),
		reasonEntry("c", impl.ChangeTypeAdded, "", "3"),
	})

	verdict, err := g.Judge("r-1")
	if err != nil {
		t.Fatalf("Judge failed: %v", err)
	}
	if verdict.Passed || verdict.Code != impl.VerdictCodeMissingKeys {
		t.Fatalf("verdict = %+v, want missing_keys", verdict)
	}
	if len(verdict.Missing) != 1 || verdict.Missing[0] != "b" {
		t.Fatalf("missing = %v, want [b]", verdict.Missing)
	}
}

func TestJudgeBlocksExtraKeys(t *testing.T) {
	g := newRationaleGate()
	g.SetNow(rationaleBase)
	setGateConfig(t, g, "a", "1")
	prepareGateRelease(t, g, "r-1", map[string]string{"a": "2"})
	registerGateRationale(t, g, "r-1", []impl.RationaleEntry{
		reasonEntry("a", impl.ChangeTypeChanged, "1", "2"),
		reasonEntry("x", impl.ChangeTypeAdded, "", "9"),
	})

	verdict, err := g.Judge("r-1")
	if err != nil {
		t.Fatalf("Judge failed: %v", err)
	}
	if verdict.Passed || verdict.Code != impl.VerdictCodeExtraKeys {
		t.Fatalf("verdict = %+v, want extra_keys", verdict)
	}
	if len(verdict.Extra) != 1 || verdict.Extra[0] != "x" {
		t.Fatalf("extra = %v, want [x]", verdict.Extra)
	}
}

func TestJudgeBlocksValueMismatch(t *testing.T) {
	g := newRationaleGate()
	g.SetNow(rationaleBase)
	setGateConfig(t, g, "a", "1")
	prepareGateRelease(t, g, "r-1", map[string]string{"a": "2"})
	registerGateRationale(t, g, "r-1", []impl.RationaleEntry{
		reasonEntry("a", impl.ChangeTypeChanged, "2", "1"),
	})

	verdict, err := g.Judge("r-1")
	if err != nil {
		t.Fatalf("Judge failed: %v", err)
	}
	if verdict.Passed || verdict.Code != impl.VerdictCodeValueMismatch {
		t.Fatalf("verdict = %+v, want value_mismatch", verdict)
	}
	if len(verdict.Mismatched) != 1 || verdict.Mismatched[0] != "a" {
		t.Fatalf("mismatched = %v, want [a]", verdict.Mismatched)
	}
}

func TestJudgeBlocksDuplicateEntries(t *testing.T) {
	g := newRationaleGate()
	g.SetNow(rationaleBase)
	setGateConfig(t, g, "a", "1")
	prepareGateRelease(t, g, "r-1", map[string]string{"a": "2"})
	registerGateRationale(t, g, "r-1", []impl.RationaleEntry{
		reasonEntry("a", impl.ChangeTypeChanged, "1", "2"),
		reasonEntry("a", impl.ChangeTypeChanged, "2", "1"),
	})

	verdict, err := g.Judge("r-1")
	if err != nil {
		t.Fatalf("Judge failed: %v", err)
	}
	if verdict.Passed || verdict.Code != impl.VerdictCodeDuplicate {
		t.Fatalf("verdict = %+v, want duplicate_entry", verdict)
	}
	if len(verdict.Duplicates) != 1 || verdict.Duplicates[0] != "a" {
		t.Fatalf("duplicates = %v, want [a]", verdict.Duplicates)
	}
}

func TestJudgeZeroDiffRequiresEmptyRationale(t *testing.T) {
	g := newRationaleGate()
	g.SetNow(rationaleBase)
	setGateConfig(t, g, "a", "1")
	prepareGateRelease(t, g, "r-1", map[string]string{"a": "1"})
	registerGateRationale(t, g, "r-1", nil)

	verdict, err := g.Judge("r-1")
	if err != nil {
		t.Fatalf("Judge on empty rationale failed: %v", err)
	}
	if !verdict.Passed || verdict.Code != impl.VerdictCodePassed {
		t.Fatalf("zero diff verdict = %+v, want passed", verdict)
	}

	prepareGateRelease(t, g, "r-2", map[string]string{"a": "1"})
	registerGateRationale(t, g, "r-2", []impl.RationaleEntry{
		reasonEntry("a", impl.ChangeTypeChanged, "1", "2"),
	})
	blocked, err := g.Judge("r-2")
	if err != nil {
		t.Fatalf("Judge on non-empty rationale failed: %v", err)
	}
	if blocked.Passed || blocked.Code != impl.VerdictCodeExtraKeys {
		t.Fatalf("zero diff with entries verdict = %+v, want extra_keys", blocked)
	}
	if len(blocked.Extra) != 1 || blocked.Extra[0] != "a" {
		t.Fatalf("extra = %v, want [a]", blocked.Extra)
	}
}

func TestWithdrawClearsJudgement(t *testing.T) {
	g := newRationaleGate()
	g.SetNow(rationaleBase)
	setGateConfig(t, g, "a", "1")
	prepareGateRelease(t, g, "r-1", map[string]string{"a": "2"})
	registerGateRationale(t, g, "r-1", []impl.RationaleEntry{
		reasonEntry("a", impl.ChangeTypeChanged, "1", "2"),
	})
	if _, err := g.Judge("r-1"); err != nil {
		t.Fatalf("Judge failed: %v", err)
	}
	if _, err := g.Judge("r-1"); !errors.Is(err, impl.ErrRationaleJudged) {
		t.Fatalf("second Judge error = %v, want ErrRationaleJudged", err)
	}
	g.SetNow(rationaleBase.Add(time.Hour))
	retried, err := g.RetryVerdict("r-1")
	if err != nil {
		t.Fatalf("RetryVerdict failed: %v", err)
	}
	if !retried.Passed || !retried.EvaluatedAt.Equal(rationaleBase.Add(time.Hour)) {
		t.Fatalf("retried verdict = %+v, want passed at %v", retried, rationaleBase.Add(time.Hour))
	}

	withdrawn, err := g.WithdrawRationale("r-1")
	if err != nil {
		t.Fatalf("WithdrawRationale failed: %v", err)
	}
	if withdrawn.State != impl.ReleaseStateDraft || len(withdrawn.Entries) != 0 || !withdrawn.SubmittedAt.IsZero() {
		t.Fatalf("withdrawn rationale = %+v, want empty draft", withdrawn)
	}
	if _, ok := g.Verdict("r-1"); ok {
		t.Fatal("Verdict after withdraw = present, want cleared")
	}
	if _, err := g.Judge("r-1"); !errors.Is(err, impl.ErrRationaleNotSubmitted) {
		t.Fatalf("Judge after withdraw error = %v, want ErrRationaleNotSubmitted", err)
	}
	registerGateRationale(t, g, "r-1", []impl.RationaleEntry{
		reasonEntry("a", impl.ChangeTypeChanged, "1", "2"),
	})
	if _, err := g.Judge("r-1"); err != nil {
		t.Fatalf("Judge after re-register failed: %v", err)
	}
}

func TestSnapshotRestoreKeepsReleaseAndVerdict(t *testing.T) {
	g := newRationaleGate()
	g.SetNow(rationaleBase)
	setGateConfig(t, g, "a", "1")
	setGateConfig(t, g, "b", "2")
	prepareGateRelease(t, g, "r-1", map[string]string{"b": "3"})
	registerGateRationale(t, g, "r-1", []impl.RationaleEntry{
		reasonEntry("b", impl.ChangeTypeChanged, "2", "3"),
	})
	if _, err := g.Judge("r-1"); err != nil {
		t.Fatalf("Judge failed: %v", err)
	}

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRationaleGate()
	restored.SetNow(rationaleBase)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	current := restored.CurrentConfig()
	if len(current) != 2 || current["a"] != "1" || current["b"] != "2" {
		t.Fatalf("restored config = %+v, want a=1 b=2", current)
	}
	diffs, err := restored.ListDiffKeys("r-1")
	if err != nil {
		t.Fatalf("restored ListDiffKeys failed: %v", err)
	}
	if len(diffs) != 1 || diffs[0].Key != "b" || diffs[0].After != "3" {
		t.Fatalf("restored diff = %+v, want b changed to 3", diffs)
	}
	stored, ok := restored.Verdict("r-1")
	if !ok || !stored.Passed || stored.Code != impl.VerdictCodePassed {
		t.Fatalf("restored verdict = %+v ok=%v, want passed", stored, ok)
	}
	retried, err := restored.RetryVerdict("r-1")
	if err != nil {
		t.Fatalf("restored RetryVerdict failed: %v", err)
	}
	if !retried.Passed {
		t.Fatalf("restored retried verdict = %+v, want passed", retried)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newRationaleGate()
	g.SetNow(rationaleBase)
	setGateConfig(t, g, "a", "1")
	prepareGateRelease(t, g, "r-1", map[string]string{"a": "2"})

	if err := g.Restore([]byte(`{"releases":[{"release":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	current := g.CurrentConfig()
	if len(current) != 1 || current["a"] != "1" {
		t.Fatalf("config after malformed restore = %+v, want a=1", current)
	}
	diffs, err := g.ListDiffKeys("r-1")
	if err != nil {
		t.Fatalf("ListDiffKeys after malformed restore failed: %v", err)
	}
	if len(diffs) != 1 || diffs[0].ChangeType != impl.ChangeTypeChanged {
		t.Fatalf("diffs after malformed restore = %+v, want a changed", diffs)
	}
}
