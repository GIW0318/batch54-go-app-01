package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-notify-10"
)

var notifyBaseTime = time.Date(2026, 8, 4, 9, 30, 0, 0, time.UTC)

func newNotifyRunner(quota, batchSize, maxCampaigns int) *impl.NotifyCampaignAudience {
	return impl.NewNotifyCampaignAudience(impl.NotifyConfig{
		DailyQuota:   quota,
		MaxBatchSize: batchSize,
		MaxCampaigns: maxCampaigns,
	})
}

func newDefaultNotifyRunner() *impl.NotifyCampaignAudience {
	return newNotifyRunner(10, 2, 10)
}

func mustCreateCampaign(t *testing.T, runner *impl.NotifyCampaignAudience, id string, audience ...string) impl.Campaign {
	t.Helper()
	campaign, err := runner.CreateCampaign(id, audience)
	if err != nil {
		t.Fatalf("CreateCampaign(%q) failed: %v", id, err)
	}
	return campaign
}

func mustStartCampaign(t *testing.T, runner *impl.NotifyCampaignAudience, id string) impl.Campaign {
	t.Helper()
	campaign, err := runner.Start(id)
	if err != nil {
		t.Fatalf("Start(%q) failed: %v", id, err)
	}
	return campaign
}

func mustSendBatch(t *testing.T, runner *impl.NotifyCampaignAudience, campaignID, batchID string) impl.BatchDispatch {
	t.Helper()
	dispatch, err := runner.SendBatch(campaignID, batchID)
	if err != nil {
		t.Fatalf("SendBatch(%q, %q) failed: %v", campaignID, batchID, err)
	}
	return dispatch
}

func mustCompleteBatch(t *testing.T, runner *impl.NotifyCampaignAudience, campaignID, batchID string, delivered int) impl.Campaign {
	t.Helper()
	campaign, err := runner.CompleteBatch(campaignID, batchID, delivered)
	if err != nil {
		t.Fatalf("CompleteBatch(%q, %q) failed: %v", campaignID, batchID, err)
	}
	return campaign
}

