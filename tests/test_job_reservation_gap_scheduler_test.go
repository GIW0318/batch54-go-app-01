package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-job-08"
)

func newGapScheduler() *impl.JobReservationGapScheduler {
	return impl.NewJobReservationGapScheduler(impl.SchedulerConfig{
		Capacity:        10,
		MaxJobs:         20,
		MaxReservations: 20,
		Horizon:         4 * time.Hour,
	})
}

func jobClock(hour, minute int) time.Time {
	return time.Date(2026, 3, 2, hour, minute, 0, 0, time.UTC)
}

func submitJob(t *testing.T, s *impl.JobReservationGapScheduler, id string, units int, estimate, worst time.Duration) impl.JobRecord {
	t.Helper()
	job, err := s.SubmitJob(impl.JobSpec{ID: id, Units: units, Estimate: estimate, WorstCase: worst})
	if err != nil {
		t.Fatalf("SubmitJob(%q) failed: %v", id, err)
	}
	return job
}

func jobByID(t *testing.T, jobs []impl.JobRecord, id string) impl.JobRecord {
	t.Helper()
	for _, job := range jobs {
		if job.ID == id {
			return job
		}
	}
	t.Fatalf("job %q not present in %v", id, jobs)
	return impl.JobRecord{}
}

func reserveJob(t *testing.T, s *impl.JobReservationGapScheduler, jobID string, start time.Time) impl.Reservation {
	t.Helper()
	reservation, err := s.CreateReservation(jobID, start)
	if err != nil {
		t.Fatalf("CreateReservation(%q, %v) failed: %v", jobID, start, err)
	}
	return reservation
}

func TestSubmitJobValidation(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 0))

	job := submitJob(t, s, "job-a", 2, 30*time.Minute, time.Hour)
	if job.State != impl.JobStateQueued {
		t.Fatalf("job state = %q, want %q", job.State, impl.JobStateQueued)
	}
	if job.Units != 2 || job.WorstCase != time.Hour {
		t.Fatalf("job record = %+v", job)
	}
	if _, err := s.SubmitJob(impl.JobSpec{ID: "job-a", Units: 1, Estimate: time.Minute, WorstCase: time.Hour}); !errors.Is(err, impl.ErrJobExists) {
		t.Fatalf("duplicate job error = %v, want ErrJobExists", err)
	}
	if _, err := s.SubmitJob(impl.JobSpec{ID: "  ", Units: 1, Estimate: time.Minute, WorstCase: time.Hour}); !errors.Is(err, impl.ErrInvalidJob) {
		t.Fatalf("blank job error = %v, want ErrInvalidJob", err)
	}
	if _, err := s.SubmitJob(impl.JobSpec{ID: "job-b", Units: 0, Estimate: time.Minute, WorstCase: time.Hour}); !errors.Is(err, impl.ErrInvalidJob) {
		t.Fatalf("zero units error = %v, want ErrInvalidJob", err)
	}
	if _, err := s.SubmitJob(impl.JobSpec{ID: "job-c", Units: 1, Estimate: time.Minute, WorstCase: 0}); !errors.Is(err, impl.ErrInvalidJob) {
		t.Fatalf("zero worst case error = %v, want ErrInvalidJob", err)
	}
	if _, err := s.SubmitJob(impl.JobSpec{ID: "job-d", Units: 1, Estimate: 2 * time.Hour, WorstCase: time.Hour}); !errors.Is(err, impl.ErrInvalidJob) {
		t.Fatalf("estimate beyond worst case error = %v, want ErrInvalidJob", err)
	}
}

func TestSubmitJobLimit(t *testing.T) {
	s := impl.NewJobReservationGapScheduler(impl.SchedulerConfig{Capacity: 10, MaxJobs: 1, MaxReservations: 5, Horizon: time.Hour})
	s.SetNow(jobClock(9, 0))
	submitJob(t, s, "job-a", 1, time.Minute, time.Hour)

	if _, err := s.SubmitJob(impl.JobSpec{ID: "job-b", Units: 1, Estimate: time.Minute, WorstCase: time.Hour}); !errors.Is(err, impl.ErrJobLimit) {
		t.Fatalf("second job error = %v, want ErrJobLimit", err)
	}
	if got := len(s.Jobs()); got != 1 {
		t.Fatalf("job count = %d, want 1", got)
	}
}

