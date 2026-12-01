package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-event-08"
)

var backfillBase = time.Date(2026, 3, 3, 8, 0, 0, 0, time.UTC)

func newBackfillQuota() *impl.EventBackfillQuota {
	return impl.NewEventBackfillQuota(impl.QuotaConfig{
		TotalQuota:         1000,
		RealtimeReserve:    300,
		MaxSessions:        2,
		MaxInFlightBatches: 2,
		MaxBatchSize:       200,
		PauseTTL:           10 * time.Minute,
	})
}

func admitBackfill(t *testing.T, q *impl.EventBackfillQuota, sessionID string, requested int) impl.AdmissionResult {
	t.Helper()
	result, err := q.Admit(sessionID, requested)
	if err != nil {
		t.Fatalf("Admit(%q,%d) failed: %v", sessionID, requested, err)
	}
	return result
}

func claimBackfillBatch(t *testing.T, q *impl.EventBackfillQuota, sessionID string, seq int64, count int) impl.BackfillBatch {
	t.Helper()
	batch, err := q.ClaimBatch(sessionID, seq, count)
	if err != nil {
		t.Fatalf("ClaimBatch(%q,%d,%d) failed: %v", sessionID, seq, count, err)
	}
	return batch
}

func TestAdmitCreatesBackfillingSession(t *testing.T) {
	q := newBackfillQuota()
	q.SetNow(backfillBase)

	if _, err := q.Admit("   ", 10); !errors.Is(err, impl.ErrInvalidSessionID) {
		t.Fatalf("blank Admit error = %v, want ErrInvalidSessionID", err)
	}
	result := admitBackfill(t, q, "s-1", 100)
	if !result.Admitted {
		t.Fatal("Admit(s-1) admitted = false, want true")
	}
	if result.Requested != 100 || result.Available != 700 {
		t.Fatalf("admission = %+v, want requested 100 available 700", result)
	}
	if result.Reason != "" {
		t.Fatalf("admission reason = %q, want empty", result.Reason)
	}
	progress, err := q.Progress("s-1")
	if err != nil {
		t.Fatalf("Progress(s-1) failed: %v", err)
	}
	if progress.State != impl.SessionStateBackfilling || progress.ConfirmedSeq != 0 {
		t.Fatalf("new progress = %+v, want backfilling with seq 0", progress)
	}
	if _, err := q.Admit("s-1", 10); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate Admit error = %v, want ErrSessionExists", err)
	}
}

func TestAdmitRejectsWhenBackfillBudgetConsumed(t *testing.T) {
	q := impl.NewEventBackfillQuota(impl.QuotaConfig{
		TotalQuota:         1000,
		RealtimeReserve:    300,
		MaxSessions:        4,
		MaxInFlightBatches: 8,
		MaxBatchSize:       200,
		PauseTTL:           10 * time.Minute,
	})
	q.SetNow(backfillBase)
	admitBackfill(t, q, "s-1", 700)
	claimBackfillBatch(t, q, "s-1", 1, 200)
	claimBackfillBatch(t, q, "s-1", 2, 200)
	claimBackfillBatch(t, q, "s-1", 3, 200)
	claimBackfillBatch(t, q, "s-1", 4, 100)

	result, err := q.Admit("s-2", 1)
	if !errors.Is(err, impl.ErrAdmissionDenied) {
		t.Fatalf("Admit without budget error = %v, want ErrAdmissionDenied", err)
	}
	if result.Admitted {
		t.Fatal("Admit without budget admitted = true, want false")
	}
	if result.Available != 0 || result.Requested != 1 {
		t.Fatalf("denied admission = %+v, want available 0 requested 1", result)
	}
	if result.Reason != impl.AdmissionReasonBudget {
		t.Fatalf("denied admission reason = %q, want %q", result.Reason, impl.AdmissionReasonBudget)
	}
}