func equalMembers(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestCreateCampaignNormalizesAudience(t *testing.T) {
	runner := newNotifyRunner(10, 2, 3)
	runner.SetNow(notifyBaseTime)

	campaign := mustCreateCampaign(t, runner, "c-1", "u2", "u1", "u2")
	if campaign.State != impl.CampaignStateDraft {
		t.Fatalf("new campaign state = %q, want %q", campaign.State, impl.CampaignStateDraft)
	}
	if !equalMembers(campaign.Audience, []string{"u1", "u2"}) {
		t.Fatalf("audience = %v, want [u1 u2]", campaign.Audience)
	}
	if campaign.Frozen {
		t.Fatal("new campaign audience frozen = true, want false")
	}
	if _, err := runner.CreateCampaign("", []string{"u1"}); !errors.Is(err, impl.ErrInvalidCampaignID) {
		t.Fatalf("blank campaign error = %v, want ErrInvalidCampaignID", err)
	}
	if _, err := runner.CreateCampaign("c-1", []string{"u1"}); !errors.Is(err, impl.ErrCampaignExists) {
		t.Fatalf("duplicate campaign error = %v, want ErrCampaignExists", err)
	}
	if _, err := runner.CreateCampaign("c-bad", []string{"u1", ""}); !errors.Is(err, impl.ErrInvalidAudience) {
		t.Fatalf("blank audience error = %v, want ErrInvalidAudience", err)
	}
	mustCreateCampaign(t, runner, "c-2", "u3")
	mustCreateCampaign(t, runner, "c-3", "u4")
	if _, err := runner.CreateCampaign("c-4", []string{"u5"}); !errors.Is(err, impl.ErrCampaignLimit) {
		t.Fatalf("fourth campaign error = %v, want ErrCampaignLimit", err)
	}
}

func TestDedupeAcrossCampaigns(t *testing.T) {
	runner := newDefaultNotifyRunner()
	runner.SetNow(notifyBaseTime)
	mustCreateCampaign(t, runner, "c-a", "u1", "u2")
	mustCreateCampaign(t, runner, "c-b", "u2", "u3")

	report, err := runner.DedupeAcrossCampaigns("c-b")
	if err != nil {
		t.Fatalf("DedupeAcrossCampaigns failed: %v", err)
	}
	if report.CampaignID != "c-b" || !equalMembers(report.Excluded, []string{"u2"}) {
		t.Fatalf("dedupe report = %+v, want c-b excluding u2", report)
	}
	if !equalMembers(report.Remaining, []string{"u3"}) {
		t.Fatalf("dedupe remaining = %v, want [u3]", report.Remaining)
	}
	state, _ := runner.CampaignState("c-b")
	if !equalMembers(state.Excluded, []string{"u2"}) {
		t.Fatalf("stored excluded = %v, want [u2]", state.Excluded)
	}
}

func TestFreezeAudienceIsStable(t *testing.T) {
	runner := newDefaultNotifyRunner()
	runner.SetNow(notifyBaseTime)
	mustCreateCampaign(t, runner, "c-1", "u2", "u1")

	frozen, err := runner.FreezeAudience("c-1")
	if err != nil {
		t.Fatalf("FreezeAudience failed: %v", err)
	}
	if frozen.State != impl.CampaignStateAudienceFrozen || !frozen.Frozen {
		t.Fatalf("frozen campaign = %+v, want audience_frozen", frozen)
	}
	if !equalMembers(frozen.Audience, []string{"u1", "u2"}) {
		t.Fatalf("frozen audience = %v, want [u1 u2]", frozen.Audience)
	}
	if err := runner.AddAudienceMember("c-1", "u3"); !errors.Is(err, impl.ErrAudienceFrozen) {
		t.Fatalf("add after freeze error = %v, want ErrAudienceFrozen", err)
	}
	if _, err := runner.FreezeAudience("c-1"); !errors.Is(err, impl.ErrCampaignState) {
		t.Fatalf("repeat freeze error = %v, want ErrCampaignState", err)
	}
}

func TestStartFreezesAudienceAtomically(t *testing.T) {
	runner := newDefaultNotifyRunner()
	runner.SetNow(notifyBaseTime)
	mustCreateCampaign(t, runner, "c-1", "u2", "u1")

	started := mustStartCampaign(t, runner, "c-1")
	if started.State != impl.CampaignStateSending {
		t.Fatalf("started state = %q, want %q", started.State, impl.CampaignStateSending)
	}
	if !started.Frozen || !equalMembers(started.Audience, []string{"u1", "u2"}) {
		t.Fatalf("started campaign = %+v, want frozen audience [u1 u2]", started)
	}
	if _, err := runner.Start("c-1"); !errors.Is(err, impl.ErrCampaignState) {
		t.Fatalf("repeat start error = %v, want ErrCampaignState", err)
	}

	mustCreateCampaign(t, runner, "c-2", "u3")
	if _, err := runner.FreezeAudience("c-2"); err != nil {
		t.Fatalf("FreezeAudience failed: %v", err)
	}
	if _, err := runner.Start("c-2"); err != nil {
		t.Fatalf("Start after freeze failed: %v", err)
	}
}

func TestSendBatchOrderAndSize(t *testing.T) {
	runner := newNotifyRunner(10, 2, 10)
	runner.SetNow(notifyBaseTime)
	mustCreateCampaign(t, runner, "c-1", "u1", "u2", "u3", "u4", "u5")
	mustStartCampaign(t, runner, "c-1")

	first := mustSendBatch(t, runner, "c-1", "b-1")
	if !equalMembers(first.Recipients, []string{"u1", "u2"}) {
		t.Fatalf("first batch = %v, want [u1 u2]", first.Recipients)
	}
	if !first.SentAt.Equal(notifyBaseTime) {
		t.Fatalf("batch time = %v, want %v", first.SentAt, notifyBaseTime)
	}
	if _, err := runner.SendBatch("c-1", "b-2"); !errors.Is(err, impl.ErrBatchInFlight) {
		t.Fatalf("second in-flight batch error = %v, want ErrBatchInFlight", err)
	}
	usage, _ := runner.DailyUsage("2026-08-04")
	if usage.Used != 2 {
		t.Fatalf("usage after first batch = %+v, want used 2", usage)
	}

	mustCompleteBatch(t, runner, "c-1", "b-1", 2)
	second := mustSendBatch(t, runner, "c-1", "b-2")
	if !equalMembers(second.Recipients, []string{"u3", "u4"}) {
		t.Fatalf("second batch = %v, want [u3 u4]", second.Recipients)
	}
	mustCompleteBatch(t, runner, "c-1", "b-2", 2)
	third := mustSendBatch(t, runner, "c-1", "b-3")
	if !equalMembers(third.Recipients, []string{"u5"}) {
		t.Fatalf("third batch = %v, want [u5]", third.Recipients)
	}
	final := mustCompleteBatch(t, runner, "c-1", "b-3", 1)
	if final.State != impl.CampaignStateCompleted {
		t.Fatalf("final state = %q, want %q", final.State, impl.CampaignStateCompleted)
	}
	if !equalMembers(final.Sent, []string{"u1", "u2", "u3", "u4", "u5"}) {
		t.Fatalf("sent set = %v, want all five", final.Sent)
	}
}

func TestSendBatchDedupesAlreadySentToday(t *testing.T) {
	runner := newDefaultNotifyRunner()
	runner.SetNow(notifyBaseTime)
	mustCreateCampaign(t, runner, "c-a", "u1", "u2")
	mustStartCampaign(t, runner, "c-a")
	mustSendBatch(t, runner, "c-a", "a-1")
	mustCompleteBatch(t, runner, "c-a", "a-1", 2)

	mustCreateCampaign(t, runner, "c-b", "u1", "u3")
	mustStartCampaign(t, runner, "c-b")
	dispatch := mustSendBatch(t, runner, "c-b", "b-1")
	if !equalMembers(dispatch.Recipients, []string{"u3"}) {
		t.Fatalf("second campaign batch = %v, want [u3]", dispatch.Recipients)
	}
	usage, _ := runner.DailyUsage("2026-08-04")
	if usage.Used != 3 {
		t.Fatalf("shared usage = %d, want 3", usage.Used)
	}
}

func TestQuotaExhaustedKeepsCampaignWaiting(t *testing.T) {
	runner := newNotifyRunner(1, 2, 10)
	runner.SetNow(notifyBaseTime)
	mustCreateCampaign(t, runner, "c-1", "u1", "u2", "u3")
	mustStartCampaign(t, runner, "c-1")

	if _, err := runner.SendBatch("c-1", "b-1"); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("over quota error = %v, want ErrQuotaExhausted", err)
	}
	state, _ := runner.CampaignState("c-1")
	if state.State != impl.CampaignStateSending || !state.Waiting {
		t.Fatalf("campaign after quota error = %+v, want sending and waiting", state)
	}
	if len(state.Sent) != 0 || state.InFlight != "" {
		t.Fatalf("campaign after quota error = %+v, want no sent or in-flight batch", state)
	}
	if usage, ok := runner.DailyUsage("2026-08-04"); ok && usage.Used != 0 {
		t.Fatalf("usage after rejected batch = %d, want 0", usage.Used)
	}
}