func TestCreateReservationLifecycle(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 0))
	submitJob(t, s, "job-a", 2, 30*time.Minute, time.Hour)

	reservation := reserveJob(t, s, "job-a", jobClock(10, 0))
	if reservation.State != impl.ReservationStatePending {
		t.Fatalf("reservation state = %q, want %q", reservation.State, impl.ReservationStatePending)
	}
	if !reservation.Start.Equal(jobClock(10, 0)) || !reservation.End.Equal(jobClock(11, 0)) {
		t.Fatalf("reservation window = %v..%v, want 10:00..11:00", reservation.Start, reservation.End)
	}
	if reservation.Units != 2 {
		t.Fatalf("reservation units = %d, want 2", reservation.Units)
	}
	job := jobByID(t, s.Jobs(), "job-a")
	if job.State != impl.JobStateReserved {
		t.Fatalf("job state after reservation = %q, want %q", job.State, impl.JobStateReserved)
	}
	if job.ReservationID != reservation.ID {
		t.Fatalf("job reservation id = %q, want %q", job.ReservationID, reservation.ID)
	}
	if got := len(s.Reservations()); got != 1 {
		t.Fatalf("reservation count = %d, want 1", got)
	}
}

func TestCreateReservationRejectsBadWindows(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 30))
	submitJob(t, s, "job-a", 2, 30*time.Minute, time.Hour)
	submitJob(t, s, "job-big", 20, 30*time.Minute, time.Hour)

	if _, err := s.CreateReservation("job-a", jobClock(9, 0)); !errors.Is(err, impl.ErrInvalidReservation) {
		t.Fatalf("past reservation error = %v, want ErrInvalidReservation", err)
	}
	if _, err := s.CreateReservation("job-big", jobClock(10, 0)); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("oversized reservation error = %v, want ErrCapacityExceeded", err)
	}
	if _, err := s.CreateReservation("job-missing", jobClock(10, 0)); !errors.Is(err, impl.ErrJobNotFound) {
		t.Fatalf("unknown job error = %v, want ErrJobNotFound", err)
	}

	reserveJob(t, s, "job-a", jobClock(10, 0))
	if _, err := s.CreateReservation("job-a", jobClock(12, 0)); !errors.Is(err, impl.ErrJobAlreadyOccupied) {
		t.Fatalf("second reservation error = %v, want ErrJobAlreadyOccupied", err)
	}
	if got := len(s.Reservations()); got != 1 {
		t.Fatalf("reservation count = %d, want 1", got)
	}
}

func TestReservationOverlapExceedsCapacity(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 0))
	submitJob(t, s, "job-a", 6, 30*time.Minute, time.Hour)
	submitJob(t, s, "job-b", 6, 30*time.Minute, time.Hour)

	reserveJob(t, s, "job-a", jobClock(10, 0))
	if _, err := s.CreateReservation("job-b", jobClock(10, 30)); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("overlapping reservation error = %v, want ErrCapacityExceeded", err)
	}
	if got := len(s.Reservations()); got != 1 {
		t.Fatalf("reservation count = %d, want 1", got)
	}
	job := jobByID(t, s.Jobs(), "job-b")
	if job.State != impl.JobStateQueued {
		t.Fatalf("job-b state = %q, want queued", job.State)
	}
}

func TestFindGapsReturnsWindowBeforeReservation(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 30))
	submitJob(t, s, "job-a", 2, 20*time.Minute, 30*time.Minute)
	submitJob(t, s, "job-b", 5, 30*time.Minute, time.Hour)
	bReservation := reserveJob(t, s, "job-b", jobClock(10, 0))

	gaps, err := s.FindGaps("job-a")
	if err != nil {
		t.Fatalf("FindGaps failed: %v", err)
	}
	if len(gaps) == 0 {
		t.Fatal("FindGaps returned no candidate, want a window before the reservation")
	}
	gap := gaps[0]
	if !gap.Start.Equal(jobClock(9, 30)) || !gap.End.Equal(jobClock(10, 0)) {
		t.Fatalf("first gap = %v..%v, want 09:30..10:00", gap.Start, gap.End)
	}
	if gap.Units != 2 {
		t.Fatalf("gap units = %d, want 2", gap.Units)
	}
	if gap.NextReservationID != bReservation.ID {
		t.Fatalf("gap next reservation = %q, want %q", gap.NextReservationID, bReservation.ID)
	}
}

func TestFillRejectedWhenWorstEndMeetsReservation(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 30))
	submitJob(t, s, "job-a", 2, 20*time.Minute, 30*time.Minute)
	submitJob(t, s, "job-b", 5, 30*time.Minute, time.Hour)
	reserveJob(t, s, "job-b", jobClock(10, 0))

	gaps, err := s.FindGaps("job-a")
	if err != nil {
		t.Fatalf("FindGaps failed: %v", err)
	}
	if len(gaps) == 0 {
		t.Fatal("FindGaps returned no candidate")
	}
	if _, err := s.TryFillGap("job-a", gaps[0]); !errors.Is(err, impl.ErrFillWouldDelayReservation) {
		t.Fatalf("fill error = %v, want ErrFillWouldDelayReservation", err)
	}
	if job := jobByID(t, s.Jobs(), "job-a"); job.State != impl.JobStateQueued {
		t.Fatalf("job-a state = %q, want queued", job.State)
	}
	if got := len(s.Fills()); got != 0 {
		t.Fatalf("fill count = %d, want 0", got)
	}
}

