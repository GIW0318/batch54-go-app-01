package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-event-05"
)

var classifierBaseTime = time.Date(2026, 5, 11, 14, 0, 0, 0, time.UTC)

func newClassifier() *impl.EventFailureClassifier {
	return impl.NewEventFailureClassifier(impl.ClassifierConfig{
		MaxRules:             6,
		MaxRecordsPerMessage: 3,
	})
}

func transientRule() impl.FailureRule {
	return impl.FailureRule{
		RuleID:     "r-transient",
		MatchField: impl.RuleFieldCode,
		MatchValue: "timeout",
		Category:   impl.CategoryTransient,
		Reason:     "upstream timeout",
	}
}

func dataRule() impl.FailureRule {
	return impl.FailureRule{
		RuleID:     "r-data",
		MatchField: impl.RuleFieldCode,
		MatchValue: "schema",
		Category:   impl.CategoryData,
		Reason:     "payload does not match schema",
	}
}

func policyRule() impl.FailureRule {
	return impl.FailureRule{
		RuleID:     "r-policy",
		MatchField: impl.RuleFieldOperation,
		MatchValue: "refund",
		Category:   impl.CategoryPolicy,
		Reason:     "refund is prohibited by policy",
	}
}

func registerRule(t *testing.T, c *impl.EventFailureClassifier, rule impl.FailureRule) impl.FailureRule {
	t.Helper()
	got, err := c.RegisterRule(rule)
	if err != nil {
		t.Fatalf("RegisterRule(%q) failed: %v", rule.RuleID, err)
	}
	return got
}

func submitFailure(t *testing.T, c *impl.EventFailureClassifier, msgID, queue string, signal impl.FailureSignal) impl.Classification {
	t.Helper()
	got, err := c.SubmitFailure(msgID, queue, signal)
	if err != nil {
		t.Fatalf("SubmitFailure(%q) failed: %v", msgID, err)
	}
	return got
}

func TestRegisterRuleValidationAndSequence(t *testing.T) {
	c := newClassifier()
	first := registerRule(t, c, transientRule())
	if first.Sequence != 1 || first.Version != 1 {
		t.Fatalf("registered rule = %+v, want sequence 1 version 1", first)
	}
	if _, err := c.RegisterRule(transientRule()); !errors.Is(err, impl.ErrRuleExists) {
		t.Fatalf("duplicate rule error = %v, want ErrRuleExists", err)
	}

	bad := impl.FailureRule{RuleID: " ", MatchField: impl.RuleFieldCode, MatchValue: "x", Category: impl.CategoryData}
	if _, err := c.RegisterRule(bad); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("blank rule id error = %v, want ErrInvalidRule", err)
	}
	bad = impl.FailureRule{RuleID: "r-bad-field", MatchField: "header", MatchValue: "x", Category: impl.CategoryData}
	if _, err := c.RegisterRule(bad); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("bad match field error = %v, want ErrInvalidRule", err)
	}
	bad = impl.FailureRule{RuleID: "r-bad-cat", MatchField: impl.RuleFieldCode, MatchValue: "x", Category: "unknown"}
	if _, err := c.RegisterRule(bad); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("bad category error = %v, want ErrInvalidRule", err)
	}

	tiny := impl.NewEventFailureClassifier(impl.ClassifierConfig{MaxRules: 1, MaxRecordsPerMessage: 3})
	registerRule(t, tiny, dataRule())
	if _, err := tiny.RegisterRule(transientRule()); !errors.Is(err, impl.ErrRuleLimit) {
		t.Fatalf("rule limit error = %v, want ErrRuleLimit", err)
	}
}

func TestPolicyFailureIsDiscarded(t *testing.T) {
	c := newClassifier()
	c.SetNow(classifierBaseTime)
	registerRule(t, c, policyRule())

	got := submitFailure(t, c, "msg-1", "queue-a", impl.FailureSignal{Operation: "refund"})
	if got.Category != impl.CategoryPolicy || got.Route != impl.RouteDiscard {
		t.Fatalf("classification = category %q route %q, want policy/discard", got.Category, got.Route)
	}
	if got.RuleID != "r-policy" || got.RuleVersion != 1 || got.FailCount != 1 {
		t.Fatalf("classification rule/version/count = %q/%d/%d", got.RuleID, got.RuleVersion, got.FailCount)
	}
	if !got.NextVisibleAt.IsZero() {
		t.Fatalf("discarded message next visible = %v, want zero", got.NextVisibleAt)
	}
	if len(got.Records) != 1 || got.Records[0].MatchedField != impl.RuleFieldOperation {
		t.Fatalf("classification records = %+v", got.Records)
	}
	result, ok := c.RouteResult("msg-1")
	if !ok || result.Route != impl.RouteDiscard || result.Category != impl.CategoryPolicy {
		t.Fatalf("RouteResult = %+v, ok=%v", result, ok)
	}
	if _, ok := c.NextRetry("queue-a"); ok {
		t.Fatal("discarded message offered as retry candidate")
	}
}

