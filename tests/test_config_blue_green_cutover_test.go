package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-config-03"
)

var cutoverBaseTime = time.Date(2026, 8, 17, 23, 40, 0, 0, time.UTC)

const cutoverDigest = "sha256:6f1c2a"

func newCutover() *impl.ConfigBlueGreenCutover {
	return impl.NewConfigBlueGreenCutover(impl.CutoverConfig{})
}

func createCutoverCase(t *testing.T, c *impl.ConfigBlueGreenCutover, caseID, resourceID, baseVersion string) impl.CutoverCase {
	t.Helper()
	record, err := c.CreateCase(caseID, resourceID, baseVersion)
	if err != nil {
		t.Fatalf("CreateCase(%q,%q,%q) failed: %v", caseID, resourceID, baseVersion, err)
	}
	return record
}

func bindCutoverCandidate(t *testing.T, c *impl.ConfigBlueGreenCutover, caseID, version, digest string) impl.CutoverCase {
	t.Helper()
	record, err := c.BindCandidate(caseID, version, digest)
	if err != nil {
		t.Fatalf("BindCandidate(%q,%q) failed: %v", caseID, version, err)
	}
	return record
}

func reportCutoverCheck(t *testing.T, c *impl.ConfigBlueGreenCutover, caseID, name string, required, passed bool, digest string) impl.CheckResult {
	t.Helper()
	result, err := c.ReportCheck(caseID, name, required, passed, digest)
	if err != nil {
		t.Fatalf("ReportCheck(%q,%q) failed: %v", caseID, name, err)
	}
	return result
}

func prepareReadyCutover(t *testing.T, c *impl.ConfigBlueGreenCutover, caseID, resourceID, baseVersion, candidate, digest string) {
	t.Helper()
	createCutoverCase(t, c, caseID, resourceID, baseVersion)
	bindCutoverCandidate(t, c, caseID, candidate, digest)
	for _, name := range []string{"smoke", "config", "traffic"} {
		reportCutoverCheck(t, c, caseID, name, true, true, digest)
	}
	gate, err := c.Gate(caseID)
	if err != nil {
		t.Fatalf("Gate(%q) failed: %v", caseID, err)
	}
	if !gate.Ready {
		t.Fatalf("gate for prepared case = %+v, want ready", gate)
	}
}

func requireCutoverRoute(t *testing.T, c *impl.ConfigBlueGreenCutover, resourceID, want string) {
	t.Helper()
	route, err := c.Route(resourceID)
	if err != nil {
		t.Fatalf("Route(%q) failed: %v", resourceID, err)
	}
	if route != want {
		t.Fatalf("Route(%q) = %q, want %q", resourceID, route, want)
	}
}

func requireCutoverStack(t *testing.T, c *impl.ConfigBlueGreenCutover, resourceID string, want []string) {
	t.Helper()
	stack, err := c.Stack(resourceID)
	if err != nil {
		t.Fatalf("Stack(%q) failed: %v", resourceID, err)
	}
	if len(stack) != len(want) {
		t.Fatalf("Stack(%q) = %v, want %v", resourceID, stack, want)
	}
	for i := range want {
		if stack[i] != want[i] {
			t.Fatalf("Stack(%q) = %v, want %v", resourceID, stack, want)
		}
	}
}

func TestCreateCaseStartsIdle(t *testing.T) {
	c := newCutover()
	c.SetNow(cutoverBaseTime)

	record, err := c.CreateCase("case-1", "res-1", "v1")
	if err != nil {
		t.Fatalf("CreateCase(case-1) failed: %v", err)
	}
	if record.State != impl.CaseStateIdle {
		t.Fatalf("new case state = %q, want idle", record.State)
	}
	if record.BaseVersion != "v1" || record.ResourceID != "res-1" {
		t.Fatalf("new case = %+v, want base v1 on res-1", record)
	}
	requireCutoverRoute(t, c, "res-1", "v1")
	requireCutoverStack(t, c, "res-1", []string{"v1"})
	if _, err := c.CreateCase("case-1", "res-2", "v1"); !errors.Is(err, impl.ErrCaseExists) {
		t.Fatalf("duplicate case error = %v, want ErrCaseExists", err)
	}
	if _, err := c.CreateCase("   ", "res-2", "v1"); !errors.Is(err, impl.ErrInvalidCaseID) {
		t.Fatalf("blank case error = %v, want ErrInvalidCaseID", err)
	}
	if _, err := c.CreateCase("case-2", "  ", "v1"); !errors.Is(err, impl.ErrInvalidResourceID) {
		t.Fatalf("blank resource error = %v, want ErrInvalidResourceID", err)
	}
	if _, err := c.CreateCase("case-2", "res-2", " "); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("blank base version error = %v, want ErrInvalidVersion", err)
	}
}