func TestSessionLimitRejectsAdmission(t *testing.T) {
	q := impl.NewEventBackfillQuota(impl.QuotaConfig{
		TotalQuota:         1000,
		RealtimeReserve:    300,
		MaxSessions:        1,
		MaxInFlightBatches: 2,
		MaxBatchSize:       200,
		PauseTTL:           10 * time.Minute,
	})
	q.SetNow(backfillBase)
	admitBackfill(t, q, "s-1", 100)
	if _, err := q.Admit("s-2", 100); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("second Admit error = %v, want ErrSessionLimit", err)
	}
	if _, err := q.Progress("s-2"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("Progress(s-2) error = %v, want ErrSessionNotFound", err)
	}
}

func TestClaimBatchHoldsQuota(t *testing.T) {
	q := newBackfillQuota()
	q.SetNow(backfillBase)
	admitBackfill(t, q, "s-1", 700)

	batch := claimBackfillBatch(t, q, "s-1", 1, 200)
	if batch.State != impl.BatchStateClaimed {
		t.Fatalf("claimed batch state = %q, want %q", batch.State, impl.BatchStateClaimed)
	}
	if batch.Count != 200 || batch.Seq != 1 || batch.SessionID != "s-1" {
		t.Fatalf("claimed batch = %+v, want s-1 seq 1 count 200", batch)
	}
	if !batch.ClaimedAt.Equal(backfillBase) {
		t.Fatalf("claim time = %v, want %v", batch.ClaimedAt, backfillBase)
	}
	view := q.Quota()
	if view.Borrowed != 200 || view.Available != 500 {
		t.Fatalf("quota after claim = %+v, want borrowed 200 available 500", view)
	}
	progress, err := q.Progress("s-1")
	if err != nil {
		t.Fatalf("Progress(s-1) failed: %v", err)
	}
	if progress.InFlightBatches != 1 || progress.PendingBatches != 0 {
		t.Fatalf("progress after claim = %+v, want 1 in flight", progress)
	}
}

func TestClaimRejectsOversizedBatch(t *testing.T) {
	q := newBackfillQuota()
	q.SetNow(backfillBase)
	admitBackfill(t, q, "s-1", 700)

	if _, err := q.ClaimBatch("s-1", 1, 201); !errors.Is(err, impl.ErrBatchTooLarge) {
		t.Fatalf("oversized ClaimBatch error = %v, want ErrBatchTooLarge", err)
	}
	if _, err := q.ClaimBatch("s-1", 1, 0); !errors.Is(err, impl.ErrBatchTooLarge) {
		t.Fatalf("empty ClaimBatch error = %v, want ErrBatchTooLarge", err)
	}
	if got := q.Quota().Borrowed; got != 0 {
		t.Fatalf("borrowed after rejected claims = %d, want 0", got)
	}
}

func TestClaimRejectsBeyondInFlightLimit(t *testing.T) {
	q := newBackfillQuota()
	q.SetNow(backfillBase)
	admitBackfill(t, q, "s-1", 700)
	claimBackfillBatch(t, q, "s-1", 1, 200)
	claimBackfillBatch(t, q, "s-1", 2, 200)

	if _, err := q.ClaimBatch("s-1", 3, 200); !errors.Is(err, impl.ErrInFlightLimit) {
		t.Fatalf("third ClaimBatch error = %v, want ErrInFlightLimit", err)
	}
	if got := q.Quota().Borrowed; got != 400 {
		t.Fatalf("borrowed after in-flight limit = %d, want 400", got)
	}
	if _, err := q.ClaimBatch("s-1", 1, 100); !errors.Is(err, impl.ErrBatchExists) {
		t.Fatalf("duplicate ClaimBatch error = %v, want ErrBatchExists", err)
	}
}

