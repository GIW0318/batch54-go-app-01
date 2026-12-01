package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch54-go-app-collab-10"
)

const collabNamespace = "ns-main"

func newLedger(t *testing.T) *impl.CollabTransclusionLedger {
	t.Helper()
	return impl.NewCollabTransclusionLedger(impl.LedgerConfig{
		MaxBlocks:     32,
		MaxReferences: 64,
	})
}

func registerBlock(t *testing.T, l *impl.CollabTransclusionLedger, docID, blockID, content string) impl.Block {
	t.Helper()
	block, err := l.RegisterBlock(impl.Block{
		DocID:     docID,
		BlockID:   blockID,
		Namespace: collabNamespace,
		Content:   content,
	})
	if err != nil {
		t.Fatalf("RegisterBlock(%q, %q) failed: %v", docID, blockID, err)
	}
	return block
}

func createReference(t *testing.T, l *impl.CollabTransclusionLedger, req impl.ReferenceRequest) impl.ContentReference {
	t.Helper()
	ref, err := l.CreateReference(req)
	if err != nil {
		t.Fatalf("CreateReference(%+v) failed: %v", req, err)
	}
	return ref
}

func liveRefRequest(sourceDoc, sourceBlock, targetDoc, targetBlock, position string) impl.ReferenceRequest {
	return impl.ReferenceRequest{
		SourceDocID:    sourceDoc,
		SourceBlockID:  sourceBlock,
		TargetDocID:    targetDoc,
		TargetBlockID:  targetBlock,
		TargetPosition: position,
	}
}

func TestRegisterBlockValidation(t *testing.T) {
	l := newLedger(t)

	block := registerBlock(t, l, "doc-a", "a1", "alpha")
	if block.Generation != 1 || !block.Available {
		t.Fatalf("new block = %+v, want generation 1 and available", block)
	}
	if block.DocID != "doc-a" || block.BlockID != "a1" || block.Namespace != collabNamespace || block.Content != "alpha" {
		t.Fatalf("new block fields = %+v", block)
	}
	if _, err := l.RegisterBlock(impl.Block{DocID: " ", BlockID: "a2", Namespace: collabNamespace}); !errors.Is(err, impl.ErrInvalidBlock) {
		t.Fatalf("blank doc error = %v, want ErrInvalidBlock", err)
	}
	if _, err := l.RegisterBlock(impl.Block{DocID: "doc-a", BlockID: " ", Namespace: collabNamespace}); !errors.Is(err, impl.ErrInvalidBlock) {
		t.Fatalf("blank block error = %v, want ErrInvalidBlock", err)
	}
	if _, err := l.RegisterBlock(impl.Block{DocID: "doc-a", BlockID: "a2", Namespace: " "}); !errors.Is(err, impl.ErrInvalidBlock) {
		t.Fatalf("blank namespace error = %v, want ErrInvalidBlock", err)
	}
	if _, err := l.RegisterBlock(impl.Block{DocID: "doc-a", BlockID: "a1", Namespace: collabNamespace}); !errors.Is(err, impl.ErrBlockExists) {
		t.Fatalf("duplicate block error = %v, want ErrBlockExists", err)
	}

	limited := impl.NewCollabTransclusionLedger(impl.LedgerConfig{MaxBlocks: 2, MaxReferences: 4})
	registerBlock(t, limited, "doc-a", "a1", "alpha")
	registerBlock(t, limited, "doc-a", "a2", "beta")
	if _, err := limited.RegisterBlock(impl.Block{DocID: "doc-a", BlockID: "a3", Namespace: collabNamespace}); !errors.Is(err, impl.ErrBlockLimit) {
		t.Fatalf("third block error = %v, want ErrBlockLimit", err)
	}
}

