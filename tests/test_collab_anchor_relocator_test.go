package task

import (
	"errors"
	"strings"
	"testing"
	"time"

	impl "gsb/batch54-go-app-collab-02"
)

var anchorBase = time.Date(2026, 8, 4, 14, 0, 0, 0, time.UTC)

func newAnchorRelocator() *impl.CollabAnchorRelocator {
	return impl.NewCollabAnchorRelocator(impl.AnchorConfig{
		FuzzyThreshold:   0.8,
		MaxAnchorsPerDoc: 32,
		MaxContentBytes:  4096,
	})
}

func mustCommitVersion(t *testing.T, relocator *impl.CollabAnchorRelocator, docID string, version int, content string) impl.VersionCommit {
	t.Helper()
	commit, err := relocator.CommitVersion(docID, version, content)
	if err != nil {
		t.Fatalf("CommitVersion(%q, %d) failed: %v", docID, version, err)
	}
	return commit
}

func mustAttachAnchor(t *testing.T, relocator *impl.CollabAnchorRelocator, spec impl.AnchorSpec) impl.Anchor {
	t.Helper()
	anchor, err := relocator.AttachAnchor(spec)
	if err != nil {
		t.Fatalf("AttachAnchor(%q) failed: %v", spec.ID, err)
	}
	return anchor
}

func TestCommitVersionAndAttachAnchor(t *testing.T) {
	relocator := newAnchorRelocator()
	relocator.SetNow(anchorBase)
	content := "alpha beta gamma"

	commit := mustCommitVersion(t, relocator, "doc-1", 1, content)
	if commit.Version != 1 || commit.DocID != "doc-1" {
		t.Fatalf("commit = %+v, want doc-1 version 1", commit)
	}
	if len(commit.Relocated) != 0 || len(commit.Orphaned) != 0 {
		t.Fatalf("first commit report = %+v, want empty", commit)
	}
	version, err := relocator.CurrentVersion("doc-1")
	if err != nil {
		t.Fatalf("CurrentVersion failed: %v", err)
	}
	if version != 1 {
		t.Fatalf("current version = %d, want 1", version)
	}

	start := strings.Index(content, "beta")
	anchor := mustAttachAnchor(t, relocator, impl.AnchorSpec{
		ID:        "a-1",
		DocID:     "doc-1",
		CommentID: "c-1",
		Quote:     "beta",
		Prefix:    "alpha ",
		Suffix:    " gamma",
		Start:     start,
		End:       start + len("beta"),
		Version:   1,
	})
	if anchor.State != impl.AnchorStateActive {
		t.Fatalf("anchor state = %q, want %q", anchor.State, impl.AnchorStateActive)
	}
	if anchor.Start != start || anchor.End != start+len("beta") {
		t.Fatalf("anchor range = %d..%d, want %d..%d", anchor.Start, anchor.End, start, start+len("beta"))
	}
	if anchor.Version != 1 || anchor.Quote != "beta" {
		t.Fatalf("anchor = %+v, want version 1 quoting beta", anchor)
	}
	if !anchor.CreatedAt.Equal(anchorBase) {
		t.Fatalf("anchor created time = %v, want %v", anchor.CreatedAt, anchorBase)
	}
}

func TestAttachAnchorValidation(t *testing.T) {
	relocator := newAnchorRelocator()
	relocator.SetNow(anchorBase)
	content := "alpha beta gamma"
	mustCommitVersion(t, relocator, "doc-1", 1, content)
	start := strings.Index(content, "beta")
	mustAttachAnchor(t, relocator, impl.AnchorSpec{
		ID: "a-1", DocID: "doc-1", CommentID: "c-1", Quote: "beta",
		Start: start, End: start + len("beta"), Version: 1,
	})

	if _, err := relocator.AttachAnchor(impl.AnchorSpec{
		ID: "a-1", DocID: "doc-1", CommentID: "c-2", Quote: "alpha",
		Start: 0, End: 5, Version: 1,
	}); !errors.Is(err, impl.ErrAnchorExists) {
		t.Fatalf("duplicate anchor error = %v, want ErrAnchorExists", err)
	}
	if _, err := relocator.AttachAnchor(impl.AnchorSpec{
		ID: "a-2", DocID: "doc-1", CommentID: "c-1", Quote: "alpha",
		Start: 0, End: 5, Version: 1,
	}); !errors.Is(err, impl.ErrAnchorExists) {
		t.Fatalf("second anchor for comment error = %v, want ErrAnchorExists", err)
	}
	if _, err := relocator.AttachAnchor(impl.AnchorSpec{
		ID: "a-3", DocID: "doc-1", CommentID: "c-3", Quote: "beta",
		Start: 0, End: 4, Version: 1,
	}); !errors.Is(err, impl.ErrQuoteMismatch) {
		t.Fatalf("mismatched quote error = %v, want ErrQuoteMismatch", err)
	}
	if _, err := relocator.AttachAnchor(impl.AnchorSpec{
		ID: "a-4", DocID: "doc-1", CommentID: "c-4", Quote: "beta",
		Start: -1, End: 3, Version: 1,
	}); !errors.Is(err, impl.ErrInvalidRange) {
		t.Fatalf("negative range error = %v, want ErrInvalidRange", err)
	}
	if _, err := relocator.AttachAnchor(impl.AnchorSpec{
		ID: "", DocID: "doc-1", CommentID: "c-5", Quote: "beta",
		Start: start, End: start + len("beta"), Version: 1,
	}); !errors.Is(err, impl.ErrInvalidAnchor) {
		t.Fatalf("blank anchor id error = %v, want ErrInvalidAnchor", err)
	}
}

