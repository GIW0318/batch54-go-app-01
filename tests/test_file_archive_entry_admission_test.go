package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-file-03"
)

var admissionBaseTime = time.Date(2026, 6, 2, 10, 5, 0, 0, time.UTC)

func newAdmission() *impl.FileArchiveEntryAdmission {
	return impl.NewFileArchiveEntryAdmission(impl.AdmissionConfig{
		MaxJobEntries: 16,
		MaxJobBytes:   64 << 10,
		MaxPathDepth:  6,
	})
}

func createExpandingJob(t *testing.T, f *impl.FileArchiveEntryAdmission, jobID string, entries int, bytes int64, depth int) {
	t.Helper()
	if _, err := f.CreateJob(jobID, "assets.zip", entries); err != nil {
		t.Fatalf("CreateJob(%q) failed: %v", jobID, err)
	}
	job, err := f.DeclareBudget(jobID, entries, bytes, depth)
	if err != nil {
		t.Fatalf("DeclareBudget(%q) failed: %v", jobID, err)
	}
	if job.State != impl.JobStateExpanding {
		t.Fatalf("job state after budget = %q, want expanding", job.State)
	}
}

func admitArchiveEntry(t *testing.T, f *impl.FileArchiveEntryAdmission, jobID, entryID, path string, size int64) impl.AdmissionEntry {
	t.Helper()
	entry, err := f.AdmitEntry(jobID, impl.EntrySpec{EntryID: entryID, Path: path, DeclaredBytes: size})
	if err != nil {
		t.Fatalf("AdmitEntry(%q,%q) failed: %v", jobID, entryID, err)
	}
	return entry
}

func writeArchiveEntry(t *testing.T, f *impl.FileArchiveEntryAdmission, jobID, entryID string, size int64) impl.AdmissionEntry {
	t.Helper()
	entry, err := f.MarkWritten(jobID, entryID, size)
	if err != nil {
		t.Fatalf("MarkWritten(%q,%q) failed: %v", jobID, entryID, err)
	}
	return entry
}

func commitArchiveEntry(t *testing.T, f *impl.FileArchiveEntryAdmission, jobID, entryID string) impl.AdmissionEntry {
	t.Helper()
	entry, err := f.CommitEntry(jobID, entryID)
	if err != nil {
		t.Fatalf("CommitEntry(%q,%q) failed: %v", jobID, entryID, err)
	}
	return entry
}

func requireUsage(t *testing.T, f *impl.FileArchiveEntryAdmission, jobID string, entries int, bytes int64) {
	t.Helper()
	usage, err := f.BudgetUsage(jobID)
	if err != nil {
		t.Fatalf("BudgetUsage(%q) failed: %v", jobID, err)
	}
	if usage.ReservedEntries != entries || usage.ReservedBytes != bytes {
		t.Fatalf("usage = %+v, want %d entries and %d bytes", usage, entries, bytes)
	}
}

func TestCreateJobStartsPlanning(t *testing.T) {
	f := newAdmission()
	f.SetNow(admissionBaseTime)

	job, err := f.CreateJob("job-1", "assets.zip", 3)
	if err != nil {
		t.Fatalf("CreateJob(job-1) failed: %v", err)
	}
	if job.State != impl.JobStatePlanning {
		t.Fatalf("new job state = %q, want planning", job.State)
	}
	if job.DeclaredEntries != 3 {
		t.Fatalf("declared entries = %d, want 3", job.DeclaredEntries)
	}
	if _, ok := f.JobState("job-1"); !ok {
		t.Fatal("JobState(job-1) missing after CreateJob")
	}
	if _, err := f.CreateJob("job-1", "other.zip", 1); !errors.Is(err, impl.ErrJobExists) {
		t.Fatalf("duplicate job error = %v, want ErrJobExists", err)
	}
	if _, err := f.CreateJob("   ", "assets.zip", 1); !errors.Is(err, impl.ErrInvalidJobID) {
		t.Fatalf("blank job error = %v, want ErrInvalidJobID", err)
	}
}