func TestFillAllowedWhenWorstEndStrictlyBeforeReservation(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 30))
	submitJob(t, s, "job-a", 2, 20*time.Minute, 25*time.Minute)
	submitJob(t, s, "job-b", 5, 30*time.Minute, time.Hour)
	reserveJob(t, s, "job-b", jobClock(10, 0))

	gaps, err := s.FindGaps("job-a")
	if err != nil {
		t.Fatalf("FindGaps failed: %v", err)
	}
	if len(gaps) == 0 {
		t.Fatal("FindGaps returned no candidate")
	}
	fill, err := s.TryFillGap("job-a", gaps[0])
	if err != nil {
		t.Fatalf("TryFillGap failed: %v", err)
	}
	if fill.State != impl.FillStateActive {
		t.Fatalf("fill state = %q, want %q", fill.State, impl.FillStateActive)
	}
	if !fill.Start.Equal(jobClock(9, 30)) || !fill.WorstEnd.Equal(jobClock(9, 55)) {
		t.Fatalf("fill window = %v..%v, want 09:30..09:55", fill.Start, fill.WorstEnd)
	}
	job := jobByID(t, s.Jobs(), "job-a")
	if job.State != impl.JobStateFilling || job.FillID != fill.ID {
		t.Fatalf("job-a after fill = %+v", job)
	}
}

func TestFillCapacityCheckedAgainstActiveFill(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 30))
	submitJob(t, s, "job-x", 6, time.Hour, 2*time.Hour)
	submitJob(t, s, "job-a", 5, 20*time.Minute, 30*time.Minute)

	xGaps, err := s.FindGaps("job-x")
	if err != nil {
		t.Fatalf("FindGaps(job-x) failed: %v", err)
	}
	if len(xGaps) == 0 {
		t.Fatal("FindGaps(job-x) returned no candidate")
	}
	if _, err := s.TryFillGap("job-x", xGaps[0]); err != nil {
		t.Fatalf("TryFillGap(job-x) failed: %v", err)
	}

	gaps, err := s.FindGaps("job-a")
	if err != nil {
		t.Fatalf("FindGaps(job-a) failed: %v", err)
	}
	if len(gaps) != 0 {
		t.Fatalf("FindGaps(job-a) = %v, want no candidate while 6 units are occupied", gaps)
	}
	forced := impl.GapCandidate{JobID: "job-a", Start: jobClock(9, 30), End: jobClock(13, 30), Units: 5}
	if _, err := s.TryFillGap("job-a", forced); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("forced fill error = %v, want ErrCapacityExceeded", err)
	}
}

func TestFillAndReservationMutualExclusion(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 0))
	submitJob(t, s, "job-a", 2, 20*time.Minute, 30*time.Minute)
	submitJob(t, s, "job-b", 2, 20*time.Minute, 30*time.Minute)
	reserveJob(t, s, "job-a", jobClock(10, 0))

	gaps, err := s.FindGaps("job-b")
	if err != nil {
		t.Fatalf("FindGaps(job-b) failed: %v", err)
	}
	if len(gaps) == 0 {
		t.Fatal("FindGaps(job-b) returned no candidate")
	}
	if _, err := s.TryFillGap("job-b", gaps[0]); err != nil {
		t.Fatalf("TryFillGap(job-b) failed: %v", err)
	}

	if _, err := s.TryFillGap("job-a", impl.GapCandidate{JobID: "job-a", Start: jobClock(9, 0), End: jobClock(10, 0), Units: 2}); !errors.Is(err, impl.ErrJobAlreadyOccupied) {
		t.Fatalf("fill reserved job error = %v, want ErrJobAlreadyOccupied", err)
	}
	if _, err := s.CreateReservation("job-b", jobClock(11, 0)); !errors.Is(err, impl.ErrJobAlreadyOccupied) {
		t.Fatalf("reserve filled job error = %v, want ErrJobAlreadyOccupied", err)
	}
}

