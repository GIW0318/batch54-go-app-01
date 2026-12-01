package task

import (
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	impl "gsb/batch54-go-app-config-10"
)

var quarantineBaseTime = time.Date(2026, 7, 21, 10, 0, 0, 0, time.UTC)

func newQuarantineService(maxPending int) *impl.ConfigValueQuarantine {
	return impl.NewConfigValueQuarantine(impl.QuarantineConfig{
		MaxPendingPerKey:   maxPending,
		QuarantineTTL:      24 * time.Hour,
		BaselineWindow:     20,
		MinBaselineSamples: 5,
		MADScale:           1.4826,
		MADThreshold:       3,
	})
}

func registerQuarantineKey(t *testing.T, q *impl.ConfigValueQuarantine, key string) impl.KeyState {
	t.Helper()
	state, err := q.RegisterKey(key)
	if err != nil {
		t.Fatalf("RegisterKey(%q) failed: %v", key, err)
	}
	return state
}

func submitConfigValue(t *testing.T, q *impl.ConfigValueQuarantine, key string, value float64, digest string) impl.CandidateResult {
	t.Helper()
	result, err := q.SubmitCandidate(key, value, digest)
	if err != nil {
		t.Fatalf("SubmitCandidate(%q,%v,%q) failed: %v", key, value, digest, err)
	}
	return result
}

func seedBaseline(t *testing.T, q *impl.ConfigValueQuarantine, key string, values []float64) {
	t.Helper()
	for i, value := range values {
		result := submitConfigValue(t, q, key, value, fmt.Sprintf("seed-%d", i))
		if result.Decision != impl.DecisionPassed {
			t.Fatalf("seed value %v decision = %q, want passed", value, result.Decision)
		}
	}
}

func TestRegisterKeyStartsEmpty(t *testing.T) {
	service := newQuarantineService(20)
	service.SetNow(quarantineBaseTime)

	state := registerQuarantineKey(t, service, "payment.timeout")
	if state.Key != "payment.timeout" {
		t.Fatalf("key = %q, want payment.timeout", state.Key)
	}
	if state.HasCurrent || state.BaselineCount != 0 || state.PendingCount != 0 {
		t.Fatalf("new key state = %+v, want empty baseline and no current value", state)
	}
	if state.Bounds.HasLower || state.Bounds.HasUpper {
		t.Fatalf("new key bounds = %+v, want none", state.Bounds)
	}
	if _, err := service.RegisterKey("payment.timeout"); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate key error = %v, want ErrKeyExists", err)
	}
	if _, err := service.RegisterKey("   "); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank key error = %v, want ErrInvalidKey", err)
	}
}

func TestDeclareBoundsValidatesRange(t *testing.T) {
	service := newQuarantineService(20)
	service.SetNow(quarantineBaseTime)
	registerQuarantineKey(t, service, "payment.timeout")

	if _, err := service.DeclareBounds("payment.timeout", impl.ValueBounds{HasLower: true, Lower: 10, HasUpper: true, Upper: 5}); !errors.Is(err, impl.ErrInvalidBounds) {
		t.Fatalf("inverted bounds error = %v, want ErrInvalidBounds", err)
	}
	if _, err := service.DeclareBounds("missing", impl.ValueBounds{HasUpper: true, Upper: 5}); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("missing key bounds error = %v, want ErrKeyNotFound", err)
	}
	state, err := service.DeclareBounds("payment.timeout", impl.ValueBounds{HasLower: true, Lower: 0, HasUpper: true, Upper: 100})
	if err != nil {
		t.Fatalf("DeclareBounds failed: %v", err)
	}
	if !state.Bounds.HasLower || state.Bounds.Lower != 0 || !state.Bounds.HasUpper || state.Bounds.Upper != 100 {
		t.Fatalf("declared bounds = %+v, want closed interval 0..100", state.Bounds)
	}
}

func TestSubmitCandidateValidatesKeyValueAndDigest(t *testing.T) {
	service := newQuarantineService(20)
	service.SetNow(quarantineBaseTime)
	registerQuarantineKey(t, service, "payment.timeout")

	if _, err := service.SubmitCandidate("missing", 1, "digest-a"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown key error = %v, want ErrKeyNotFound", err)
	}
	if _, err := service.SubmitCandidate("payment.timeout", 1, "   "); !errors.Is(err, impl.ErrInvalidDigest) {
		t.Fatalf("blank digest error = %v, want ErrInvalidDigest", err)
	}
	if _, err := service.SubmitCandidate("payment.timeout", math.NaN(), "digest-a"); !errors.Is(err, impl.ErrInvalidValue) {
		t.Fatalf("NaN value error = %v, want ErrInvalidValue", err)
	}
	if _, err := service.SubmitCandidate("payment.timeout", math.Inf(1), "digest-a"); !errors.Is(err, impl.ErrInvalidValue) {
		t.Fatalf("infinite value error = %v, want ErrInvalidValue", err)
	}
}

