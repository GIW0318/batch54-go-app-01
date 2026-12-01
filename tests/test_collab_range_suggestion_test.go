package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch54-go-app-collab-03"
)

func newSuggestionService(maxPending int) *impl.CollabRangeSuggestion {
	return impl.NewCollabRangeSuggestion(impl.SuggestionConfig{MaxPendingPerDoc: maxPending})
}

func mustCreateDocument(t *testing.T, c *impl.CollabRangeSuggestion, documentID, content string) impl.DocumentVersion {
	t.Helper()
	doc, err := c.CreateDocument(documentID, content)
	if err != nil {
		t.Fatalf("CreateDocument(%q) failed: %v", documentID, err)
	}
	return doc
}

func mustPropose(t *testing.T, c *impl.CollabRangeSuggestion, documentID string, proposal impl.Proposal) impl.Suggestion {
	t.Helper()
	s, err := c.Propose(documentID, proposal)
	if err != nil {
		t.Fatalf("Propose(%q, %+v) failed: %v", documentID, proposal, err)
	}
	return s
}

func mustDocument(t *testing.T, c *impl.CollabRangeSuggestion, documentID string) impl.DocumentVersion {
	t.Helper()
	doc, ok := c.Document(documentID)
	if !ok {
		t.Fatalf("Document(%q) missing", documentID)
	}
	return doc
}

func TestCreateDocumentValidation(t *testing.T) {
	c := newSuggestionService(8)
	if _, err := c.CreateDocument("  ", "content"); !errors.Is(err, impl.ErrInvalidDocument) {
		t.Fatalf("blank document error = %v, want ErrInvalidDocument", err)
	}
	doc := mustCreateDocument(t, c, "doc-1", "hello world")
	if doc.Version != 1 || doc.Content != "hello world" {
		t.Fatalf("created document = %+v, want version 1 with content", doc)
	}
	if _, err := c.CreateDocument("doc-1", "again"); !errors.Is(err, impl.ErrDocumentExists) {
		t.Fatalf("duplicate document error = %v, want ErrDocumentExists", err)
	}
	current := mustDocument(t, c, "doc-1")
	if current.Version != 1 || current.Content != "hello world" {
		t.Fatalf("current document = %+v, want unchanged version 1", current)
	}
}

func TestProposeValidations(t *testing.T) {
	c := newSuggestionService(8)
	mustCreateDocument(t, c, "doc-1", "hello world")
	if _, err := c.Propose("doc-missing", impl.Proposal{Author: "alice", Start: 0, End: 5, Quoted: "hello", Replacement: "HELLO"}); !errors.Is(err, impl.ErrDocumentNotFound) {
		t.Fatalf("unknown document error = %v, want ErrDocumentNotFound", err)
	}
	invalid := []impl.Proposal{
		{Author: " ", Start: 0, End: 5, Quoted: "hello", Replacement: "HELLO"},
		{Author: "alice", Start: -1, End: 5, Quoted: "hello", Replacement: "HELLO"},
		{Author: "alice", Start: 5, End: 3, Quoted: "lo", Replacement: "HELLO"},
		{Author: "alice", Start: 0, End: 12, Quoted: "hello world!", Replacement: "HELLO"},
	}
	for i, proposal := range invalid {
		if _, err := c.Propose("doc-1", proposal); !errors.Is(err, impl.ErrInvalidProposal) {
			t.Fatalf("invalid proposal %d error = %v, want ErrInvalidProposal", i, err)
		}
	}
	if _, err := c.Propose("doc-1", impl.Proposal{Author: "alice", Start: 0, End: 5, Quoted: "world", Replacement: "HELLO"}); !errors.Is(err, impl.ErrQuoteMismatch) {
		t.Fatalf("mismatched quote error = %v, want ErrQuoteMismatch", err)
	}
	s := mustPropose(t, c, "doc-1", impl.Proposal{Author: "alice", Start: 0, End: 5, Quoted: "hello", Replacement: "HELLO"})
	if s.State != impl.SuggestionStatePending || s.Seq != 1 || s.Version != 0 {
		t.Fatalf("proposed suggestion = %+v, want pending sequence 1 version 0", s)
	}
	if s.DocumentID != "doc-1" || s.Author != "alice" || s.Quoted != "hello" || s.Replacement != "HELLO" {
		t.Fatalf("proposed suggestion payload = %+v", s)
	}
	if got := c.PendingCount("doc-1"); got != 1 {
		t.Fatalf("pending count = %d, want 1", got)
	}
}