func TestAttachAnchorRequiresCurrentVersion(t *testing.T) {
	relocator := newAnchorRelocator()
	relocator.SetNow(anchorBase)
	content := "alpha beta gamma"
	mustCommitVersion(t, relocator, "doc-1", 1, content)
	start := strings.Index(content, "beta")

	if _, err := relocator.AttachAnchor(impl.AnchorSpec{
		ID: "a-1", DocID: "doc-1", CommentID: "c-1", Quote: "beta",
		Start: start, End: start + len("beta"), Version: 0,
	}); !errors.Is(err, impl.ErrVersionMismatch) {
		t.Fatalf("version 0 attach error = %v, want ErrVersionMismatch", err)
	}
	if _, err := relocator.AttachAnchor(impl.AnchorSpec{
		ID: "a-2", DocID: "doc-1", CommentID: "c-1", Quote: "beta",
		Start: start, End: start + len("beta"), Version: 2,
	}); !errors.Is(err, impl.ErrVersionMismatch) {
		t.Fatalf("future version attach error = %v, want ErrVersionMismatch", err)
	}
	if _, err := relocator.Relocate("missing-anchor"); !errors.Is(err, impl.ErrAnchorNotFound) {
		t.Fatalf("unknown anchor error = %v, want ErrAnchorNotFound", err)
	}
}

func TestRelocateUniqueMatch(t *testing.T) {
	relocator := newAnchorRelocator()
	relocator.SetNow(anchorBase)
	v1 := "alpha beta gamma"
	mustCommitVersion(t, relocator, "doc-1", 1, v1)
	mustAttachAnchor(t, relocator, impl.AnchorSpec{
		ID: "a-1", DocID: "doc-1", CommentID: "c-1", Quote: "beta",
		Start: strings.Index(v1, "beta"), End: strings.Index(v1, "beta") + len("beta"), Version: 1,
	})

	v2 := "moved alpha beta gamma here"
	commit := mustCommitVersion(t, relocator, "doc-1", 2, v2)
	if len(commit.Relocated) != 1 || commit.Relocated[0] != "a-1" || len(commit.Orphaned) != 0 {
		t.Fatalf("commit report = %+v, want a-1 relocated only", commit)
	}
	anchor, ok := relocator.GetAnchor("a-1")
	if !ok {
		t.Fatal("GetAnchor(a-1) not found")
	}
	if anchor.State != impl.AnchorStateActive || anchor.Version != 2 {
		t.Fatalf("anchor = %+v, want active at version 2", anchor)
	}
	if anchor.Start != strings.Index(v2, "beta") {
		t.Fatalf("relocated start = %d, want %d", anchor.Start, strings.Index(v2, "beta"))
	}
	again, err := relocator.Relocate("a-1")
	if err != nil {
		t.Fatalf("Relocate failed: %v", err)
	}
	if again.Start != anchor.Start || again.End != anchor.End || again.State != impl.AnchorStateActive {
		t.Fatalf("re-relocated anchor = %+v, want range %d..%d active", again, anchor.Start, anchor.End)
	}
}