func TestShortBaselinePassesAndSeeds(t *testing.T) {
	service := newQuarantineService(20)
	service.SetNow(quarantineBaseTime)
	registerQuarantineKey(t, service, "payment.timeout")

	for i, value := range []float64{9, 10, 11} {
		result := submitConfigValue(t, service, "payment.timeout", value, fmt.Sprintf("short-%d", i))
		if result.Decision != impl.DecisionPassed || result.Path != impl.PathShortBaseline {
			t.Fatalf("short baseline result %v = %+v, want passed via short baseline", value, result)
		}
	}
	baseline, err := service.Baseline("payment.timeout")
	if err != nil {
		t.Fatalf("Baseline failed: %v", err)
	}
	if baseline.Count != 3 || len(baseline.Values) != 3 {
		t.Fatalf("baseline = %+v, want three values", baseline)
	}
	state, ok := service.KeyState("payment.timeout")
	if !ok || !state.HasCurrent || state.CurrentValue != 11 || state.BaselineCount != 3 {
		t.Fatalf("key state = %+v, want current 11 with baseline 3", state)
	}
	if got := len(service.ListQuarantines("payment.timeout")); got != 0 {
		t.Fatalf("quarantine count after short baseline = %d, want 0", got)
	}
}

func TestRelativeOutlierCreatesQuarantine(t *testing.T) {
	service := newQuarantineService(20)
	service.SetNow(quarantineBaseTime)
	registerQuarantineKey(t, service, "payment.timeout")
	seedBaseline(t, service, "payment.timeout", []float64{9, 10, 11, 9, 11})

	result := submitConfigValue(t, service, "payment.timeout", 400, "outlier-400")
	if result.Decision != impl.DecisionQuarantined || result.Path != impl.PathMAD {
		t.Fatalf("outlier result = %+v, want quarantined via mad", result)
	}
	if result.QuarantineID == "" || result.CurrentValue != 11 {
		t.Fatalf("outlier result = %+v, want sheet id and unchanged current 11", result)
	}
	if result.BaselineCount != 5 {
		t.Fatalf("baseline count in result = %d, want 5", result.BaselineCount)
	}
	baseline, err := service.Baseline("payment.timeout")
	if err != nil {
		t.Fatalf("Baseline failed: %v", err)
	}
	if baseline.Count != 5 {
		t.Fatalf("baseline count = %d, want 5", baseline.Count)
	}
	state, ok := service.KeyState("payment.timeout")
	if !ok || state.CurrentValue != 11 || state.PendingCount != 1 {
		t.Fatalf("key state = %+v, want current 11 and one pending sheet", state)
	}
	sheets := service.ListQuarantines("payment.timeout")
	if len(sheets) != 1 || sheets[0].State != impl.QuarantinePending || sheets[0].Value != 400 {
		t.Fatalf("quarantine sheets = %+v, want one pending 400", sheets)
	}
	if !sheets[0].ExpiresAt.Equal(quarantineBaseTime.Add(24 * time.Hour)) {
		t.Fatalf("sheet expiry = %v, want base+24h", sheets[0].ExpiresAt)
	}
}

func TestRelativeInlierPassesAndAppends(t *testing.T) {
	service := newQuarantineService(20)
	service.SetNow(quarantineBaseTime)
	registerQuarantineKey(t, service, "payment.timeout")
	seedBaseline(t, service, "payment.timeout", []float64{9, 10, 11, 9, 11})

	result := submitConfigValue(t, service, "payment.timeout", 10.5, "inlier-105")
	if result.Decision != impl.DecisionPassed || result.Path != impl.PathMAD {
		t.Fatalf("inlier result = %+v, want passed via mad", result)
	}
	if result.CurrentValue != 10.5 || result.BaselineCount != 6 {
		t.Fatalf("inlier result = %+v, want current 10.5 and baseline 6", result)
	}
	baseline, err := service.Baseline("payment.timeout")
	if err != nil {
		t.Fatalf("Baseline failed: %v", err)
	}
	if baseline.Count != 6 || baseline.Values[5] != 10.5 {
		t.Fatalf("baseline = %+v, want 10.5 appended", baseline)
	}
	if got := len(service.ListQuarantines("payment.timeout")); got != 0 {
		t.Fatalf("quarantine count = %d, want 0", got)
	}
}