func TestConfirmAdvancesConfirmedSeq(t *testing.T) {
	q := newBackfillQuota()
	q.SetNow(backfillBase)
	admitBackfill(t, q, "s-1", 700)
	claimBackfillBatch(t, q, "s-1", 1, 200)

	sent, err := q.SendBatch("s-1", 1)
	if err != nil {
		t.Fatalf("SendBatch failed: %v", err)
	}
	if sent.State != impl.BatchStateSent || !sent.SentAt.Equal(backfillBase) {
		t.Fatalf("sent batch = %+v, want sent state with send time", sent)
	}
	confirmed, err := q.ConfirmBatch("s-1", 1)
	if err != nil {
		t.Fatalf("ConfirmBatch failed: %v", err)
	}
	if confirmed.State != impl.BatchStateConfirmed {
		t.Fatalf("confirmed batch state = %q, want %q", confirmed.State, impl.BatchStateConfirmed)
	}
	if !confirmed.ConfirmedAt.Equal(backfillBase) {
		t.Fatalf("confirm time = %v, want %v", confirmed.ConfirmedAt, backfillBase)
	}
	progress, err := q.Progress("s-1")
	if err != nil {
		t.Fatalf("Progress(s-1) failed: %v", err)
	}
	if progress.ConfirmedSeq != 1 || progress.ConfirmedBatches != 1 || progress.InFlightBatches != 0 {
		t.Fatalf("progress after confirm = %+v, want seq 1 with one confirmed batch", progress)
	}
	if got := q.Quota().Borrowed; got != 0 {
		t.Fatalf("borrowed after confirm = %d, want 0", got)
	}
}

func TestConfirmRequiresSentBatch(t *testing.T) {
	q := newBackfillQuota()
	q.SetNow(backfillBase)
	admitBackfill(t, q, "s-1", 700)
	claimBackfillBatch(t, q, "s-1", 1, 200)

	if _, err := q.ConfirmBatch("s-1", 1); !errors.Is(err, impl.ErrBatchState) {
		t.Fatalf("confirm before send error = %v, want ErrBatchState", err)
	}
	if got := q.Quota().Borrowed; got != 200 {
		t.Fatalf("borrowed after rejected confirm = %d, want 200", got)
	}
	if _, err := q.SendBatch("s-1", 1); err != nil {
		t.Fatalf("SendBatch after rejected confirm failed: %v", err)
	}
	if _, err := q.ConfirmBatch("s-1", 1); err != nil {
		t.Fatalf("ConfirmBatch after send failed: %v", err)
	}
	if _, err := q.SendBatch("s-1", 1); !errors.Is(err, impl.ErrBatchState) {
		t.Fatalf("second SendBatch error = %v, want ErrBatchState", err)
	}
	if _, err := q.SendBatch("s-1", 9); !errors.Is(err, impl.ErrBatchNotFound) {
		t.Fatalf("unknown SendBatch error = %v, want ErrBatchNotFound", err)
	}
}

func TestRealtimeEmitKeepsClaimedBatchWithinReserve(t *testing.T) {
	q := newBackfillQuota()
	q.SetNow(backfillBase)
	admitBackfill(t, q, "s-1", 700)
	claimBackfillBatch(t, q, "s-1", 1, 200)

	view, err := q.RealtimeEmit(100)
	if err != nil {
		t.Fatalf("RealtimeEmit failed: %v", err)
	}
	if view.RealtimeUsed != 100 {
		t.Fatalf("realtime used = %d, want 100", view.RealtimeUsed)
	}
	if view.Borrowed != 200 || view.Available != 500 {
		t.Fatalf("quota after realtime emit = %+v, want borrowed 200 available 500", view)
	}
	progress, err := q.Progress("s-1")
	if err != nil {
		t.Fatalf("Progress(s-1) failed: %v", err)
	}
	if progress.InFlightBatches != 1 {
		t.Fatalf("in-flight batches after realtime emit = %d, want 1", progress.InFlightBatches)
	}
}

func TestQuotaViewReservesRealtimeShare(t *testing.T) {
	q := impl.NewEventBackfillQuota(impl.QuotaConfig{
		TotalQuota:         1000,
		RealtimeReserve:    200,
		MaxSessions:        2,
		MaxInFlightBatches: 2,
		MaxBatchSize:       200,
		PauseTTL:           10 * time.Minute,
	})
	q.SetNow(backfillBase)

	view := q.Quota()
	if view.Total != 1000 {
		t.Fatalf("total quota = %d, want 1000", view.Total)
	}
	if view.RealtimeReserved != 300 {
		t.Fatalf("realtime reserved = %d, want 300", view.RealtimeReserved)
	}
	if view.BackfillCap != 700 || view.Available != 700 || view.Borrowed != 0 {
		t.Fatalf("quota view = %+v, want cap 700 available 700 borrowed 0", view)
	}
}