func TestStartByReservationNotEarly(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 0))
	submitJob(t, s, "job-a", 2, 30*time.Minute, time.Hour)
	reservation := reserveJob(t, s, "job-a", jobClock(10, 0))

	s.SetNow(jobClock(9, 50))
	if _, err := s.StartByReservation(reservation.ID); !errors.Is(err, impl.ErrReservationNotDue) {
		t.Fatalf("early start error = %v, want ErrReservationNotDue", err)
	}
	if got := s.Reservations()[0].State; got != impl.ReservationStatePending {
		t.Fatalf("reservation state after early start = %q, want pending", got)
	}

	s.SetNow(jobClock(10, 0))
	job, err := s.StartByReservation(reservation.ID)
	if err != nil {
		t.Fatalf("StartByReservation failed: %v", err)
	}
	if job.State != impl.JobStateRunning {
		t.Fatalf("job state = %q, want running", job.State)
	}
	started := s.Reservations()[0]
	if started.State != impl.ReservationStateUsed {
		t.Fatalf("reservation state = %q, want used", started.State)
	}
	if !started.StartedAt.Equal(jobClock(10, 0)) {
		t.Fatalf("reservation started at %v, want 10:00", started.StartedAt)
	}
	if _, err := s.StartByReservation("resv-missing"); !errors.Is(err, impl.ErrReservationNotFound) {
		t.Fatalf("unknown reservation error = %v, want ErrReservationNotFound", err)
	}
}

func TestStartByReservationBlockedByOverrunningFill(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 0))
	submitJob(t, s, "job-a", 2, 20*time.Minute, 25*time.Minute)
	submitJob(t, s, "job-b", 9, 30*time.Minute, time.Hour)
	reservation := reserveJob(t, s, "job-b", jobClock(10, 0))

	s.SetNow(jobClock(9, 30))
	gaps, err := s.FindGaps("job-a")
	if err != nil {
		t.Fatalf("FindGaps failed: %v", err)
	}
	if len(gaps) == 0 {
		t.Fatal("FindGaps returned no candidate")
	}
	if _, err := s.TryFillGap("job-a", gaps[0]); err != nil {
		t.Fatalf("TryFillGap failed: %v", err)
	}

	s.SetNow(jobClock(10, 0))
	if _, err := s.StartByReservation(reservation.ID); !errors.Is(err, impl.ErrReservationBlocked) {
		t.Fatalf("blocked start error = %v, want ErrReservationBlocked", err)
	}
	failed := s.Reservations()[0]
	if failed.State != impl.ReservationStateFailed {
		t.Fatalf("reservation state = %q, want failed", failed.State)
	}
	if failed.BlockingJobID != "job-a" {
		t.Fatalf("blocking job = %q, want job-a", failed.BlockingJobID)
	}
	if !failed.End.Equal(jobClock(11, 0)) {
		t.Fatalf("failed reservation end = %v, want 11:00 (no reschedule)", failed.End)
	}
	if job := jobByID(t, s.Jobs(), "job-b"); job.State != impl.JobStateQueued {
		t.Fatalf("job-b state = %q, want queued", job.State)
	}

	if _, err := s.ReleaseFill("job-a", jobClock(10, 10)); err != nil {
		t.Fatalf("ReleaseFill failed: %v", err)
	}
	if got := s.Reservations()[0].State; got != impl.ReservationStateFailed {
		t.Fatalf("reservation state after release = %q, want failed", got)
	}
}

func TestReleaseFillFreesCapacityAndCompletesJob(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 30))
	for _, id := range []string{"job-a", "job-b", "job-c", "job-d"} {
		submitJob(t, s, id, 4, 30*time.Minute, time.Hour)
	}
	submitJob(t, s, "job-e", 3, 20*time.Minute, 30*time.Minute)

	fill := func(jobID string) impl.FillRecord {
		t.Helper()
		gaps, err := s.FindGaps(jobID)
		if err != nil {
			t.Fatalf("FindGaps(%s) failed: %v", jobID, err)
		}
		if len(gaps) == 0 {
			t.Fatalf("FindGaps(%s) returned no candidate", jobID)
		}
		record, err := s.TryFillGap(jobID, gaps[0])
		if err != nil {
			t.Fatalf("TryFillGap(%s) failed: %v", jobID, err)
		}
		return record
	}

	fill("job-a")
	fill("job-b")
	if _, err := s.TryFillGap("job-c", impl.GapCandidate{JobID: "job-c", Start: jobClock(9, 30), Units: 4}); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("third fill error = %v, want ErrCapacityExceeded", err)
	}
	used, err := s.CapacityAt(jobClock(9, 30))
	if err != nil {
		t.Fatalf("CapacityAt failed: %v", err)
	}
	if used != 8 {
		t.Fatalf("capacity at 09:30 = %d, want 8", used)
	}

	released, err := s.ReleaseFill("job-a", jobClock(9, 45))
	if err != nil {
		t.Fatalf("ReleaseFill failed: %v", err)
	}
	if released.State != impl.FillStateReleased || !released.ReleasedAt.Equal(jobClock(9, 45)) {
		t.Fatalf("released fill = %+v", released)
	}
	if job := jobByID(t, s.Jobs(), "job-a"); job.State != impl.JobStateCompleted {
		t.Fatalf("job-a state = %q, want completed", job.State)
	}
	used, err = s.CapacityAt(jobClock(9, 45))
	if err != nil {
		t.Fatalf("CapacityAt failed: %v", err)
	}
	if used != 4 {
		t.Fatalf("capacity after release = %d, want 4", used)
	}

	if _, err := s.ReleaseFill("job-a", jobClock(9, 50)); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second release error = %v, want ErrStateConflict", err)
	}
	if _, err := s.ReleaseFill("job-b", jobClock(9, 0)); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("release before start error = %v, want ErrStateConflict", err)
	}
	var bFill impl.FillRecord
	for _, record := range s.Fills() {
		if record.JobID == "job-b" {
			bFill = record
		}
	}
	if bFill.State != impl.FillStateActive {
		t.Fatalf("job-b fill = %+v, want active", bFill)
	}
}