func TestPauseWaitsForInFlightBatch(t *testing.T) {
	runner := newNotifyRunner(10, 2, 10)
	runner.SetNow(notifyBaseTime)
	mustCreateCampaign(t, runner, "c-1", "u1", "u2", "u3")
	mustStartCampaign(t, runner, "c-1")
	mustSendBatch(t, runner, "c-1", "b-1")

	pausing, err := runner.Pause("c-1")
	if err != nil {
		t.Fatalf("Pause failed: %v", err)
	}
	if pausing.State != impl.CampaignStateSending || !pausing.Pausing {
		t.Fatalf("pausing campaign = %+v, want sending with pausing flag", pausing)
	}
	if _, err := runner.SendBatch("c-1", "b-2"); !errors.Is(err, impl.ErrCampaignPausing) {
		t.Fatalf("send while pausing error = %v, want ErrCampaignPausing", err)
	}
	completed := mustCompleteBatch(t, runner, "c-1", "b-1", 2)
	if completed.State != impl.CampaignStatePaused || completed.Pausing {
		t.Fatalf("campaign after receipt = %+v, want paused", completed)
	}
	if !equalMembers(completed.Sent, []string{"u1", "u2"}) {
		t.Fatalf("sent after receipt = %v, want [u1 u2]", completed.Sent)
	}
}