func TestDeclareBudgetValidates(t *testing.T) {
	f := newAdmission()
	f.SetNow(admissionBaseTime)
	if _, err := f.CreateJob("job-1", "assets.zip", 2); err != nil {
		t.Fatalf("CreateJob(job-1) failed: %v", err)
	}

	if _, err := f.DeclareBudget("job-1", 0, 100, 2); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("zero entries budget error = %v, want ErrInvalidBudget", err)
	}
	if _, err := f.DeclareBudget("job-1", 2, 0, 2); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("zero bytes budget error = %v, want ErrInvalidBudget", err)
	}
	if _, err := f.DeclareBudget("job-1", 2, 100, 0); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("zero depth budget error = %v, want ErrInvalidBudget", err)
	}
	if _, err := f.DeclareBudget("job-1", 32, 100, 2); !errors.Is(err, impl.ErrBudgetExceedsLimit) {
		t.Fatalf("entry budget over hard cap error = %v, want ErrBudgetExceedsLimit", err)
	}
	if _, err := f.DeclareBudget("job-1", 2, 128<<10, 2); !errors.Is(err, impl.ErrBudgetExceedsLimit) {
		t.Fatalf("byte budget over hard cap error = %v, want ErrBudgetExceedsLimit", err)
	}
	job, err := f.DeclareBudget("job-1", 2, 1000, 4)
	if err != nil {
		t.Fatalf("valid DeclareBudget failed: %v", err)
	}
	if job.State != impl.JobStateExpanding {
		t.Fatalf("job state = %q, want expanding", job.State)
	}
	if _, err := f.DeclareBudget("job-1", 2, 1000, 4); !errors.Is(err, impl.ErrJobState) {
		t.Fatalf("second budget declaration error = %v, want ErrJobState", err)
	}
}

func TestAdmitReservesBudget(t *testing.T) {
	f := newAdmission()
	f.SetNow(admissionBaseTime)
	createExpandingJob(t, f, "job-1", 2, 1000, 4)

	first := admitArchiveEntry(t, f, "job-1", "e1", "docs/readme.txt", 300)
	if first.State != impl.EntryStateAdmitted {
		t.Fatalf("admitted entry state = %q, want admitted", first.State)
	}
	if first.ReservedBytes != 300 || first.Visible {
		t.Fatalf("admitted entry = %+v, want 300 reserved and invisible", first)
	}
	second := admitArchiveEntry(t, f, "job-1", "e2", "img/logo.png", 400)
	if second.State != impl.EntryStateAdmitted {
		t.Fatalf("second entry state = %q, want admitted", second.State)
	}
	requireUsage(t, f, "job-1", 2, 700)
}

func TestEntryBudgetRejectsThird(t *testing.T) {
	f := newAdmission()
	f.SetNow(admissionBaseTime)
	createExpandingJob(t, f, "job-1", 2, 1000, 4)
	admitArchiveEntry(t, f, "job-1", "e1", "a.txt", 100)
	admitArchiveEntry(t, f, "job-1", "e2", "b.txt", 100)

	if _, err := f.AdmitEntry("job-1", impl.EntrySpec{EntryID: "e3", Path: "c.txt", DeclaredBytes: 100}); !errors.Is(err, impl.ErrEntryBudget) {
		t.Fatalf("third entry error = %v, want ErrEntryBudget", err)
	}
	requireUsage(t, f, "job-1", 2, 200)
	job, ok := f.JobState("job-1")
	if !ok || job.Failed != 1 {
		t.Fatalf("job after rejected entry = %+v, want one failure", job)
	}
}

func TestByteBudgetRejects(t *testing.T) {
	f := newAdmission()
	f.SetNow(admissionBaseTime)
	createExpandingJob(t, f, "job-1", 2, 500, 4)
	admitArchiveEntry(t, f, "job-1", "e1", "a.bin", 300)

	if _, err := f.AdmitEntry("job-1", impl.EntrySpec{EntryID: "e2", Path: "b.bin", DeclaredBytes: 300}); !errors.Is(err, impl.ErrByteBudget) {
		t.Fatalf("oversized second entry error = %v, want ErrByteBudget", err)
	}
	requireUsage(t, f, "job-1", 1, 300)
}

func TestMarkWrittenMakesVisible(t *testing.T) {
	f := newAdmission()
	f.SetNow(admissionBaseTime)
	createExpandingJob(t, f, "job-1", 2, 1000, 4)
	admitArchiveEntry(t, f, "job-1", "e1", "docs/report.pdf", 400)

	written := writeArchiveEntry(t, f, "job-1", "e1", 350)
	if written.State != impl.EntryStateWritten {
		t.Fatalf("written entry state = %q, want written", written.State)
	}
	if !written.Visible {
		t.Fatal("written entry is not visible")
	}
	if written.WrittenBytes != 350 {
		t.Fatalf("written bytes = %d, want 350", written.WrittenBytes)
	}
	requireUsage(t, f, "job-1", 1, 400)
}