func TestProposeQueuesByRange(t *testing.T) {
	c := newSuggestionService(8)
	mustCreateDocument(t, c, "doc-1", "hello world")
	p1 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "alice", Start: 0, End: 5, Quoted: "hello", Replacement: "HELLO"})
	p2 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "bob", Start: 0, End: 5, Quoted: "hello", Replacement: "hi"})
	p3 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "carol", Start: 6, End: 11, Quoted: "world", Replacement: "earth"})

	queue, err := c.ListQueue("doc-1", 0, 5)
	if err != nil {
		t.Fatalf("ListQueue(0,5) failed: %v", err)
	}
	if queue.Head != p1.ID || !reflect.DeepEqual(queue.PendingIDs, []string{p1.ID, p2.ID}) {
		t.Fatalf("first queue = %+v, want head %s with [%s %s]", queue, p1.ID, p1.ID, p2.ID)
	}
	queue, err = c.ListQueue("doc-1", 6, 11)
	if err != nil {
		t.Fatalf("ListQueue(6,11) failed: %v", err)
	}
	if queue.Head != p3.ID || !reflect.DeepEqual(queue.PendingIDs, []string{p3.ID}) {
		t.Fatalf("second queue = %+v, want only %s", queue, p3.ID)
	}
	if got, ok := c.GetProposal("doc-1", p1.ID); !ok || got.State != impl.SuggestionStatePending {
		t.Fatalf("GetProposal = %+v (ok=%v), want pending", got, ok)
	}
	if _, ok := c.GetProposal("doc-2", p1.ID); ok {
		t.Fatal("suggestion found under the wrong document")
	}
	if got := c.PendingCount("doc-1"); got != 3 {
		t.Fatalf("pending count = %d, want 3", got)
	}
}

func TestAcceptNonHeadRejected(t *testing.T) {
	c := newSuggestionService(8)
	mustCreateDocument(t, c, "doc-1", "hello world")
	p1 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "alice", Start: 0, End: 5, Quoted: "hello", Replacement: "HELLO"})
	p2 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "bob", Start: 0, End: 5, Quoted: "hello", Replacement: "hi"})
	_ = p1

	if _, err := c.Accept("doc-1", p2.ID); !errors.Is(err, impl.ErrNotQueueHead) {
		t.Fatalf("Accept(non-head) error = %v, want ErrNotQueueHead", err)
	}
	if got, _ := c.GetProposal("doc-1", p2.ID); got.State != impl.SuggestionStatePending {
		t.Fatalf("non-head state = %q, want pending", got.State)
	}
	doc := mustDocument(t, c, "doc-1")
	if doc.Version != 1 || doc.Content != "hello world" {
		t.Fatalf("document after rejected accept = %+v, want unchanged", doc)
	}
}

func TestAcceptHeadAppliesAndAdvancesQueue(t *testing.T) {
	c := newSuggestionService(8)
	mustCreateDocument(t, c, "doc-1", "hello world")
	p1 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "alice", Start: 0, End: 5, Quoted: "hello", Replacement: "HELLO"})
	p2 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "bob", Start: 0, End: 5, Quoted: "hello", Replacement: "hi"})

	doc, err := c.Accept("doc-1", p1.ID)
	if err != nil {
		t.Fatalf("Accept(head) failed: %v", err)
	}
	if doc.Version != 2 || doc.Content != "HELLO world" {
		t.Fatalf("document after accept = %+v, want version 2 HELLO world", doc)
	}
	accepted, ok := c.GetProposal("doc-1", p1.ID)
	if !ok || accepted.State != impl.SuggestionStateAccepted || accepted.Version != 2 {
		t.Fatalf("accepted suggestion = %+v (ok=%v), want accepted at version 2", accepted, ok)
	}
	queue, err := c.ListQueue("doc-1", 0, 5)
	if err != nil {
		t.Fatalf("ListQueue failed: %v", err)
	}
	if queue.Head != p2.ID || !reflect.DeepEqual(queue.PendingIDs, []string{p2.ID}) {
		t.Fatalf("queue after accept = %+v, want head %s", queue, p2.ID)
	}
}