func TestRelocateMultipleMatchesOrphans(t *testing.T) {
	relocator := newAnchorRelocator()
	relocator.SetNow(anchorBase)
	v1 := "alpha beta gamma"
	mustCommitVersion(t, relocator, "doc-1", 1, v1)
	start := strings.Index(v1, "beta")
	mustAttachAnchor(t, relocator, impl.AnchorSpec{
		ID: "a-1", DocID: "doc-1", CommentID: "c-1", Quote: "beta",
		Start: start, End: start + len("beta"), Version: 1,
	})

	commit := mustCommitVersion(t, relocator, "doc-1", 2, "beta one and beta two")
	if len(commit.Orphaned) != 1 || commit.Orphaned[0] != "a-1" || len(commit.Relocated) != 0 {
		t.Fatalf("commit report = %+v, want a-1 orphaned only", commit)
	}
	anchor, ok := relocator.GetAnchor("a-1")
	if !ok {
		t.Fatal("GetAnchor(a-1) not found")
	}
	if anchor.State != impl.AnchorStateOrphan {
		t.Fatalf("anchor state = %q, want %q", anchor.State, impl.AnchorStateOrphan)
	}
	if anchor.OrphanReason != impl.OrphanReasonMultipleMatches {
		t.Fatalf("orphan reason = %q, want %q", anchor.OrphanReason, impl.OrphanReasonMultipleMatches)
	}
	if anchor.Start != start || anchor.End != start+len("beta") {
		t.Fatalf("orphan range = %d..%d, want old range %d..%d", anchor.Start, anchor.End, start, start+len("beta"))
	}
	if anchor.Version != 1 {
		t.Fatalf("orphan version = %d, want 1", anchor.Version)
	}
}

func TestRelocateMissingQuoteOrphans(t *testing.T) {
	relocator := newAnchorRelocator()
	relocator.SetNow(anchorBase)
	v1 := "alpha beta gamma"
	mustCommitVersion(t, relocator, "doc-1", 1, v1)
	start := strings.Index(v1, "beta")
	mustAttachAnchor(t, relocator, impl.AnchorSpec{
		ID: "a-1", DocID: "doc-1", CommentID: "c-1", Quote: "beta",
		Start: start, End: start + len("beta"), Version: 1,
	})

	commit := mustCommitVersion(t, relocator, "doc-1", 2, "nothing left here")
	if len(commit.Orphaned) != 1 || commit.Orphaned[0] != "a-1" {
		t.Fatalf("commit report = %+v, want a-1 orphaned", commit)
	}
	anchor, ok := relocator.GetAnchor("a-1")
	if !ok {
		t.Fatal("GetAnchor(a-1) not found")
	}
	if anchor.State != impl.AnchorStateOrphan || anchor.OrphanReason != impl.OrphanReasonNoMatch {
		t.Fatalf("anchor = %+v, want orphan by no_match", anchor)
	}
}

func TestCommitVersionRelocatesAllAnchors(t *testing.T) {
	relocator := newAnchorRelocator()
	relocator.SetNow(anchorBase)
	v1 := "alpha beta gamma"
	mustCommitVersion(t, relocator, "doc-1", 1, v1)
	alphaStart := strings.Index(v1, "alpha")
	betaStart := strings.Index(v1, "beta")
	mustAttachAnchor(t, relocator, impl.AnchorSpec{
		ID: "a-alpha", DocID: "doc-1", CommentID: "c-1", Quote: "alpha",
		Start: alphaStart, End: alphaStart + len("alpha"), Version: 1,
	})
	mustAttachAnchor(t, relocator, impl.AnchorSpec{
		ID: "a-beta", DocID: "doc-1", CommentID: "c-2", Quote: "beta",
		Start: betaStart, End: betaStart + len("beta"), Version: 1,
	})

	v2 := "gamma beta alpha"
	commit := mustCommitVersion(t, relocator, "doc-1", 2, v2)
	if len(commit.Relocated) != 2 || commit.Relocated[0] != "a-alpha" || commit.Relocated[1] != "a-beta" {
		t.Fatalf("relocated list = %v, want [a-alpha a-beta]", commit.Relocated)
	}
	if len(commit.Orphaned) != 0 {
		t.Fatalf("orphaned list = %v, want empty", commit.Orphaned)
	}
	alpha, ok := relocator.GetAnchor("a-alpha")
	if !ok || alpha.Version != 2 || alpha.Start != strings.Index(v2, "alpha") {
		t.Fatalf("alpha anchor = %+v, want version 2 at %d", alpha, strings.Index(v2, "alpha"))
	}
	beta, ok := relocator.GetAnchor("a-beta")
	if !ok || beta.Version != 2 || beta.Start != strings.Index(v2, "beta") {
		t.Fatalf("beta anchor = %+v, want version 2 at %d", beta, strings.Index(v2, "beta"))
	}
}

