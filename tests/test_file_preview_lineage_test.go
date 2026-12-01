package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-file-07"
)

var lineageBase = time.Date(2026, 6, 3, 14, 0, 0, 0, time.UTC)

func newLineage() *impl.FilePreviewLineage {
	return impl.NewFilePreviewLineage(impl.PreviewConfig{
		MaxArtifactsPerDoc: 4,
		MaxArtifactBytes:   4096,
	})
}

func submitRevision(t *testing.T, l *impl.FilePreviewLineage, docID, revisionID, parentID string) impl.Revision {
	t.Helper()
	revision, err := l.SubmitRevision(docID, revisionID, parentID)
	if err != nil {
		t.Fatalf("SubmitRevision(%q,%q,%q) failed: %v", docID, revisionID, parentID, err)
	}
	if revision.RevisionID != revisionID {
		t.Fatalf("SubmitRevision(%q).RevisionID = %q", revisionID, revision.RevisionID)
	}
	return revision
}

func beginArtifact(t *testing.T, l *impl.FilePreviewLineage, docID, revisionID, artifactID string) impl.PreviewArtifact {
	t.Helper()
	artifact, err := l.BeginArtifact(docID, revisionID, artifactID)
	if err != nil {
		t.Fatalf("BeginArtifact(%q,%q) failed: %v", revisionID, artifactID, err)
	}
	return artifact
}

func completeArtifact(t *testing.T, l *impl.FilePreviewLineage, docID, revisionID string, size int64) impl.PreviewArtifact {
	t.Helper()
	artifact, err := l.CompleteArtifact(docID, revisionID, size)
	if err != nil {
		t.Fatalf("CompleteArtifact(%q,%d) failed: %v", revisionID, size, err)
	}
	return artifact
}

func artifactOf(t *testing.T, l *impl.FilePreviewLineage, docID, revisionID string) impl.PreviewArtifact {
	t.Helper()
	artifact, ok := l.ArtifactState(docID, revisionID)
	if !ok {
		t.Fatalf("ArtifactState(%q) not found", revisionID)
	}
	return artifact
}

func TestSubmitRevisionChain(t *testing.T) {
	l := newLineage()
	l.SetNow(lineageBase)

	root := submitRevision(t, l, "doc-1", "rev-1", "")
	if root.State != impl.RevisionStateCurrent {
		t.Fatalf("root state = %q, want %q", root.State, impl.RevisionStateCurrent)
	}
	if root.Depth != 0 {
		t.Fatalf("root depth = %d, want 0", root.Depth)
	}

	second := submitRevision(t, l, "doc-1", "rev-2", "rev-1")
	if second.Depth != 1 {
		t.Fatalf("rev-2 depth = %d, want 1", second.Depth)
	}
	third := submitRevision(t, l, "doc-1", "rev-3", "rev-2")
	if third.Depth != 2 {
		t.Fatalf("rev-3 depth = %d, want 2", third.Depth)
	}

	first, ok := l.RevisionState("doc-1", "rev-1")
	if !ok || first.State != impl.RevisionStateSuperseded {
		t.Fatalf("rev-1 = %+v, want superseded", first)
	}
	middle, ok := l.RevisionState("doc-1", "rev-2")
	if !ok || middle.State != impl.RevisionStateSuperseded {
		t.Fatalf("rev-2 = %+v, want superseded", middle)
	}
	current, ok := l.CurrentRevision("doc-1")
	if !ok || current.RevisionID != "rev-3" || current.State != impl.RevisionStateCurrent {
		t.Fatalf("current revision = %+v, want rev-3 current", current)
	}
}

func TestSubmitRevisionRejectsBadInput(t *testing.T) {
	l := newLineage()
	l.SetNow(lineageBase)

	if _, err := l.SubmitRevision("", "rev-1", ""); !errors.Is(err, impl.ErrInvalidRevision) {
		t.Fatalf("blank doc error = %v, want ErrInvalidRevision", err)
	}
	if _, err := l.SubmitRevision("doc-1", "", ""); !errors.Is(err, impl.ErrInvalidRevision) {
		t.Fatalf("blank revision error = %v, want ErrInvalidRevision", err)
	}
	submitRevision(t, l, "doc-1", "rev-1", "")
	if _, err := l.SubmitRevision("doc-1", "rev-1", ""); !errors.Is(err, impl.ErrRevisionExists) {
		t.Fatalf("duplicate revision error = %v, want ErrRevisionExists", err)
	}
	if _, err := l.SubmitRevision("doc-1", "rev-2", "rev-missing"); !errors.Is(err, impl.ErrParentNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrParentNotFound", err)
	}
	if _, err := l.SubmitRevision("doc-1", "rev-3", ""); !errors.Is(err, impl.ErrParentNotFound) {
		t.Fatalf("second root error = %v, want ErrParentNotFound", err)
	}
}

