package task

import (
	"errors"
	"reflect"
	"testing"
	"time"

	impl "gsb/batch54-go-app-job-03"
)

var jobNow = time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)

func newQuarantine(cfg impl.QuarantineConfig) *impl.JobDeadletterQuarantine {
	q := impl.NewJobDeadletterQuarantine(cfg)
	q.SetNow(jobNow)
	return q
}

func jobReport(jobID, class, step, message string) impl.FailureReport {
	return impl.FailureReport{
		JobID:      jobID,
		ErrorClass: class,
		FailedStep: step,
		Message:    message,
		OccurredAt: jobNow,
	}
}

func mustQuarantine(t *testing.T, q *impl.JobDeadletterQuarantine, report impl.FailureReport) impl.QuarantineFamily {
	t.Helper()
	family, err := q.Quarantine(report)
	if err != nil {
		t.Fatalf("Quarantine(%s) failed: %v", report.JobID, err)
	}
	return family
}

func TestQuarantineCreatesFamilyWithFirstSnapshot(t *testing.T) {
	q := newQuarantine(impl.QuarantineConfig{MaxFamilies: 4, MaxAttemptsPerFamily: 5, MaxReplaysPerFamily: 2})
	family := mustQuarantine(t, q, jobReport("job-1", "transport", "fetch", "dial timeout"))

	if family.State != impl.FamilyStateQuarantined {
		t.Fatalf("family state = %q, want %q", family.State, impl.FamilyStateQuarantined)
	}
	if family.ReplayCount != 0 {
		t.Fatalf("replay count = %d, want 0", family.ReplayCount)
	}
	fingerprint := q.FingerprintOf("transport", "fetch")
	if fingerprint == "" {
		t.Fatal("fingerprint is empty, want a value derived from class and step")
	}
	if family.Fingerprint != fingerprint {
		t.Fatalf("family fingerprint = %q, want %q", family.Fingerprint, fingerprint)
	}
	if len(family.Attempts) != 1 {
		t.Fatalf("attempt count = %d, want 1", len(family.Attempts))
	}
	attempt := family.Attempts[0]
	if attempt.AttemptNo != 1 || attempt.Status != impl.AttemptStateArchived || attempt.Origin != impl.AttemptOriginFailure {
		t.Fatalf("first attempt = %+v, want no 1 archived failure", attempt)
	}
	if attempt.ReplayOf != 0 {
		t.Fatalf("first attempt replay-of = %d, want 0", attempt.ReplayOf)
	}
	if attempt.Message != "dial timeout" {
		t.Fatalf("first attempt message = %q, want dial timeout", attempt.Message)
	}
	if !attempt.RecordedAt.Equal(jobNow) {
		t.Fatalf("first attempt recorded at %v, want %v", attempt.RecordedAt, jobNow)
	}
	found, ok := q.FamilyByFingerprint(fingerprint)
	if !ok || found.ID != family.ID {
		t.Fatalf("FamilyByFingerprint = %+v, %v; want family %s", found, ok, family.ID)
	}
}

func TestSameFingerprintAppendsAttemptInOneFamily(t *testing.T) {
	q := newQuarantine(impl.QuarantineConfig{MaxFamilies: 4, MaxAttemptsPerFamily: 5, MaxReplaysPerFamily: 2})
	first := mustQuarantine(t, q, jobReport("job-1", "transport", "fetch", "dial timeout"))
	second := mustQuarantine(t, q, jobReport("job-2", "transport", "fetch", "reset by peer"))

	if second.ID != first.ID {
		t.Fatalf("second failure family = %s, want same family %s", second.ID, first.ID)
	}
	if got := len(q.Families()); got != 1 {
		t.Fatalf("family count = %d, want 1", got)
	}
	attempts, err := q.Attempts(first.ID)
	if err != nil {
		t.Fatalf("Attempts failed: %v", err)
	}
	if len(attempts) != 2 {
		t.Fatalf("attempt count = %d, want 2", len(attempts))
	}
	if attempts[1].AttemptNo != 2 || attempts[1].Message != "reset by peer" {
		t.Fatalf("second attempt = %+v, want no 2 with reset by peer", attempts[1])
	}
}

