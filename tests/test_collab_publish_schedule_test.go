package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-collab-05"
)

var publishBaseTime = time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)

// Instant of 2026-03-02 09:00 in the +08:00 effective zone.
var publishMorning = time.Date(2026, 3, 2, 1, 0, 0, 0, time.UTC)

// Instant of 2026-03-02 09:00 in the -05:00 effective zone.
var publishEvening = time.Date(2026, 3, 2, 14, 0, 0, 0, time.UTC)

func newCalendar() *impl.CollabPublishSchedule {
	return impl.NewCollabPublishSchedule(impl.ScheduleConfig{
		DefaultZone:        "+08:00",
		PublishLead:        15 * time.Minute,
		MaxRevisions:       20,
		MaxPlansPerContent: 4,
	})
}

func saveContent(t *testing.T, s *impl.CollabPublishSchedule, contentID string, revision int, body string) impl.ContentRevision {
	t.Helper()
	revisionRecord, err := s.SaveContent(contentID, revision, body)
	if err != nil {
		t.Fatalf("SaveContent(%q,%d) failed: %v", contentID, revision, err)
	}
	return revisionRecord
}

func createPlan(t *testing.T, s *impl.CollabPublishSchedule, planID, contentID, zone, local string) impl.PublishPlan {
	t.Helper()
	plan, err := s.CreatePlan(planID, contentID, zone, local)
	if err != nil {
		t.Fatalf("CreatePlan(%q,%q,%q,%q) failed: %v", planID, contentID, zone, local, err)
	}
	return plan
}

func lockVersion(t *testing.T, s *impl.CollabPublishSchedule, planID string, revision int) impl.PublishPlan {
	t.Helper()
	plan, err := s.LockVersion(planID, revision)
	if err != nil {
		t.Fatalf("LockVersion(%q,%d) failed: %v", planID, revision, err)
	}
	return plan
}

func TestSaveContentValidation(t *testing.T) {
	s := newCalendar()
	s.SetNow(publishBaseTime)

	revision := saveContent(t, s, "post-1", 1, "body-a")
	if revision.Revision != 1 || revision.Body != "body-a" {
		t.Fatalf("saved revision = %+v, want revision 1 with body-a", revision)
	}
	if !revision.SavedAt.Equal(publishBaseTime) {
		t.Fatalf("saved at = %v, want %v", revision.SavedAt, publishBaseTime)
	}
	if _, err := s.SaveContent("post-1", 1, "body-b"); !errors.Is(err, impl.ErrRevisionExists) {
		t.Fatalf("duplicate revision error = %v, want ErrRevisionExists", err)
	}
	if _, err := s.SaveContent("post-1", 0, "body-b"); !errors.Is(err, impl.ErrInvalidRevision) {
		t.Fatalf("zero revision error = %v, want ErrInvalidRevision", err)
	}
	if _, err := s.SaveContent("   ", 2, "body-b"); !errors.Is(err, impl.ErrInvalidContentID) {
		t.Fatalf("blank content error = %v, want ErrInvalidContentID", err)
	}
	found, ok := s.ContentRevisionAt("post-1", 1)
	if !ok || found.Body != "body-a" {
		t.Fatalf("ContentRevisionAt = %+v,%v, want body-a", found, ok)
	}
	if _, ok := s.ContentRevisionAt("post-1", 2); ok {
		t.Fatal("ContentRevisionAt must not find an unsaved revision")
	}
}

