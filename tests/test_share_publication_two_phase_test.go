package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-share-04"
)

var shareBaseTime = time.Date(2026, 8, 12, 11, 45, 0, 0, time.UTC)

func newPublicationStore(maxChecks int) *impl.SharePublicationTwoPhase {
	s := impl.NewSharePublicationTwoPhase(impl.PublishConfig{MaxChecks: maxChecks, MaxResources: 100})
	s.SetNow(shareBaseTime)
	return s
}

func applyPublication(t *testing.T, s *impl.SharePublicationTwoPhase, resourceID string) impl.Publication {
	t.Helper()
	pub, err := s.ApplyPublication(resourceID)
	if err != nil {
		t.Fatalf("ApplyPublication(%q) failed: %v", resourceID, err)
	}
	return pub
}

func passPublicationChecks(t *testing.T, s *impl.SharePublicationTwoPhase, resourceID string) impl.Publication {
	t.Helper()
	pub, err := s.RunChecks(resourceID, []impl.CheckItem{
		{Name: "owner-confirmed", Passed: true},
		{Name: "sensitivity-scan", Passed: true},
	})
	if err != nil {
		t.Fatalf("RunChecks(%q) failed: %v", resourceID, err)
	}
	return pub
}

func publishResource(t *testing.T, s *impl.SharePublicationTwoPhase, resourceID string) impl.Publication {
	t.Helper()
	applyPublication(t, s, resourceID)
	passPublicationChecks(t, s, resourceID)
	if _, err := s.WriteIndex(resourceID); err != nil {
		t.Fatalf("WriteIndex(%q) failed: %v", resourceID, err)
	}
	if _, err := s.ConfirmIndexSearchable(resourceID); err != nil {
		t.Fatalf("ConfirmIndexSearchable(%q) failed: %v", resourceID, err)
	}
	pub, err := s.CommitVisibility(resourceID)
	if err != nil {
		t.Fatalf("CommitVisibility(%q) failed: %v", resourceID, err)
	}
	return pub
}

func TestApplyPublicationMovesToChecking(t *testing.T) {
	s := newPublicationStore(10)

	if _, err := s.ApplyPublication("  "); !errors.Is(err, impl.ErrInvalidResource) {
		t.Fatalf("blank resource error = %v, want ErrInvalidResource", err)
	}
	pub := applyPublication(t, s, "doc-1")
	if pub.State != impl.VisibilityChecking {
		t.Fatalf("state = %q, want %q", pub.State, impl.VisibilityChecking)
	}
	if pub.ChecksPassed || len(pub.Checks) != 0 {
		t.Fatalf("new publication = %+v, want no checks passed yet", pub)
	}
	if !pub.RequestedAt.Equal(shareBaseTime) {
		t.Fatalf("RequestedAt = %v, want %v", pub.RequestedAt, shareBaseTime)
	}
	if _, ok := s.PublicationState("doc-1"); !ok {
		t.Fatal("PublicationState(doc-1) missing after apply")
	}
	if _, err := s.ApplyPublication("doc-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second apply error = %v, want ErrStateConflict", err)
	}
}

func TestRunChecksRejectsTooManyItems(t *testing.T) {
	s := newPublicationStore(10)
	applyPublication(t, s, "doc-1")

	eleven := make([]impl.CheckItem, 11)
	for i := range eleven {
		eleven[i] = impl.CheckItem{Name: "check", Passed: true}
	}
	if _, err := s.RunChecks("doc-1", eleven); !errors.Is(err, impl.ErrTooManyChecks) {
		t.Fatalf("eleven checks error = %v, want ErrTooManyChecks", err)
	}
	state, ok := s.PublicationState("doc-1")
	if !ok || state.ChecksPassed {
		t.Fatalf("state after rejected checks = %+v, want checking without passed checks", state)
	}

	ten := make([]impl.CheckItem, 10)
	for i := range ten {
		ten[i] = impl.CheckItem{Name: "check", Passed: true}
	}
	pub, err := s.RunChecks("doc-1", ten)
	if err != nil {
		t.Fatalf("ten checks failed: %v", err)
	}
	if !pub.ChecksPassed || len(pub.Checks) != 10 {
		t.Fatalf("publication after ten checks = %+v, want 10 passed checks", pub)
	}
}