func TestDataFailureGoesToReview(t *testing.T) {
	c := newClassifier()
	c.SetNow(classifierBaseTime)
	registerRule(t, c, dataRule())

	got := submitFailure(t, c, "msg-9", "queue-a", impl.FailureSignal{Code: "schema"})
	if got.Route != impl.RouteReview || got.Category != impl.CategoryData {
		t.Fatalf("classification = %+v, want data/pending_review", got)
	}
	poison := c.PendingPoison("queue-a")
	if len(poison) != 1 || poison[0].MsgID != "msg-9" {
		t.Fatalf("PendingPoison(queue-a) = %+v", poison)
	}
	if len(c.PendingPoison("queue-b")) != 0 {
		t.Fatal("PendingPoison(queue-b) should be empty")
	}
	if _, ok := c.NextRetry("queue-a"); ok {
		t.Fatal("review message offered as retry candidate")
	}
}

func TestTransientBackoffLadder(t *testing.T) {
	c := newClassifier()
	c.SetNow(classifierBaseTime)
	registerRule(t, c, transientRule())

	wantVisible := []time.Time{
		classifierBaseTime.Add(time.Second),
		classifierBaseTime.Add(5 * time.Second),
		classifierBaseTime.Add(30 * time.Second),
		classifierBaseTime.Add(5 * time.Minute),
		classifierBaseTime.Add(5 * time.Minute),
	}
	for i, want := range wantVisible {
		got := submitFailure(t, c, "msg-1", "queue-a", impl.FailureSignal{Code: "timeout"})
		if got.FailCount != i+1 {
			t.Fatalf("submit %d fail count = %d, want %d", i+1, got.FailCount, i+1)
		}
		if !got.NextVisibleAt.Equal(want) {
			t.Fatalf("submit %d next visible = %v, want %v", i+1, got.NextVisibleAt, want)
		}
		if len(got.Records) != 1 {
			t.Fatalf("submit %d record count = %d, want 1", i+1, len(got.Records))
		}
	}
}

func TestNoRuleMatchLeavesNoRecord(t *testing.T) {
	c := newClassifier()
	c.SetNow(classifierBaseTime)
	registerRule(t, c, transientRule())

	if _, err := c.SubmitFailure("msg-1", "queue-a", impl.FailureSignal{Code: "unheard"}); !errors.Is(err, impl.ErrNoRuleMatch) {
		t.Fatalf("unmatched failure error = %v, want ErrNoRuleMatch", err)
	}
	if _, ok := c.Classify("msg-1"); ok {
		t.Fatal("unmatched failure created a classification")
	}
	if _, err := c.NextVisibleAt("msg-1"); !errors.Is(err, impl.ErrRecordNotFound) {
		t.Fatalf("NextVisibleAt(unknown) error = %v, want ErrRecordNotFound", err)
	}
}

func TestRepeatAfterReviewRejected(t *testing.T) {
	c := newClassifier()
	c.SetNow(classifierBaseTime)
	registerRule(t, c, dataRule())

	first := submitFailure(t, c, "msg-1", "queue-a", impl.FailureSignal{Code: "schema"})
	if _, err := c.SubmitFailure("msg-1", "queue-a", impl.FailureSignal{Code: "schema"}); !errors.Is(err, impl.ErrAlreadyRouted) {
		t.Fatalf("second submit error = %v, want ErrAlreadyRouted", err)
	}
	got, ok := c.Classify("msg-1")
	if !ok {
		t.Fatal("Classify(msg-1) missing")
	}
	if got.FailCount != first.FailCount || len(got.Records) != len(first.Records) {
		t.Fatalf("classification changed by rejected submit: %+v", got)
	}
	if got.Route != impl.RouteReview {
		t.Fatalf("route = %q, want pending_review", got.Route)
	}
}