func TestBoundsUseClosedInterval(t *testing.T) {
	service := newQuarantineService(20)
	service.SetNow(quarantineBaseTime)
	registerQuarantineKey(t, service, "payment.timeout")
	if _, err := service.DeclareBounds("payment.timeout", impl.ValueBounds{HasLower: true, Lower: 0, HasUpper: true, Upper: 100}); err != nil {
		t.Fatalf("DeclareBounds failed: %v", err)
	}

	atLimit := submitConfigValue(t, service, "payment.timeout", 100, "limit-100")
	if atLimit.Decision != impl.DecisionPassed || atLimit.Path != impl.PathBounds {
		t.Fatalf("upper bound result = %+v, want passed via bounds", atLimit)
	}
	over := submitConfigValue(t, service, "payment.timeout", 100.5, "limit-1005")
	if over.Decision != impl.DecisionQuarantined || over.Path != impl.PathBounds {
		t.Fatalf("over bound result = %+v, want quarantined via bounds", over)
	}
	if over.CurrentValue != 100 {
		t.Fatalf("current value after over bound = %v, want 100", over.CurrentValue)
	}
	state, ok := service.KeyState("payment.timeout")
	if !ok || state.PendingCount != 1 || state.CurrentValue != 100 {
		t.Fatalf("key state = %+v, want one pending and current 100", state)
	}
}

func TestBoundsIgnoreRelativeDecision(t *testing.T) {
	service := newQuarantineService(20)
	service.SetNow(quarantineBaseTime)
	registerQuarantineKey(t, service, "payment.timeout")
	seedBaseline(t, service, "payment.timeout", []float64{9, 10, 11, 9, 11})
	if _, err := service.DeclareBounds("payment.timeout", impl.ValueBounds{HasLower: true, Lower: 0, HasUpper: true, Upper: 1000}); err != nil {
		t.Fatalf("DeclareBounds failed: %v", err)
	}

	result := submitConfigValue(t, service, "payment.timeout", 400, "bounds-400")
	if result.Decision != impl.DecisionPassed || result.Path != impl.PathBounds {
		t.Fatalf("in-bound outlier result = %+v, want passed via bounds", result)
	}
	if result.CurrentValue != 400 || result.BaselineCount != 6 {
		t.Fatalf("in-bound result = %+v, want current 400 and baseline 6", result)
	}
	if got := len(service.ListQuarantines("payment.timeout")); got != 0 {
		t.Fatalf("quarantine count = %d, want 0", got)
	}
}

func TestBoundsApplyBeforeBaselineWarmsUp(t *testing.T) {
	service := newQuarantineService(20)
	service.SetNow(quarantineBaseTime)
	registerQuarantineKey(t, service, "payment.timeout")
	if _, err := service.DeclareBounds("payment.timeout", impl.ValueBounds{HasUpper: true, Upper: 100}); err != nil {
		t.Fatalf("DeclareBounds failed: %v", err)
	}
	for i, value := range []float64{9, 10, 11} {
		result := submitConfigValue(t, service, "payment.timeout", value, fmt.Sprintf("cold-%d", i))
		if result.Decision != impl.DecisionPassed || result.Path != impl.PathBounds {
			t.Fatalf("cold seed result %v = %+v, want passed via bounds", value, result)
		}
	}

	result := submitConfigValue(t, service, "payment.timeout", 400, "cold-400")
	if result.Decision != impl.DecisionQuarantined || result.Path != impl.PathBounds {
		t.Fatalf("cold bounds result = %+v, want quarantined via bounds", result)
	}
	baseline, err := service.Baseline("payment.timeout")
	if err != nil {
		t.Fatalf("Baseline failed: %v", err)
	}
	if baseline.Count != 3 {
		t.Fatalf("baseline count = %d, want 3", baseline.Count)
	}
	state, ok := service.KeyState("payment.timeout")
	if !ok || !state.HasCurrent || state.CurrentValue != 11 || state.PendingCount != 1 {
		t.Fatalf("key state = %+v, want current 11 and one pending sheet", state)
	}
}