func TestBindCandidateWarmsUp(t *testing.T) {
	c := newCutover()
	c.SetNow(cutoverBaseTime)
	createCutoverCase(t, c, "case-1", "res-1", "v1")

	record := bindCutoverCandidate(t, c, "case-1", "v2", cutoverDigest)
	if record.State != impl.CaseStateWarming || record.CandidateVersion != "v2" || record.CandidateDigest != cutoverDigest {
		t.Fatalf("bound case = %+v, want warming candidate v2", record)
	}
	gate, err := c.Gate("case-1")
	if err != nil {
		t.Fatalf("Gate(case-1) failed: %v", err)
	}
	if gate.Ready {
		t.Fatalf("gate without checks = %+v, want not ready", gate)
	}
	if gate.Missing == 0 {
		t.Fatalf("gate missing count = 0, want a missing required check")
	}
	requireCutoverRoute(t, c, "res-1", "v1")
}

func TestGateRequiresAllRequiredChecks(t *testing.T) {
	c := newCutover()
	c.SetNow(cutoverBaseTime)
	createCutoverCase(t, c, "case-1", "res-1", "v1")
	bindCutoverCandidate(t, c, "case-1", "v2", cutoverDigest)
	reportCutoverCheck(t, c, "case-1", "smoke", true, true, cutoverDigest)
	reportCutoverCheck(t, c, "case-1", "config", true, true, cutoverDigest)
	reportCutoverCheck(t, c, "case-1", "traffic", true, false, cutoverDigest)

	gate, err := c.Gate("case-1")
	if err != nil {
		t.Fatalf("Gate(case-1) failed: %v", err)
	}
	if gate.Ready {
		t.Fatalf("gate = %+v, want not ready because traffic failed", gate)
	}
	if gate.Required != 3 || gate.Passed != 2 || gate.Failed != 1 {
		t.Fatalf("gate counters = %+v, want 3 required, 2 passed, 1 failed", gate)
	}
	record, ok := c.CaseState("case-1")
	if !ok || record.State != impl.CaseStateWarming {
		t.Fatalf("case after failed gate = %+v, want warming", record)
	}
	requireCutoverRoute(t, c, "res-1", "v1")
}

func TestGateBindsChecksToDigest(t *testing.T) {
	c := newCutover()
	c.SetNow(cutoverBaseTime)
	createCutoverCase(t, c, "case-1", "res-1", "v1")
	bindCutoverCandidate(t, c, "case-1", "v2", cutoverDigest)
	reportCutoverCheck(t, c, "case-1", "smoke", true, true, "sha256:older")
	reportCutoverCheck(t, c, "case-1", "config", true, true, cutoverDigest)

	gate, err := c.Gate("case-1")
	if err != nil {
		t.Fatalf("Gate(case-1) failed: %v", err)
	}
	if gate.Ready {
		t.Fatalf("gate with stale digest = %+v, want not ready", gate)
	}
	if gate.Stale != 1 {
		t.Fatalf("stale checks = %d, want 1", gate.Stale)
	}
	reportCutoverCheck(t, c, "case-1", "smoke", true, true, cutoverDigest)
	gate, err = c.Gate("case-1")
	if err != nil {
		t.Fatalf("second Gate(case-1) failed: %v", err)
	}
	if !gate.Ready || gate.Required != 2 || gate.Passed != 2 {
		t.Fatalf("gate after digest refresh = %+v, want ready with two passed", gate)
	}
}