func TestCreateReferencePending(t *testing.T) {
	l := newLedger(t)
	registerBlock(t, l, "doc-a", "a1", "target body")

	ref := createReference(t, l, impl.ReferenceRequest{
		TargetDocID:    "doc-a",
		TargetBlockID:  "a1",
		TargetPosition: "p1",
	})
	if ref.ReferenceID == "" {
		t.Fatal("pending reference id is empty")
	}
	if ref.State != impl.ReferenceStatePending {
		t.Fatalf("pending reference state = %q, want %q", ref.State, impl.ReferenceStatePending)
	}
	if ref.Generation != 0 || ref.Content != "" {
		t.Fatalf("pending reference content = %q/%d, want empty", ref.Content, ref.Generation)
	}
	if _, err := l.Resolve(ref.ReferenceID); !errors.Is(err, impl.ErrReferencePending) {
		t.Fatalf("Resolve(pending) error = %v, want ErrReferencePending", err)
	}
	list := l.ListReferences("doc-a")
	if len(list) != 1 || list[0].ReferenceID != ref.ReferenceID || list[0].State != impl.ReferenceStatePending {
		t.Fatalf("pending list = %+v, want the pending reference", list)
	}
}

func TestBindSourceMakesLive(t *testing.T) {
	l := newLedger(t)
	registerBlock(t, l, "doc-a", "a1", "target body")
	registerBlock(t, l, "doc-b", "b1", "alpha")
	ref := createReference(t, l, impl.ReferenceRequest{
		TargetDocID:    "doc-a",
		TargetBlockID:  "a1",
		TargetPosition: "p1",
	})

	bound, err := l.BindSource(ref.ReferenceID, "doc-b", "b1")
	if err != nil {
		t.Fatalf("BindSource failed: %v", err)
	}
	if bound.State != impl.ReferenceStateLive || bound.SourceBlockID != "b1" {
		t.Fatalf("bound reference = %+v, want live on b1", bound)
	}
	if bound.Generation != 1 || bound.Content != "alpha" {
		t.Fatalf("bound content = %q gen %d, want alpha gen 1", bound.Content, bound.Generation)
	}
	resolved, err := l.Resolve(ref.ReferenceID)
	if err != nil {
		t.Fatalf("Resolve(live) failed: %v", err)
	}
	if resolved.Mode != impl.ModeLive || resolved.ReadOnly || resolved.Content != "alpha" || resolved.Generation != 1 {
		t.Fatalf("resolved live = %+v, want live alpha gen 1", resolved)
	}
	if _, err := l.BindSource(ref.ReferenceID, "doc-b", "b1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("repeat BindSource error = %v, want ErrStateConflict", err)
	}
	if _, err := l.BindSource("ref-missing", "doc-b", "b1"); !errors.Is(err, impl.ErrReferenceNotFound) {
		t.Fatalf("unknown BindSource error = %v, want ErrReferenceNotFound", err)
	}
}

func TestCreateReferenceLive(t *testing.T) {
	l := newLedger(t)
	registerBlock(t, l, "doc-a", "a1", "target body")
	registerBlock(t, l, "doc-b", "b1", "alpha")

	ref := createReference(t, l, liveRefRequest("doc-b", "b1", "doc-a", "a1", "p1"))
	if ref.State != impl.ReferenceStateLive || ref.Generation != 1 || ref.Content != "alpha" {
		t.Fatalf("live reference = %+v, want live alpha gen 1", ref)
	}
	if ref.SourceDocID != "doc-b" || ref.SourceBlockID != "b1" || ref.TargetPosition != "p1" {
		t.Fatalf("live reference fields = %+v", ref)
	}
	if _, ok := l.Reference(ref.ReferenceID); !ok {
		t.Fatal("Reference(live) lookup returned false")
	}
	list := l.ListReferences("doc-a")
	if len(list) != 1 || list[0].ReferenceID != ref.ReferenceID {
		t.Fatalf("live list = %+v, want the live reference", list)
	}
}