func TestRunChecksRecordsFailedItem(t *testing.T) {
	s := newPublicationStore(10)
	applyPublication(t, s, "doc-1")

	pub, err := s.RunChecks("doc-1", []impl.CheckItem{
		{Name: "owner-confirmed", Passed: true},
		{Name: "sensitivity-scan", Passed: false},
	})
	if err != nil {
		t.Fatalf("RunChecks failed: %v", err)
	}
	if pub.ChecksPassed {
		t.Fatal("ChecksPassed true with a failing check")
	}
	if len(pub.Checks) != 2 || pub.Checks[1].Name != "sensitivity-scan" || pub.Checks[1].Passed {
		t.Fatalf("checks = %+v, want failing sensitivity check retained", pub.Checks)
	}
	if _, err := s.WriteIndex("doc-1"); !errors.Is(err, impl.ErrChecksFailed) {
		t.Fatalf("WriteIndex after failed checks error = %v, want ErrChecksFailed", err)
	}
	if _, ok := s.IndexEntryOf("doc-1"); ok {
		t.Fatal("index entry written although checks failed")
	}
}

func TestRunChecksRequiresNonEmptyList(t *testing.T) {
	s := newPublicationStore(10)
	applyPublication(t, s, "doc-1")

	if _, err := s.RunChecks("doc-1", nil); !errors.Is(err, impl.ErrNoChecks) {
		t.Fatalf("empty checks error = %v, want ErrNoChecks", err)
	}
	state, ok := s.PublicationState("doc-1")
	if !ok || state.State != impl.VisibilityChecking {
		t.Fatalf("state after empty checks = %+v, want checking", state)
	}
}

func TestWriteIndexStagesPendingEntry(t *testing.T) {
	s := newPublicationStore(10)
	applyPublication(t, s, "doc-1")
	passPublicationChecks(t, s, "doc-1")

	entry, err := s.WriteIndex("doc-1")
	if err != nil {
		t.Fatalf("WriteIndex failed: %v", err)
	}
	if entry.State != impl.IndexPending {
		t.Fatalf("index state = %q, want %q", entry.State, impl.IndexPending)
	}
	if entry.Digest == "" {
		t.Fatal("index entry has no digest")
	}
	if !entry.WrittenAt.Equal(shareBaseTime) {
		t.Fatalf("index WrittenAt = %v, want %v", entry.WrittenAt, shareBaseTime)
	}
	stored, ok := s.IndexEntryOf("doc-1")
	if !ok || stored.State != impl.IndexPending {
		t.Fatalf("IndexEntryOf = %+v/%v, want pending", stored, ok)
	}
	byID, err := s.ReadByID("doc-1")
	if err != nil {
		t.Fatalf("ReadByID failed: %v", err)
	}
	if byID.ByID {
		t.Fatal("resource visible by id before visibility commit")
	}
	search, err := s.SearchRead("doc-1")
	if err != nil {
		t.Fatalf("SearchRead failed: %v", err)
	}
	if search.Search {
		t.Fatal("resource visible in search before index confirmation")
	}
}

func TestWriteIndexFailsKeepsPrivate(t *testing.T) {
	s := newPublicationStore(10)
	applyPublication(t, s, "doc-1")
	passPublicationChecks(t, s, "doc-1")
	s.SetIndexFault(true)

	if _, err := s.WriteIndex("doc-1"); !errors.Is(err, impl.ErrIndexWriteFailed) {
		t.Fatalf("faulted WriteIndex error = %v, want ErrIndexWriteFailed", err)
	}
	if _, ok := s.IndexEntryOf("doc-1"); ok {
		t.Fatal("index entry stored although the write failed")
	}
	state, ok := s.PublicationState("doc-1")
	if !ok || state.State != impl.VisibilityChecking {
		t.Fatalf("state after failed index write = %+v, want checking", state)
	}
	byID, err := s.ReadByID("doc-1")
	if err != nil {
		t.Fatalf("ReadByID failed: %v", err)
	}
	if byID.ByID {
		t.Fatal("resource visible by id after failed index write")
	}
	search, err := s.SearchRead("doc-1")
	if err != nil {
		t.Fatalf("SearchRead failed: %v", err)
	}
	if search.Search {
		t.Fatal("resource visible in search after failed index write")
	}
}

func TestCommitVisibilityRequiresSearchableIndex(t *testing.T) {
	s := newPublicationStore(10)
	applyPublication(t, s, "doc-1")
	passPublicationChecks(t, s, "doc-1")
	if _, err := s.WriteIndex("doc-1"); err != nil {
		t.Fatalf("WriteIndex failed: %v", err)
	}

	if _, err := s.CommitVisibility("doc-1"); !errors.Is(err, impl.ErrIndexNotSearchable) {
		t.Fatalf("commit with pending index error = %v, want ErrIndexNotSearchable", err)
	}
	state, ok := s.PublicationState("doc-1")
	if !ok || state.State != impl.VisibilityChecking {
		t.Fatalf("state after rejected commit = %+v, want checking", state)
	}
	byID, err := s.ReadByID("doc-1")
	if err != nil {
		t.Fatalf("ReadByID failed: %v", err)
	}
	if byID.ByID {
		t.Fatal("resource visible by id although visibility was not committed")
	}
}