func TestCommitVersionOrphansAmbiguousAnchors(t *testing.T) {
	relocator := newAnchorRelocator()
	relocator.SetNow(anchorBase)
	v1 := "alpha beta gamma"
	mustCommitVersion(t, relocator, "doc-1", 1, v1)
	alphaStart := strings.Index(v1, "alpha")
	betaStart := strings.Index(v1, "beta")
	mustAttachAnchor(t, relocator, impl.AnchorSpec{
		ID: "a-alpha", DocID: "doc-1", CommentID: "c-1", Quote: "alpha",
		Start: alphaStart, End: alphaStart + len("alpha"), Version: 1,
	})
	mustAttachAnchor(t, relocator, impl.AnchorSpec{
		ID: "a-beta", DocID: "doc-1", CommentID: "c-2", Quote: "beta",
		Start: betaStart, End: betaStart + len("beta"), Version: 1,
	})

	v2 := "alpha beta and alpha again"
	commit := mustCommitVersion(t, relocator, "doc-1", 2, v2)
	if len(commit.Orphaned) != 1 || commit.Orphaned[0] != "a-alpha" {
		t.Fatalf("orphaned list = %v, want [a-alpha]", commit.Orphaned)
	}
	if len(commit.Relocated) != 1 || commit.Relocated[0] != "a-beta" {
		t.Fatalf("relocated list = %v, want [a-beta]", commit.Relocated)
	}
	alpha, ok := relocator.GetAnchor("a-alpha")
	if !ok || alpha.State != impl.AnchorStateOrphan {
		t.Fatalf("alpha anchor = %+v, want orphan", alpha)
	}
	beta, ok := relocator.GetAnchor("a-beta")
	if !ok || beta.State != impl.AnchorStateActive || beta.Start != strings.Index(v2, "beta") {
		t.Fatalf("beta anchor = %+v, want active at %d", beta, strings.Index(v2, "beta"))
	}
}

func TestOrphanIsNotAutoRestoredByCommit(t *testing.T) {
	relocator := newAnchorRelocator()
	relocator.SetNow(anchorBase)
	v1 := "alpha beta gamma"
	mustCommitVersion(t, relocator, "doc-1", 1, v1)
	start := strings.Index(v1, "beta")
	mustAttachAnchor(t, relocator, impl.AnchorSpec{
		ID: "a-1", DocID: "doc-1", CommentID: "c-1", Quote: "beta",
		Start: start, End: start + len("beta"), Version: 1,
	})
	mustCommitVersion(t, relocator, "doc-1", 2, "alpha gamma")

	commit := mustCommitVersion(t, relocator, "doc-1", 3, v1)
	if len(commit.Relocated) != 0 || len(commit.Orphaned) != 0 {
		t.Fatalf("commit report = %+v, want no anchor movement", commit)
	}
	anchor, ok := relocator.GetAnchor("a-1")
	if !ok || anchor.State != impl.AnchorStateOrphan {
		t.Fatalf("anchor after re-commit = %+v, want orphan", anchor)
	}
	if got := len(relocator.ListOrphans("doc-1")); got != 1 {
		t.Fatalf("orphan count = %d, want 1", got)
	}
}

func TestRestoreOrphanToFreeRange(t *testing.T) {
	relocator := newAnchorRelocator()
	relocator.SetNow(anchorBase)
	v1 := "alpha beta gamma"
	mustCommitVersion(t, relocator, "doc-1", 1, v1)
	start := strings.Index(v1, "beta")
	mustAttachAnchor(t, relocator, impl.AnchorSpec{
		ID: "a-1", DocID: "doc-1", CommentID: "c-1", Quote: "beta",
		Start: start, End: start + len("beta"), Version: 1,
	})
	v2 := "alpha gamma delta"
	mustCommitVersion(t, relocator, "doc-1", 2, v2)

	gammaStart := strings.Index(v2, "gamma")
	anchor, err := relocator.Restore("a-1", gammaStart, gammaStart+len("gamma"))
	if err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if anchor.State != impl.AnchorStateActive || anchor.Version != 2 {
		t.Fatalf("restored anchor = %+v, want active at version 2", anchor)
	}
	if anchor.Start != gammaStart || anchor.End != gammaStart+len("gamma") {
		t.Fatalf("restored range = %d..%d, want %d..%d", anchor.Start, anchor.End, gammaStart, gammaStart+len("gamma"))
	}
	if got := len(relocator.ListOrphans("doc-1")); got != 0 {
		t.Fatalf("orphan count after restore = %d, want 0", got)
	}
}