func TestSubmitCutoverSwitchesRoute(t *testing.T) {
	c := newCutover()
	c.SetNow(cutoverBaseTime)
	prepareReadyCutover(t, c, "case-1", "res-1", "v1", "v2", cutoverDigest)

	result, err := c.SubmitCutover("case-1", cutoverDigest)
	if err != nil {
		t.Fatalf("SubmitCutover failed: %v", err)
	}
	if !result.Applied || result.Version != "v2" {
		t.Fatalf("cutover result = %+v, want applied v2", result)
	}
	requireCutoverRoute(t, c, "res-1", "v2")
	record, ok := c.CaseState("case-1")
	if !ok || record.State != impl.CaseStateObserving {
		t.Fatalf("case after cutover = %+v, want observing", record)
	}
	if want := cutoverBaseTime.Add(5 * time.Minute); !record.ObservationDeadline.Equal(want) {
		t.Fatalf("observation deadline = %v, want %v", record.ObservationDeadline, want)
	}
	if !result.ObservationDeadline.Equal(record.ObservationDeadline) {
		t.Fatalf("result deadline = %v, want %v", result.ObservationDeadline, record.ObservationDeadline)
	}
}

func TestSubmitRejectsWrongDigest(t *testing.T) {
	c := newCutover()
	c.SetNow(cutoverBaseTime)
	prepareReadyCutover(t, c, "case-1", "res-1", "v1", "v2", cutoverDigest)

	if _, err := c.SubmitCutover("case-1", "sha256:other"); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("wrong digest error = %v, want ErrDigestMismatch", err)
	}
	requireCutoverRoute(t, c, "res-1", "v1")
	record, ok := c.CaseState("case-1")
	if !ok || record.State != impl.CaseStateReady {
		t.Fatalf("case after digest rejection = %+v, want ready", record)
	}
	gate, err := c.Gate("case-1")
	if err != nil {
		t.Fatalf("Gate after rejection failed: %v", err)
	}
	if !gate.Ready {
		t.Fatalf("gate after digest rejection = %+v, want still ready", gate)
	}
}

func TestDuplicateCutoverKeepsObservation(t *testing.T) {
	c := newCutover()
	c.SetNow(cutoverBaseTime)
	prepareReadyCutover(t, c, "case-1", "res-1", "v1", "v2", cutoverDigest)
	first, err := c.SubmitCutover("case-1", cutoverDigest)
	if err != nil {
		t.Fatalf("first SubmitCutover failed: %v", err)
	}

	c.SetNow(cutoverBaseTime.Add(time.Minute))
	second, err := c.SubmitCutover("case-1", cutoverDigest)
	if err != nil {
		t.Fatalf("duplicate SubmitCutover failed: %v", err)
	}
	if !second.AlreadySubmitted || second.Applied {
		t.Fatalf("duplicate result = %+v, want already submitted without a second switch", second)
	}
	if !second.ObservationDeadline.Equal(first.ObservationDeadline) {
		t.Fatalf("duplicate deadline = %v, want %v", second.ObservationDeadline, first.ObservationDeadline)
	}
	observation, err := c.Observation("case-1")
	if err != nil {
		t.Fatalf("Observation(case-1) failed: %v", err)
	}
	if observation.Remaining != 4*time.Minute {
		t.Fatalf("remaining observation = %v, want 4m", observation.Remaining)
	}
	requireCutoverRoute(t, c, "res-1", "v2")
}

func TestSubmitBeforeGateReady(t *testing.T) {
	c := newCutover()
	c.SetNow(cutoverBaseTime)
	createCutoverCase(t, c, "case-1", "res-1", "v1")
	bindCutoverCandidate(t, c, "case-1", "v2", cutoverDigest)

	if _, err := c.SubmitCutover("case-1", cutoverDigest); !errors.Is(err, impl.ErrGateNotReady) {
		t.Fatalf("submit before checks error = %v, want ErrGateNotReady", err)
	}
	requireCutoverRoute(t, c, "res-1", "v1")
	record, ok := c.CaseState("case-1")
	if !ok || record.State != impl.CaseStateWarming {
		t.Fatalf("case after early submit = %+v, want warming", record)
	}
}