func TestCommitVisibilityPublishesBothReadPaths(t *testing.T) {
	s := newPublicationStore(10)
	applyPublication(t, s, "doc-1")
	passPublicationChecks(t, s, "doc-1")
	if _, err := s.WriteIndex("doc-1"); err != nil {
		t.Fatalf("WriteIndex failed: %v", err)
	}
	entry, err := s.ConfirmIndexSearchable("doc-1")
	if err != nil {
		t.Fatalf("ConfirmIndexSearchable failed: %v", err)
	}
	if entry.State != impl.IndexSearchable {
		t.Fatalf("confirmed index state = %q, want %q", entry.State, impl.IndexSearchable)
	}

	pub, err := s.CommitVisibility("doc-1")
	if err != nil {
		t.Fatalf("CommitVisibility failed: %v", err)
	}
	if pub.State != impl.VisibilityPublic {
		t.Fatalf("state = %q, want %q", pub.State, impl.VisibilityPublic)
	}
	if !pub.PublicAt.Equal(shareBaseTime) {
		t.Fatalf("PublicAt = %v, want %v", pub.PublicAt, shareBaseTime)
	}
	byID, err := s.ReadByID("doc-1")
	if err != nil {
		t.Fatalf("ReadByID failed: %v", err)
	}
	if !byID.ByID {
		t.Fatal("published resource invisible on the id read path")
	}
	search, err := s.SearchRead("doc-1")
	if err != nil {
		t.Fatalf("SearchRead failed: %v", err)
	}
	if !search.Search {
		t.Fatal("published resource invisible on the search read path")
	}
}

func TestConfirmIndexSearchableIsIdempotent(t *testing.T) {
	s := newPublicationStore(10)
	applyPublication(t, s, "doc-1")
	passPublicationChecks(t, s, "doc-1")
	first, err := s.WriteIndex("doc-1")
	if err != nil {
		t.Fatalf("WriteIndex failed: %v", err)
	}

	if _, err := s.ConfirmIndexSearchable("doc-1"); err != nil {
		t.Fatalf("first confirm failed: %v", err)
	}
	second, err := s.ConfirmIndexSearchable("doc-1")
	if err != nil {
		t.Fatalf("second confirm failed: %v", err)
	}
	if second.State != impl.IndexSearchable {
		t.Fatalf("second confirm state = %q, want %q", second.State, impl.IndexSearchable)
	}
	if second.Digest != first.Digest {
		t.Fatalf("confirm changed index digest: %q vs %q", second.Digest, first.Digest)
	}
	if _, err := s.ConfirmIndexSearchable("ghost"); !errors.Is(err, impl.ErrIndexNotFound) {
		t.Fatalf("confirm without index error = %v, want ErrIndexNotFound", err)
	}
}

func TestWithdrawRemovesIndexAndHidesBothPaths(t *testing.T) {
	s := newPublicationStore(10)
	publishResource(t, s, "doc-1")

	pub, err := s.Withdraw("doc-1")
	if err != nil {
		t.Fatalf("Withdraw failed: %v", err)
	}
	if pub.State != impl.VisibilityPrivate {
		t.Fatalf("state after withdraw = %q, want %q", pub.State, impl.VisibilityPrivate)
	}
	if _, ok := s.IndexEntryOf("doc-1"); ok {
		t.Fatal("index entry survived a successful withdraw")
	}
	byID, err := s.ReadByID("doc-1")
	if err != nil {
		t.Fatalf("ReadByID failed: %v", err)
	}
	if byID.ByID {
		t.Fatal("withdrawn resource visible by id")
	}
	search, err := s.SearchRead("doc-1")
	if err != nil {
		t.Fatalf("SearchRead failed: %v", err)
	}
	if search.Search {
		t.Fatal("withdrawn resource still visible in search")
	}
	if tasks := s.CompensationTasks(); len(tasks) != 0 {
		t.Fatalf("compensation tasks after clean withdraw = %+v, want none", tasks)
	}
}

func TestWithdrawOnPrivateResourceRejected(t *testing.T) {
	s := newPublicationStore(10)
	if _, err := s.Withdraw("ghost"); !errors.Is(err, impl.ErrResourceNotFound) {
		t.Fatalf("unknown withdraw error = %v, want ErrResourceNotFound", err)
	}
	applyPublication(t, s, "doc-1")
	if _, err := s.Withdraw("doc-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("withdraw while checking error = %v, want ErrStateConflict", err)
	}
	state, ok := s.PublicationState("doc-1")
	if !ok || state.State != impl.VisibilityChecking {
		t.Fatalf("state after rejected withdraw = %+v, want checking", state)
	}
}