func TestPauseReleasesClaimedBatches(t *testing.T) {
	q := newBackfillQuota()
	q.SetNow(backfillBase)
	admitBackfill(t, q, "s-1", 700)
	claimBackfillBatch(t, q, "s-1", 1, 200)
	claimBackfillBatch(t, q, "s-1", 2, 200)

	paused, err := q.PauseSession("s-1")
	if err != nil {
		t.Fatalf("PauseSession failed: %v", err)
	}
	if paused.State != impl.SessionStatePaused || !paused.PausedAt.Equal(backfillBase) {
		t.Fatalf("paused session = %+v, want paused at %v", paused, backfillBase)
	}
	if got := q.Quota().Borrowed; got != 0 {
		t.Fatalf("borrowed after pause = %d, want 0", got)
	}
	progress, err := q.Progress("s-1")
	if err != nil {
		t.Fatalf("Progress(s-1) failed: %v", err)
	}
	if progress.PendingBatches != 2 || progress.InFlightBatches != 0 {
		t.Fatalf("progress after pause = %+v, want two pending batches", progress)
	}
	if _, err := q.ClaimBatch("s-1", 3, 100); !errors.Is(err, impl.ErrSessionState) {
		t.Fatalf("claim while paused error = %v, want ErrSessionState", err)
	}
}

func TestResumeWithinPauseTTL(t *testing.T) {
	q := newBackfillQuota()
	q.SetNow(backfillBase)
	admitBackfill(t, q, "s-1", 700)
	claimBackfillBatch(t, q, "s-1", 1, 200)
	if _, err := q.PauseSession("s-1"); err != nil {
		t.Fatalf("PauseSession failed: %v", err)
	}
	q.SetNow(backfillBase.Add(5 * time.Minute))

	resumed, err := q.ResumeSession("s-1")
	if err != nil {
		t.Fatalf("ResumeSession failed: %v", err)
	}
	if resumed.State != impl.SessionStateBackfilling {
		t.Fatalf("resumed state = %q, want %q", resumed.State, impl.SessionStateBackfilling)
	}
	if !resumed.PausedAt.IsZero() {
		t.Fatalf("resumed paused at = %v, want zero", resumed.PausedAt)
	}
	claimBackfillBatch(t, q, "s-1", 2, 200)
	if got := q.Quota().Borrowed; got != 200 {
		t.Fatalf("borrowed after resume claim = %d, want 200", got)
	}
	if _, err := q.ResumeSession("s-1"); !errors.Is(err, impl.ErrSessionState) {
		t.Fatalf("resume of active session error = %v, want ErrSessionState", err)
	}
}

