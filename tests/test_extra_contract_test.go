package task

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-job-08"
)

func TestCapacityAtReservationWindowBoundaries(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 0))
	submitJob(t, s, "big", 6, time.Hour, time.Hour)
	reservation := reserveJob(t, s, "big", jobClock(10, 0))

	if got, err := s.CapacityAt(jobClock(9, 59)); err != nil || got != 0 {
		t.Fatalf("CapacityAt(09:59) = %d, %v; want 0", got, err)
	}
	if got, err := s.CapacityAt(jobClock(10, 0)); err != nil || got != 6 {
		t.Fatalf("CapacityAt(10:00) = %d, %v; want 6", got, err)
	}
	if got, err := s.CapacityAt(jobClock(10, 30)); err != nil || got != 6 {
		t.Fatalf("CapacityAt(10:30) = %d, %v; want 6", got, err)
	}
	if got, err := s.CapacityAt(jobClock(11, 0)); err != nil || got != 0 {
		t.Fatalf("CapacityAt(11:00) = %d, %v; want 0 (window end exclusive)", got, err)
	}

	s.SetNow(jobClock(10, 0))
	if _, err := s.StartByReservation(reservation.ID); err != nil {
		t.Fatalf("StartByReservation failed: %v", err)
	}
	if got, _ := s.CapacityAt(jobClock(10, 30)); got != 6 {
		t.Fatalf("used reservation CapacityAt(10:30) = %d; want 6", got)
	}
	if got, _ := s.CapacityAt(jobClock(11, 0)); got != 0 {
		t.Fatalf("used reservation CapacityAt(11:00) = %d; want 0", got)
	}
}

func TestMaxReservationsHardLimit(t *testing.T) {
	s := impl.NewJobReservationGapScheduler(impl.SchedulerConfig{
		Capacity:        100,
		MaxJobs:         20,
		MaxReservations: 1,
		Horizon:         time.Hour,
	})
	s.SetNow(jobClock(9, 0))
	submitJob(t, s, "j1", 1, time.Minute, time.Hour)
	reserveJob(t, s, "j1", jobClock(10, 0))
	submitJob(t, s, "j2", 1, time.Minute, time.Hour)

	if _, err := s.CreateReservation("j2", jobClock(11, 0)); !errors.Is(err, impl.ErrReservationLimit) {
		t.Fatalf("second reservation error = %v, want ErrReservationLimit", err)
	}
	if got := len(s.Reservations()); got != 1 {
		t.Fatalf("reservation count = %d, want 1", got)
	}
	if job := jobByID(t, s.Jobs(), "j2"); job.State != impl.JobStateQueued {
		t.Fatalf("j2 state = %q, want queued", job.State)
	}
}

func TestMarkReservationFailedDuplicateConflictAndJobCanRefill(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 30))
	submitJob(t, s, "job-a", 2, 20*time.Minute, 30*time.Minute)
	reservation := reserveJob(t, s, "job-a", jobClock(10, 0))

	if _, err := s.MarkReservationFailed(reservation.ID, "job-b", "first"); err != nil {
		t.Fatalf("first MarkReservationFailed failed: %v", err)
	}
	if _, err := s.MarkReservationFailed(reservation.ID, "job-b", "again"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("duplicate mark error = %v, want ErrStateConflict", err)
	}
	if job := jobByID(t, s.Jobs(), "job-a"); job.State != impl.JobStateQueued || job.ReservationID != "" {
		t.Fatalf("job-a after failure = %+v, want queued without reservation link", job)
	}

	gaps, err := s.FindGaps("job-a")
	if err != nil || len(gaps) != 1 {
		t.Fatalf("FindGaps after failure: gaps=%v err=%v", gaps, err)
	}
	fill, err := s.TryFillGap("job-a", gaps[0])
	if err != nil {
		t.Fatalf("refill after failed reservation failed: %v", err)
	}
	if fill.State != impl.FillStateActive {
		t.Fatalf("refill state = %q, want active", fill.State)
	}
}