func TestDifferentFingerprintCreatesSeparateFamily(t *testing.T) {
	q := newQuarantine(impl.QuarantineConfig{MaxFamilies: 4, MaxAttemptsPerFamily: 5, MaxReplaysPerFamily: 2})
	first := mustQuarantine(t, q, jobReport("job-1", "transport", "fetch", "dial timeout"))
	second := mustQuarantine(t, q, jobReport("job-2", "transport", "index", "shard missing"))

	if second.ID == first.ID {
		t.Fatalf("different step reused family %s", first.ID)
	}
	if second.Fingerprint == first.Fingerprint {
		t.Fatalf("different step produced the same fingerprint %q", first.Fingerprint)
	}
	if got := len(q.Families()); got != 2 {
		t.Fatalf("family count = %d, want 2", got)
	}
	if len(second.Attempts) != 1 || second.Attempts[0].AttemptNo != 1 {
		t.Fatalf("second family attempts = %+v, want a single first attempt", second.Attempts)
	}
}

func TestInvalidFailureReportsRejected(t *testing.T) {
	q := newQuarantine(impl.QuarantineConfig{MaxFamilies: 4, MaxAttemptsPerFamily: 5, MaxReplaysPerFamily: 2})
	cases := []impl.FailureReport{
		jobReport("  ", "transport", "fetch", "blank job"),
		jobReport("job-1", "", "fetch", "blank class"),
		jobReport("job-1", "transport", " ", "blank step"),
	}
	for i, report := range cases {
		if _, err := q.Quarantine(report); !errors.Is(err, impl.ErrInvalidFailure) {
			t.Fatalf("case %d error = %v, want ErrInvalidFailure", i, err)
		}
	}
	if got := len(q.Families()); got != 0 {
		t.Fatalf("family count after rejected reports = %d, want 0", got)
	}
}

func TestFamilyLimitRejectsNewFingerprintOnly(t *testing.T) {
	q := newQuarantine(impl.QuarantineConfig{MaxFamilies: 2, MaxAttemptsPerFamily: 5, MaxReplaysPerFamily: 2})
	first := mustQuarantine(t, q, jobReport("job-1", "transport", "fetch", "one"))
	mustQuarantine(t, q, jobReport("job-2", "storage", "flush", "two"))

	if _, err := q.Quarantine(jobReport("job-3", "render", "encode", "three")); !errors.Is(err, impl.ErrFamilyLimit) {
		t.Fatalf("third fingerprint error = %v, want ErrFamilyLimit", err)
	}
	again := mustQuarantine(t, q, jobReport("job-4", "transport", "fetch", "four"))
	if again.ID != first.ID {
		t.Fatalf("existing fingerprint landed in %s, want %s", again.ID, first.ID)
	}
	if got := len(q.Families()); got != 2 {
		t.Fatalf("family count = %d, want 2", got)
	}
}

func TestAttemptLimitStopsHistoryGrowth(t *testing.T) {
	q := newQuarantine(impl.QuarantineConfig{MaxFamilies: 4, MaxAttemptsPerFamily: 2, MaxReplaysPerFamily: 2})
	family := mustQuarantine(t, q, jobReport("job-1", "transport", "fetch", "one"))
	mustQuarantine(t, q, jobReport("job-2", "transport", "fetch", "two"))

	if _, err := q.Quarantine(jobReport("job-3", "transport", "fetch", "three")); !errors.Is(err, impl.ErrAttemptLimit) {
		t.Fatalf("third attempt error = %v, want ErrAttemptLimit", err)
	}
	attempts, err := q.Attempts(family.ID)
	if err != nil {
		t.Fatalf("Attempts failed: %v", err)
	}
	if len(attempts) != 2 {
		t.Fatalf("attempt count = %d, want 2", len(attempts))
	}
}