func TestDuplicateSameSourceReturnsExisting(t *testing.T) {
	l := newLedger(t)
	registerBlock(t, l, "doc-a", "a1", "target body")
	registerBlock(t, l, "doc-b", "b1", "alpha")
	req := liveRefRequest("doc-b", "b1", "doc-a", "a1", "p1")

	first := createReference(t, l, req)
	second := createReference(t, l, req)
	if second.ReferenceID != first.ReferenceID {
		t.Fatalf("duplicate reference id = %q, want existing %q", second.ReferenceID, first.ReferenceID)
	}
	if got := len(l.ListReferences("doc-a")); got != 1 {
		t.Fatalf("duplicate created %d references, want 1", got)
	}
	updated, err := l.PropagateUpdate("doc-b", "b1", "beta")
	if err != nil {
		t.Fatalf("PropagateUpdate failed: %v", err)
	}
	if updated != 1 {
		t.Fatalf("updated references = %d, want 1 despite duplicate create", updated)
	}
	resolved, err := l.Resolve(first.ReferenceID)
	if err != nil {
		t.Fatalf("Resolve after update failed: %v", err)
	}
	if resolved.Content != "beta" || resolved.Generation != 2 {
		t.Fatalf("resolved content = %q gen %d, want beta gen 2", resolved.Content, resolved.Generation)
	}
}

func TestPositionOccupiedByDifferentSource(t *testing.T) {
	l := newLedger(t)
	registerBlock(t, l, "doc-a", "a1", "target body")
	registerBlock(t, l, "doc-b", "b1", "alpha")
	registerBlock(t, l, "doc-b", "b2", "gamma")
	first := createReference(t, l, liveRefRequest("doc-b", "b1", "doc-a", "a1", "p1"))

	if _, err := l.CreateReference(liveRefRequest("doc-b", "b2", "doc-a", "a1", "p1")); !errors.Is(err, impl.ErrPositionOccupied) {
		t.Fatalf("second source at same position error = %v, want ErrPositionOccupied", err)
	}
	list := l.ListReferences("doc-a")
	if len(list) != 1 || list[0].ReferenceID != first.ReferenceID || list[0].SourceBlockID != "b1" {
		t.Fatalf("list after occupied position = %+v, want only b1", list)
	}
}

func TestSelfReferenceRejected(t *testing.T) {
	l := newLedger(t)
	registerBlock(t, l, "doc-a", "a1", "alpha")

	if _, err := l.CreateReference(liveRefRequest("doc-a", "a1", "doc-a", "a1", "p1")); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("self reference error = %v, want ErrCycle", err)
	}
	if got := len(l.ListReferences("doc-a")); got != 0 {
		t.Fatalf("references after self reference = %d, want 0", got)
	}
}

func TestCrossDocumentCycleRejected(t *testing.T) {
	l := newLedger(t)
	registerBlock(t, l, "doc-a", "a1", "alpha body")
	registerBlock(t, l, "doc-b", "b1", "beta body")

	first := createReference(t, l, liveRefRequest("doc-b", "b1", "doc-a", "a1", "p1"))
	reverse := liveRefRequest("doc-a", "a1", "doc-b", "b1", "p2")
	if _, err := l.CreateReference(reverse); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("reverse reference error = %v, want ErrCycle", err)
	}
	check, err := l.DetectCycle(reverse)
	if err != nil {
		t.Fatalf("DetectCycle failed: %v", err)
	}
	if !check.WouldCycle || len(check.Path) < 2 {
		t.Fatalf("cycle check = %+v, want would-cycle path", check)
	}
	if got := len(l.ListReferences("doc-b")); got != 0 {
		t.Fatalf("doc-b references after rejected cycle = %d, want 0", got)
	}
	resolved, err := l.Resolve(first.ReferenceID)
	if err != nil {
		t.Fatalf("Resolve original reference failed: %v", err)
	}
	if resolved.Content != "beta body" || resolved.Mode != impl.ModeLive {
		t.Fatalf("original reference after rejected cycle = %+v, want live beta body", resolved)
	}
}