func TestFindGapsRejectsUnknownAndOccupiedJobs(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 0))
	submitJob(t, s, "job-a", 2, 20*time.Minute, 30*time.Minute)
	reserveJob(t, s, "job-a", jobClock(10, 0))

	if _, err := s.FindGaps("job-a"); !errors.Is(err, impl.ErrJobAlreadyOccupied) {
		t.Fatalf("FindGaps reserved job error = %v, want ErrJobAlreadyOccupied", err)
	}
	if _, err := s.FindGaps("missing"); !errors.Is(err, impl.ErrJobNotFound) {
		t.Fatalf("FindGaps missing job error = %v, want ErrJobNotFound", err)
	}
	if _, err := s.MarkReservationFailed("resv-missing", "", ""); !errors.Is(err, impl.ErrReservationNotFound) {
		t.Fatalf("MarkFailed missing reservation error = %v, want ErrReservationNotFound", err)
	}
}

func TestCreateReservationAtCurrentTimeRejected(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 30))
	submitJob(t, s, "job-a", 1, time.Minute, time.Hour)
	if _, err := s.CreateReservation("job-a", jobClock(9, 30)); !errors.Is(err, impl.ErrInvalidReservation) {
		t.Fatalf("reservation at now error = %v, want ErrInvalidReservation", err)
	}
}

func TestRestorePlanRoundTripIsStableAndAtomic(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 30))
	submitJob(t, s, "job-a", 2, 20*time.Minute, 25*time.Minute)
	submitJob(t, s, "job-b", 6, 30*time.Minute, time.Hour)
	reservation := reserveJob(t, s, "job-b", jobClock(10, 0))
	gaps, err := s.FindGaps("job-a")
	if err != nil {
		t.Fatal(err)
	}
	fill, err := s.TryFillGap("job-a", gaps[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReleaseFill("job-a", jobClock(9, 58)); err != nil {
		t.Fatalf("release failed: %v", err)
	}
	s.SetNow(jobClock(10, 0))
	if _, err := s.StartByReservation(reservation.ID); err != nil {
		t.Fatalf("start should succeed after fill release: %v", err)
	}

	payload, err := s.ExportPlan()
	if err != nil {
		t.Fatal(err)
	}
	restored := newGapScheduler()
	if err := restored.RestorePlan(payload); err != nil {
		t.Fatalf("RestorePlan failed: %v", err)
	}

	payload2, err := restored.ExportPlan()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(payload, payload2) {
		t.Fatalf("re-export differs from original payload\nfirst:\n%s\nsecond:\n%s", payload, payload2)
	}
	if got := len(restored.Jobs()); got != 2 {
		t.Fatalf("restored jobs = %d, want 2", got)
	}
	if got := restored.Reservations()[0]; got.State != impl.ReservationStateUsed || !got.StartedAt.Equal(jobClock(10, 0)) {
		t.Fatalf("restored reservation = %+v, want used started at 10:00", got)
	}
	var restoredFill impl.FillRecord
	for _, record := range restored.Fills() {
		if record.ID == fill.ID {
			restoredFill = record
		}
	}
	if restoredFill.State != impl.FillStateReleased || !restoredFill.ReleasedAt.Equal(jobClock(9, 58)) {
		t.Fatalf("restored fill = %+v, want released at 09:58", restoredFill)
	}
	if job := jobByID(t, restored.Jobs(), "job-a"); job.State != impl.JobStateCompleted {
		t.Fatalf("restored job-a state = %q, want completed", job.State)
	}

	for _, corrupt := range [][]byte{nil, {}, []byte(`{`), []byte(`{"version":99}`), []byte(`{"jobs":[{"ID":"x","Units":0}]}`)} {
		if err := restored.RestorePlan(corrupt); !errors.Is(err, impl.ErrBadPlan) {
			t.Fatalf("corrupt payload %q error = %v, want ErrBadPlan", corrupt, err)
		}
		if got := len(restored.Jobs()); got != 2 {
			t.Fatalf("jobs changed to %d after corrupt restore %q", got, corrupt)
		}
	}
}

func TestSchedulerConcurrentAccess(t *testing.T) {
	s := newGapScheduler()
	s.SetNow(jobClock(9, 0))
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("job-%02d", i)
			_, _ = s.SubmitJob(impl.JobSpec{ID: id, Units: 1, Estimate: time.Minute, WorstCase: time.Hour})
			_ = s.Jobs()
			_ = s.Reservations()
			_ = s.Fills()
			_, _ = s.ExportPlan()
			_, _ = s.CapacityAt(jobClock(10, 0))
		}(i)
	}
	wg.Wait()
	if got := len(s.Jobs()); got != 20 {
		t.Fatalf("job count = %d, want 20", got)
	}
}
