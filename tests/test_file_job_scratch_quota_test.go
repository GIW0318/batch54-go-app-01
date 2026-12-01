package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-file-08"
)

var scratchBase = time.Date(2026, 3, 4, 9, 0, 0, 0, time.UTC)

func newScratchManager() *impl.FileJobScratchQuota {
	return impl.NewFileJobScratchQuota(impl.ScratchConfig{
		MaxJobs:         2,
		ArtifactQuota:   5,
		DiagnosticMax:   2,
		DiagnosticBytes: 1000,
		OrphanAfter:     30 * time.Minute,
	})
}

func openJobScratch(t *testing.T, m *impl.FileJobScratchQuota, jobID string) impl.JobScratch {
	t.Helper()
	scratch, err := m.OpenScratch(jobID)
	if err != nil {
		t.Fatalf("OpenScratch(%q) failed: %v", jobID, err)
	}
	return scratch
}

func registerScratchArtifact(t *testing.T, m *impl.FileJobScratchQuota, jobID, name, role string, bytes int64) impl.ScratchArtifact {
	t.Helper()
	artifact, err := m.RegisterArtifact(jobID, name, role, bytes)
	if err != nil {
		t.Fatalf("RegisterArtifact(%q,%q,%q,%d) failed: %v", jobID, name, role, bytes, err)
	}
	return artifact
}

func TestOpenScratchCreatesOpenArea(t *testing.T) {
	m := newScratchManager()
	m.SetNow(scratchBase)

	if _, err := m.OpenScratch("  "); !errors.Is(err, impl.ErrInvalidJobID) {
		t.Fatalf("blank OpenScratch error = %v, want ErrInvalidJobID", err)
	}
	scratch := openJobScratch(t, m, "job-1")
	if scratch.State != impl.ScratchStateOpen {
		t.Fatalf("new scratch state = %q, want %q", scratch.State, impl.ScratchStateOpen)
	}
	if scratch.Used != 0 {
		t.Fatalf("new scratch used = %d, want 0", scratch.Used)
	}
	if !scratch.CreatedAt.Equal(scratchBase) {
		t.Fatalf("scratch created at = %v, want %v", scratch.CreatedAt, scratchBase)
	}
	if _, err := m.OpenScratch("job-1"); !errors.Is(err, impl.ErrScratchExists) {
		t.Fatalf("duplicate OpenScratch error = %v, want ErrScratchExists", err)
	}
	quota, err := m.Quota("job-1")
	if err != nil {
		t.Fatalf("Quota(job-1) failed: %v", err)
	}
	if quota.Limit != 5 || quota.Used != 0 || quota.Remaining != 5 || quota.State != impl.ScratchStateOpen {
		t.Fatalf("quota = %+v, want limit 5 used 0 remaining 5 open", quota)
	}
}

func TestOpenScratchLimit(t *testing.T) {
	m := impl.NewFileJobScratchQuota(impl.ScratchConfig{
		MaxJobs:         1,
		ArtifactQuota:   3,
		DiagnosticMax:   1,
		DiagnosticBytes: 100,
		OrphanAfter:     30 * time.Minute,
	})
	m.SetNow(scratchBase)
	openJobScratch(t, m, "job-1")
	if _, err := m.OpenScratch("job-2"); !errors.Is(err, impl.ErrScratchLimit) {
		t.Fatalf("second OpenScratch error = %v, want ErrScratchLimit", err)
	}
	if _, err := m.FinishScratch("job-1"); err != nil {
		t.Fatalf("FinishScratch(job-1) failed: %v", err)
	}
	openJobScratch(t, m, "job-2")
	if _, err := m.OpenScratch("job-1"); !errors.Is(err, impl.ErrScratchExists) {
		t.Fatalf("reopen finished job error = %v, want ErrScratchExists", err)
	}
}