func TestBeginArtifactEntersConverting(t *testing.T) {
	l := newLineage()
	l.SetNow(lineageBase)
	submitRevision(t, l, "doc-1", "rev-1", "")

	artifact := beginArtifact(t, l, "doc-1", "rev-1", "art-1")
	if artifact.State != impl.ArtifactStateConverting {
		t.Fatalf("artifact state = %q, want %q", artifact.State, impl.ArtifactStateConverting)
	}
	if artifact.LineageDepth != 0 {
		t.Fatalf("artifact lineage depth = %d, want 0", artifact.LineageDepth)
	}
	if !artifact.CreatedAt.Equal(lineageBase) {
		t.Fatalf("artifact created at = %v, want %v", artifact.CreatedAt, lineageBase)
	}
	if got := artifactOf(t, l, "doc-1", "rev-1"); got.ArtifactID != "art-1" {
		t.Fatalf("stored artifact id = %q, want art-1", got.ArtifactID)
	}

	if _, err := l.BeginArtifact("doc-1", "rev-missing", "art-2"); !errors.Is(err, impl.ErrRevisionNotFound) {
		t.Fatalf("unknown revision artifact error = %v, want ErrRevisionNotFound", err)
	}
	if _, err := l.BeginArtifact("doc-1", "rev-1", "  "); !errors.Is(err, impl.ErrInvalidArtifact) {
		t.Fatalf("blank artifact id error = %v, want ErrInvalidArtifact", err)
	}
}

func TestDuplicateBeginReturnsFirstArtifact(t *testing.T) {
	l := newLineage()
	l.SetNow(lineageBase)
	submitRevision(t, l, "doc-1", "rev-1", "")
	beginArtifact(t, l, "doc-1", "rev-1", "art-1")

	second := beginArtifact(t, l, "doc-1", "rev-1", "art-2")
	if second.ArtifactID != "art-1" {
		t.Fatalf("duplicate begin artifact id = %q, want art-1", second.ArtifactID)
	}
	if second.State != impl.ArtifactStateConverting {
		t.Fatalf("duplicate begin state = %q, want %q", second.State, impl.ArtifactStateConverting)
	}
	if chain := l.ArtifactChain("doc-1"); len(chain) != 1 {
		t.Fatalf("artifact chain length = %d, want 1", len(chain))
	}
}

func TestCompleteArtifactBecomesAvailable(t *testing.T) {
	l := newLineage()
	l.SetNow(lineageBase)
	submitRevision(t, l, "doc-1", "rev-1", "")
	beginArtifact(t, l, "doc-1", "rev-1", "art-1")

	artifact := completeArtifact(t, l, "doc-1", "rev-1", 2048)
	if artifact.State != impl.ArtifactStateAvailable {
		t.Fatalf("completed artifact state = %q, want %q", artifact.State, impl.ArtifactStateAvailable)
	}
	if artifact.Size != 2048 {
		t.Fatalf("completed artifact size = %d, want 2048", artifact.Size)
	}
	if !artifact.CompletedAt.Equal(lineageBase) {
		t.Fatalf("completed at = %v, want %v", artifact.CompletedAt, lineageBase)
	}

	again := completeArtifact(t, l, "doc-1", "rev-1", 9000)
	if again.Size != 2048 {
		t.Fatalf("repeat completion size = %d, want 2048", again.Size)
	}
	if !again.CompletedAt.Equal(lineageBase) {
		t.Fatalf("repeat completion time = %v, want %v", again.CompletedAt, lineageBase)
	}

	resolution, err := l.ResolvePreview("doc-1", "rev-1")
	if err != nil {
		t.Fatalf("ResolvePreview failed: %v", err)
	}
	if resolution.Approximate {
		t.Fatal("exact resolution marked approximate")
	}
	if resolution.Resolution != impl.ResolutionExact {
		t.Fatalf("resolution kind = %q, want %q", resolution.Resolution, impl.ResolutionExact)
	}
	if resolution.ResolvedRevision != "rev-1" || resolution.ArtifactID != "art-1" {
		t.Fatalf("resolution = %+v, want rev-1 art-1", resolution)
	}
}