func TestPauseWithoutInFlightIsImmediate(t *testing.T) {
	runner := newDefaultNotifyRunner()
	runner.SetNow(notifyBaseTime)
	mustCreateCampaign(t, runner, "c-1", "u1", "u2")
	mustStartCampaign(t, runner, "c-1")

	paused, err := runner.Pause("c-1")
	if err != nil {
		t.Fatalf("Pause failed: %v", err)
	}
	if paused.State != impl.CampaignStatePaused || paused.Pausing {
		t.Fatalf("paused campaign = %+v, want paused", paused)
	}
	if _, err := runner.SendBatch("c-1", "b-1"); !errors.Is(err, impl.ErrCampaignState) {
		t.Fatalf("send while paused error = %v, want ErrCampaignState", err)
	}
	resumed, err := runner.Resume("c-1")
	if err != nil {
		t.Fatalf("Resume failed: %v", err)
	}
	if resumed.State != impl.CampaignStateSending {
		t.Fatalf("resumed state = %q, want sending", resumed.State)
	}
}

func TestResumeContinuesFromSentSet(t *testing.T) {
	runner := newNotifyRunner(10, 2, 10)
	runner.SetNow(notifyBaseTime)
	mustCreateCampaign(t, runner, "c-1", "u1", "u2", "u3", "u4")
	mustStartCampaign(t, runner, "c-1")
	mustSendBatch(t, runner, "c-1", "b-1")
	mustCompleteBatch(t, runner, "c-1", "b-1", 2)

	if _, err := runner.Pause("c-1"); err != nil {
		t.Fatalf("Pause failed: %v", err)
	}
	if _, err := runner.Resume("c-1"); err != nil {
		t.Fatalf("Resume failed: %v", err)
	}
	dispatch := mustSendBatch(t, runner, "c-1", "b-2")
	if !equalMembers(dispatch.Recipients, []string{"u3", "u4"}) {
		t.Fatalf("resumed batch = %v, want [u3 u4]", dispatch.Recipients)
	}
	final := mustCompleteBatch(t, runner, "c-1", "b-2", 2)
	if !equalMembers(final.Sent, []string{"u1", "u2", "u3", "u4"}) {
		t.Fatalf("sent after resume = %v, want all four without duplicates", final.Sent)
	}
	if final.State != impl.CampaignStateCompleted {
		t.Fatalf("final state = %q, want completed", final.State)
	}
}

func TestCancelKeepsSentAndWritesTombstone(t *testing.T) {
	runner := newNotifyRunner(10, 2, 10)
	runner.SetNow(notifyBaseTime)
	mustCreateCampaign(t, runner, "c-1", "u1", "u2", "u3", "u4")
	mustStartCampaign(t, runner, "c-1")
	mustSendBatch(t, runner, "c-1", "b-1")
	mustCompleteBatch(t, runner, "c-1", "b-1", 2)

	canceled, err := runner.Cancel("c-1")
	if err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if canceled.State != impl.CampaignStateCanceled {
		t.Fatalf("canceled campaign = %+v, want canceled", canceled)
	}
	if !equalMembers(canceled.Sent, []string{"u1", "u2"}) {
		t.Fatalf("sent after cancel = %v, want [u1 u2]", canceled.Sent)
	}
	if !equalMembers(canceled.Tombstone, []string{"u3", "u4"}) {
		t.Fatalf("tombstone = %v, want [u3 u4]", canceled.Tombstone)
	}
	if _, err := runner.SendBatch("c-1", "b-2"); !errors.Is(err, impl.ErrCampaignState) {
		t.Fatalf("send after cancel error = %v, want ErrCampaignState", err)
	}
}

func TestReopenSkipsTombstoneMembers(t *testing.T) {
	runner := newNotifyRunner(10, 1, 10)
	runner.SetNow(notifyBaseTime)
	mustCreateCampaign(t, runner, "c-1", "u1", "u2", "u3")
	mustStartCampaign(t, runner, "c-1")
	mustSendBatch(t, runner, "c-1", "b-1")
	mustCompleteBatch(t, runner, "c-1", "b-1", 1)
	if _, err := runner.Cancel("c-1"); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}

	reopened, err := runner.Reopen("c-1")
	if err != nil {
		t.Fatalf("Reopen failed: %v", err)
	}
	if reopened.State != impl.CampaignStateAudienceFrozen || !reopened.Frozen {
		t.Fatalf("reopened campaign = %+v, want audience_frozen", reopened)
	}
	mustStartCampaign(t, runner, "c-1")
	if _, err := runner.SendBatch("c-1", "b-2"); !errors.Is(err, impl.ErrNoRecipients) {
		t.Fatalf("send after reopen error = %v, want ErrNoRecipients", err)
	}
	state, _ := runner.CampaignState("c-1")
	if !equalMembers(state.Sent, []string{"u1"}) {
		t.Fatalf("sent after reopen = %v, want [u1]", state.Sent)
	}
	if !equalMembers(state.Tombstone, []string{"u2", "u3"}) {
		t.Fatalf("tombstone after reopen = %v, want [u2 u3]", state.Tombstone)
	}
}