func TestWithdrawIndexDeleteFailureLeavesCompensation(t *testing.T) {
	s := newPublicationStore(10)
	publishResource(t, s, "doc-1")
	s.SetIndexFault(true)

	pub, err := s.Withdraw("doc-1")
	if err != nil {
		t.Fatalf("Withdraw failed: %v", err)
	}
	if pub.State != impl.VisibilityPrivate {
		t.Fatalf("state after failed delete = %q, want %q", pub.State, impl.VisibilityPrivate)
	}
	search, err := s.SearchRead("doc-1")
	if err != nil {
		t.Fatalf("SearchRead failed: %v", err)
	}
	if search.Search {
		t.Fatal("resource with failed index delete still visible in search")
	}
	tasks := s.CompensationTasks()
	if len(tasks) != 1 {
		t.Fatalf("compensation tasks = %+v, want one", tasks)
	}
	if tasks[0].ResourceID != "doc-1" || tasks[0].State != impl.CompensationPending {
		t.Fatalf("compensation task = %+v, want pending task for doc-1", tasks[0])
	}
	state, ok := s.PublicationState("doc-1")
	if !ok || state.CompensationID == "" {
		t.Fatalf("publication = %+v, want compensation id recorded", state)
	}
}

func TestCommitWithoutChecksRejected(t *testing.T) {
	s := newPublicationStore(10)
	applyPublication(t, s, "doc-1")

	if _, err := s.WriteIndex("doc-1"); !errors.Is(err, impl.ErrChecksFailed) {
		t.Fatalf("WriteIndex before checks error = %v, want ErrChecksFailed", err)
	}
	if _, err := s.CommitVisibility("doc-1"); !errors.Is(err, impl.ErrChecksFailed) {
		t.Fatalf("CommitVisibility before checks error = %v, want ErrChecksFailed", err)
	}
	state, ok := s.PublicationState("doc-1")
	if !ok || state.State != impl.VisibilityChecking || state.ChecksPassed {
		t.Fatalf("state without checks = %+v, want checking without passed checks", state)
	}
}

func TestRunChecksReplacesPreviousResults(t *testing.T) {
	s := newPublicationStore(10)
	applyPublication(t, s, "doc-1")
	passPublicationChecks(t, s, "doc-1")

	pub, err := s.RunChecks("doc-1", []impl.CheckItem{
		{Name: "owner-confirmed", Passed: true},
		{Name: "sensitivity-scan", Passed: false},
	})
	if err != nil {
		t.Fatalf("second RunChecks failed: %v", err)
	}
	if pub.ChecksPassed {
		t.Fatal("ChecksPassed stayed true after a failing rerun")
	}
	if len(pub.Checks) != 2 {
		t.Fatalf("checks = %+v, want rerun results only", pub.Checks)
	}
	if _, err := s.WriteIndex("doc-1"); !errors.Is(err, impl.ErrChecksFailed) {
		t.Fatalf("WriteIndex after rerun error = %v, want ErrChecksFailed", err)
	}
}

func TestSnapshotRestoreKeepsPublicState(t *testing.T) {
	s := newPublicationStore(10)
	publishResource(t, s, "doc-1")

	blob, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPublicationStore(10)
	if err := restored.Restore(blob); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := restored.PublicationState("doc-1")
	if !ok || state.State != impl.VisibilityPublic {
		t.Fatalf("restored publication = %+v/%v, want public", state, ok)
	}
	entry, ok := restored.IndexEntryOf("doc-1")
	if !ok || entry.State != impl.IndexSearchable {
		t.Fatalf("restored index = %+v/%v, want searchable", entry, ok)
	}
	byID, err := restored.ReadByID("doc-1")
	if err != nil {
		t.Fatalf("restored ReadByID failed: %v", err)
	}
	if !byID.ByID {
		t.Fatal("restored public resource invisible by id")
	}
	search, err := restored.SearchRead("doc-1")
	if err != nil {
		t.Fatalf("restored SearchRead failed: %v", err)
	}
	if !search.Search {
		t.Fatal("restored public resource invisible in search")
	}
	if err := restored.Restore([]byte("broken-publication")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad Restore error = %v, want ErrBadSnapshot", err)
	}
	if kept, ok := restored.PublicationState("doc-1"); !ok || kept.State != impl.VisibilityPublic {
		t.Fatal("bad Restore damaged the public publication")
	}
}