func TestRegisterArtifactConsumesQuota(t *testing.T) {
	m := newScratchManager()
	m.SetNow(scratchBase)
	openJobScratch(t, m, "job-1")

	artifact := registerScratchArtifact(t, m, "job-1", "part-1.tmp", impl.ArtifactRoleIntermediate, 10)
	if artifact.Name != "part-1.tmp" || artifact.Role != impl.ArtifactRoleIntermediate {
		t.Fatalf("artifact = %+v, want part-1.tmp intermediate", artifact)
	}
	if artifact.State != impl.ArtifactStateWritten || artifact.Bytes != 10 {
		t.Fatalf("artifact state/bytes = %+v, want written 10", artifact)
	}
	if !artifact.CreatedAt.Equal(scratchBase) {
		t.Fatalf("artifact created at = %v, want %v", artifact.CreatedAt, scratchBase)
	}
	quota, err := m.Quota("job-1")
	if err != nil {
		t.Fatalf("Quota(job-1) failed: %v", err)
	}
	if quota.Used != 1 || quota.Remaining != 4 {
		t.Fatalf("quota after register = %+v, want used 1 remaining 4", quota)
	}
	if artifacts := m.Artifacts("job-1"); len(artifacts) != 1 || artifacts[0].Name != "part-1.tmp" {
		t.Fatalf("artifacts = %+v, want one part-1.tmp", artifacts)
	}
}

func TestRegisterRejectsBeyondQuota(t *testing.T) {
	m := impl.NewFileJobScratchQuota(impl.ScratchConfig{
		MaxJobs:         1,
		ArtifactQuota:   1,
		DiagnosticMax:   1,
		DiagnosticBytes: 100,
		OrphanAfter:     30 * time.Minute,
	})
	m.SetNow(scratchBase)
	openJobScratch(t, m, "job-1")
	registerScratchArtifact(t, m, "job-1", "keep.bin", impl.ArtifactRoleIntermediate, 5)

	if _, err := m.RegisterArtifact("job-1", "extra.bin", impl.ArtifactRoleIntermediate, 5); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("register beyond quota error = %v, want ErrQuotaExceeded", err)
	}
	artifacts := m.Artifacts("job-1")
	if len(artifacts) != 1 || artifacts[0].Name != "keep.bin" || artifacts[0].State != impl.ArtifactStateWritten {
		t.Fatalf("artifacts after rejected register = %+v, want keep.bin readable", artifacts)
	}
	quota, err := m.Quota("job-1")
	if err != nil {
		t.Fatalf("Quota(job-1) failed: %v", err)
	}
	if quota.Used != 1 || quota.Remaining != 0 {
		t.Fatalf("quota after rejected register = %+v, want used 1 remaining 0", quota)
	}
}

func TestRegisterValidatesRoleAndName(t *testing.T) {
	m := newScratchManager()
	m.SetNow(scratchBase)
	openJobScratch(t, m, "job-1")

	if _, err := m.RegisterArtifact("job-1", "a.bin", "temp", 1); !errors.Is(err, impl.ErrInvalidRole) {
		t.Fatalf("invalid role error = %v, want ErrInvalidRole", err)
	}
	if _, err := m.RegisterArtifact("job-1", "  ", impl.ArtifactRoleIntermediate, 1); !errors.Is(err, impl.ErrInvalidArtifact) {
		t.Fatalf("blank name error = %v, want ErrInvalidArtifact", err)
	}
	if _, err := m.RegisterArtifact("job-1", "a.bin", impl.ArtifactRoleIntermediate, -1); !errors.Is(err, impl.ErrInvalidArtifact) {
		t.Fatalf("negative bytes error = %v, want ErrInvalidArtifact", err)
	}
	registerScratchArtifact(t, m, "job-1", "a.bin", impl.ArtifactRoleIntermediate, 1)
	if _, err := m.RegisterArtifact("job-1", "a.bin", impl.ArtifactRoleOutput, 1); !errors.Is(err, impl.ErrArtifactExists) {
		t.Fatalf("duplicate name error = %v, want ErrArtifactExists", err)
	}
	if _, err := m.RegisterArtifact("job-404", "b.bin", impl.ArtifactRoleOutput, 1); !errors.Is(err, impl.ErrScratchNotFound) {
		t.Fatalf("unknown job error = %v, want ErrScratchNotFound", err)
	}
}

