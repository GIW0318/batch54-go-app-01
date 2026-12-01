// Command timeline runs the Wednesday capacity-review scenario for the
// job_reservation_gap_scheduler module and prints the full timeline together
// with the exported plan JSON. Every placeholder in the timeline can be
// matched to a moment in the exported plan.
package main

import (
	"errors"
	"fmt"
	"os"
	"time"

	impl "gsb/batch54-go-app-job-08"
)

func at(hour, minute int) time.Time {
	return time.Date(2026, 3, 4, hour, minute, 0, 0, time.UTC)
}

func check(cond bool, format string, args ...any) {
	if !cond {
		fmt.Fprintf(os.Stderr, "TIMELINE CHECK FAILED: "+format+"\n", args...)
		os.Exit(1)
	}
}

func must[T any](value T, err error) T {
	if err != nil {
		fmt.Fprintf(os.Stderr, "unexpected error: %v\n", err)
		os.Exit(1)
	}
	return value
}

func findReservation(s *impl.JobReservationGapScheduler, id string) impl.Reservation {
	for _, reservation := range s.Reservations() {
		if reservation.ID == id {
			return reservation
		}
	}
	fmt.Fprintf(os.Stderr, "reservation %s not found\n", id)
	os.Exit(1)
	return impl.Reservation{}
}

func findFill(s *impl.JobReservationGapScheduler, id string) impl.FillRecord {
	for _, fill := range s.Fills() {
		if fill.ID == id {
			return fill
		}
	}
	fmt.Fprintf(os.Stderr, "fill %s not found\n", id)
	os.Exit(1)
	return impl.FillRecord{}
}

func findJob(s *impl.JobReservationGapScheduler, id string) impl.JobRecord {
	for _, job := range s.Jobs() {
		if job.ID == id {
			return job
		}
	}
	fmt.Fprintf(os.Stderr, "job %s not found\n", id)
	os.Exit(1)
	return impl.JobRecord{}
}

func capacity(s *impl.JobReservationGapScheduler, label string, moment time.Time, want int) {
	got := must(s.CapacityAt(moment))
	check(got == want, "CapacityAt(%s) = %d, want %d", label, got, want)
	fmt.Printf("  %-12s CapacityAt(%s) = %d units (capacity 10)\n", label, moment.Format("15:04"), got)
}