func TestReclaimKeepsConfirmedProgress(t *testing.T) {
	q := newBackfillQuota()
	q.SetNow(backfillBase)
	admitBackfill(t, q, "s-1", 700)
	claimBackfillBatch(t, q, "s-1", 1, 200)
	if _, err := q.SendBatch("s-1", 1); err != nil {
		t.Fatalf("SendBatch(1) failed: %v", err)
	}
	if _, err := q.ConfirmBatch("s-1", 1); err != nil {
		t.Fatalf("ConfirmBatch(1) failed: %v", err)
	}
	claimBackfillBatch(t, q, "s-1", 2, 200)
	if _, err := q.SendBatch("s-1", 2); err != nil {
		t.Fatalf("SendBatch(2) failed: %v", err)
	}
	if _, err := q.PauseSession("s-1"); err != nil {
		t.Fatalf("PauseSession failed: %v", err)
	}
	q.SetNow(backfillBase.Add(10*time.Minute + time.Second))

	reclaimed := q.ReclaimPaused()
	if len(reclaimed) != 1 || reclaimed[0].SessionID != "s-1" {
		t.Fatalf("reclaimed = %+v, want only s-1", reclaimed)
	}
	if reclaimed[0].State != impl.SessionStateReclaimed || !reclaimed[0].Reclaimed {
		t.Fatalf("reclaimed session = %+v, want reclaimed state", reclaimed[0])
	}
	progress, err := q.Progress("s-1")
	if err != nil {
		t.Fatalf("Progress(s-1) failed: %v", err)
	}
	if progress.ConfirmedSeq != 1 || progress.ConfirmedBatches != 1 || !progress.Reclaimed {
		t.Fatalf("progress after reclaim = %+v, want confirmed seq 1 retained", progress)
	}
	if _, err := q.ResumeSession("s-1"); !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("resume after reclaim error = %v, want ErrSessionExpired", err)
	}
	result := admitBackfill(t, q, "s-1", 100)
	if !result.Admitted {
		t.Fatal("re-admit after reclaim admitted = false, want true")
	}
	again, err := q.Progress("s-1")
	if err != nil {
		t.Fatalf("Progress after re-admit failed: %v", err)
	}
	if again.ConfirmedSeq != 1 || again.State != impl.SessionStateBackfilling || again.Reclaimed {
		t.Fatalf("progress after re-admit = %+v, want seq 1 backfilling", again)
	}
}

func TestSnapshotRestoreKeepsQuotaAndProgress(t *testing.T) {
	q := newBackfillQuota()
	q.SetNow(backfillBase)
	admitBackfill(t, q, "s-1", 700)
	claimBackfillBatch(t, q, "s-1", 1, 200)
	if _, err := q.SendBatch("s-1", 1); err != nil {
		t.Fatalf("SendBatch(1) failed: %v", err)
	}
	if _, err := q.ConfirmBatch("s-1", 1); err != nil {
		t.Fatalf("ConfirmBatch(1) failed: %v", err)
	}
	claimBackfillBatch(t, q, "s-1", 2, 200)
	if _, err := q.SendBatch("s-1", 2); err != nil {
		t.Fatalf("SendBatch(2) failed: %v", err)
	}

	data, err := q.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBackfillQuota()
	restored.SetNow(backfillBase)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Quota().Borrowed; got != 200 {
		t.Fatalf("restored borrowed = %d, want 200", got)
	}
	progress, err := restored.Progress("s-1")
	if err != nil {
		t.Fatalf("restored Progress failed: %v", err)
	}
	if progress.ConfirmedSeq != 1 || progress.InFlightBatches != 1 {
		t.Fatalf("restored progress = %+v, want seq 1 with one in flight", progress)
	}
	if _, err := restored.ClaimBatch("s-1", 1, 100); !errors.Is(err, impl.ErrBatchExists) {
		t.Fatalf("duplicate claim after restore error = %v, want ErrBatchExists", err)
	}
	if _, err := restored.ConfirmBatch("s-1", 2); err != nil {
		t.Fatalf("ConfirmBatch after restore failed: %v", err)
	}
	final, err := restored.Progress("s-1")
	if err != nil {
		t.Fatalf("final Progress failed: %v", err)
	}
	if final.ConfirmedSeq != 2 || final.ConfirmedBatches != 2 {
		t.Fatalf("final progress = %+v, want seq 2 with two confirmed", final)
	}
	if got := restored.Quota().Borrowed; got != 0 {
		t.Fatalf("borrowed after restored confirm = %d, want 0", got)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	q := newBackfillQuota()
	q.SetNow(backfillBase)
	admitBackfill(t, q, "s-1", 100)

	if err := q.Restore([]byte(`{"sessions":[{"session_id":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	progress, err := q.Progress("s-1")
	if err != nil {
		t.Fatalf("Progress after malformed restore failed: %v", err)
	}
	if progress.State != impl.SessionStateBackfilling {
		t.Fatalf("session after malformed restore = %+v, want backfilling intact", progress)
	}
	if got := q.Quota().Available; got != 700 {
		t.Fatalf("available after malformed restore = %d, want 700", got)
	}
}