func TestCommitMakesFinal(t *testing.T) {
	f := newAdmission()
	f.SetNow(admissionBaseTime)
	createExpandingJob(t, f, "job-1", 2, 1000, 4)
	admitArchiveEntry(t, f, "job-1", "e1", "docs/report.pdf", 400)
	writeArchiveEntry(t, f, "job-1", "e1", 400)

	committed := commitArchiveEntry(t, f, "job-1", "e1")
	if committed.State != impl.EntryStateCommitted || !committed.Visible {
		t.Fatalf("committed entry = %+v, want committed and visible", committed)
	}
	if _, err := f.RollbackEntry("job-1", "e1", "late failure"); !errors.Is(err, impl.ErrCommittedEntry) {
		t.Fatalf("rollback of committed entry error = %v, want ErrCommittedEntry", err)
	}
	entries, err := f.ListEntries("job-1")
	if err != nil {
		t.Fatalf("ListEntries(job-1) failed: %v", err)
	}
	if len(entries) != 1 || entries[0].State != impl.EntryStateCommitted {
		t.Fatalf("entries after rejected rollback = %+v, want one committed entry", entries)
	}
}

func TestRollbackReturnsBudgetOnce(t *testing.T) {
	f := newAdmission()
	f.SetNow(admissionBaseTime)
	createExpandingJob(t, f, "job-1", 2, 1000, 4)
	admitArchiveEntry(t, f, "job-1", "e1", "broken.bin", 400)

	rolled, err := f.RollbackEntry("job-1", "e1", "checksum mismatch")
	if err != nil {
		t.Fatalf("RollbackEntry(e1) failed: %v", err)
	}
	if rolled.State != impl.EntryStateRolledBack || rolled.Visible {
		t.Fatalf("rolled back entry = %+v, want rolled_back and invisible", rolled)
	}
	requireUsage(t, f, "job-1", 0, 0)
	if _, err := f.RollbackEntry("job-1", "e1", "again"); !errors.Is(err, impl.ErrEntryState) {
		t.Fatalf("second rollback error = %v, want ErrEntryState", err)
	}
	admitArchiveEntry(t, f, "job-1", "e2", "replacement.bin", 400)
	requireUsage(t, f, "job-1", 1, 400)
}

func TestMarkWrittenRejectsTraversal(t *testing.T) {
	f := newAdmission()
	f.SetNow(admissionBaseTime)
	createExpandingJob(t, f, "job-1", 2, 1000, 4)
	admitArchiveEntry(t, f, "job-1", "e1", "../escape.txt", 200)

	if _, err := f.MarkWritten("job-1", "e1", 200); !errors.Is(err, impl.ErrPathEscape) {
		t.Fatalf("traversal write error = %v, want ErrPathEscape", err)
	}
	entries, err := f.ListEntries("job-1")
	if err != nil {
		t.Fatalf("ListEntries(job-1) failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Visible || entries[0].State != impl.EntryStateAdmitted {
		t.Fatalf("entry after rejected write = %+v, want admitted and invisible", entries)
	}
	if _, err := f.RollbackEntry("job-1", "e1", "path escape"); err != nil {
		t.Fatalf("RollbackEntry after path escape failed: %v", err)
	}
	report, err := f.FinishJob("job-1", false)
	if err != nil {
		t.Fatalf("FinishJob failed: %v", err)
	}
	if report.State != impl.JobStatePartiallyCompleted {
		t.Fatalf("report state = %q, want partially_completed", report.State)
	}
	if len(report.Failed) != 1 || report.Failed[0] != "e1" {
		t.Fatalf("failed list = %v, want [e1]", report.Failed)
	}
}

func TestDepthCapRejected(t *testing.T) {
	f := newAdmission()
	f.SetNow(admissionBaseTime)
	createExpandingJob(t, f, "job-1", 2, 1000, 2)
	admitArchiveEntry(t, f, "job-1", "e1", "a/b", 100)

	if _, err := f.AdmitEntry("job-1", impl.EntrySpec{EntryID: "e2", Path: "a/b/c", DeclaredBytes: 100}); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("deep path error = %v, want ErrDepthExceeded", err)
	}
	requireUsage(t, f, "job-1", 1, 100)
}