func TestDailyUsageRollsOverAtMidnight(t *testing.T) {
	runner := newNotifyRunner(1, 1, 10)
	runner.SetNow(notifyBaseTime)
	mustCreateCampaign(t, runner, "c-1", "u1")
	mustStartCampaign(t, runner, "c-1")
	mustSendBatch(t, runner, "c-1", "b-1")
	mustCompleteBatch(t, runner, "c-1", "b-1", 1)

	dayOne, _ := runner.DailyUsage("2026-08-04")
	if dayOne.Used != 1 || dayOne.Limit != 1 {
		t.Fatalf("day one usage = %+v, want used 1 limit 1", dayOne)
	}
	runner.SetNow(notifyBaseTime.Add(24 * time.Hour))
	dayTwo, _ := runner.DailyUsage("2026-08-05")
	if dayTwo.Used != 0 {
		t.Fatalf("day two usage = %+v, want zero", dayTwo)
	}

	mustCreateCampaign(t, runner, "c-2", "u1")
	mustStartCampaign(t, runner, "c-2")
	dispatch := mustSendBatch(t, runner, "c-2", "b-2")
	if !equalMembers(dispatch.Recipients, []string{"u1"}) {
		t.Fatalf("next-day batch = %v, want [u1]", dispatch.Recipients)
	}
}

func TestSnapshotRestoreCampaignState(t *testing.T) {
	runner := newNotifyRunner(10, 2, 10)
	runner.SetNow(notifyBaseTime)
	mustCreateCampaign(t, runner, "c-1", "u1", "u2", "u3")
	mustStartCampaign(t, runner, "c-1")
	mustSendBatch(t, runner, "c-1", "b-1")
	mustCompleteBatch(t, runner, "c-1", "b-1", 2)
	if _, err := runner.Cancel("c-1"); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	mustCreateCampaign(t, runner, "c-2", "u4", "u5")

	data, err := runner.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newNotifyRunner(10, 2, 10)
	restored.SetNow(notifyBaseTime.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := restored.CampaignState("c-1")
	if !ok || state.State != impl.CampaignStateCanceled {
		t.Fatalf("restored c-1 = %+v, want canceled", state)
	}
	if !equalMembers(state.Sent, []string{"u1", "u2"}) || !equalMembers(state.Tombstone, []string{"u3"}) {
		t.Fatalf("restored c-1 sets = sent %v tombstone %v", state.Sent, state.Tombstone)
	}
	usage, _ := restored.DailyUsage("2026-08-04")
	if usage.Used != 2 {
		t.Fatalf("restored usage = %+v, want used 2", usage)
	}
	if _, ok := restored.CampaignState("c-2"); !ok {
		t.Fatal("restored draft campaign c-2 not found")
	}
	if err := restored.Restore([]byte(`{"campaigns":[{"info":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if state, ok := restored.CampaignState("c-1"); !ok || state.State != impl.CampaignStateCanceled {
		t.Fatalf("c-1 after malformed restore = %+v, want canceled", state)
	}
}

func TestConcurrentStartKeepsOneRun(t *testing.T) {
	runner := newDefaultNotifyRunner()
	runner.SetNow(notifyBaseTime)
	mustCreateCampaign(t, runner, "c-1", "u2", "u1")

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, errs[idx] = runner.Start("c-1")
		}(i)
	}
	wg.Wait()

	success := 0
	for _, err := range errs {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("successful starts = %d, want 1 (errors %v)", success, errs)
	}
	state, _ := runner.CampaignState("c-1")
	if state.State != impl.CampaignStateSending || !equalMembers(state.Audience, []string{"u1", "u2"}) {
		t.Fatalf("campaign after concurrent start = %+v, want sending with [u1 u2]", state)
	}
}