func TestOverrideRevokesPendingRetry(t *testing.T) {
	c := newClassifier()
	c.SetNow(classifierBaseTime)
	registerRule(t, c, transientRule())
	submitFailure(t, c, "msg-1", "queue-a", impl.FailureSignal{Code: "timeout"})

	c.SetNow(classifierBaseTime.Add(2 * time.Second))
	got, err := c.Override("msg-1", impl.CategoryData, "ops-li", "manual review requested")
	if err != nil {
		t.Fatalf("Override failed: %v", err)
	}
	if got.Category != impl.CategoryData || got.Route != impl.RouteReview {
		t.Fatalf("override classification = %+v, want data/pending_review", got)
	}
	if !got.Overridden {
		t.Fatal("override classification not marked as overridden")
	}
	if !got.NextVisibleAt.IsZero() {
		t.Fatalf("override next visible = %v, want zero", got.NextVisibleAt)
	}
	if len(got.Records) != 2 || got.Records[1].Operator != "ops-li" || got.Records[1].Reason != "manual review requested" {
		t.Fatalf("override records = %+v", got.Records)
	}
	if _, ok := c.NextRetry("queue-a"); ok {
		t.Fatal("overridden message still offered as retry candidate")
	}
	if poison := c.PendingPoison("queue-a"); len(poison) != 1 || poison[0].MsgID != "msg-1" {
		t.Fatalf("PendingPoison after override = %+v", poison)
	}
}

func TestOverrideValidation(t *testing.T) {
	c := newClassifier()
	c.SetNow(classifierBaseTime)
	registerRule(t, c, transientRule())
	submitFailure(t, c, "msg-1", "queue-a", impl.FailureSignal{Code: "timeout"})

	if _, err := c.Override("msg-404", impl.CategoryData, "ops", "x"); !errors.Is(err, impl.ErrRecordNotFound) {
		t.Fatalf("override unknown message error = %v, want ErrRecordNotFound", err)
	}
	if _, err := c.Override("msg-1", impl.CategoryTransient, "ops", "x"); !errors.Is(err, impl.ErrInvalidCategory) {
		t.Fatalf("override to transient error = %v, want ErrInvalidCategory", err)
	}
	if _, err := c.Override("msg-1", impl.CategoryData, " ", "x"); !errors.Is(err, impl.ErrInvalidOperator) {
		t.Fatalf("blank operator error = %v, want ErrInvalidOperator", err)
	}
	if _, err := c.Override("msg-1", impl.CategoryData, "ops", "  "); !errors.Is(err, impl.ErrInvalidReason) {
		t.Fatalf("blank reason error = %v, want ErrInvalidReason", err)
	}
	if _, err := c.Finalize("msg-1"); err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	if _, err := c.Override("msg-1", impl.CategoryData, "ops", "late"); !errors.Is(err, impl.ErrFinalized) {
		t.Fatalf("override finalized error = %v, want ErrFinalized", err)
	}
}

func TestReclassifyUsesCurrentRuleVersion(t *testing.T) {
	c := newClassifier()
	c.SetNow(classifierBaseTime)
	registerRule(t, c, transientRule())
	submitFailure(t, c, "msg-1", "queue-a", impl.FailureSignal{Code: "timeout"})

	version, err := c.UpgradeRules([]impl.FailureRule{{
		RuleID:     "r-data-v2",
		MatchField: impl.RuleFieldCode,
		MatchValue: "timeout",
		Category:   impl.CategoryData,
		Reason:     "timeouts are data defects",
	}})
	if err != nil {
		t.Fatalf("UpgradeRules failed: %v", err)
	}
	if version != 2 {
		t.Fatalf("rule version after upgrade = %d, want 2", version)
	}

	got, err := c.Reclassify("msg-1", impl.FailureSignal{Code: "timeout"})
	if err != nil {
		t.Fatalf("Reclassify failed: %v", err)
	}
	if got.RuleVersion != 2 || got.Route != impl.RouteReview || got.Category != impl.CategoryData {
		t.Fatalf("reclassified = %+v, want version 2 data/pending_review", got)
	}
	if !got.NextVisibleAt.IsZero() {
		t.Fatalf("reclassified next visible = %v, want zero", got.NextVisibleAt)
	}
	if len(got.Records) != 2 {
		t.Fatalf("reclassified record count = %d, want 2", len(got.Records))
	}
	if _, err := c.Reclassify("msg-1", impl.FailureSignal{Code: "unheard"}); !errors.Is(err, impl.ErrNoRuleMatch) {
		t.Fatalf("reclassify unmatched error = %v, want ErrNoRuleMatch", err)
	}
	again, _ := c.Classify("msg-1")
	if again.RuleVersion != 2 || again.Route != impl.RouteReview {
		t.Fatalf("classification changed by failed reclassify: %+v", again)
	}
}