func TestFinishJobPartiallyCompleted(t *testing.T) {
	f := newAdmission()
	f.SetNow(admissionBaseTime)
	createExpandingJob(t, f, "job-1", 2, 1000, 4)
	for _, id := range []string{"e1", "e2"} {
		admitArchiveEntry(t, f, "job-1", id, "dir/"+id+".txt", 200)
		writeArchiveEntry(t, f, "job-1", id, 200)
		commitArchiveEntry(t, f, "job-1", id)
	}
	if _, err := f.AdmitEntry("job-1", impl.EntrySpec{EntryID: "e3", Path: "dir/e3.txt", DeclaredBytes: 200}); !errors.Is(err, impl.ErrEntryBudget) {
		t.Fatalf("third entry error = %v, want ErrEntryBudget", err)
	}

	report, err := f.FinishJob("job-1", false)
	if err != nil {
		t.Fatalf("FinishJob failed: %v", err)
	}
	if report.State != impl.JobStatePartiallyCompleted {
		t.Fatalf("report state = %q, want partially_completed", report.State)
	}
	if len(report.Succeeded) != 2 || report.Succeeded[0] != "e1" || report.Succeeded[1] != "e2" {
		t.Fatalf("succeeded list = %v, want [e1 e2]", report.Succeeded)
	}
	if len(report.Failed) != 1 || report.Failed[0] != "e3" {
		t.Fatalf("failed list = %v, want [e3]", report.Failed)
	}
	if report.Usage.CommittedEntries != 2 || report.Usage.CommittedBytes != 400 {
		t.Fatalf("report usage = %+v, want two committed entries and 400 bytes", report.Usage)
	}
}

func TestFinishFatalRollsBackUncommitted(t *testing.T) {
	f := newAdmission()
	f.SetNow(admissionBaseTime)
	createExpandingJob(t, f, "job-1", 2, 1000, 4)
	admitArchiveEntry(t, f, "job-1", "e1", "keep/one.txt", 200)
	writeArchiveEntry(t, f, "job-1", "e1", 200)
	commitArchiveEntry(t, f, "job-1", "e1")
	admitArchiveEntry(t, f, "job-1", "e2", "half/two.txt", 300)
	writeArchiveEntry(t, f, "job-1", "e2", 300)

	report, err := f.FinishJob("job-1", true)
	if err != nil {
		t.Fatalf("fatal FinishJob failed: %v", err)
	}
	if report.State != impl.JobStateAborted {
		t.Fatalf("report state = %q, want aborted", report.State)
	}
	entries, err := f.ListEntries("job-1")
	if err != nil {
		t.Fatalf("ListEntries(job-1) failed: %v", err)
	}
	states := map[string]impl.AdmissionEntry{}
	for _, entry := range entries {
		states[entry.EntryID] = entry
	}
	if kept, ok := states["e1"]; !ok || kept.State != impl.EntryStateCommitted || !kept.Visible {
		t.Fatalf("committed entry after fatal finish = %+v, want committed and visible", kept)
	}
	if dropped, ok := states["e2"]; !ok || dropped.State != impl.EntryStateRolledBack || dropped.Visible {
		t.Fatalf("uncommitted entry after fatal finish = %+v, want rolled_back and invisible", dropped)
	}
	requireUsage(t, f, "job-1", 1, 200)
}

func TestResumeRollsBackInFlight(t *testing.T) {
	f := newAdmission()
	f.SetNow(admissionBaseTime)
	createExpandingJob(t, f, "job-1", 2, 1000, 4)
	admitArchiveEntry(t, f, "job-1", "e1", "done/one.txt", 200)
	writeArchiveEntry(t, f, "job-1", "e1", 200)
	commitArchiveEntry(t, f, "job-1", "e1")
	admitArchiveEntry(t, f, "job-1", "e2", "half/two.txt", 300)
	writeArchiveEntry(t, f, "job-1", "e2", 300)

	data, err := f.ExportJob("job-1")
	if err != nil {
		t.Fatalf("ExportJob failed: %v", err)
	}
	restored := newAdmission()
	restored.SetNow(admissionBaseTime.Add(time.Minute))
	if err := restored.RestoreJob(data); err != nil {
		t.Fatalf("RestoreJob failed: %v", err)
	}
	job, err := restored.ResumeJob("job-1")
	if err != nil {
		t.Fatalf("ResumeJob failed: %v", err)
	}
	if job.State != impl.JobStateExpanding {
		t.Fatalf("job state after resume = %q, want expanding", job.State)
	}
	entries, err := restored.ListEntries("job-1")
	if err != nil {
		t.Fatalf("ListEntries after resume failed: %v", err)
	}
	states := map[string]impl.AdmissionEntry{}
	for _, entry := range entries {
		states[entry.EntryID] = entry
	}
	if kept := states["e1"]; kept.State != impl.EntryStateCommitted || !kept.Visible {
		t.Fatalf("committed entry after resume = %+v, want untouched", kept)
	}
	if dropped := states["e2"]; dropped.State != impl.EntryStateRolledBack || dropped.Visible {
		t.Fatalf("in-flight entry after resume = %+v, want rolled_back and invisible", dropped)
	}
	requireUsage(t, restored, "job-1", 1, 200)
	admitArchiveEntry(t, restored, "job-1", "e3", "next/three.txt", 200)
}