func TestMarkReservationFailedRecordsBlocker(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 30))
	submitJob(t, s, "job-a", 2, 20*time.Minute, 30*time.Minute)
	submitJob(t, s, "job-b", 2, 20*time.Minute, 30*time.Minute)
	submitJob(t, s, "job-c", 2, 20*time.Minute, 30*time.Minute)
	reservation := reserveJob(t, s, "job-a", jobClock(10, 0))

	failed, err := s.MarkReservationFailed(reservation.ID, "job-b", "manual-hold")
	if err != nil {
		t.Fatalf("MarkReservationFailed failed: %v", err)
	}
	if failed.State != impl.ReservationStateFailed || failed.Reason != "manual-hold" {
		t.Fatalf("failed reservation = %+v", failed)
	}
	if failed.BlockingJobID != "job-b" {
		t.Fatalf("blocking job = %q, want job-b", failed.BlockingJobID)
	}
	if job := jobByID(t, s.Jobs(), "job-a"); job.State != impl.JobStateQueued {
		t.Fatalf("job-a state = %q, want queued", job.State)
	}

	cReservation := reserveJob(t, s, "job-c", jobClock(11, 0))
	s.SetNow(jobClock(11, 0))
	if _, err := s.StartByReservation(cReservation.ID); err != nil {
		t.Fatalf("StartByReservation(job-c) failed: %v", err)
	}
	if _, err := s.MarkReservationFailed(cReservation.ID, "job-b", "late"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("mark used reservation error = %v, want ErrStateConflict", err)
	}
}

func TestExportRestoreAndMalformedPlan(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 30))
	submitJob(t, s, "job-a", 2, 20*time.Minute, 25*time.Minute)
	submitJob(t, s, "job-b", 5, 30*time.Minute, time.Hour)
	reserveJob(t, s, "job-b", jobClock(10, 0))
	gaps, err := s.FindGaps("job-a")
	if err != nil {
		t.Fatalf("FindGaps failed: %v", err)
	}
	if len(gaps) == 0 {
		t.Fatal("FindGaps returned no candidate")
	}
	if _, err := s.TryFillGap("job-a", gaps[0]); err != nil {
		t.Fatalf("TryFillGap failed: %v", err)
	}

	payload, err := s.ExportPlan()
	if err != nil {
		t.Fatalf("ExportPlan failed: %v", err)
	}
	restored := newGapScheduler()
	if err := restored.RestorePlan(payload); err != nil {
		t.Fatalf("RestorePlan failed: %v", err)
	}
	if got := len(restored.Jobs()); got != 2 {
		t.Fatalf("restored job count = %d, want 2", got)
	}
	if got := restored.Reservations(); len(got) != 1 || got[0].State != impl.ReservationStatePending {
		t.Fatalf("restored reservations = %+v", got)
	}
	if got := restored.Fills(); len(got) != 1 || got[0].State != impl.FillStateActive {
		t.Fatalf("restored fills = %+v", got)
	}

	if err := restored.RestorePlan([]byte(`{"jobs":`)); !errors.Is(err, impl.ErrBadPlan) {
		t.Fatalf("malformed restore error = %v, want ErrBadPlan", err)
	}
	if got := len(restored.Jobs()); got != 2 {
		t.Fatalf("job count after malformed restore = %d, want 2", got)
	}
}