func TestMarkRoleChangesArtifact(t *testing.T) {
	m := newScratchManager()
	m.SetNow(scratchBase)
	openJobScratch(t, m, "job-1")
	registerScratchArtifact(t, m, "job-1", "candidate.bin", impl.ArtifactRoleIntermediate, 10)

	updated, err := m.MarkRole("job-1", "candidate.bin", impl.ArtifactRoleOutput)
	if err != nil {
		t.Fatalf("MarkRole failed: %v", err)
	}
	if updated.Role != impl.ArtifactRoleOutput || updated.State != impl.ArtifactStateWritten {
		t.Fatalf("updated artifact = %+v, want output and written", updated)
	}
	if _, err := m.MarkRole("job-1", "missing.bin", impl.ArtifactRoleOutput); !errors.Is(err, impl.ErrArtifactMissing) {
		t.Fatalf("MarkRole missing error = %v, want ErrArtifactMissing", err)
	}
	if _, err := m.MarkRole("job-1", "candidate.bin", "temp"); !errors.Is(err, impl.ErrInvalidRole) {
		t.Fatalf("MarkRole invalid role error = %v, want ErrInvalidRole", err)
	}
}

func TestPromoteOutputsOnlyPromotesOutputRole(t *testing.T) {
	m := newScratchManager()
	m.SetNow(scratchBase)
	openJobScratch(t, m, "job-1")
	registerScratchArtifact(t, m, "job-1", "result.bin", impl.ArtifactRoleOutput, 100)
	registerScratchArtifact(t, m, "job-1", "scratch.bin", impl.ArtifactRoleIntermediate, 10)

	report, err := m.PromoteOutputs("job-1")
	if err != nil {
		t.Fatalf("PromoteOutputs failed: %v", err)
	}
	if len(report.Promoted) != 1 || report.Promoted[0] != "result.bin" {
		t.Fatalf("promoted = %v, want [result.bin]", report.Promoted)
	}
	if len(report.Deleted) != 0 {
		t.Fatalf("deleted during promote = %v, want none", report.Deleted)
	}
	if report.Released != 0 {
		t.Fatalf("released during promote = %d, want 0", report.Released)
	}
	artifacts := m.Artifacts("job-1")
	if artifacts[0].State != impl.ArtifactStatePromoted {
		t.Fatalf("output state = %q, want %q", artifacts[0].State, impl.ArtifactStatePromoted)
	}
	if artifacts[1].State != impl.ArtifactStateWritten {
		t.Fatalf("intermediate state = %q, want %q", artifacts[1].State, impl.ArtifactStateWritten)
	}
	if quota, err := m.Quota("job-1"); err != nil || quota.Used != 2 {
		t.Fatalf("quota after promote = %+v err %v, want used 2", quota, err)
	}
}

func TestFinishScratchPromotesOutputAndDeletesIntermediate(t *testing.T) {
	m := newScratchManager()
	m.SetNow(scratchBase)
	openJobScratch(t, m, "job-1")
	registerScratchArtifact(t, m, "job-1", "i-1.tmp", impl.ArtifactRoleIntermediate, 10)
	registerScratchArtifact(t, m, "job-1", "i-2.tmp", impl.ArtifactRoleIntermediate, 10)
	registerScratchArtifact(t, m, "job-1", "o-1.bin", impl.ArtifactRoleOutput, 100)

	report, err := m.FinishScratch("job-1")
	if err != nil {
		t.Fatalf("FinishScratch failed: %v", err)
	}
	if report.State != impl.ScratchStatePromoted {
		t.Fatalf("finish state = %q, want %q", report.State, impl.ScratchStatePromoted)
	}
	if len(report.Promoted) != 1 || report.Promoted[0] != "o-1.bin" {
		t.Fatalf("promoted = %v, want [o-1.bin]", report.Promoted)
	}
	if len(report.Deleted) != 2 || report.Deleted[0] != "i-1.tmp" || report.Deleted[1] != "i-2.tmp" {
		t.Fatalf("deleted = %v, want [i-1.tmp i-2.tmp]", report.Deleted)
	}
	if report.Released != 3 {
		t.Fatalf("released = %d, want 3", report.Released)
	}
	quota, err := m.Quota("job-1")
	if err != nil {
		t.Fatalf("Quota(job-1) failed: %v", err)
	}
	if quota.Used != 0 || quota.Remaining != 5 || quota.State != impl.ScratchStatePromoted {
		t.Fatalf("quota after finish = %+v, want used 0 remaining 5 promoted", quota)
	}
	artifacts := m.Artifacts("job-1")
	if artifacts[0].State != impl.ArtifactStateDeleted || artifacts[1].State != impl.ArtifactStateDeleted {
		t.Fatalf("intermediate states = %+v, want deleted", artifacts)
	}
	if artifacts[2].State != impl.ArtifactStatePromoted {
		t.Fatalf("output state = %+v, want promoted", artifacts[2])
	}
}