func TestStartReplayDerivesNextAttemptNumber(t *testing.T) {
	q := newQuarantine(impl.QuarantineConfig{MaxFamilies: 4, MaxAttemptsPerFamily: 6, MaxReplaysPerFamily: 2})
	family := mustQuarantine(t, q, jobReport("job-1", "transport", "fetch", "one"))
	mustQuarantine(t, q, jobReport("job-2", "transport", "fetch", "two"))

	ticket, err := q.StartReplay(family.ID)
	if err != nil {
		t.Fatalf("StartReplay failed: %v", err)
	}
	if ticket.AttemptNo != 3 || ticket.BasedOn != 2 {
		t.Fatalf("ticket = %+v, want attempt 3 based on 2", ticket)
	}
	if ticket.FamilyID != family.ID || ticket.Fingerprint != family.Fingerprint {
		t.Fatalf("ticket identity = %+v, want family %s fingerprint %s", ticket, family.ID, family.Fingerprint)
	}
	if !ticket.IssuedAt.Equal(jobNow) {
		t.Fatalf("ticket issued at %v, want %v", ticket.IssuedAt, jobNow)
	}
	current, ok := q.Family(family.ID)
	if !ok || current.State != impl.FamilyStateReplaying {
		t.Fatalf("family after StartReplay = %+v, %v; want replaying", current, ok)
	}
	attempts, err := q.Attempts(family.ID)
	if err != nil {
		t.Fatalf("Attempts failed: %v", err)
	}
	if len(attempts) != 2 {
		t.Fatalf("attempt count before replay result = %d, want 2", len(attempts))
	}
}

func TestSuccessfulReplayResolvesAndPreservesHistory(t *testing.T) {
	q := newQuarantine(impl.QuarantineConfig{MaxFamilies: 4, MaxAttemptsPerFamily: 6, MaxReplaysPerFamily: 2})
	family := mustQuarantine(t, q, jobReport("job-1", "transport", "fetch", "one"))
	mustQuarantine(t, q, jobReport("job-2", "transport", "fetch", "two"))
	before, err := q.Attempts(family.ID)
	if err != nil {
		t.Fatalf("Attempts before replay failed: %v", err)
	}

	ticket, err := q.StartReplay(family.ID)
	if err != nil {
		t.Fatalf("StartReplay failed: %v", err)
	}
	updated, err := q.RecordReplayResult(family.ID, ticket.AttemptNo, true, "deployed fix")
	if err != nil {
		t.Fatalf("RecordReplayResult failed: %v", err)
	}
	if updated.State != impl.FamilyStateResolved {
		t.Fatalf("family state = %q, want resolved", updated.State)
	}
	if updated.ReplayCount != 1 {
		t.Fatalf("replay count = %d, want 1", updated.ReplayCount)
	}
	if len(updated.Attempts) != 3 {
		t.Fatalf("attempt count = %d, want 3", len(updated.Attempts))
	}
	replay := updated.Attempts[2]
	if replay.AttemptNo != 3 || replay.Status != impl.AttemptStateSucceeded || replay.Origin != impl.AttemptOriginReplay {
		t.Fatalf("replay attempt = %+v, want no 3 succeeded replay", replay)
	}
	if replay.ReplayOf != 2 || replay.Message != "deployed fix" {
		t.Fatalf("replay lineage = %+v, want replay-of 2 with deployed fix", replay)
	}
	if !reflect.DeepEqual(updated.Attempts[:2], before) {
		t.Fatalf("original attempts changed: got %+v, want %+v", updated.Attempts[:2], before)
	}
}