func TestPropagateUpdateLiveOnly(t *testing.T) {
	l := newLedger(t)
	registerBlock(t, l, "doc-a", "a1", "slot one")
	registerBlock(t, l, "doc-a", "a2", "slot two")
	registerBlock(t, l, "doc-b", "b1", "alpha")

	live := createReference(t, l, liveRefRequest("doc-b", "b1", "doc-a", "a1", "p1"))
	snapshot := createReference(t, l, liveRefRequest("doc-b", "b1", "doc-a", "a2", "p2"))
	if _, err := l.SnapshotReference(snapshot.ReferenceID); err != nil {
		t.Fatalf("SnapshotReference failed: %v", err)
	}

	updated, err := l.PropagateUpdate("doc-b", "b1", "beta")
	if err != nil {
		t.Fatalf("PropagateUpdate failed: %v", err)
	}
	if updated != 1 {
		t.Fatalf("updated count = %d, want 1 live reference", updated)
	}
	liveView, err := l.Resolve(live.ReferenceID)
	if err != nil {
		t.Fatalf("Resolve(live) failed: %v", err)
	}
	if liveView.Content != "beta" || liveView.Generation != 2 || liveView.Mode != impl.ModeLive {
		t.Fatalf("live view = %+v, want live beta gen 2", liveView)
	}
	snapshotView, err := l.Resolve(snapshot.ReferenceID)
	if err != nil {
		t.Fatalf("Resolve(snapshot) failed: %v", err)
	}
	if snapshotView.Content != "alpha" || snapshotView.Generation != 1 || snapshotView.Mode != impl.ModeSnapshot {
		t.Fatalf("snapshot view = %+v, want frozen alpha gen 1", snapshotView)
	}
	if snapshotView.ReadOnly != true {
		t.Fatalf("snapshot read-only = %v, want true", snapshotView.ReadOnly)
	}
	if _, err := l.PropagateUpdate("doc-b", "b-missing", "gamma"); !errors.Is(err, impl.ErrBlockNotFound) {
		t.Fatalf("unknown source update error = %v, want ErrBlockNotFound", err)
	}
}

func TestSnapshotReferenceFreezesContent(t *testing.T) {
	l := newLedger(t)
	registerBlock(t, l, "doc-a", "a1", "slot one")
	registerBlock(t, l, "doc-b", "b1", "alpha")
	registerBlock(t, l, "doc-b", "b2", "gamma")
	live := createReference(t, l, liveRefRequest("doc-b", "b1", "doc-a", "a1", "p1"))

	frozen, err := l.SnapshotReference(live.ReferenceID)
	if err != nil {
		t.Fatalf("SnapshotReference failed: %v", err)
	}
	if frozen.State != impl.ReferenceStateSnapshot || frozen.Content != "alpha" || frozen.Generation != 1 {
		t.Fatalf("frozen reference = %+v, want snapshot alpha gen 1", frozen)
	}
	if _, err := l.PropagateUpdate("doc-b", "b1", "beta"); err != nil {
		t.Fatalf("PropagateUpdate failed: %v", err)
	}
	view, err := l.Resolve(live.ReferenceID)
	if err != nil {
		t.Fatalf("Resolve(snapshot) failed: %v", err)
	}
	if view.Content != "alpha" || view.Generation != 1 {
		t.Fatalf("snapshot after update = %+v, want alpha gen 1 kept", view)
	}
	again, err := l.SnapshotReference(live.ReferenceID)
	if err != nil {
		t.Fatalf("repeat SnapshotReference failed: %v", err)
	}
	if again.State != impl.ReferenceStateSnapshot || again.Content != "alpha" {
		t.Fatalf("repeat snapshot = %+v, want unchanged", again)
	}
	pending := createReference(t, l, impl.ReferenceRequest{
		TargetDocID: "doc-a", TargetBlockID: "a1", TargetPosition: "p2",
	})
	if _, err := l.SnapshotReference(pending.ReferenceID); !errors.Is(err, impl.ErrReferencePending) {
		t.Fatalf("SnapshotReference(pending) error = %v, want ErrReferencePending", err)
	}
}