func TestAcceptAfterRejectRejected(t *testing.T) {
	c := newSuggestionService(8)
	mustCreateDocument(t, c, "doc-1", "hello world")
	p1 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "alice", Start: 0, End: 5, Quoted: "hello", Replacement: "HELLO"})
	rejected, err := c.Reject("doc-1", p1.ID)
	if err != nil {
		t.Fatalf("Reject failed: %v", err)
	}
	if rejected.State != impl.SuggestionStateRejected {
		t.Fatalf("rejected state = %q, want rejected", rejected.State)
	}
	if _, err := c.Accept("doc-1", p1.ID); !errors.Is(err, impl.ErrSuggestionClosed) {
		t.Fatalf("Accept after reject error = %v, want ErrSuggestionClosed", err)
	}
	if got, _ := c.GetProposal("doc-1", p1.ID); got.State != impl.SuggestionStateRejected {
		t.Fatalf("state after second decision = %q, want rejected", got.State)
	}
	if _, err := c.Reject("doc-missing", p1.ID); !errors.Is(err, impl.ErrDocumentNotFound) {
		t.Fatalf("Reject on unknown document error = %v, want ErrDocumentNotFound", err)
	}
}

func TestAcceptAfterExpireRejected(t *testing.T) {
	c := newSuggestionService(8)
	mustCreateDocument(t, c, "doc-1", "hello world")
	p1 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "alice", Start: 0, End: 5, Quoted: "hello", Replacement: "HELLO"})
	expired, err := c.Expire("doc-1", p1.ID)
	if err != nil {
		t.Fatalf("Expire failed: %v", err)
	}
	if expired.State != impl.SuggestionStateExpired {
		t.Fatalf("expired state = %q, want expired", expired.State)
	}
	if _, err := c.Accept("doc-1", p1.ID); !errors.Is(err, impl.ErrSuggestionClosed) {
		t.Fatalf("Accept after expire error = %v, want ErrSuggestionClosed", err)
	}
	if _, err := c.Reject("doc-1", p1.ID); !errors.Is(err, impl.ErrSuggestionClosed) {
		t.Fatalf("Reject after expire error = %v, want ErrSuggestionClosed", err)
	}
	if doc := mustDocument(t, c, "doc-1"); doc.Version != 1 {
		t.Fatalf("document version after expiry = %d, want 1", doc.Version)
	}
}

func TestRejectTwiceIsClosed(t *testing.T) {
	c := newSuggestionService(8)
	mustCreateDocument(t, c, "doc-1", "hello world")
	p1 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "alice", Start: 0, End: 5, Quoted: "hello", Replacement: "HELLO"})
	if _, err := c.Reject("doc-1", p1.ID); err != nil {
		t.Fatalf("first Reject failed: %v", err)
	}
	if _, err := c.Reject("doc-1", p1.ID); !errors.Is(err, impl.ErrSuggestionClosed) {
		t.Fatalf("second Reject error = %v, want ErrSuggestionClosed", err)
	}
	if _, err := c.Expire("doc-1", p1.ID); !errors.Is(err, impl.ErrSuggestionClosed) {
		t.Fatalf("Expire after reject error = %v, want ErrSuggestionClosed", err)
	}
	if got, _ := c.GetProposal("doc-1", p1.ID); got.State != impl.SuggestionStateRejected {
		t.Fatalf("final state = %q, want rejected", got.State)
	}
}

func TestQuoteReplacedOnAcceptExpiresSuggestion(t *testing.T) {
	c := newSuggestionService(8)
	mustCreateDocument(t, c, "doc-1", "hello world")
	p1 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "alice", Start: 0, End: 5, Quoted: "hello", Replacement: "HELLO"})
	p2 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "bob", Start: 0, End: 5, Quoted: "hello", Replacement: "hi"})

	if _, err := c.Accept("doc-1", p1.ID); err != nil {
		t.Fatalf("Accept(head) failed: %v", err)
	}
	if _, err := c.Accept("doc-1", p2.ID); !errors.Is(err, impl.ErrQuoteExpired) {
		t.Fatalf("Accept(stale quote) error = %v, want ErrQuoteExpired", err)
	}
	if got, _ := c.GetProposal("doc-1", p2.ID); got.State != impl.SuggestionStateExpired {
		t.Fatalf("stale suggestion state = %q, want expired", got.State)
	}
	doc := mustDocument(t, c, "doc-1")
	if doc.Version != 2 || doc.Content != "HELLO world" {
		t.Fatalf("document after expired accept = %+v, want version 2 HELLO world", doc)
	}
}