func TestFailedReplayKeepsFamilyQuarantined(t *testing.T) {
	q := newQuarantine(impl.QuarantineConfig{MaxFamilies: 4, MaxAttemptsPerFamily: 6, MaxReplaysPerFamily: 2})
	family := mustQuarantine(t, q, jobReport("job-1", "transport", "fetch", "one"))

	ticket, err := q.StartReplay(family.ID)
	if err != nil {
		t.Fatalf("StartReplay failed: %v", err)
	}
	updated, err := q.RecordReplayResult(family.ID, ticket.AttemptNo, false, "still broken")
	if err != nil {
		t.Fatalf("RecordReplayResult failed: %v", err)
	}
	if updated.State != impl.FamilyStateQuarantined {
		t.Fatalf("family state = %q, want quarantined", updated.State)
	}
	if updated.ReplayCount != 1 || len(updated.Attempts) != 2 {
		t.Fatalf("family after failed replay = %+v, want replay count 1 and 2 attempts", updated)
	}
	if updated.Attempts[1].Status != impl.AttemptStateFailed || updated.Attempts[1].Message != "still broken" {
		t.Fatalf("failed replay attempt = %+v", updated.Attempts[1])
	}
	again := mustQuarantine(t, q, jobReport("job-2", "transport", "fetch", "third failure"))
	if again.ID != family.ID {
		t.Fatalf("later failure opened family %s, want %s", again.ID, family.ID)
	}
	if len(again.Attempts) != 3 || again.Attempts[2].AttemptNo != 3 {
		t.Fatalf("family history after later failure = %+v, want attempt no 3", again.Attempts)
	}
}

func TestReplayLimitKeepsFullHistory(t *testing.T) {
	q := newQuarantine(impl.QuarantineConfig{MaxFamilies: 4, MaxAttemptsPerFamily: 8, MaxReplaysPerFamily: 1})
	family := mustQuarantine(t, q, jobReport("job-1", "transport", "fetch", "one"))

	ticket, err := q.StartReplay(family.ID)
	if err != nil {
		t.Fatalf("first StartReplay failed: %v", err)
	}
	if _, err := q.RecordReplayResult(family.ID, ticket.AttemptNo, false, "nope"); err != nil {
		t.Fatalf("first RecordReplayResult failed: %v", err)
	}
	if _, err := q.StartReplay(family.ID); !errors.Is(err, impl.ErrReplayLimit) {
		t.Fatalf("second StartReplay error = %v, want ErrReplayLimit", err)
	}
	attempts, err := q.Attempts(family.ID)
	if err != nil {
		t.Fatalf("Attempts failed: %v", err)
	}
	if len(attempts) != 2 {
		t.Fatalf("attempt count = %d, want 2 (replay ticket must not append a snapshot)", len(attempts))
	}
	current, ok := q.Family(family.ID)
	if !ok || current.State != impl.FamilyStateQuarantined || current.ReplayCount != 1 {
		t.Fatalf("family after limit = %+v, %v", current, ok)
	}
}

func TestReplayStateConflicts(t *testing.T) {
	q := newQuarantine(impl.QuarantineConfig{MaxFamilies: 6, MaxAttemptsPerFamily: 8, MaxReplaysPerFamily: 2})
	family := mustQuarantine(t, q, jobReport("job-1", "transport", "fetch", "one"))

	if _, err := q.RecordReplayResult(family.ID, 2, true, "no ticket"); !errors.Is(err, impl.ErrFamilyState) {
		t.Fatalf("RecordReplayResult without ticket error = %v, want ErrFamilyState", err)
	}
	ticket, err := q.StartReplay(family.ID)
	if err != nil {
		t.Fatalf("StartReplay failed: %v", err)
	}
	if _, err := q.RecordReplayResult(family.ID, ticket.AttemptNo+10, true, "wrong number"); !errors.Is(err, impl.ErrReplayMismatch) {
		t.Fatalf("wrong attempt number error = %v, want ErrReplayMismatch", err)
	}
	current, ok := q.Family(family.ID)
	if !ok || current.State != impl.FamilyStateReplaying || len(current.Attempts) != 1 {
		t.Fatalf("family after mismatch = %+v, %v; want replaying with one attempt", current, ok)
	}
	if _, err := q.StartReplay("family-missing"); !errors.Is(err, impl.ErrFamilyNotFound) {
		t.Fatalf("StartReplay(unknown) error = %v, want ErrFamilyNotFound", err)
	}

	resolved := mustQuarantine(t, q, jobReport("job-2", "storage", "flush", "two"))
	resolvedTicket, err := q.StartReplay(resolved.ID)
	if err != nil {
		t.Fatalf("StartReplay(resolved candidate) failed: %v", err)
	}
	if _, err := q.RecordReplayResult(resolved.ID, resolvedTicket.AttemptNo, true, "fixed"); err != nil {
		t.Fatalf("RecordReplayResult(success) failed: %v", err)
	}
	if _, err := q.StartReplay(resolved.ID); !errors.Is(err, impl.ErrFamilyState) {
		t.Fatalf("StartReplay(resolved) error = %v, want ErrFamilyState", err)
	}
}