func TestConfirmStablePushesStack(t *testing.T) {
	c := newCutover()
	c.SetNow(cutoverBaseTime)
	prepareReadyCutover(t, c, "case-1", "res-1", "v1", "v2", cutoverDigest)
	if _, err := c.SubmitCutover("case-1", cutoverDigest); err != nil {
		t.Fatalf("SubmitCutover failed: %v", err)
	}

	c.SetNow(cutoverBaseTime.Add(5 * time.Minute))
	result, err := c.ConfirmStable("case-1")
	if err != nil {
		t.Fatalf("ConfirmStable failed: %v", err)
	}
	if result.Version != "v2" || !result.Applied {
		t.Fatalf("confirm result = %+v, want v2 applied", result)
	}
	record, ok := c.CaseState("case-1")
	if !ok || record.State != impl.CaseStateStable {
		t.Fatalf("case after confirm = %+v, want stable", record)
	}
	requireCutoverStack(t, c, "res-1", []string{"v1", "v2"})
	requireCutoverRoute(t, c, "res-1", "v2")
}

func TestConfirmBeforeObservationEnds(t *testing.T) {
	c := newCutover()
	c.SetNow(cutoverBaseTime)
	prepareReadyCutover(t, c, "case-1", "res-1", "v1", "v2", cutoverDigest)
	if _, err := c.SubmitCutover("case-1", cutoverDigest); err != nil {
		t.Fatalf("SubmitCutover failed: %v", err)
	}

	c.SetNow(cutoverBaseTime.Add(4*time.Minute + 59*time.Second))
	if _, err := c.ConfirmStable("case-1"); !errors.Is(err, impl.ErrObservationPending) {
		t.Fatalf("early confirm error = %v, want ErrObservationPending", err)
	}
	record, ok := c.CaseState("case-1")
	if !ok || record.State != impl.CaseStateObserving {
		t.Fatalf("case after early confirm = %+v, want observing", record)
	}
	requireCutoverStack(t, c, "res-1", []string{"v1"})
	requireCutoverRoute(t, c, "res-1", "v2")
}

func TestRollbackPopsPreviousStable(t *testing.T) {
	c := newCutover()
	c.SetNow(cutoverBaseTime)
	prepareReadyCutover(t, c, "case-1", "res-1", "v1", "v2", cutoverDigest)
	if _, err := c.SubmitCutover("case-1", cutoverDigest); err != nil {
		t.Fatalf("SubmitCutover failed: %v", err)
	}
	c.SetNow(cutoverBaseTime.Add(5 * time.Minute))
	if _, err := c.ConfirmStable("case-1"); err != nil {
		t.Fatalf("ConfirmStable failed: %v", err)
	}

	c.SetNow(cutoverBaseTime.Add(20 * time.Minute))
	result, err := c.Rollback("res-1")
	if err != nil {
		t.Fatalf("Rollback(res-1) failed: %v", err)
	}
	if result.Version != "v2" || !result.Applied {
		t.Fatalf("rollback result = %+v, want v2 popped", result)
	}
	requireCutoverRoute(t, c, "res-1", "v1")
	requireCutoverStack(t, c, "res-1", []string{"v1"})
	record, ok := c.CaseState("case-1")
	if !ok || record.State != impl.CaseStateRolledBack {
		t.Fatalf("case after rollback = %+v, want rolled_back", record)
	}
}

func TestRollbackRejectedWithSingleStack(t *testing.T) {
	c := newCutover()
	c.SetNow(cutoverBaseTime)
	createCutoverCase(t, c, "case-1", "res-1", "v1")

	if _, err := c.Rollback("res-1"); !errors.Is(err, impl.ErrNoRollbackTarget) {
		t.Fatalf("rollback with one version error = %v, want ErrNoRollbackTarget", err)
	}
	requireCutoverRoute(t, c, "res-1", "v1")
	requireCutoverStack(t, c, "res-1", []string{"v1"})
	if _, err := c.Rollback("res-unknown"); !errors.Is(err, impl.ErrResourceNotFound) {
		t.Fatalf("rollback on unknown resource error = %v, want ErrResourceNotFound", err)
	}
}