func TestPendingQuarantineReusedForSameDigest(t *testing.T) {
	service := newQuarantineService(20)
	service.SetNow(quarantineBaseTime)
	registerQuarantineKey(t, service, "payment.timeout")
	seedBaseline(t, service, "payment.timeout", []float64{9, 10, 11, 9, 11})

	first := submitConfigValue(t, service, "payment.timeout", 400, "same-400")
	second := submitConfigValue(t, service, "payment.timeout", 400, "same-400")
	if first.QuarantineID == "" || second.QuarantineID != first.QuarantineID {
		t.Fatalf("quarantine ids = %q and %q, want reused", first.QuarantineID, second.QuarantineID)
	}
	if second.Decision != impl.DecisionQuarantined || second.Reason == "" {
		t.Fatalf("reused result = %+v, want quarantined with reuse reason", second)
	}
	if got := len(service.ListQuarantines("payment.timeout")); got != 1 {
		t.Fatalf("quarantine count = %d, want 1", got)
	}
	state, ok := service.KeyState("payment.timeout")
	if !ok || state.PendingCount != 1 {
		t.Fatalf("key state = %+v, want one pending sheet", state)
	}
}

func TestPendingQuarantineLimitEnforced(t *testing.T) {
	service := newQuarantineService(1)
	service.SetNow(quarantineBaseTime)
	registerQuarantineKey(t, service, "payment.timeout")
	seedBaseline(t, service, "payment.timeout", []float64{9, 10, 11, 9, 11})
	submitConfigValue(t, service, "payment.timeout", 400, "first-400")

	if _, err := service.SubmitCandidate("payment.timeout", 500, "second-500"); !errors.Is(err, impl.ErrQuarantineLimit) {
		t.Fatalf("pending limit error = %v, want ErrQuarantineLimit", err)
	}
	if got := len(service.ListQuarantines("payment.timeout")); got != 1 {
		t.Fatalf("quarantine count = %d, want 1", got)
	}
}

func TestReleasePublishSuccessUpdatesBaseline(t *testing.T) {
	service := newQuarantineService(20)
	service.SetNow(quarantineBaseTime)
	registerQuarantineKey(t, service, "payment.timeout")
	seedBaseline(t, service, "payment.timeout", []float64{9, 10, 11, 9, 11})
	result := submitConfigValue(t, service, "payment.timeout", 400, "release-400")

	released, err := service.ReleaseQuarantine(result.QuarantineID, true)
	if err != nil {
		t.Fatalf("ReleaseQuarantine failed: %v", err)
	}
	if released.State != impl.QuarantineReleased || !released.Published {
		t.Fatalf("released sheet = %+v, want released and published", released)
	}
	if !released.ReleasedAt.Equal(quarantineBaseTime) {
		t.Fatalf("released at = %v, want %v", released.ReleasedAt, quarantineBaseTime)
	}
	baseline, err := service.Baseline("payment.timeout")
	if err != nil {
		t.Fatalf("Baseline failed: %v", err)
	}
	if baseline.Count != 6 || baseline.Values[5] != 400 {
		t.Fatalf("baseline after release = %+v, want 400 appended", baseline)
	}
	state, ok := service.KeyState("payment.timeout")
	if !ok || state.CurrentValue != 400 || state.PendingCount != 0 {
		t.Fatalf("key state after release = %+v, want current 400 and no pending", state)
	}
}

func TestReleasePublishFailureKeepsBaseline(t *testing.T) {
	service := newQuarantineService(20)
	service.SetNow(quarantineBaseTime)
	registerQuarantineKey(t, service, "payment.timeout")
	seedBaseline(t, service, "payment.timeout", []float64{9, 10, 11, 9, 11})
	result := submitConfigValue(t, service, "payment.timeout", 400, "failed-publish-400")

	released, err := service.ReleaseQuarantine(result.QuarantineID, false)
	if err != nil {
		t.Fatalf("ReleaseQuarantine(false) failed: %v", err)
	}
	if released.State != impl.QuarantineApproved || released.Published {
		t.Fatalf("failed publish sheet = %+v, want approved but unpublished", released)
	}
	baseline, err := service.Baseline("payment.timeout")
	if err != nil {
		t.Fatalf("Baseline failed: %v", err)
	}
	if baseline.Count != 5 {
		t.Fatalf("baseline count after failed publish = %d, want 5", baseline.Count)
	}
	state, ok := service.KeyState("payment.timeout")
	if !ok || state.CurrentValue != 11 || state.PendingCount != 1 {
		t.Fatalf("key state after failed publish = %+v, want current 11 and one sheet", state)
	}
}