func TestCompleteArtifactValidation(t *testing.T) {
	l := newLineage()
	l.SetNow(lineageBase)
	submitRevision(t, l, "doc-1", "rev-1", "")

	if _, err := l.CompleteArtifact("doc-1", "rev-1", 1024); !errors.Is(err, impl.ErrArtifactNotFound) {
		t.Fatalf("complete before begin error = %v, want ErrArtifactNotFound", err)
	}
	beginArtifact(t, l, "doc-1", "rev-1", "art-1")
	if _, err := l.CompleteArtifact("doc-1", "rev-1", 0); !errors.Is(err, impl.ErrInvalidArtifact) {
		t.Fatalf("zero size error = %v, want ErrInvalidArtifact", err)
	}
	if state := artifactOf(t, l, "doc-1", "rev-1").State; state != impl.ArtifactStateConverting {
		t.Fatalf("state after zero size = %q, want converting", state)
	}
	if _, err := l.CompleteArtifact("doc-1", "rev-1", 4097); !errors.Is(err, impl.ErrArtifactTooLarge) {
		t.Fatalf("oversized artifact error = %v, want ErrArtifactTooLarge", err)
	}
	if state := artifactOf(t, l, "doc-1", "rev-1").State; state != impl.ArtifactStateConverting {
		t.Fatalf("state after oversized artifact = %q, want converting", state)
	}
}

func TestArtifactCountLimitPerDocument(t *testing.T) {
	l := impl.NewFilePreviewLineage(impl.PreviewConfig{
		MaxArtifactsPerDoc: 1,
		MaxArtifactBytes:   4096,
	})
	l.SetNow(lineageBase)
	submitRevision(t, l, "doc-1", "rev-1", "")
	submitRevision(t, l, "doc-1", "rev-2", "rev-1")
	beginArtifact(t, l, "doc-1", "rev-1", "art-1")
	completeArtifact(t, l, "doc-1", "rev-1", 1024)

	if _, err := l.BeginArtifact("doc-1", "rev-2", "art-2"); !errors.Is(err, impl.ErrArtifactLimit) {
		t.Fatalf("artifact limit error = %v, want ErrArtifactLimit", err)
	}
}

func TestResolveBeforeCompletionNotReady(t *testing.T) {
	l := newLineage()
	l.SetNow(lineageBase)
	submitRevision(t, l, "doc-1", "rev-1", "")
	beginArtifact(t, l, "doc-1", "rev-1", "art-1")

	if _, err := l.ResolvePreview("doc-1", "rev-1"); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("resolve converting error = %v, want ErrNotReady", err)
	}
}

func TestResolveWithoutArtifactNotReady(t *testing.T) {
	l := newLineage()
	l.SetNow(lineageBase)
	submitRevision(t, l, "doc-1", "rev-1", "")

	if _, err := l.ResolvePreview("doc-1", "rev-1"); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("resolve without artifact error = %v, want ErrNotReady", err)
	}
}

func TestResolveUnknownAndAbandonedRevision(t *testing.T) {
	l := newLineage()
	l.SetNow(lineageBase)

	if _, err := l.ResolvePreview("doc-1", "rev-1"); !errors.Is(err, impl.ErrRevisionNotFound) {
		t.Fatalf("resolve unknown error = %v, want ErrRevisionNotFound", err)
	}
	submitRevision(t, l, "doc-1", "rev-1", "")
	if _, err := l.AbandonBranch("doc-1", "rev-1"); err != nil {
		t.Fatalf("AbandonBranch failed: %v", err)
	}
	if _, err := l.ResolvePreview("doc-1", "rev-1"); !errors.Is(err, impl.ErrRevisionAbandoned) {
		t.Fatalf("resolve abandoned error = %v, want ErrRevisionAbandoned", err)
	}
}

func TestAbandonBranchMarksDescendants(t *testing.T) {
	l := newLineage()
	l.SetNow(lineageBase)
	submitRevision(t, l, "doc-1", "rev-1", "")
	submitRevision(t, l, "doc-1", "rev-2", "rev-1")
	submitRevision(t, l, "doc-1", "rev-3", "rev-2")
	beginArtifact(t, l, "doc-1", "rev-3", "art-3")
	completeArtifact(t, l, "doc-1", "rev-3", 512)

	abandoned, err := l.AbandonBranch("doc-1", "rev-2")
	if err != nil {
		t.Fatalf("AbandonBranch failed: %v", err)
	}
	if abandoned != 2 {
		t.Fatalf("abandoned revision count = %d, want 2", abandoned)
	}
	for _, revisionID := range []string{"rev-2", "rev-3"} {
		revision, ok := l.RevisionState("doc-1", revisionID)
		if !ok || revision.State != impl.RevisionStateAbandoned {
			t.Fatalf("%s = %+v, want abandoned", revisionID, revision)
		}
	}
	if current, ok := l.CurrentRevision("doc-1"); ok {
		t.Fatalf("current revision after abandoning the tip = %+v, want none", current)
	}
	artifact := artifactOf(t, l, "doc-1", "rev-3")
	if artifact.State != impl.ArtifactStateInvalidated {
		t.Fatalf("abandoned artifact state = %q, want %q", artifact.State, impl.ArtifactStateInvalidated)
	}
}