func TestMarkSourceUnavailableDegrades(t *testing.T) {
	l := newLedger(t)
	registerBlock(t, l, "doc-a", "a1", "slot one")
	registerBlock(t, l, "doc-b", "b1", "alpha")
	ref := createReference(t, l, liveRefRequest("doc-b", "b1", "doc-a", "a1", "p1"))

	affected, err := l.MarkSourceUnavailable("doc-b", "b1")
	if err != nil {
		t.Fatalf("MarkSourceUnavailable failed: %v", err)
	}
	if affected != 1 {
		t.Fatalf("degraded references = %d, want 1", affected)
	}
	view, err := l.Resolve(ref.ReferenceID)
	if err != nil {
		t.Fatalf("Resolve(degraded) failed: %v", err)
	}
	if view.Mode != impl.ModeSnapshot || !view.ReadOnly {
		t.Fatalf("degraded view = %+v, want read-only snapshot", view)
	}
	if view.Content != "alpha" || view.Generation != 1 {
		t.Fatalf("degraded content = %q gen %d, want alpha gen 1 retained", view.Content, view.Generation)
	}
	stored, ok := l.Reference(ref.ReferenceID)
	if !ok || stored.State != impl.ReferenceStateSnapshot {
		t.Fatalf("stored degraded reference = %+v/%v, want snapshot", stored, ok)
	}
	if _, err := l.PropagateUpdate("doc-b", "b1", "beta"); !errors.Is(err, impl.ErrSourceUnavailable) {
		t.Fatalf("update unavailable source error = %v, want ErrSourceUnavailable", err)
	}
	if _, err := l.MarkSourceUnavailable("doc-b", "b-missing"); !errors.Is(err, impl.ErrBlockNotFound) {
		t.Fatalf("unavailable unknown source error = %v, want ErrBlockNotFound", err)
	}
}

func TestDetachFreesPosition(t *testing.T) {
	l := newLedger(t)
	registerBlock(t, l, "doc-a", "a1", "slot one")
	registerBlock(t, l, "doc-b", "b1", "alpha")
	registerBlock(t, l, "doc-b", "b2", "gamma")
	ref := createReference(t, l, liveRefRequest("doc-b", "b1", "doc-a", "a1", "p1"))

	detached, err := l.Detach(ref.ReferenceID, "author removed")
	if err != nil {
		t.Fatalf("Detach failed: %v", err)
	}
	if detached.State != impl.ReferenceStateDetached || detached.DetachReason != "author removed" {
		t.Fatalf("detached reference = %+v, want detached with reason", detached)
	}
	if _, err := l.Resolve(ref.ReferenceID); !errors.Is(err, impl.ErrReferenceDetached) {
		t.Fatalf("Resolve(detached) error = %v, want ErrReferenceDetached", err)
	}
	if got := len(l.ListReferences("doc-a")); got != 0 {
		t.Fatalf("references after detach = %d, want 0", got)
	}
	if _, err := l.Detach(ref.ReferenceID, "again"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("repeat Detach error = %v, want ErrStateConflict", err)
	}
	if _, err := l.Detach("ref-missing", "none"); !errors.Is(err, impl.ErrReferenceNotFound) {
		t.Fatalf("unknown Detach error = %v, want ErrReferenceNotFound", err)
	}

	replacement := createReference(t, l, liveRefRequest("doc-b", "b2", "doc-a", "a1", "p1"))
	if replacement.State != impl.ReferenceStateLive || replacement.SourceBlockID != "b2" {
		t.Fatalf("replacement reference = %+v, want live on b2", replacement)
	}
	if got := len(l.ListReferences("doc-a")); got != 1 {
		t.Fatalf("references after replacement = %d, want 1", got)
	}
}

func TestListReferencesSortedExcludesDetached(t *testing.T) {
	l := newLedger(t)
	registerBlock(t, l, "doc-x", "x1", "target body")
	registerBlock(t, l, "doc-y", "y1", "one")
	registerBlock(t, l, "doc-y", "y2", "two")
	registerBlock(t, l, "doc-y", "y3", "three")
	first := createReference(t, l, liveRefRequest("doc-y", "y1", "doc-x", "x1", "p3"))
	middle := createReference(t, l, liveRefRequest("doc-y", "y2", "doc-x", "x1", "p1"))
	last := createReference(t, l, liveRefRequest("doc-y", "y3", "doc-x", "x1", "p2"))
	if _, err := l.Detach(middle.ReferenceID, "gone"); err != nil {
		t.Fatalf("Detach failed: %v", err)
	}

	list := l.ListReferences("doc-x")
	if len(list) != 2 {
		t.Fatalf("listed references = %d, want 2", len(list))
	}
	if list[0].ReferenceID != last.ReferenceID || list[0].TargetPosition != "p2" {
		t.Fatalf("list[0] = %+v, want p2 reference", list[0])
	}
	if list[1].ReferenceID != first.ReferenceID || list[1].TargetPosition != "p3" {
		t.Fatalf("list[1] = %+v, want p3 reference", list[1])
	}
	stored, ok := l.Reference(middle.ReferenceID)
	if !ok || stored.State != impl.ReferenceStateDetached {
		t.Fatalf("detached reference lookup = %+v/%v, want detached kept", stored, ok)
	}
	if got := l.ListReferences("doc-empty"); len(got) != 0 {
		t.Fatalf("references of empty document = %+v, want none", got)
	}
}