func TestFinishScratchWithoutOutputsCleans(t *testing.T) {
	m := newScratchManager()
	m.SetNow(scratchBase)
	openJobScratch(t, m, "job-1")
	registerScratchArtifact(t, m, "job-1", "i-1.tmp", impl.ArtifactRoleIntermediate, 10)
	registerScratchArtifact(t, m, "job-1", "i-2.tmp", impl.ArtifactRoleIntermediate, 10)

	report, err := m.FinishScratch("job-1")
	if err != nil {
		t.Fatalf("FinishScratch failed: %v", err)
	}
	if report.State != impl.ScratchStateCleaned {
		t.Fatalf("finish state = %q, want %q", report.State, impl.ScratchStateCleaned)
	}
	if len(report.Promoted) != 0 {
		t.Fatalf("promoted = %v, want none", report.Promoted)
	}
	if len(report.Deleted) != 2 || report.Released != 2 {
		t.Fatalf("report = %+v, want two deleted and released 2", report)
	}
	if quota, err := m.Quota("job-1"); err != nil || quota.Used != 0 || quota.State != impl.ScratchStateCleaned {
		t.Fatalf("quota after clean = %+v err %v", quota, err)
	}
}

func TestDiagnosticRetentionBounded(t *testing.T) {
	m := impl.NewFileJobScratchQuota(impl.ScratchConfig{
		MaxJobs:         1,
		ArtifactQuota:   10,
		DiagnosticMax:   3,
		DiagnosticBytes: 1000,
		OrphanAfter:     30 * time.Minute,
	})
	m.SetNow(scratchBase)
	openJobScratch(t, m, "job-1")
	for _, name := range []string{"d-1.log", "d-2.log", "d-3.log", "d-4.log", "d-5.log"} {
		registerScratchArtifact(t, m, "job-1", name, impl.ArtifactRoleDiagnostic, 400)
	}

	report, err := m.FinishScratch("job-1")
	if err != nil {
		t.Fatalf("FinishScratch failed: %v", err)
	}
	if len(report.Retained) != 2 || report.Retained[0] != "d-4.log" || report.Retained[1] != "d-5.log" {
		t.Fatalf("retained = %v, want [d-4.log d-5.log]", report.Retained)
	}
	if len(report.Deleted) != 3 || report.Deleted[0] != "d-1.log" || report.Deleted[2] != "d-3.log" {
		t.Fatalf("deleted = %v, want [d-1.log d-2.log d-3.log]", report.Deleted)
	}
	artifacts := m.Artifacts("job-1")
	for i, artifact := range artifacts {
		want := impl.ArtifactStateDeleted
		if artifact.Name == "d-4.log" || artifact.Name == "d-5.log" {
			want = impl.ArtifactStateRetained
		}
		if artifact.State != want {
			t.Fatalf("artifact %d (%s) state = %q, want %q", i, artifact.Name, artifact.State, want)
		}
	}
	if quota, err := m.Quota("job-1"); err != nil || quota.Used != 0 {
		t.Fatalf("quota after diagnostics finish = %+v err %v, want used 0", quota, err)
	}
}