func TestPurgeInvalidatedArtifacts(t *testing.T) {
	l := newLineage()
	l.SetNow(lineageBase)
	submitRevision(t, l, "doc-1", "rev-1", "")
	submitRevision(t, l, "doc-1", "rev-2", "rev-1")
	beginArtifact(t, l, "doc-1", "rev-2", "art-2")
	completeArtifact(t, l, "doc-1", "rev-2", 256)
	if _, err := l.AbandonBranch("doc-1", "rev-2"); err != nil {
		t.Fatalf("AbandonBranch failed: %v", err)
	}

	purged, err := l.PurgeInvalidated("doc-1")
	if err != nil {
		t.Fatalf("PurgeInvalidated failed: %v", err)
	}
	if purged != 1 {
		t.Fatalf("purged count = %d, want 1", purged)
	}
	if _, ok := l.ArtifactState("doc-1", "rev-2"); ok {
		t.Fatal("artifact still present after purge")
	}
	again, err := l.PurgeInvalidated("doc-1")
	if err != nil {
		t.Fatalf("repeat PurgeInvalidated failed: %v", err)
	}
	if again != 0 {
		t.Fatalf("repeat purged count = %d, want 0", again)
	}
}

func TestLateCompletionKeepsRevisionOwnership(t *testing.T) {
	l := newLineage()
	l.SetNow(lineageBase)
	submitRevision(t, l, "doc-1", "rev-1", "")
	beginArtifact(t, l, "doc-1", "rev-1", "art-1")
	submitRevision(t, l, "doc-1", "rev-2", "rev-1")

	artifact := completeArtifact(t, l, "doc-1", "rev-1", 1024)
	if artifact.RevisionID != "rev-1" {
		t.Fatalf("completed artifact revision = %q, want rev-1", artifact.RevisionID)
	}
	if artifact.State != impl.ArtifactStateAvailable {
		t.Fatalf("late artifact state = %q, want available", artifact.State)
	}
	current, ok := l.CurrentRevision("doc-1")
	if !ok || current.RevisionID != "rev-2" {
		t.Fatalf("current revision = %+v, want rev-2", current)
	}
	if _, ok := l.ArtifactState("doc-1", "rev-2"); ok {
		t.Fatal("late completion created an artifact on rev-2")
	}
	chain := l.ArtifactChain("doc-1")
	if len(chain) != 1 || chain[0].RevisionID != "rev-1" {
		t.Fatalf("artifact chain = %+v, want one artifact on rev-1", chain)
	}
	resolution, err := l.ResolvePreview("doc-1", "rev-1")
	if err != nil {
		t.Fatalf("ResolvePreview(rev-1) failed: %v", err)
	}
	if resolution.Resolution != impl.ResolutionExact || resolution.Approximate {
		t.Fatalf("rev-1 resolution = %+v, want exact", resolution)
	}
}

func TestExportRestorePreservesLineage(t *testing.T) {
	l := newLineage()
	l.SetNow(lineageBase)
	submitRevision(t, l, "doc-1", "rev-1", "")
	submitRevision(t, l, "doc-1", "rev-2", "rev-1")
	beginArtifact(t, l, "doc-1", "rev-1", "art-1")
	completeArtifact(t, l, "doc-1", "rev-1", 1024)

	data, err := l.Export()
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	restored := newLineage()
	restored.SetNow(lineageBase)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	current, ok := restored.CurrentRevision("doc-1")
	if !ok || current.RevisionID != "rev-2" {
		t.Fatalf("restored current revision = %+v, want rev-2", current)
	}
	first, ok := restored.RevisionState("doc-1", "rev-1")
	if !ok || first.State != impl.RevisionStateSuperseded {
		t.Fatalf("restored rev-1 = %+v, want superseded", first)
	}
	resolution, err := restored.ResolvePreview("doc-1", "rev-1")
	if err != nil {
		t.Fatalf("restored ResolvePreview failed: %v", err)
	}
	if resolution.Resolution != impl.ResolutionExact || resolution.ArtifactID != "art-1" {
		t.Fatalf("restored resolution = %+v, want exact art-1", resolution)
	}
	again := beginArtifact(t, restored, "doc-1", "rev-1", "art-2")
	if again.ArtifactID != "art-1" || again.State != impl.ArtifactStateAvailable {
		t.Fatalf("artifact after restore = %+v, want first artifact", again)
	}
}

func TestRestoreMalformedKeepsContent(t *testing.T) {
	l := newLineage()
	l.SetNow(lineageBase)
	submitRevision(t, l, "doc-1", "rev-1", "")

	if err := l.Restore([]byte(`{"revisions":[`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	current, ok := l.CurrentRevision("doc-1")
	if !ok || current.RevisionID != "rev-1" || current.State != impl.RevisionStateCurrent {
		t.Fatalf("current revision after malformed restore = %+v, want rev-1", current)
	}
}