func TestRestoreRejectsOccupiedRange(t *testing.T) {
	relocator := newAnchorRelocator()
	relocator.SetNow(anchorBase)
	v1 := "alpha beta gamma"
	mustCommitVersion(t, relocator, "doc-1", 1, v1)
	alphaStart := strings.Index(v1, "alpha")
	betaStart := strings.Index(v1, "beta")
	mustAttachAnchor(t, relocator, impl.AnchorSpec{
		ID: "a-alpha", DocID: "doc-1", CommentID: "c-1", Quote: "alpha",
		Start: alphaStart, End: alphaStart + len("alpha"), Version: 1,
	})
	mustAttachAnchor(t, relocator, impl.AnchorSpec{
		ID: "a-beta", DocID: "doc-1", CommentID: "c-2", Quote: "beta",
		Start: betaStart, End: betaStart + len("beta"), Version: 1,
	})
	if _, err := relocator.MarkOrphan("a-alpha", "reviewer moved the paragraph"); err != nil {
		t.Fatalf("MarkOrphan failed: %v", err)
	}

	if _, err := relocator.Restore("a-alpha", betaStart, betaStart+len("beta")); !errors.Is(err, impl.ErrRangeOccupied) {
		t.Fatalf("occupied restore error = %v, want ErrRangeOccupied", err)
	}
	anchor, ok := relocator.GetAnchor("a-alpha")
	if !ok || anchor.State != impl.AnchorStateOrphan {
		t.Fatalf("anchor after occupied restore = %+v, want orphan preserved", anchor)
	}
	if _, err := relocator.MarkOrphan("a-alpha", "again"); !errors.Is(err, impl.ErrAnchorState) {
		t.Fatalf("second orphan mark error = %v, want ErrAnchorState", err)
	}
}

func TestRestoreRejectsInvalidRange(t *testing.T) {
	relocator := newAnchorRelocator()
	relocator.SetNow(anchorBase)
	v1 := "alpha beta gamma"
	mustCommitVersion(t, relocator, "doc-1", 1, v1)
	start := strings.Index(v1, "beta")
	mustAttachAnchor(t, relocator, impl.AnchorSpec{
		ID: "a-1", DocID: "doc-1", CommentID: "c-1", Quote: "beta",
		Start: start, End: start + len("beta"), Version: 1,
	})
	if _, err := relocator.MarkOrphan("a-1", "need move"); err != nil {
		t.Fatalf("MarkOrphan failed: %v", err)
	}

	if _, err := relocator.Restore("a-1", -1, 3); !errors.Is(err, impl.ErrInvalidRange) {
		t.Fatalf("negative restore error = %v, want ErrInvalidRange", err)
	}
	if _, err := relocator.Restore("a-1", 3, 3); !errors.Is(err, impl.ErrInvalidRange) {
		t.Fatalf("empty restore error = %v, want ErrInvalidRange", err)
	}
	if _, err := relocator.Restore("a-1", 0, len(v1)+10); !errors.Is(err, impl.ErrInvalidRange) {
		t.Fatalf("oversized restore error = %v, want ErrInvalidRange", err)
	}
	anchor, ok := relocator.GetAnchor("a-1")
	if !ok || anchor.State != impl.AnchorStateOrphan {
		t.Fatalf("anchor after invalid restores = %+v, want orphan", anchor)
	}
}

func TestDetachAnchor(t *testing.T) {
	relocator := newAnchorRelocator()
	relocator.SetNow(anchorBase)
	v1 := "alpha beta gamma"
	mustCommitVersion(t, relocator, "doc-1", 1, v1)
	start := strings.Index(v1, "beta")
	mustAttachAnchor(t, relocator, impl.AnchorSpec{
		ID: "a-1", DocID: "doc-1", CommentID: "c-1", Quote: "beta",
		Start: start, End: start + len("beta"), Version: 1,
	})

	anchor, err := relocator.Detach("a-1")
	if err != nil {
		t.Fatalf("Detach failed: %v", err)
	}
	if anchor.State != impl.AnchorStateDetached {
		t.Fatalf("detached state = %q, want %q", anchor.State, impl.AnchorStateDetached)
	}
	if _, err := relocator.Relocate("a-1"); !errors.Is(err, impl.ErrAnchorState) {
		t.Fatalf("relocate detached error = %v, want ErrAnchorState", err)
	}
	if _, err := relocator.Detach("a-1"); !errors.Is(err, impl.ErrAnchorState) {
		t.Fatalf("second detach error = %v, want ErrAnchorState", err)
	}
	anchors := relocator.AnchorsForComment("doc-1", "c-1")
	if len(anchors) != 1 || anchors[0].State != impl.AnchorStateDetached {
		t.Fatalf("comment anchors = %+v, want one detached anchor", anchors)
	}
	if got := len(relocator.ListOrphans("doc-1")); got != 0 {
		t.Fatalf("orphan count = %d, want 0", got)
	}
}