func TestRejectAndExpireLeaveBaselineUntouched(t *testing.T) {
	service := newQuarantineService(20)
	service.SetNow(quarantineBaseTime)
	registerQuarantineKey(t, service, "payment.timeout")
	seedBaseline(t, service, "payment.timeout", []float64{9, 10, 11, 9, 11})
	first := submitConfigValue(t, service, "payment.timeout", 400, "reject-400")

	rejected, err := service.RejectQuarantine(first.QuarantineID, "typo")
	if err != nil {
		t.Fatalf("RejectQuarantine failed: %v", err)
	}
	if rejected.State != impl.QuarantineRejected {
		t.Fatalf("rejected sheet = %+v, want rejected", rejected)
	}
	second := submitConfigValue(t, service, "payment.timeout", 500, "expire-500")
	service.SetNow(quarantineBaseTime.Add(24 * time.Hour))
	expired, err := service.ExpireQuarantines(quarantineBaseTime.Add(24 * time.Hour))
	if err != nil {
		t.Fatalf("ExpireQuarantines failed: %v", err)
	}
	if expired != 1 {
		t.Fatalf("expired count = %d, want 1", expired)
	}
	sheets := service.ListQuarantines("payment.timeout")
	if len(sheets) != 2 {
		t.Fatalf("quarantine count = %d, want 2", len(sheets))
	}
	if sheets[0].State != impl.QuarantineRejected || sheets[1].State != impl.QuarantineExpired {
		t.Fatalf("quarantine states = %q and %q, want rejected and expired", sheets[0].State, sheets[1].State)
	}
	if _, err := service.ReleaseQuarantine(second.QuarantineID, true); !errors.Is(err, impl.ErrQuarantineState) {
		t.Fatalf("release expired sheet error = %v, want ErrQuarantineState", err)
	}
	baseline, err := service.Baseline("payment.timeout")
	if err != nil {
		t.Fatalf("Baseline failed: %v", err)
	}
	if baseline.Count != 5 {
		t.Fatalf("baseline count = %d, want 5", baseline.Count)
	}
	state, ok := service.KeyState("payment.timeout")
	if !ok || state.CurrentValue != 11 {
		t.Fatalf("key state = %+v, want current 11", state)
	}
}

func TestSnapshotRestorePreservesBaselineBoundsAndSheets(t *testing.T) {
	service := newQuarantineService(20)
	service.SetNow(quarantineBaseTime)
	registerQuarantineKey(t, service, "payment.timeout")
	if _, err := service.DeclareBounds("payment.timeout", impl.ValueBounds{HasLower: true, Lower: 0, HasUpper: true, Upper: 1000}); err != nil {
		t.Fatalf("DeclareBounds failed: %v", err)
	}
	seedBaseline(t, service, "payment.timeout", []float64{9, 10, 11, 9, 11})
	result := submitConfigValue(t, service, "payment.timeout", 400, "snapshot-400")

	data, err := service.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newQuarantineService(20)
	restored.SetNow(quarantineBaseTime.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := restored.KeyState("payment.timeout")
	if !ok || !state.Bounds.HasLower || state.Bounds.Lower != 0 || !state.Bounds.HasUpper || state.Bounds.Upper != 1000 {
		t.Fatalf("restored key state = %+v, want bounds 0..1000", state)
	}
	if state.CurrentValue != 11 || state.BaselineCount != 5 || state.PendingCount != 1 {
		t.Fatalf("restored counters = %+v, want current 11 baseline 5 pending 1", state)
	}
	baseline, err := restored.Baseline("payment.timeout")
	if err != nil {
		t.Fatalf("restored Baseline failed: %v", err)
	}
	if baseline.Count != 5 || len(baseline.Values) != 5 {
		t.Fatalf("restored baseline = %+v, want five values", baseline)
	}
	sheets := restored.ListQuarantines("payment.timeout")
	if len(sheets) != 1 || sheets[0].ID != result.QuarantineID || sheets[0].State != impl.QuarantinePending {
		t.Fatalf("restored sheets = %+v, want pending original sheet", sheets)
	}

	if err := restored.Restore([]byte("{\"keys\":[")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	state, ok = restored.KeyState("payment.timeout")
	if !ok || state.BaselineCount != 5 {
		t.Fatalf("state after malformed restore = %+v, want unchanged", state)
	}
}