func TestStackDepthCappedAtTwo(t *testing.T) {
	c := newCutover()
	c.SetNow(cutoverBaseTime)
	prepareReadyCutover(t, c, "case-1", "res-1", "v1", "v2", cutoverDigest)
	if _, err := c.SubmitCutover("case-1", cutoverDigest); err != nil {
		t.Fatalf("first SubmitCutover failed: %v", err)
	}
	c.SetNow(cutoverBaseTime.Add(5 * time.Minute))
	if _, err := c.ConfirmStable("case-1"); err != nil {
		t.Fatalf("first ConfirmStable failed: %v", err)
	}

	c.SetNow(cutoverBaseTime.Add(10 * time.Minute))
	prepareReadyCutover(t, c, "case-2", "res-1", "v2", "v3", "sha256:9a4b")
	if _, err := c.SubmitCutover("case-2", "sha256:9a4b"); err != nil {
		t.Fatalf("second SubmitCutover failed: %v", err)
	}
	c.SetNow(cutoverBaseTime.Add(15 * time.Minute))
	if _, err := c.ConfirmStable("case-2"); err != nil {
		t.Fatalf("second ConfirmStable failed: %v", err)
	}
	requireCutoverStack(t, c, "res-1", []string{"v2", "v3"})
	if cfg := c.Config(); cfg.MaxStackDepth != 2 {
		t.Fatalf("MaxStackDepth = %d, want 2", cfg.MaxStackDepth)
	}
}

func TestSnapshotRestoreKeepsObservation(t *testing.T) {
	c := newCutover()
	c.SetNow(cutoverBaseTime)
	prepareReadyCutover(t, c, "case-1", "res-1", "v1", "v2", cutoverDigest)
	first, err := c.SubmitCutover("case-1", cutoverDigest)
	if err != nil {
		t.Fatalf("SubmitCutover failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newCutover()
	restored.SetNow(cutoverBaseTime.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	requireCutoverRoute(t, restored, "res-1", "v2")
	observation, err := restored.Observation("case-1")
	if err != nil {
		t.Fatalf("restored Observation failed: %v", err)
	}
	if observation.Remaining != 4*time.Minute {
		t.Fatalf("restored remaining = %v, want 4m", observation.Remaining)
	}
	duplicate, err := restored.SubmitCutover("case-1", cutoverDigest)
	if err != nil {
		t.Fatalf("restored duplicate submit failed: %v", err)
	}
	if !duplicate.AlreadySubmitted || !duplicate.ObservationDeadline.Equal(first.ObservationDeadline) {
		t.Fatalf("restored duplicate = %+v, want first deadline %v", duplicate, first.ObservationDeadline)
	}
	restored.SetNow(cutoverBaseTime.Add(5 * time.Minute))
	if _, err := restored.ConfirmStable("case-1"); err != nil {
		t.Fatalf("restored ConfirmStable failed: %v", err)
	}
	requireCutoverStack(t, restored, "res-1", []string{"v1", "v2"})

	if err := restored.Restore([]byte(`{"cases":[{"id":"case-1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	requireCutoverRoute(t, restored, "res-1", "v2")
}

func TestCheckVersionInvalidatesResults(t *testing.T) {
	c := newCutover()
	c.SetNow(cutoverBaseTime)
	createCutoverCase(t, c, "case-1", "res-1", "v1")
	bindCutoverCandidate(t, c, "case-1", "v2", cutoverDigest)
	reportCutoverCheck(t, c, "case-1", "smoke", true, true, cutoverDigest)
	reportCutoverCheck(t, c, "case-1", "traffic", true, true, cutoverDigest)
	gate, err := c.Gate("case-1")
	if err != nil {
		t.Fatalf("Gate(case-1) failed: %v", err)
	}
	if !gate.Ready {
		t.Fatalf("gate before version bump = %+v, want ready", gate)
	}

	record, err := c.AdvanceCheckVersion("case-1")
	if err != nil {
		t.Fatalf("AdvanceCheckVersion failed: %v", err)
	}
	if record.CheckVersion != 2 || record.State != impl.CaseStateWarming {
		t.Fatalf("case after version bump = %+v, want check version 2 and warming", record)
	}
	gate, err = c.Gate("case-1")
	if err != nil {
		t.Fatalf("Gate after version bump failed: %v", err)
	}
	if gate.Ready {
		t.Fatalf("gate after version bump = %+v, want not ready", gate)
	}
	reportCutoverCheck(t, c, "case-1", "smoke", true, true, cutoverDigest)
	gate, err = c.Gate("case-1")
	if err != nil {
		t.Fatalf("Gate after fresh check failed: %v", err)
	}
	if !gate.Ready || gate.Required != 1 {
		t.Fatalf("gate after fresh check = %+v, want ready with one required check", gate)
	}
}