func TestUpgradeOnlyAffectsLaterFailures(t *testing.T) {
	c := newClassifier()
	c.SetNow(classifierBaseTime)
	registerRule(t, c, transientRule())
	old := submitFailure(t, c, "msg-old", "queue-a", impl.FailureSignal{Code: "timeout"})
	if old.RuleVersion != 1 || old.Route != impl.RouteRetry {
		t.Fatalf("old classification = %+v, want version 1 retry", old)
	}
	if !old.NextVisibleAt.Equal(classifierBaseTime.Add(time.Second)) {
		t.Fatalf("old next visible = %v", old.NextVisibleAt)
	}

	if _, err := c.UpgradeRules([]impl.FailureRule{{
		RuleID:     "r-data-v2",
		MatchField: impl.RuleFieldCode,
		MatchValue: "timeout",
		Category:   impl.CategoryData,
		Reason:     "timeouts are data defects",
	}}); err != nil {
		t.Fatalf("UpgradeRules failed: %v", err)
	}

	kept, ok := c.Classify("msg-old")
	if !ok || kept.RuleVersion != 1 || kept.Route != impl.RouteRetry {
		t.Fatalf("old classification rewritten by upgrade: %+v", kept)
	}
	if !kept.NextVisibleAt.Equal(classifierBaseTime.Add(time.Second)) {
		t.Fatalf("old next visible after upgrade = %v", kept.NextVisibleAt)
	}
	fresh := submitFailure(t, c, "msg-new", "queue-a", impl.FailureSignal{Code: "timeout"})
	if fresh.RuleVersion != 2 || fresh.Route != impl.RouteReview {
		t.Fatalf("new classification after upgrade = %+v, want version 2 review", fresh)
	}
}

func TestClassificationRecordLimit(t *testing.T) {
	c := newClassifier()
	c.SetNow(classifierBaseTime)
	registerRule(t, c, transientRule())
	submitFailure(t, c, "msg-1", "queue-a", impl.FailureSignal{Code: "timeout"})

	if _, err := c.Override("msg-1", impl.CategoryPolicy, "ops", "first override"); err != nil {
		t.Fatalf("first override failed: %v", err)
	}
	if _, err := c.Reclassify("msg-1", impl.FailureSignal{Code: "timeout"}); err != nil {
		t.Fatalf("reclassify failed: %v", err)
	}
	got, _ := c.Classify("msg-1")
	if len(got.Records) != 3 {
		t.Fatalf("record count = %d, want 3", len(got.Records))
	}
	if _, err := c.Override("msg-1", impl.CategoryData, "ops", "fourth record"); !errors.Is(err, impl.ErrRecordLimit) {
		t.Fatalf("fourth record error = %v, want ErrRecordLimit", err)
	}
	after, _ := c.Classify("msg-1")
	if len(after.Records) != 3 || after.Category != impl.CategoryTransient {
		t.Fatalf("classification changed by rejected record: %+v", after)
	}
}

func TestPendingPoisonOrdering(t *testing.T) {
	c := newClassifier()
	registerRule(t, c, dataRule())

	c.SetNow(classifierBaseTime.Add(3 * time.Second))
	submitFailure(t, c, "msg-b", "queue-a", impl.FailureSignal{Code: "schema"})
	c.SetNow(classifierBaseTime.Add(time.Second))
	submitFailure(t, c, "msg-c", "queue-a", impl.FailureSignal{Code: "schema"})
	submitFailure(t, c, "msg-a", "queue-a", impl.FailureSignal{Code: "schema"})
	submitFailure(t, c, "msg-z", "queue-b", impl.FailureSignal{Code: "schema"})

	poison := c.PendingPoison("queue-a")
	if len(poison) != 3 {
		t.Fatalf("PendingPoison(queue-a) length = %d, want 3", len(poison))
	}
	want := []string{"msg-a", "msg-c", "msg-b"}
	for i, id := range want {
		if poison[i].MsgID != id {
			t.Fatalf("poison order = %+v, want %v", poison, want)
		}
	}
	if other := c.PendingPoison("queue-b"); len(other) != 1 || other[0].MsgID != "msg-z" {
		t.Fatalf("PendingPoison(queue-b) = %+v", other)
	}
}