func TestFinishScratchIsIdempotent(t *testing.T) {
	m := newScratchManager()
	m.SetNow(scratchBase)
	openJobScratch(t, m, "job-1")
	registerScratchArtifact(t, m, "job-1", "o-1.bin", impl.ArtifactRoleOutput, 100)
	registerScratchArtifact(t, m, "job-1", "i-1.tmp", impl.ArtifactRoleIntermediate, 10)
	if _, err := m.FinishScratch("job-1"); err != nil {
		t.Fatalf("first FinishScratch failed: %v", err)
	}

	if _, err := m.FinishScratch("job-1"); !errors.Is(err, impl.ErrScratchFinished) {
		t.Fatalf("second FinishScratch error = %v, want ErrScratchFinished", err)
	}
	artifacts := m.Artifacts("job-1")
	if artifacts[0].State != impl.ArtifactStatePromoted || artifacts[1].State != impl.ArtifactStateDeleted {
		t.Fatalf("artifacts after second finish = %+v, want promoted and deleted", artifacts)
	}
	if quota, err := m.Quota("job-1"); err != nil || quota.Used != 0 {
		t.Fatalf("quota after second finish = %+v err %v, want used 0", quota, err)
	}
}

func TestClaimOrphanRequiresOrphanState(t *testing.T) {
	m := newScratchManager()
	m.SetNow(scratchBase)
	openJobScratch(t, m, "job-1")
	registerScratchArtifact(t, m, "job-1", "part.tmp", impl.ArtifactRoleIntermediate, 10)

	m.SetNow(scratchBase.Add(29 * time.Minute))
	if marked := m.MarkOrphans(); len(marked) != 0 {
		t.Fatalf("MarkOrphans before limit = %+v, want none", marked)
	}
	m.SetNow(scratchBase.Add(31 * time.Minute))
	marked := m.MarkOrphans()
	if len(marked) != 1 || marked[0].JobID != "job-1" {
		t.Fatalf("marked orphans = %+v, want job-1", marked)
	}
	if marked[0].State != impl.ScratchStateOrphaned || !marked[0].Orphaned {
		t.Fatalf("orphan record = %+v, want orphaned", marked[0])
	}
	claimed, err := m.ClaimOrphan("job-1", "ops-team")
	if err != nil {
		t.Fatalf("ClaimOrphan failed: %v", err)
	}
	if claimed.State != impl.ScratchStateOpen || claimed.Claimant != "ops-team" || claimed.Orphaned {
		t.Fatalf("claimed scratch = %+v, want open with claimant", claimed)
	}
	openJobScratch(t, m, "job-2")
	if _, err := m.ClaimOrphan("job-2", "ops-team"); !errors.Is(err, impl.ErrScratchNotOrphan) {
		t.Fatalf("ClaimOrphan on open scratch error = %v, want ErrScratchNotOrphan", err)
	}
	if _, err := m.ClaimOrphan("job-404", "ops-team"); !errors.Is(err, impl.ErrScratchNotFound) {
		t.Fatalf("unknown ClaimOrphan error = %v, want ErrScratchNotFound", err)
	}
	if artifacts := m.Artifacts("job-1"); len(artifacts) != 1 || artifacts[0].State != impl.ArtifactStateWritten {
		t.Fatalf("artifacts after claim = %+v, want part.tmp intact", artifacts)
	}
}