func TestAnchorAtVersion(t *testing.T) {
	relocator := newAnchorRelocator()
	relocator.SetNow(anchorBase)
	v1 := "alpha beta gamma"
	mustCommitVersion(t, relocator, "doc-1", 1, v1)
	alphaStart := strings.Index(v1, "alpha")
	mustAttachAnchor(t, relocator, impl.AnchorSpec{
		ID: "a-alpha", DocID: "doc-1", CommentID: "c-1", Quote: "alpha",
		Start: alphaStart, End: alphaStart + len("alpha"), Version: 1,
	})
	v2 := "moved alpha beta gamma"
	mustCommitVersion(t, relocator, "doc-1", 2, v2)

	old, ok := relocator.AnchorAtVersion("a-alpha", 1)
	if !ok {
		t.Fatal("AnchorAtVersion(a-alpha, 1) not found")
	}
	if old.Start != alphaStart || old.Version != 1 {
		t.Fatalf("version 1 anchor = %+v, want start %d version 1", old, alphaStart)
	}
	current, ok := relocator.AnchorAtVersion("a-alpha", 2)
	if !ok {
		t.Fatal("AnchorAtVersion(a-alpha, 2) not found")
	}
	if current.Start != strings.Index(v2, "alpha") || current.Version != 2 {
		t.Fatalf("version 2 anchor = %+v, want start %d version 2", current, strings.Index(v2, "alpha"))
	}
	if _, ok := relocator.AnchorAtVersion("a-alpha", 9); ok {
		t.Fatal("AnchorAtVersion(a-alpha, 9) reported a record for an unwritten version")
	}
}

func TestSnapshotRestoreAnchorStates(t *testing.T) {
	relocator := newAnchorRelocator()
	relocator.SetNow(anchorBase)
	v1 := "alpha beta gamma"
	mustCommitVersion(t, relocator, "doc-1", 1, v1)
	alphaStart := strings.Index(v1, "alpha")
	betaStart := strings.Index(v1, "beta")
	mustAttachAnchor(t, relocator, impl.AnchorSpec{
		ID: "a-alpha", DocID: "doc-1", CommentID: "c-1", Quote: "alpha",
		Start: alphaStart, End: alphaStart + len("alpha"), Version: 1,
	})
	mustAttachAnchor(t, relocator, impl.AnchorSpec{
		ID: "a-beta", DocID: "doc-1", CommentID: "c-2", Quote: "beta",
		Start: betaStart, End: betaStart + len("beta"), Version: 1,
	})
	if _, err := relocator.MarkOrphan("a-beta", "manual"); err != nil {
		t.Fatalf("MarkOrphan failed: %v", err)
	}
	data, err := relocator.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newAnchorRelocator()
	restored.SetNow(anchorBase)
	if err := restored.RestoreState(data); err != nil {
		t.Fatalf("RestoreState failed: %v", err)
	}
	version, err := restored.CurrentVersion("doc-1")
	if err != nil || version != 1 {
		t.Fatalf("restored version = %d/%v, want 1", version, err)
	}
	alpha, ok := restored.GetAnchor("a-alpha")
	if !ok || alpha.State != impl.AnchorStateActive {
		t.Fatalf("restored alpha = %+v, want active", alpha)
	}
	beta, ok := restored.GetAnchor("a-beta")
	if !ok || beta.State != impl.AnchorStateOrphan || beta.OrphanReason != impl.OrphanReasonManual {
		t.Fatalf("restored beta = %+v, want manual orphan", beta)
	}
	if got := len(restored.ListOrphans("doc-1")); got != 1 {
		t.Fatalf("restored orphan count = %d, want 1", got)
	}
	if err := restored.RestoreState([]byte("not-an-anchor-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("corrupt restore error = %v, want ErrBadSnapshot", err)
	}
	if got := len(restored.AnchorsForComment("doc-1", "c-1")); got != 1 {
		t.Fatalf("anchor count after corrupt restore = %d, want 1", got)
	}
}