func main() {
	s := impl.NewJobReservationGapScheduler(impl.SchedulerConfig{
		Capacity:        10,
		MaxJobs:         20,
		MaxReservations: 20,
		Horizon:         4 * time.Hour,
	})
	s.SetNow(at(9, 30))

	fmt.Println("== Wednesday capacity review timeline (2026-03-04, UTC) ==")
	fmt.Println()

	// 1. Submissions: the 10:00 big job (9 units, 1h worst), a 30-minute
	// edge job whose worst case exactly reaches 10:00, and a 25-minute
	// short job that fits strictly before 10:00.
	must(s.SubmitJob(impl.JobSpec{ID: "big-10am", Units: 9, Estimate: time.Hour, WorstCase: time.Hour}))
	must(s.SubmitJob(impl.JobSpec{ID: "edge-30m", Units: 2, Estimate: 20 * time.Minute, WorstCase: 30 * time.Minute}))
	must(s.SubmitJob(impl.JobSpec{ID: "short-25m", Units: 2, Estimate: 20 * time.Minute, WorstCase: 25 * time.Minute}))
	fmt.Println("09:30  submit      big-10am  units=9 estimate=60m worst=60m -> queued")
	fmt.Println("09:30  submit      edge-30m  units=2 estimate=20m worst=30m -> queued")
	fmt.Println("09:30  submit      short-25m units=2 estimate=20m worst=25m -> queued")

	// 2. The big job reserves 10:00-11:00 using its worst case.
	bigReservation := must(s.CreateReservation("big-10am", at(10, 0)))
	check(bigReservation.State == impl.ReservationStatePending, "big reservation pending")
	check(bigReservation.End.Equal(at(11, 0)), "big reservation ends 11:00")
	fmt.Printf("10:00  reserve     %s for big-10am window %s..%s state=pending\n",
		bigReservation.ID, bigReservation.Start.Format("15:04"), bigReservation.End.Format("15:04"))

	// 3. Find gaps for the edge job: 09:30 -> 10:00, bounded by the reservation start.
	edgeGaps := must(s.FindGaps("edge-30m"))
	check(len(edgeGaps) == 1, "edge should see one gap, got %d", len(edgeGaps))
	edgeGap := edgeGaps[0]
	check(edgeGap.Start.Equal(at(9, 30)) && edgeGap.End.Equal(at(10, 0)), "edge gap 09:30..10:00")
	check(edgeGap.NextReservationID == bigReservation.ID, "edge gap tagged with big reservation")
	fmt.Printf("09:30  find-gaps   edge-30m -> %s..%s next=%s\n",
		edgeGap.Start.Format("15:04"), edgeGap.End.Format("15:04"), edgeGap.NextReservationID)

	// 4. Fill rejected: worst end 10:00 equals the reservation start.
	_, fillErr := s.TryFillGap("edge-30m", edgeGap)
	check(errors.Is(fillErr, impl.ErrFillWouldDelayReservation), "edge fill must be rejected, got %v", fillErr)
	check(findJob(s, "edge-30m").State == impl.JobStateQueued, "edge stays queued after rejection")
	check(len(s.Fills()) == 0, "no fill may exist after rejection")
	fmt.Println("09:30  fill REJECT edge-30m worst-end=10:00 == resv start -> ErrFillWouldDelayReservation (no placeholder)")

	// 5. The short job fits strictly: worst end 09:55 < 10:00.
	shortGaps := must(s.FindGaps("short-25m"))
	shortGap := shortGaps[0]
	shortFill := must(s.TryFillGap("short-25m", shortGap))
	check(shortFill.State == impl.FillStateActive, "short fill active")
	check(shortFill.Start.Equal(at(9, 30)) && shortFill.WorstEnd.Equal(at(9, 55)), "short fill 09:30..09:55 worst")
	check(findJob(s, "short-25m").State == impl.JobStateFilling, "short job filling")
	fmt.Printf("09:30  fill OK      %s for short-25m window %s..%s(worst) state=active\n",
		shortFill.ID, shortFill.Start.Format("15:04"), shortFill.WorstEnd.Format("15:04"))

	// 6. Capacity observations: the fill keeps counting past its worst end
	// until it is released; at 10:00 the big reservation plus the stuck fill
	// exceed the 10-unit cap.
	capacity(s, "fill start", at(9, 30), 2)
	capacity(s, "worst end", at(9, 55), 2)
	capacity(s, "resv start", at(10, 0), 11)

	// 7. At 10:00 the big reservation cannot start because the fill is still
	// unreleased (the short job actually runs to 10:10). The scheduler marks
	// the reservation failed, records the blocker and returns the job to the
	// queue without moving the window.
	s.SetNow(at(10, 0))
	_, startErr := s.StartByReservation(bigReservation.ID)
	check(errors.Is(startErr, impl.ErrReservationBlocked), "big start must be blocked, got %v", startErr)
	failedBig := findReservation(s, bigReservation.ID)
	check(failedBig.State == impl.ReservationStateFailed, "big reservation failed, got %s", failedBig.State)
	check(failedBig.BlockingJobID == "short-25m", "blocker = short-25m, got %q", failedBig.BlockingJobID)
	check(failedBig.End.Equal(at(11, 0)), "failed reservation window stays 10:00..11:00")
	bigAfterFail := findJob(s, "big-10am")
	check(bigAfterFail.State == impl.JobStateQueued && bigAfterFail.Units == 9 && bigAfterFail.WorstCase == time.Hour,
		"big job back to queue with original submission info: %+v", bigAfterFail)
	fmt.Printf("10:00  start FAIL   %s -> failed blocker=%s reason=%q window unchanged %s..%s; big-10am -> queued\n",
		failedBig.ID, failedBig.BlockingJobID, failedBig.Reason,
		failedBig.Start.Format("15:04"), failedBig.End.Format("15:04"))
	capacity(s, "after fail", at(10, 0), 2)

	// 8. The overrunning fill is released at the actual end 10:10. The job
	// completes; capacity drops. The failed reservation is NOT revived.
	releasedFill := must(s.ReleaseFill("short-25m", at(10, 10)))
	check(releasedFill.State == impl.FillStateReleased && releasedFill.ReleasedAt.Equal(at(10, 10)), "fill released at 10:10")
	check(findJob(s, "short-25m").State == impl.JobStateCompleted, "short job completed")
	capacity(s, "before release moment", at(10, 5), 2)
	capacity(s, "release moment", at(10, 10), 0)
	check(findReservation(s, bigReservation.ID).State == impl.ReservationStateFailed, "failed reservation stays failed after release")
	fmt.Println("10:10  release      fill-1 actualEnd=10:10 -> released; short-25m -> completed; capacity freed")

	// 9. Manual failure path for the edge job's 11:00 reservation.
	edgeReservation := must(s.CreateReservation("edge-30m", at(11, 0)))
	marked := must(s.MarkReservationFailed(edgeReservation.ID, "review-chair", "周三评审会手动搁置，等待下一轮"))
	check(marked.State == impl.ReservationStateFailed && marked.BlockingJobID == "review-chair", "manual mark recorded")
	check(findJob(s, "edge-30m").State == impl.JobStateQueued, "edge back to queue after manual failure")
	fmt.Printf("11:00  mark-failed %s blocker=review-chair reason=%q; edge-30m -> queued\n",
		marked.ID, marked.Reason)

	// 10. The big job re-enters the queue with its original spec and gets a
	// fresh reservation at 11:30, which starts on time and becomes used.
	retryReservation := must(s.CreateReservation("big-10am", at(11, 30)))
	s.SetNow(at(11, 30))
	runningJob := must(s.StartByReservation(retryReservation.ID))
	check(runningJob.State == impl.JobStateRunning, "big job running after retry")
	usedReservation := findReservation(s, retryReservation.ID)
	check(usedReservation.State == impl.ReservationStateUsed && usedReservation.StartedAt.Equal(at(11, 30)),
		"retry reservation used with original start recorded")
	capacity(s, "retry start", at(11, 30), 9)
	fmt.Printf("11:30  start OK     %s -> used startedAt=%s; big-10am -> running\n",
		usedReservation.ID, usedReservation.StartedAt.Format("15:04"))

	// 11. Export the plan and recover it into a fresh scheduler.
	payload := must(s.ExportPlan())
	restored := impl.NewJobReservationGapScheduler(impl.SchedulerConfig{
		Capacity: 10, MaxJobs: 20, MaxReservations: 20, Horizon: 4 * time.Hour,
	})
	if err := restored.RestorePlan(payload); err != nil {
		fmt.Fprintf(os.Stderr, "RestorePlan failed: %v\n", err)
		os.Exit(1)
	}
	check(len(restored.Jobs()) == 3, "restored jobs = 3")
	check(len(restored.Reservations()) == 3, "restored reservations = 3")
	check(len(restored.Fills()) == 1, "restored fills = 1")
	check(findReservationIn(restored, bigReservation.ID).State == impl.ReservationStateFailed, "restored R1 failed")
	check(findReservationIn(restored, edgeReservation.ID).State == impl.ReservationStateFailed, "restored R2 failed")
	check(findReservationIn(restored, retryReservation.ID).State == impl.ReservationStateUsed, "restored R3 used")
	check(findFillIn(restored, shortFill.ID).State == impl.FillStateReleased, "restored fill released")
	restoredC1000 := must(restored.CapacityAt(at(10, 0)))
	check(restoredC1000 == 2, "restored CapacityAt(10:00) = 2 (released fill historical interval), got %d", restoredC1000)
	restoredC1130 := must(restored.CapacityAt(at(11, 30)))
	check(restoredC1130 == 9, "restored CapacityAt(11:30) = 9, got %d", restoredC1130)

	if err := restored.RestorePlan([]byte(`{"jobs":`)); !errors.Is(err, impl.ErrBadPlan) {
		fmt.Fprintf(os.Stderr, "malformed restore error = %v, want ErrBadPlan\n", err)
		os.Exit(1)
	}
	check(len(restored.Jobs()) == 3, "existing plan untouched after malformed restore")
	fmt.Println("11:30  export/restore plan round-trip OK; malformed payload rejected with ErrBadPlan and old plan intact")
	fmt.Println()
	fmt.Println("== exported plan (every placeholder above maps to these moments) ==")
	fmt.Println(string(payload))
	fmt.Println("TIMELINE SAMPLE OK")
}

func findReservationIn(s *impl.JobReservationGapScheduler, id string) impl.Reservation {
	for _, reservation := range s.Reservations() {
		if reservation.ID == id {
			return reservation
		}
	}
	return impl.Reservation{}
}

func findFillIn(s *impl.JobReservationGapScheduler, id string) impl.FillRecord {
	for _, fill := range s.Fills() {
		if fill.ID == id {
			return fill
		}
	}
	return impl.FillRecord{}
}