func TestExportRestoreRoundTrip(t *testing.T) {
	f := newAdmission()
	f.SetNow(admissionBaseTime)
	createExpandingJob(t, f, "job-1", 3, 1000, 4)
	admitArchiveEntry(t, f, "job-1", "e1", "keep/one.txt", 200)
	writeArchiveEntry(t, f, "job-1", "e1", 200)
	commitArchiveEntry(t, f, "job-1", "e1")
	admitArchiveEntry(t, f, "job-1", "e2", "pending/two.txt", 300)

	data, err := f.ExportJob("job-1")
	if err != nil {
		t.Fatalf("ExportJob failed: %v", err)
	}
	restored := newAdmission()
	if err := restored.RestoreJob(data); err != nil {
		t.Fatalf("RestoreJob failed: %v", err)
	}
	before, err := f.BudgetUsage("job-1")
	if err != nil {
		t.Fatalf("BudgetUsage before export failed: %v", err)
	}
	after, err := restored.BudgetUsage("job-1")
	if err != nil {
		t.Fatalf("BudgetUsage after restore failed: %v", err)
	}
	if before != after {
		t.Fatalf("usage after restore = %+v, want %+v", after, before)
	}
	entries, err := restored.ListEntries("job-1")
	if err != nil {
		t.Fatalf("ListEntries after restore failed: %v", err)
	}
	if len(entries) != 2 || entries[0].State != impl.EntryStateCommitted || entries[1].State != impl.EntryStateAdmitted {
		t.Fatalf("restored entries = %+v, want committed then admitted", entries)
	}

	if err := restored.RestoreJob([]byte(`{"job":{"id":"job-1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.JobState("job-1"); !ok {
		t.Fatal("job lost after malformed restore")
	}
}

func TestWrongStateAndUnknownReferences(t *testing.T) {
	f := newAdmission()
	f.SetNow(admissionBaseTime)
	if _, err := f.CreateJob("job-1", "assets.zip", 2); err != nil {
		t.Fatalf("CreateJob(job-1) failed: %v", err)
	}
	if _, err := f.AdmitEntry("job-1", impl.EntrySpec{EntryID: "e1", Path: "a.txt", DeclaredBytes: 10}); !errors.Is(err, impl.ErrJobState) {
		t.Fatalf("admit while planning error = %v, want ErrJobState", err)
	}
	if _, err := f.AdmitEntry("job-x", impl.EntrySpec{EntryID: "e1", Path: "a.txt", DeclaredBytes: 10}); !errors.Is(err, impl.ErrJobNotFound) {
		t.Fatalf("admit on unknown job error = %v, want ErrJobNotFound", err)
	}
	if _, err := f.DeclareBudget("job-1", 2, 100, 2); err != nil {
		t.Fatalf("DeclareBudget failed: %v", err)
	}
	admitArchiveEntry(t, f, "job-1", "e1", "a.txt", 10)
	if _, err := f.AdmitEntry("job-1", impl.EntrySpec{EntryID: "e1", Path: "b.txt", DeclaredBytes: 10}); !errors.Is(err, impl.ErrEntryExists) {
		t.Fatalf("duplicate entry id error = %v, want ErrEntryExists", err)
	}
	if _, err := f.CommitEntry("job-1", "missing"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("commit unknown entry error = %v, want ErrEntryNotFound", err)
	}
	if _, err := f.ListEntries("job-x"); !errors.Is(err, impl.ErrJobNotFound) {
		t.Fatalf("list unknown job error = %v, want ErrJobNotFound", err)
	}
}