func TestSnapshotRestoreReferenceModes(t *testing.T) {
	l := newLedger(t)
	registerBlock(t, l, "doc-a", "a1", "slot one")
	registerBlock(t, l, "doc-a", "a2", "slot two")
	registerBlock(t, l, "doc-b", "b1", "v1")
	live := createReference(t, l, liveRefRequest("doc-b", "b1", "doc-a", "a1", "p1"))
	frozen := createReference(t, l, liveRefRequest("doc-b", "b1", "doc-a", "a2", "p2"))
	if _, err := l.SnapshotReference(frozen.ReferenceID); err != nil {
		t.Fatalf("SnapshotReference failed: %v", err)
	}
	if _, err := l.PropagateUpdate("doc-b", "b1", "v2"); err != nil {
		t.Fatalf("PropagateUpdate failed: %v", err)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned empty payload")
	}

	restored := newLedger(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	liveView, err := restored.Resolve(live.ReferenceID)
	if err != nil {
		t.Fatalf("restored Resolve(live) failed: %v", err)
	}
	if liveView.Content != "v2" || liveView.Generation != 2 || liveView.Mode != impl.ModeLive {
		t.Fatalf("restored live view = %+v, want v2 live gen 2", liveView)
	}
	frozenView, err := restored.Resolve(frozen.ReferenceID)
	if err != nil {
		t.Fatalf("restored Resolve(frozen) failed: %v", err)
	}
	if frozenView.Content != "v1" || frozenView.Generation != 1 || frozenView.Mode != impl.ModeSnapshot {
		t.Fatalf("restored frozen view = %+v, want v1 snapshot gen 1", frozenView)
	}
	updated, err := restored.PropagateUpdate("doc-b", "b1", "v3")
	if err != nil {
		t.Fatalf("restored PropagateUpdate failed: %v", err)
	}
	if updated != 1 {
		t.Fatalf("restored updated count = %d, want 1", updated)
	}
	if err := restored.Restore([]byte(`{"blocks":[`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	after, err := restored.Resolve(live.ReferenceID)
	if err != nil {
		t.Fatalf("Resolve after malformed restore failed: %v", err)
	}
	if after.Content != "v3" || after.Generation != 3 {
		t.Fatalf("view after malformed restore = %+v, want v3 gen 3 kept", after)
	}
}

func TestConcurrentCreateSamePosition(t *testing.T) {
	l := newLedger(t)
	registerBlock(t, l, "doc-a", "a1", "slot one")
	registerBlock(t, l, "doc-b", "b1", "alpha")
	req := liveRefRequest("doc-b", "b1", "doc-a", "a1", "p1")

	var wg sync.WaitGroup
	refs := make([]impl.ContentReference, 2)
	errs := make([]error, 2)
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			refs[i], errs[i] = l.CreateReference(req)
		}(i)
	}
	close(start)
	wg.Wait()

	for i := 0; i < 2; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent CreateReference[%d] error = %v", i, errs[i])
		}
		if refs[i].State != impl.ReferenceStateLive {
			t.Fatalf("concurrent reference[%d] state = %q, want live", i, refs[i].State)
		}
	}
	if refs[0].ReferenceID != refs[1].ReferenceID {
		t.Fatalf("concurrent reference ids = %q/%q, want one shared reference", refs[0].ReferenceID, refs[1].ReferenceID)
	}
	if got := len(l.ListReferences("doc-a")); got != 1 {
		t.Fatalf("references after concurrent create = %d, want 1", got)
	}
}