func TestDifferentRangesDecideIndependently(t *testing.T) {
	c := newSuggestionService(8)
	mustCreateDocument(t, c, "doc-1", "hello world")
	p1 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "alice", Start: 0, End: 5, Quoted: "hello", Replacement: "HELLO"})
	p2 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "bob", Start: 6, End: 11, Quoted: "world", Replacement: "earth"})

	doc, err := c.Accept("doc-1", p2.ID)
	if err != nil {
		t.Fatalf("Accept(second range) failed: %v", err)
	}
	if doc.Version != 2 || doc.Content != "hello earth" {
		t.Fatalf("document after second-range accept = %+v, want hello earth", doc)
	}
	if got, _ := c.GetProposal("doc-1", p1.ID); got.State != impl.SuggestionStatePending {
		t.Fatalf("first-range suggestion state = %q, want pending", got.State)
	}
	doc, err = c.Accept("doc-1", p1.ID)
	if err != nil {
		t.Fatalf("Accept(first range) failed: %v", err)
	}
	if doc.Version != 3 || doc.Content != "HELLO earth" {
		t.Fatalf("document after first-range accept = %+v, want HELLO earth", doc)
	}
}

func TestPendingLimitRejectsNewSuggestion(t *testing.T) {
	c := newSuggestionService(2)
	mustCreateDocument(t, c, "doc-1", "hello world")
	p1 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "alice", Start: 0, End: 5, Quoted: "hello", Replacement: "HELLO"})
	mustPropose(t, c, "doc-1", impl.Proposal{Author: "bob", Start: 6, End: 11, Quoted: "world", Replacement: "earth"})
	if _, err := c.Propose("doc-1", impl.Proposal{Author: "carol", Start: 0, End: 5, Quoted: "hello", Replacement: "hi"}); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("overflow proposal error = %v, want ErrPendingLimit", err)
	}
	if got := c.PendingCount("doc-1"); got != 2 {
		t.Fatalf("pending count after limit = %d, want 2", got)
	}
	if got, _ := c.GetProposal("doc-1", p1.ID); got.State != impl.SuggestionStatePending {
		t.Fatalf("existing suggestion state = %q, want pending", got.State)
	}
	if _, err := c.Reject("doc-1", p1.ID); err != nil {
		t.Fatalf("Reject failed: %v", err)
	}
	p3 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "carol", Start: 0, End: 5, Quoted: "hello", Replacement: "hi"})
	queue, err := c.ListQueue("doc-1", 0, 5)
	if err != nil {
		t.Fatalf("ListQueue failed: %v", err)
	}
	if queue.Head != p3.ID || !reflect.DeepEqual(queue.PendingIDs, []string{p3.ID}) {
		t.Fatalf("queue after capacity freed = %+v, want head %s", queue, p3.ID)
	}
}

func TestEmptyRangeInsertion(t *testing.T) {
	c := newSuggestionService(8)
	mustCreateDocument(t, c, "doc-1", "abc")
	p := mustPropose(t, c, "doc-1", impl.Proposal{Author: "alice", Start: 1, End: 1, Quoted: "", Replacement: "XY"})
	doc, err := c.Accept("doc-1", p.ID)
	if err != nil {
		t.Fatalf("Accept(insertion) failed: %v", err)
	}
	if doc.Version != 2 || doc.Content != "aXYbc" {
		t.Fatalf("document after insertion = %+v, want version 2 aXYbc", doc)
	}
	if got, _ := c.GetProposal("doc-1", p.ID); got.Version != 2 {
		t.Fatalf("insertion suggestion version = %d, want 2", got.Version)
	}
}