func TestNextRetrySkipsPoisonAndHonorsVisibility(t *testing.T) {
	c := newClassifier()
	c.SetNow(classifierBaseTime)
	registerRule(t, c, transientRule())
	registerRule(t, c, dataRule())

	submitFailure(t, c, "msg-a", "queue-a", impl.FailureSignal{Code: "timeout"})
	submitFailure(t, c, "msg-c", "queue-a", impl.FailureSignal{Code: "timeout"})
	submitFailure(t, c, "msg-b", "queue-a", impl.FailureSignal{Code: "schema"})

	if _, ok := c.NextRetry("queue-a"); ok {
		t.Fatal("NextRetry returned a candidate before the backoff window")
	}
	c.SetNow(classifierBaseTime.Add(time.Second))
	got, ok := c.NextRetry("queue-a")
	if !ok || got.MsgID != "msg-a" {
		t.Fatalf("NextRetry = %+v, ok=%v, want msg-a", got, ok)
	}
	if _, err := c.Finalize("msg-a"); err != nil {
		t.Fatalf("Finalize(msg-a) failed: %v", err)
	}
	c.SetNow(classifierBaseTime.Add(2 * time.Second))
	got, ok = c.NextRetry("queue-a")
	if !ok || got.MsgID != "msg-c" {
		t.Fatalf("NextRetry after finalize = %+v, ok=%v, want msg-c", got, ok)
	}
	if poison := c.PendingPoison("queue-a"); len(poison) != 1 || poison[0].MsgID != "msg-b" {
		t.Fatalf("PendingPoison(queue-a) = %+v", poison)
	}
}

func TestFinalizeStopsRetries(t *testing.T) {
	c := newClassifier()
	c.SetNow(classifierBaseTime)
	registerRule(t, c, transientRule())
	submitFailure(t, c, "msg-1", "queue-a", impl.FailureSignal{Code: "timeout"})

	c.SetNow(classifierBaseTime.Add(5 * time.Second))
	got, err := c.Finalize("msg-1")
	if err != nil {
		t.Fatalf("Finalize failed: %v", err)
	}
	if !got.Finalized {
		t.Fatal("finalized classification not marked")
	}
	if !got.NextVisibleAt.IsZero() {
		t.Fatalf("finalized next visible = %v, want zero", got.NextVisibleAt)
	}
	if _, ok := c.NextRetry("queue-a"); ok {
		t.Fatal("finalized message offered as retry candidate")
	}
	if _, err := c.Finalize("msg-1"); !errors.Is(err, impl.ErrFinalized) {
		t.Fatalf("second finalize error = %v, want ErrFinalized", err)
	}
	visible, err := c.NextVisibleAt("msg-1")
	if err != nil {
		t.Fatalf("NextVisibleAt(finalized) error = %v", err)
	}
	if !visible.IsZero() {
		t.Fatalf("NextVisibleAt(finalized) = %v, want zero", visible)
	}
}

func TestSnapshotRestoreKeepsBackoffCount(t *testing.T) {
	c := newClassifier()
	c.SetNow(classifierBaseTime)
	registerRule(t, c, transientRule())
	submitFailure(t, c, "msg-1", "queue-a", impl.FailureSignal{Code: "timeout"})
	submitFailure(t, c, "msg-1", "queue-a", impl.FailureSignal{Code: "timeout"})

	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newClassifier()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	got, ok := restored.Classify("msg-1")
	if !ok || got.FailCount != 2 || got.Route != impl.RouteRetry || got.RuleVersion != 1 {
		t.Fatalf("restored classification = %+v", got)
	}
	if !got.NextVisibleAt.Equal(classifierBaseTime.Add(5 * time.Second)) {
		t.Fatalf("restored next visible = %v", got.NextVisibleAt)
	}

	restored.SetNow(classifierBaseTime.Add(10 * time.Second))
	next := submitFailure(t, restored, "msg-1", "queue-a", impl.FailureSignal{Code: "timeout"})
	if next.FailCount != 3 {
		t.Fatalf("fail count after restore = %d, want 3", next.FailCount)
	}
	if !next.NextVisibleAt.Equal(classifierBaseTime.Add(40 * time.Second)) {
		t.Fatalf("next visible after restore = %v, want base+40s", next.NextVisibleAt)
	}
	if err := restored.Restore([]byte(`{"rules":[`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	kept, _ := restored.Classify("msg-1")
	if kept.FailCount != 3 {
		t.Fatalf("classification lost after malformed restore: %+v", kept)
	}
}