func TestResolveAndDiscardKeepAttemptHistory(t *testing.T) {
	q := newQuarantine(impl.QuarantineConfig{MaxFamilies: 4, MaxAttemptsPerFamily: 6, MaxReplaysPerFamily: 2})
	first := mustQuarantine(t, q, jobReport("job-1", "transport", "fetch", "one"))
	mustQuarantine(t, q, jobReport("job-2", "transport", "fetch", "two"))
	second := mustQuarantine(t, q, jobReport("job-3", "storage", "flush", "three"))

	resolved, err := q.Resolve(first.ID, "fixed by rollback")
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if resolved.State != impl.FamilyStateResolved || resolved.Resolution != "fixed by rollback" {
		t.Fatalf("resolved family = %+v", resolved)
	}
	if len(resolved.Attempts) != 2 {
		t.Fatalf("resolved attempt count = %d, want 2", len(resolved.Attempts))
	}
	discarded, err := q.Discard(second.ID, "duplicate noise")
	if err != nil {
		t.Fatalf("Discard failed: %v", err)
	}
	if discarded.State != impl.FamilyStateDiscarded || discarded.Resolution != "duplicate noise" {
		t.Fatalf("discarded family = %+v", discarded)
	}
	if len(discarded.Attempts) != 1 {
		t.Fatalf("discarded attempt count = %d, want 1", len(discarded.Attempts))
	}
	if got := len(q.Families()); got != 2 {
		t.Fatalf("family count = %d, want 2", got)
	}
}

func TestTerminalFamiliesRejectFurtherTransitions(t *testing.T) {
	q := newQuarantine(impl.QuarantineConfig{MaxFamilies: 4, MaxAttemptsPerFamily: 6, MaxReplaysPerFamily: 2})
	family := mustQuarantine(t, q, jobReport("job-1", "transport", "fetch", "one"))
	if _, err := q.Resolve(family.ID, "done"); err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if _, err := q.Resolve(family.ID, "again"); !errors.Is(err, impl.ErrFamilyState) {
		t.Fatalf("second Resolve error = %v, want ErrFamilyState", err)
	}
	if _, err := q.Discard(family.ID, "drop"); !errors.Is(err, impl.ErrFamilyState) {
		t.Fatalf("Discard(resolved) error = %v, want ErrFamilyState", err)
	}
	if _, err := q.StartReplay(family.ID); !errors.Is(err, impl.ErrFamilyState) {
		t.Fatalf("StartReplay(resolved) error = %v, want ErrFamilyState", err)
	}

	other := mustQuarantine(t, q, jobReport("job-2", "storage", "flush", "two"))
	if _, err := q.Discard(other.ID, "noise"); err != nil {
		t.Fatalf("Discard failed: %v", err)
	}
	if _, err := q.Resolve(other.ID, "late"); !errors.Is(err, impl.ErrFamilyState) {
		t.Fatalf("Resolve(discarded) error = %v, want ErrFamilyState", err)
	}
	if _, err := q.StartReplay(other.ID); !errors.Is(err, impl.ErrFamilyState) {
		t.Fatalf("StartReplay(discarded) error = %v, want ErrFamilyState", err)
	}
}