func TestCreatePlanValidatesInputs(t *testing.T) {
	s := newCalendar()
	s.SetNow(publishBaseTime)
	saveContent(t, s, "post-1", 1, "body-a")

	plan := createPlan(t, s, "plan-a", "post-1", "+08:00", "2026-03-02 09:00")
	if plan.State != impl.PlanStateDraft || plan.VersionLock != 0 {
		t.Fatalf("new plan = %+v, want draft without version lock", plan)
	}
	if !plan.ScheduledAt.Equal(publishMorning) {
		t.Fatalf("plan scheduled at = %v, want %v", plan.ScheduledAt, publishMorning)
	}
	if plan.Zone != "+08:00" || plan.ScheduledLocal != "2026-03-02 09:00" {
		t.Fatalf("plan = %+v, want the declared zone and local time", plan)
	}
	if _, err := s.CreatePlan("plan-a", "post-1", "+08:00", "2026-03-02 10:00"); !errors.Is(err, impl.ErrPlanExists) {
		t.Fatalf("duplicate plan error = %v, want ErrPlanExists", err)
	}
	if _, err := s.CreatePlan("plan-b", "post-missing", "+08:00", "2026-03-02 10:00"); !errors.Is(err, impl.ErrContentNotFound) {
		t.Fatalf("unknown content error = %v, want ErrContentNotFound", err)
	}
	if _, err := s.CreatePlan("plan-b", "post-1", "Mars/Olympus", "2026-03-02 10:00"); !errors.Is(err, impl.ErrInvalidZone) {
		t.Fatalf("bad zone error = %v, want ErrInvalidZone", err)
	}
	if _, err := s.CreatePlan("plan-b", "post-1", "+08:00", "2026-13-02 10:00"); !errors.Is(err, impl.ErrInvalidScheduleTime) {
		t.Fatalf("bad local time error = %v, want ErrInvalidScheduleTime", err)
	}
	if _, err := s.CreatePlan("   ", "post-1", "+08:00", "2026-03-02 10:00"); !errors.Is(err, impl.ErrInvalidPlanID) {
		t.Fatalf("blank plan id error = %v, want ErrInvalidPlanID", err)
	}
}

func TestLockVersionSchedulesPlan(t *testing.T) {
	s := newCalendar()
	s.SetNow(publishBaseTime)
	saveContent(t, s, "post-1", 1, "body-a")
	saveContent(t, s, "post-1", 2, "body-b")
	createPlan(t, s, "plan-a", "post-1", "+08:00", "2026-03-02 09:00")

	plan := lockVersion(t, s, "plan-a", 2)
	if plan.State != impl.PlanStateScheduled {
		t.Fatalf("plan state after lock = %q, want %q", plan.State, impl.PlanStateScheduled)
	}
	if plan.VersionLock != 2 {
		t.Fatalf("version lock = %d, want 2", plan.VersionLock)
	}
	if !plan.LockedAt.Equal(publishBaseTime) {
		t.Fatalf("locked at = %v, want %v", plan.LockedAt, publishBaseTime)
	}
	stored, ok := s.GetPlan("plan-a")
	if !ok || stored.VersionLock != 2 || stored.State != impl.PlanStateScheduled {
		t.Fatalf("stored plan = %+v, want scheduled with lock 2", stored)
	}
}

func TestLockVersionRules(t *testing.T) {
	s := newCalendar()
	s.SetNow(publishBaseTime)
	saveContent(t, s, "post-1", 1, "body-a")
	createPlan(t, s, "plan-a", "post-1", "+08:00", "2026-03-02 09:00")

	if _, err := s.LockVersion("plan-a", 5); !errors.Is(err, impl.ErrRevisionNotFound) {
		t.Fatalf("unknown revision error = %v, want ErrRevisionNotFound", err)
	}
	if _, err := s.LockVersion("plan-a", 0); !errors.Is(err, impl.ErrInvalidRevision) {
		t.Fatalf("zero revision error = %v, want ErrInvalidRevision", err)
	}
	lockVersion(t, s, "plan-a", 1)
	if _, err := s.LockVersion("plan-a", 1); !errors.Is(err, impl.ErrVersionLocked) {
		t.Fatalf("second lock error = %v, want ErrVersionLocked", err)
	}

	if _, err := s.PublishDue(publishMorning); err != nil {
		t.Fatalf("PublishDue failed: %v", err)
	}
	if _, err := s.LockVersion("plan-a", 1); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("lock after publish error = %v, want ErrStateConflict", err)
	}
}

func TestLockVersionContentConflict(t *testing.T) {
	s := newCalendar()
	s.SetNow(publishBaseTime)
	saveContent(t, s, "post-1", 1, "body-a")
	createPlan(t, s, "plan-a", "post-1", "+08:00", "2026-03-02 09:00")
	createPlan(t, s, "plan-b", "post-1", "+08:00", "2026-03-02 09:00")

	lockVersion(t, s, "plan-a", 1)
	if _, err := s.LockVersion("plan-b", 1); !errors.Is(err, impl.ErrContentConflict) {
		t.Fatalf("same instant lock error = %v, want ErrContentConflict", err)
	}
	if _, err := s.Reschedule("plan-b", "2026-03-02 10:00"); err != nil {
		t.Fatalf("Reschedule(plan-b) failed: %v", err)
	}
	lockVersion(t, s, "plan-b", 1)
}