func TestQueuesAreIsolatedByDocument(t *testing.T) {
	c := newSuggestionService(8)
	mustCreateDocument(t, c, "doc-1", "hello")
	mustCreateDocument(t, c, "doc-2", "hello")
	p1 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "alice", Start: 0, End: 5, Quoted: "hello", Replacement: "A"})
	p2 := mustPropose(t, c, "doc-2", impl.Proposal{Author: "bob", Start: 0, End: 5, Quoted: "hello", Replacement: "B"})

	if _, err := c.Accept("doc-1", p1.ID); err != nil {
		t.Fatalf("Accept(doc-1) failed: %v", err)
	}
	if doc := mustDocument(t, c, "doc-1"); doc.Content != "A" || doc.Version != 2 {
		t.Fatalf("doc-1 after accept = %+v, want A at version 2", doc)
	}
	if doc := mustDocument(t, c, "doc-2"); doc.Content != "hello" || doc.Version != 1 {
		t.Fatalf("doc-2 after doc-1 accept = %+v, want unchanged", doc)
	}
	queue, err := c.ListQueue("doc-2", 0, 5)
	if err != nil {
		t.Fatalf("ListQueue(doc-2) failed: %v", err)
	}
	if queue.Head != p2.ID {
		t.Fatalf("doc-2 queue head = %q, want %q", queue.Head, p2.ID)
	}
}

func TestSnapshotRestoreDocumentAndQueues(t *testing.T) {
	c := newSuggestionService(8)
	mustCreateDocument(t, c, "doc-1", "hello world")
	p1 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "alice", Start: 0, End: 5, Quoted: "hello", Replacement: "HELLO"})
	if _, err := c.Accept("doc-1", p1.ID); err != nil {
		t.Fatalf("Accept failed: %v", err)
	}
	p2 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "bob", Start: 6, End: 11, Quoted: "world", Replacement: "earth"})
	p3 := mustPropose(t, c, "doc-1", impl.Proposal{Author: "carol", Start: 6, End: 11, Quoted: "world", Replacement: "planet"})
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newSuggestionService(8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	doc := mustDocument(t, restored, "doc-1")
	if doc.Version != 2 || doc.Content != "HELLO world" {
		t.Fatalf("restored document = %+v, want version 2 HELLO world", doc)
	}
	if got, ok := restored.GetProposal("doc-1", p1.ID); !ok || got.State != impl.SuggestionStateAccepted {
		t.Fatalf("restored accepted suggestion = %+v (ok=%v), want accepted", got, ok)
	}
	queue, err := restored.ListQueue("doc-1", 6, 11)
	if err != nil {
		t.Fatalf("restored ListQueue failed: %v", err)
	}
	if queue.Head != p2.ID || !reflect.DeepEqual(queue.PendingIDs, []string{p2.ID, p3.ID}) {
		t.Fatalf("restored queue = %+v, want head %s", queue, p2.ID)
	}
	after, err := restored.Accept("doc-1", p2.ID)
	if err != nil {
		t.Fatalf("Accept after restore failed: %v", err)
	}
	if after.Version != 3 || after.Content != "HELLO earth" {
		t.Fatalf("document after restored accept = %+v, want version 3 HELLO earth", after)
	}
	if err := restored.Restore([]byte(`{"documents":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if doc := mustDocument(t, restored, "doc-1"); doc.Version != 3 || doc.Content != "HELLO earth" {
		t.Fatalf("document after malformed restore = %+v, want intact", doc)
	}
}

func TestConcurrentAcceptSingleWinner(t *testing.T) {
	c := newSuggestionService(8)
	mustCreateDocument(t, c, "doc-1", "hello world")
	p := mustPropose(t, c, "doc-1", impl.Proposal{Author: "alice", Start: 0, End: 5, Quoted: "hello", Replacement: "HELLO"})

	const deciders = 12
	var wg sync.WaitGroup
	results := make(chan error, deciders)
	for i := 0; i < deciders; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := c.Accept("doc-1", p.ID)
			results <- err
		}()
	}
	wg.Wait()
	close(results)

	success := 0
	closed := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrSuggestionClosed):
			closed++
		default:
			t.Fatalf("unexpected Accept error: %v", err)
		}
	}
	if success != 1 || closed != deciders-1 {
		t.Fatalf("accept outcome success=%d closed=%d, want 1 and %d", success, closed, deciders-1)
	}
	doc := mustDocument(t, c, "doc-1")
	if doc.Version != 2 || doc.Content != "HELLO world" {
		t.Fatalf("document after contention = %+v, want one applied revision", doc)
	}
}