func TestSnapshotRestoreKeepsFamiliesAndSequence(t *testing.T) {
	cfg := impl.QuarantineConfig{MaxFamilies: 4, MaxAttemptsPerFamily: 6, MaxReplaysPerFamily: 2}
	q := newQuarantine(cfg)
	family := mustQuarantine(t, q, jobReport("job-1", "transport", "fetch", "one"))
	mustQuarantine(t, q, jobReport("job-2", "transport", "fetch", "two"))
	ticket, err := q.StartReplay(family.ID)
	if err != nil {
		t.Fatalf("StartReplay failed: %v", err)
	}
	if _, err := q.RecordReplayResult(family.ID, ticket.AttemptNo, false, "still broken"); err != nil {
		t.Fatalf("RecordReplayResult failed: %v", err)
	}
	data, err := q.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newQuarantine(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	got, ok := restored.Family(family.ID)
	if !ok {
		t.Fatalf("family %s missing after restore", family.ID)
	}
	if got.State != impl.FamilyStateQuarantined || got.ReplayCount != 1 || len(got.Attempts) != 3 {
		t.Fatalf("restored family = %+v, want quarantined with replay count 1 and 3 attempts", got)
	}
	if got.Attempts[2].AttemptNo != 3 || got.Attempts[2].ReplayOf != 2 || got.Attempts[2].Status != impl.AttemptStateFailed {
		t.Fatalf("restored replay attempt = %+v", got.Attempts[2])
	}
	next := mustQuarantine(t, restored, jobReport("job-9", "render", "encode", "new fingerprint"))
	if next.ID == family.ID {
		t.Fatalf("new family reused restored identifier %s", family.ID)
	}
	if err := restored.Restore([]byte(`{"families":[`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	kept, ok := restored.Family(family.ID)
	if !ok || len(kept.Attempts) != 3 {
		t.Fatalf("family after malformed restore = %+v, %v", kept, ok)
	}
}

func TestAttemptsReturnOrderedCopies(t *testing.T) {
	q := newQuarantine(impl.QuarantineConfig{MaxFamilies: 4, MaxAttemptsPerFamily: 6, MaxReplaysPerFamily: 2})
	family := mustQuarantine(t, q, jobReport("job-1", "transport", "fetch", "one"))
	mustQuarantine(t, q, jobReport("job-2", "transport", "fetch", "two"))
	ticket, err := q.StartReplay(family.ID)
	if err != nil {
		t.Fatalf("StartReplay failed: %v", err)
	}
	if _, err := q.RecordReplayResult(family.ID, ticket.AttemptNo, false, "three"); err != nil {
		t.Fatalf("RecordReplayResult failed: %v", err)
	}

	attempts, err := q.Attempts(family.ID)
	if err != nil {
		t.Fatalf("Attempts failed: %v", err)
	}
	if len(attempts) != 3 {
		t.Fatalf("attempt count = %d, want 3", len(attempts))
	}
	for i, attempt := range attempts {
		if attempt.AttemptNo != i+1 {
			t.Fatalf("attempt %d number = %d, want %d", i, attempt.AttemptNo, i+1)
		}
	}
	attempts[0].Message = "tampered"
	attempts[0].Status = impl.AttemptStateSucceeded
	again, err := q.Attempts(family.ID)
	if err != nil {
		t.Fatalf("second Attempts failed: %v", err)
	}
	if again[0].Message != "one" || again[0].Status != impl.AttemptStateArchived {
		t.Fatalf("history mutated through returned slice: %+v", again[0])
	}
	snapshotFamily, ok := q.Family(family.ID)
	if !ok {
		t.Fatalf("family %s missing", family.ID)
	}
	snapshotFamily.Attempts[0].Message = "tampered"
	third, err := q.Attempts(family.ID)
	if err != nil {
		t.Fatalf("third Attempts failed: %v", err)
	}
	if third[0].Message != "one" {
		t.Fatalf("history mutated through family copy: %+v", third[0])
	}
}