func TestPublishDueLeadWindow(t *testing.T) {
	s := newCalendar()
	s.SetNow(publishBaseTime)
	saveContent(t, s, "post-1", 1, "body-a")
	createPlan(t, s, "plan-a", "post-1", "+08:00", "2026-03-02 09:00")
	lockVersion(t, s, "plan-a", 1)

	results, err := s.PublishDue(publishMorning.Add(-10 * time.Minute))
	if err != nil {
		t.Fatalf("PublishDue inside lead window failed: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("PublishDue inside lead window = %v, want nothing published", results)
	}
	plan, ok := s.GetPlan("plan-a")
	if !ok || plan.State != impl.PlanStatePending {
		t.Fatalf("plan inside lead window = %+v, want pending", plan)
	}
	if _, ok := s.PlanSnapshot("plan-a"); ok {
		t.Fatal("plan must not have a publish snapshot before its instant")
	}
}

func TestPublishDuePublishesLockedVersion(t *testing.T) {
	s := newCalendar()
	s.SetNow(publishBaseTime)
	saveContent(t, s, "post-1", 2, "locked-body")
	createPlan(t, s, "plan-a", "post-1", "+08:00", "2026-03-02 09:00")
	lockVersion(t, s, "plan-a", 2)
	saveContent(t, s, "post-1", 3, "edited-later")

	results, err := s.PublishDue(publishMorning)
	if err != nil {
		t.Fatalf("PublishDue failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("PublishDue results = %v, want one publication", results)
	}
	if results[0].Version != 2 || results[0].ContentID != "post-1" {
		t.Fatalf("publish result = %+v, want version 2 of post-1", results[0])
	}
	plan, ok := s.GetPlan("plan-a")
	if !ok || plan.State != impl.PlanStatePublished || plan.PublishedVersion != 2 {
		t.Fatalf("published plan = %+v, want published version 2", plan)
	}
	if plan.SnapshotID == "" {
		t.Fatal("published plan must record a snapshot id")
	}
	snapshot, ok := s.PlanSnapshot("plan-a")
	if !ok || snapshot.Body != "locked-body" || snapshot.Version != 2 {
		t.Fatalf("publish snapshot = %+v, want the locked body at version 2", snapshot)
	}
}

func TestPublishDueIsIdempotent(t *testing.T) {
	s := newCalendar()
	s.SetNow(publishBaseTime)
	saveContent(t, s, "post-1", 1, "body-a")
	createPlan(t, s, "plan-a", "post-1", "+08:00", "2026-03-02 09:00")
	lockVersion(t, s, "plan-a", 1)
	if _, err := s.PublishDue(publishMorning); err != nil {
		t.Fatalf("first PublishDue failed: %v", err)
	}
	first, ok := s.GetPlan("plan-a")
	if !ok || first.State != impl.PlanStatePublished {
		t.Fatalf("plan after first publish = %+v, want published", first)
	}

	results, err := s.PublishDue(publishMorning.Add(5 * time.Minute))
	if err != nil {
		t.Fatalf("second PublishDue failed: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("second PublishDue results = %v, want no second publication", results)
	}
	second, ok := s.GetPlan("plan-a")
	if !ok || second.SnapshotID != first.SnapshotID || !second.PublishedAt.Equal(first.PublishedAt) {
		t.Fatalf("plan after second publish = %+v, want the first publication kept", second)
	}
}

func TestPublishDueSkipsUnlockedPlan(t *testing.T) {
	s := newCalendar()
	s.SetNow(publishBaseTime)
	saveContent(t, s, "post-1", 1, "body-a")
	createPlan(t, s, "plan-a", "post-1", "+08:00", "2026-03-02 09:00")

	results, err := s.PublishDue(publishMorning.Add(time.Minute))
	if err != nil {
		t.Fatalf("PublishDue failed: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("PublishDue results = %v, want no publication without a version lock", results)
	}
	plan, ok := s.GetPlan("plan-a")
	if !ok || plan.State != impl.PlanStateDraft {
		t.Fatalf("plan without lock = %+v, want draft", plan)
	}
}

func TestWithdrawBeforePublish(t *testing.T) {
	s := newCalendar()
	s.SetNow(publishBaseTime)
	saveContent(t, s, "post-1", 1, "body-a")
	createPlan(t, s, "plan-a", "post-1", "+08:00", "2026-03-02 09:00")
	lockVersion(t, s, "plan-a", 1)

	plan, err := s.Withdraw("plan-a", "editorial-pull")
	if err != nil {
		t.Fatalf("Withdraw failed: %v", err)
	}
	if plan.State != impl.PlanStateWithdrawn || plan.WithdrawReason != "editorial-pull" {
		t.Fatalf("withdrawn plan = %+v, want withdrawn with reason", plan)
	}
	if _, err := s.Withdraw("plan-a", "again"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second withdraw error = %v, want ErrStateConflict", err)
	}

	createPlan(t, s, "plan-b", "post-1", "+08:00", "2026-03-02 11:00")
	lockVersion(t, s, "plan-b", 1)
	if _, err := s.PublishDue(publishMorning.Add(2*time.Hour - 10*time.Minute)); err != nil {
		t.Fatalf("PublishDue before plan-b instant failed: %v", err)
	}
	pending, ok := s.GetPlan("plan-b")
	if !ok || pending.State != impl.PlanStatePending {
		t.Fatalf("plan-b inside lead window = %+v, want pending", pending)
	}
	pulled, err := s.Withdraw("plan-b", "pulled-in-lead-window")
	if err != nil {
		t.Fatalf("Withdraw of pending plan failed: %v", err)
	}
	if pulled.State != impl.PlanStateWithdrawn {
		t.Fatalf("pending plan after withdraw = %q, want %q", pulled.State, impl.PlanStateWithdrawn)
	}
}

func TestWithdrawAfterPublishRejected(t *testing.T) {
	s := newCalendar()
	s.SetNow(publishBaseTime)
	saveContent(t, s, "post-1", 1, "body-a")
	createPlan(t, s, "plan-a", "post-1", "+08:00", "2026-03-02 09:00")
	lockVersion(t, s, "plan-a", 1)
	if _, err := s.PublishDue(publishMorning); err != nil {
		t.Fatalf("PublishDue failed: %v", err)
	}

	if _, err := s.Withdraw("plan-a", "too-late"); !errors.Is(err, impl.ErrAlreadyPublished) {
		t.Fatalf("withdraw published plan error = %v, want ErrAlreadyPublished", err)
	}
	plan, ok := s.GetPlan("plan-a")
	if !ok || plan.State != impl.PlanStatePublished {
		t.Fatalf("plan after rejected withdraw = %+v, want published", plan)
	}
	if _, ok := s.PlanSnapshot("plan-a"); !ok {
		t.Fatal("publish snapshot must survive a rejected withdraw")
	}
}

func TestArchiveOnlyPublished(t *testing.T) {
	s := newCalendar()
	s.SetNow(publishBaseTime)
	saveContent(t, s, "post-1", 1, "body-a")
	createPlan(t, s, "plan-a", "post-1", "+08:00", "2026-03-02 09:00")
	lockVersion(t, s, "plan-a", 1)

	if _, err := s.Archive("plan-a"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("archive scheduled plan error = %v, want ErrStateConflict", err)
	}
	if _, err := s.PublishDue(publishMorning); err != nil {
		t.Fatalf("PublishDue failed: %v", err)
	}
	plan, err := s.Archive("plan-a")
	if err != nil {
		t.Fatalf("Archive failed: %v", err)
	}
	if plan.State != impl.PlanStateArchived {
		t.Fatalf("archived plan state = %q, want %q", plan.State, impl.PlanStateArchived)
	}
	if !plan.ArchivedAt.Equal(publishMorning) {
		t.Fatalf("archived at = %v, want %v", plan.ArchivedAt, publishMorning)
	}
	if _, err := s.Archive("plan-a"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second archive error = %v, want ErrStateConflict", err)
	}
	if _, err := s.Withdraw("plan-a", "after-archive"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("withdraw archived plan error = %v, want ErrStateConflict", err)
	}
}

func TestArchiveKeepsPublishSnapshot(t *testing.T) {
	s := newCalendar()
	s.SetNow(publishBaseTime)
	saveContent(t, s, "post-1", 1, "body-a")
	createPlan(t, s, "plan-a", "post-1", "+08:00", "2026-03-02 09:00")
	lockVersion(t, s, "plan-a", 1)
	if _, err := s.PublishDue(publishMorning); err != nil {
		t.Fatalf("PublishDue failed: %v", err)
	}
	if _, err := s.Archive("plan-a"); err != nil {
		t.Fatalf("Archive failed: %v", err)
	}

	snapshot, ok := s.PlanSnapshot("plan-a")
	if !ok || snapshot.Body != "body-a" || snapshot.Version != 1 {
		t.Fatalf("snapshot after archive = %+v, want the published body kept", snapshot)
	}
	results, err := s.PublishDue(publishMorning.Add(time.Hour))
	if err != nil {
		t.Fatalf("PublishDue after archive failed: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("PublishDue after archive = %v, want nothing published", results)
	}
}

func TestRescheduleKeepsVersionLockAndZone(t *testing.T) {
	s := newCalendar()
	s.SetNow(publishBaseTime)
	saveContent(t, s, "post-1", 1, "body-a")
	createPlan(t, s, "plan-a", "post-1", "+08:00", "2026-03-02 09:00")
	lockVersion(t, s, "plan-a", 1)

	plan, err := s.Reschedule("plan-a", "2026-03-03 18:30")
	if err != nil {
		t.Fatalf("Reschedule failed: %v", err)
	}
	if plan.VersionLock != 1 || plan.State != impl.PlanStateScheduled {
		t.Fatalf("rescheduled plan = %+v, want the same version lock and scheduled state", plan)
	}
	wantAt := time.Date(2026, 3, 3, 10, 30, 0, 0, time.UTC)
	if !plan.ScheduledAt.Equal(wantAt) {
		t.Fatalf("rescheduled instant = %v, want %v", plan.ScheduledAt, wantAt)
	}

	createPlan(t, s, "plan-b", "post-1", "-05:00", "2026-03-02 09:00")
	stored, ok := s.GetPlan("plan-b")
	if !ok || !stored.ScheduledAt.Equal(publishEvening) {
		t.Fatalf("plan-b scheduled at = %+v, want the -05:00 instant %v", stored, publishEvening)
	}

	if _, err := s.PublishDue(wantAt); err != nil {
		t.Fatalf("PublishDue failed: %v", err)
	}
	if _, err := s.Reschedule("plan-a", "2026-03-04 09:00"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("reschedule published plan error = %v, want ErrStateConflict", err)
	}
}

func TestSnapshotRestoreKeepsPlans(t *testing.T) {
	s := newCalendar()
	s.SetNow(publishBaseTime)
	saveContent(t, s, "post-1", 1, "body-a")
	createPlan(t, s, "plan-a", "post-1", "+08:00", "2026-03-02 09:00")
	lockVersion(t, s, "plan-a", 1)
	if _, err := s.PublishDue(publishMorning); err != nil {
		t.Fatalf("PublishDue failed: %v", err)
	}

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCalendar()
	restored.SetNow(publishBaseTime)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	plan, ok := restored.GetPlan("plan-a")
	if !ok || plan.State != impl.PlanStatePublished {
		t.Fatalf("restored plan = %+v, want published", plan)
	}
	snapshot, ok := restored.PlanSnapshot("plan-a")
	if !ok || snapshot.Body != "body-a" {
		t.Fatalf("restored snapshot = %+v, want the published body", snapshot)
	}
	results, err := restored.PublishDue(publishMorning.Add(time.Minute))
	if err != nil {
		t.Fatalf("PublishDue after restore failed: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("PublishDue after restore = %v, want no second publication", results)
	}

	if err := restored.Restore([]byte(`{"plans":[{"plan_id":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	plan, ok = restored.GetPlan("plan-a")
	if !ok || plan.State != impl.PlanStatePublished {
		t.Fatalf("plan after malformed restore = %+v, want published", plan)
	}
}