func TestExpireOrphansClearsAndReleasesQuota(t *testing.T) {
	m := newScratchManager()
	m.SetNow(scratchBase)
	openJobScratch(t, m, "job-1")
	openJobScratch(t, m, "job-2")
	registerScratchArtifact(t, m, "job-1", "a-1.tmp", impl.ArtifactRoleIntermediate, 10)
	registerScratchArtifact(t, m, "job-2", "a-2.tmp", impl.ArtifactRoleIntermediate, 10)
	m.SetNow(scratchBase.Add(31 * time.Minute))
	if marked := m.MarkOrphans(); len(marked) != 2 {
		t.Fatalf("marked orphans = %+v, want two", marked)
	}
	if _, err := m.ClaimOrphan("job-2", "  "); !errors.Is(err, impl.ErrInvalidClaimant) {
		t.Fatalf("blank claimant error = %v, want ErrInvalidClaimant", err)
	}
	if _, err := m.ClaimOrphan("job-1", "ops-team"); err != nil {
		t.Fatalf("ClaimOrphan(job-1) failed: %v", err)
	}

	expired := m.ExpireOrphans()
	if len(expired) != 1 || expired[0].JobID != "job-2" {
		t.Fatalf("expired = %+v, want only job-2", expired)
	}
	if expired[0].State != impl.ScratchStateExpired {
		t.Fatalf("expired scratch state = %q, want %q", expired[0].State, impl.ScratchStateExpired)
	}
	quota, err := m.Quota("job-2")
	if err != nil {
		t.Fatalf("Quota(job-2) failed: %v", err)
	}
	if quota.Used != 0 || quota.Remaining != 5 || quota.State != impl.ScratchStateExpired {
		t.Fatalf("quota after expire = %+v, want used 0 remaining 5 expired", quota)
	}
	if artifacts := m.Artifacts("job-2"); len(artifacts) != 1 || artifacts[0].State != impl.ArtifactStateDeleted {
		t.Fatalf("artifacts after expire = %+v, want a-2.tmp deleted", artifacts)
	}
	if artifacts := m.Artifacts("job-1"); len(artifacts) != 1 || artifacts[0].State != impl.ArtifactStateWritten {
		t.Fatalf("claimed artifacts = %+v, want a-1.tmp written", artifacts)
	}
	if _, err := m.ClaimOrphan("job-2", "ops-team"); !errors.Is(err, impl.ErrScratchFinished) {
		t.Fatalf("claim expired scratch error = %v, want ErrScratchFinished", err)
	}
	openJobScratch(t, m, "job-3")
}

func TestSnapshotRestoreKeepsRolesAndQuota(t *testing.T) {
	m := newScratchManager()
	m.SetNow(scratchBase)
	openJobScratch(t, m, "job-1")
	registerScratchArtifact(t, m, "job-1", "i-1.tmp", impl.ArtifactRoleIntermediate, 10)
	registerScratchArtifact(t, m, "job-1", "o-1.bin", impl.ArtifactRoleOutput, 100)
	if _, err := m.FinishScratch("job-1"); err != nil {
		t.Fatalf("FinishScratch failed: %v", err)
	}

	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newScratchManager()
	restored.SetNow(scratchBase)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	quota, err := restored.Quota("job-1")
	if err != nil {
		t.Fatalf("restored Quota failed: %v", err)
	}
	if quota.State != impl.ScratchStatePromoted || quota.Used != 0 || quota.Remaining != 5 {
		t.Fatalf("restored quota = %+v, want promoted used 0 remaining 5", quota)
	}
	artifacts := restored.Artifacts("job-1")
	if len(artifacts) != 2 || artifacts[0].State != impl.ArtifactStateDeleted || artifacts[1].State != impl.ArtifactStatePromoted {
		t.Fatalf("restored artifacts = %+v, want deleted intermediate and promoted output", artifacts)
	}
	if _, err := restored.FinishScratch("job-1"); !errors.Is(err, impl.ErrScratchFinished) {
		t.Fatalf("finish after restore error = %v, want ErrScratchFinished", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	m := newScratchManager()
	m.SetNow(scratchBase)
	openJobScratch(t, m, "job-1")
	registerScratchArtifact(t, m, "job-1", "part.tmp", impl.ArtifactRoleIntermediate, 10)

	if err := m.Restore([]byte(`{"jobs":[{"job_id":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	quota, err := m.Quota("job-1")
	if err != nil {
		t.Fatalf("Quota after malformed restore failed: %v", err)
	}
	if quota.Used != 1 || quota.State != impl.ScratchStateOpen {
		t.Fatalf("quota after malformed restore = %+v, want open used 1", quota)
	}
	if artifacts := m.Artifacts("job-1"); len(artifacts) != 1 || artifacts[0].Name != "part.tmp" {
		t.Fatalf("artifacts after malformed restore = %+v, want part.tmp", artifacts)
	}
}
