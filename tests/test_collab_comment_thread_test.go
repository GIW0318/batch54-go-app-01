package task

import (
	"errors"
	"testing"

	impl "gsb/batch54-go-app-collab-01"
)

func newThreadModule() *impl.CollabCommentThread {
	return impl.NewCollabCommentThread(impl.ThreadConfig{MaxThreads: 4, MaxReplies: 8, MaxDepth: 4})
}

func createThread(t *testing.T, c *impl.CollabCommentThread, threadID string) impl.Thread {
	t.Helper()
	thread, err := c.CreateThread(impl.ThreadSpec{
		ThreadID:   threadID,
		DocumentID: "doc-1",
		Author:     "alice",
		Body:       "please review",
	})
	if err != nil {
		t.Fatalf("CreateThread(%q) failed: %v", threadID, err)
	}
	return thread
}

func threadRecord(t *testing.T, c *impl.CollabCommentThread, threadID string) impl.Thread {
	t.Helper()
	thread, ok := c.GetThread(threadID)
	if !ok {
		t.Fatalf("GetThread(%q) not found", threadID)
	}
	return thread
}

func replyTo(t *testing.T, c *impl.CollabCommentThread, threadID, parentID, author, body string) impl.Comment {
	t.Helper()
	comment, err := c.Reply(threadID, parentID, author, body)
	if err != nil {
		t.Fatalf("Reply(%q, %q) failed: %v", threadID, parentID, err)
	}
	return comment
}

func commentByID(t *testing.T, c *impl.CollabCommentThread, threadID, commentID string) impl.Comment {
	t.Helper()
	for _, comment := range c.Comments(threadID) {
		if comment.CommentID == commentID {
			return comment
		}
	}
	t.Fatalf("comment %q not present in thread %q", commentID, threadID)
	return impl.Comment{}
}

func commentCount(t *testing.T, c *impl.CollabCommentThread, threadID string) int {
	t.Helper()
	return len(c.Comments(threadID))
}

func TestCreateThreadValidation(t *testing.T) {
	c := newThreadModule()

	if _, err := c.CreateThread(impl.ThreadSpec{ThreadID: "  ", DocumentID: "doc-1", Author: "alice"}); !errors.Is(err, impl.ErrInvalidThread) {
		t.Fatalf("blank thread error = %v, want ErrInvalidThread", err)
	}
	if _, err := c.CreateThread(impl.ThreadSpec{ThreadID: "thread-1", DocumentID: "  ", Author: "alice"}); !errors.Is(err, impl.ErrInvalidThread) {
		t.Fatalf("blank document error = %v, want ErrInvalidThread", err)
	}
	if _, err := c.CreateThread(impl.ThreadSpec{ThreadID: "thread-1", DocumentID: "doc-1", Author: "  "}); !errors.Is(err, impl.ErrInvalidThread) {
		t.Fatalf("blank author error = %v, want ErrInvalidThread", err)
	}

	thread := createThread(t, c, "thread-1")
	if thread.State != impl.ThreadStateOpen || thread.ReplyCount != 0 {
		t.Fatalf("new thread = %+v, want open without replies", thread)
	}
	if thread.RootID == "" || thread.NextSeq != 2 || thread.Version != 1 {
		t.Fatalf("new thread = %+v, want root with next seq 2 and version 1", thread)
	}
	comments := c.Comments("thread-1")
	if len(comments) != 1 {
		t.Fatalf("new thread comments = %d, want 1 root", len(comments))
	}
	root := comments[0]
	if root.CommentID != thread.RootID || root.ParentID != "" || root.Seq != 1 || root.Depth != 0 {
		t.Fatalf("root comment = %+v, want seq 1 at depth 0 without parent", root)
	}
	if root.State != impl.CommentStateOpen {
		t.Fatalf("root comment state = %q, want open", root.State)
	}
	if _, ok := c.GetThread("thread-missing"); ok {
		t.Fatal("GetThread(thread-missing) reported found")
	}

	if _, err := c.CreateThread(impl.ThreadSpec{ThreadID: "thread-1", DocumentID: "doc-2", Author: "bob"}); !errors.Is(err, impl.ErrThreadExists) {
		t.Fatalf("duplicate thread error = %v, want ErrThreadExists", err)
	}
	small := impl.NewCollabCommentThread(impl.ThreadConfig{MaxThreads: 1, MaxReplies: 8, MaxDepth: 4})
	createThread(t, small, "thread-1")
	if _, err := small.CreateThread(impl.ThreadSpec{ThreadID: "thread-2", DocumentID: "doc-1", Author: "alice"}); !errors.Is(err, impl.ErrThreadLimit) {
		t.Fatalf("thread over limit error = %v, want ErrThreadLimit", err)
	}
}

func TestReplyAppendsWithMonotonicSeq(t *testing.T) {
	c := newThreadModule()
	thread := createThread(t, c, "thread-1")

	first := replyTo(t, c, "thread-1", thread.RootID, "bob", "first reply")
	if first.Seq != 2 || first.Depth != 1 || first.ParentID != thread.RootID {
		t.Fatalf("first reply = %+v, want seq 2 depth 1 under root", first)
	}
	if first.State != impl.CommentStateOpen {
		t.Fatalf("first reply state = %q, want open", first.State)
	}
	second := replyTo(t, c, "thread-1", first.CommentID, "carol", "second reply")
	if second.Seq != 3 || second.Depth != 2 || second.ParentID != first.CommentID {
		t.Fatalf("second reply = %+v, want seq 3 depth 2 under first", second)
	}

	thread = threadRecord(t, c, "thread-1")
	if thread.ReplyCount != 2 || thread.NextSeq != 4 {
		t.Fatalf("thread after replies = %+v, want 2 replies and next seq 4", thread)
	}
	comments := c.Comments("thread-1")
	if len(comments) != 3 {
		t.Fatalf("comment count = %d, want 3", len(comments))
	}
	for i, wantSeq := range []int{1, 2, 3} {
		if comments[i].Seq != wantSeq {
			t.Fatalf("comment %d seq = %d, want %d", i, comments[i].Seq, wantSeq)
		}
	}
}

func TestReplyToResolvedThreadRejected(t *testing.T) {
	c := newThreadModule()
	thread := createThread(t, c, "thread-1")
	replyTo(t, c, "thread-1", thread.RootID, "bob", "first reply")
	if _, err := c.Resolve("thread-1", thread.RootID); err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}

	if _, err := c.Reply("thread-1", thread.RootID, "bob", "late reply"); !errors.Is(err, impl.ErrThreadResolved) {
		t.Fatalf("reply to resolved thread error = %v, want ErrThreadResolved", err)
	}
	thread = threadRecord(t, c, "thread-1")
	if thread.ReplyCount != 1 {
		t.Fatalf("reply count after rejected reply = %d, want 1", thread.ReplyCount)
	}
	if got := commentCount(t, c, "thread-1"); got != 2 {
		t.Fatalf("comment count after rejected reply = %d, want 2", got)
	}
}

func TestReplyParentValidation(t *testing.T) {
	c := newThreadModule()
	thread := createThread(t, c, "thread-1")
	otherThread := createThread(t, c, "thread-2")

	if _, err := c.Reply("thread-1", "comment-missing", "bob", "body"); !errors.Is(err, impl.ErrCommentNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrCommentNotFound", err)
	}
	if _, err := c.Reply("thread-1", "  ", "bob", "body"); !errors.Is(err, impl.ErrCommentNotFound) {
		t.Fatalf("blank parent error = %v, want ErrCommentNotFound", err)
	}
	other := replyTo(t, c, "thread-2", otherThread.RootID, "dave", "other thread")
	if _, err := c.Reply("thread-1", other.CommentID, "bob", "body"); !errors.Is(err, impl.ErrCommentNotFound) {
		t.Fatalf("foreign parent error = %v, want ErrCommentNotFound", err)
	}
	if _, err := c.Reply("thread-1", thread.RootID, "  ", "body"); !errors.Is(err, impl.ErrInvalidComment) {
		t.Fatalf("blank author error = %v, want ErrInvalidComment", err)
	}
	if _, err := c.Reply("thread-1", thread.RootID, "bob", "  "); !errors.Is(err, impl.ErrInvalidComment) {
		t.Fatalf("blank body error = %v, want ErrInvalidComment", err)
	}
	if _, err := c.Reply("thread-missing", thread.RootID, "bob", "body"); !errors.Is(err, impl.ErrThreadNotFound) {
		t.Fatalf("unknown thread error = %v, want ErrThreadNotFound", err)
	}
}

func TestReplyDepthLimit(t *testing.T) {
	c := impl.NewCollabCommentThread(impl.ThreadConfig{MaxThreads: 2, MaxReplies: 8, MaxDepth: 2})
	thread := createThread(t, c, "thread-1")

	first := replyTo(t, c, "thread-1", thread.RootID, "bob", "depth one")
	second := replyTo(t, c, "thread-1", first.CommentID, "carol", "depth two")
	if second.Depth != 2 {
		t.Fatalf("second reply depth = %d, want 2", second.Depth)
	}
	if _, err := c.Reply("thread-1", second.CommentID, "dave", "depth three"); !errors.Is(err, impl.ErrDepthLimit) {
		t.Fatalf("depth three error = %v, want ErrDepthLimit", err)
	}
	if got := commentCount(t, c, "thread-1"); got != 3 {
		t.Fatalf("comment count after depth rejection = %d, want 3", got)
	}
	if count := threadRecord(t, c, "thread-1").ReplyCount; count != 2 {
		t.Fatalf("reply count after depth rejection = %d, want 2", count)
	}
}

func TestReplyCountLimit(t *testing.T) {
	c := impl.NewCollabCommentThread(impl.ThreadConfig{MaxThreads: 2, MaxReplies: 2, MaxDepth: 4})
	thread := createThread(t, c, "thread-1")
	replyTo(t, c, "thread-1", thread.RootID, "bob", "one")
	replyTo(t, c, "thread-1", thread.RootID, "carol", "two")

	if _, err := c.Reply("thread-1", thread.RootID, "dave", "three"); !errors.Is(err, impl.ErrReplyLimit) {
		t.Fatalf("third reply error = %v, want ErrReplyLimit", err)
	}
	if got := commentCount(t, c, "thread-1"); got != 3 {
		t.Fatalf("comment count after limit = %d, want root plus two replies", got)
	}
	if count := threadRecord(t, c, "thread-1").ReplyCount; count != 2 {
		t.Fatalf("reply count after limit = %d, want 2", count)
	}
}

func TestResolvePropagatesToReplies(t *testing.T) {
	c := newThreadModule()
	thread := createThread(t, c, "thread-1")
	first := replyTo(t, c, "thread-1", thread.RootID, "bob", "one")
	second := replyTo(t, c, "thread-1", thread.RootID, "carol", "two")

	resolved, err := c.Resolve("thread-1", thread.RootID)
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if resolved.State != impl.ThreadStateResolved {
		t.Fatalf("thread state = %q, want resolved", resolved.State)
	}
	if resolved.ReplyCount != 2 {
		t.Fatalf("resolved reply count = %d, want 2", resolved.ReplyCount)
	}
	for _, id := range []string{thread.RootID, first.CommentID, second.CommentID} {
		if state := commentByID(t, c, "thread-1", id).State; state != impl.CommentStateResolved {
			t.Fatalf("comment %q state = %q, want resolved", id, state)
		}
	}
}

func TestResolveRequiresRoot(t *testing.T) {
	c := newThreadModule()
	thread := createThread(t, c, "thread-1")
	first := replyTo(t, c, "thread-1", thread.RootID, "bob", "one")

	if _, err := c.Resolve("thread-1", first.CommentID); !errors.Is(err, impl.ErrNotRoot) {
		t.Fatalf("resolve by reply error = %v, want ErrNotRoot", err)
	}
	if state := threadRecord(t, c, "thread-1").State; state != impl.ThreadStateOpen {
		t.Fatalf("thread state after rejected resolve = %q, want open", state)
	}
	if _, err := c.Resolve("thread-1", "comment-missing"); !errors.Is(err, impl.ErrCommentNotFound) {
		t.Fatalf("resolve missing comment error = %v, want ErrCommentNotFound", err)
	}
	if _, err := c.Resolve("thread-1", thread.RootID); err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if _, err := c.Resolve("thread-1", thread.RootID); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second resolve error = %v, want ErrStateConflict", err)
	}
	if _, err := c.Resolve("thread-missing", thread.RootID); !errors.Is(err, impl.ErrThreadNotFound) {
		t.Fatalf("resolve unknown thread error = %v, want ErrThreadNotFound", err)
	}
}

func TestReopenPropagatesToReplies(t *testing.T) {
	c := newThreadModule()
	thread := createThread(t, c, "thread-1")
	first := replyTo(t, c, "thread-1", thread.RootID, "bob", "one")
	if _, err := c.Resolve("thread-1", thread.RootID); err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}

	reopened, err := c.Reopen("thread-1", thread.RootID)
	if err != nil {
		t.Fatalf("Reopen failed: %v", err)
	}
	if reopened.State != impl.ThreadStateReopened {
		t.Fatalf("thread state = %q, want reopened", reopened.State)
	}
	if state := commentByID(t, c, "thread-1", first.CommentID).State; state != impl.CommentStateReopened {
		t.Fatalf("reply state = %q, want reopened", state)
	}
	next := replyTo(t, c, "thread-1", first.CommentID, "carol", "after reopen")
	if next.Seq != 3 || next.State != impl.CommentStateReopened {
		t.Fatalf("reply after reopen = %+v, want seq 3 reopened", next)
	}
	if count := threadRecord(t, c, "thread-1").ReplyCount; count != 2 {
		t.Fatalf("reply count after reopen reply = %d, want 2", count)
	}
}

func TestReopenRequiresResolvedState(t *testing.T) {
	c := newThreadModule()
	thread := createThread(t, c, "thread-1")

	if _, err := c.Reopen("thread-1", thread.RootID); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("reopen open thread error = %v, want ErrStateConflict", err)
	}
	if _, err := c.Resolve("thread-1", thread.RootID); err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if _, err := c.Close("thread-1"); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if _, err := c.Reopen("thread-1", thread.RootID); !errors.Is(err, impl.ErrThreadClosed) {
		t.Fatalf("reopen closed thread error = %v, want ErrThreadClosed", err)
	}
}

func TestCloseThreadLifecycle(t *testing.T) {
	c := newThreadModule()
	thread := createThread(t, c, "thread-1")
	replyTo(t, c, "thread-1", thread.RootID, "bob", "one")

	if _, err := c.Close("thread-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("close open thread error = %v, want ErrStateConflict", err)
	}
	if _, err := c.Resolve("thread-1", thread.RootID); err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	closed, err := c.Close("thread-1")
	if err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if closed.State != impl.ThreadStateClosed || closed.ReplyCount != 1 {
		t.Fatalf("closed thread = %+v, want closed with one reply", closed)
	}
	comments := c.Comments("thread-1")
	if len(comments) != 2 {
		t.Fatalf("comment count = %d, want 2", len(comments))
	}
	for _, comment := range comments {
		if comment.State != impl.CommentStateClosed {
			t.Fatalf("comment %q state = %q, want closed", comment.CommentID, comment.State)
		}
	}
	if _, err := c.Close("thread-1"); !errors.Is(err, impl.ErrThreadClosed) {
		t.Fatalf("second close error = %v, want ErrThreadClosed", err)
	}
	if _, err := c.Resolve("thread-1", thread.RootID); !errors.Is(err, impl.ErrThreadClosed) {
		t.Fatalf("resolve closed thread error = %v, want ErrThreadClosed", err)
	}
}

func TestDeleteRootRejectsIncompletePlan(t *testing.T) {
	c := newThreadModule()
	thread := createThread(t, c, "thread-1")
	first := replyTo(t, c, "thread-1", thread.RootID, "bob", "one")
	second := replyTo(t, c, "thread-1", thread.RootID, "carol", "two")
	third := replyTo(t, c, "thread-1", thread.RootID, "dave", "three")

	result, err := c.DeleteRoot("thread-1", thread.RootID, impl.MigrationPlan{})
	if !errors.Is(err, impl.ErrMigrationIncomplete) {
		t.Fatalf("empty plan error = %v, want ErrMigrationIncomplete", err)
	}
	if len(result.Unmigrated) != 3 {
		t.Fatalf("unmigrated replies = %v, want all three", result.Unmigrated)
	}
	for i, want := range []string{first.CommentID, second.CommentID, third.CommentID} {
		if result.Unmigrated[i] != want {
			t.Fatalf("unmigrated list = %v, want %v", result.Unmigrated, []string{first.CommentID, second.CommentID, third.CommentID})
		}
	}
	if got := commentCount(t, c, "thread-1"); got != 4 {
		t.Fatalf("comment count after rejected delete = %d, want 4", got)
	}

	partial := impl.MigrationPlan{
		NewRootID: first.CommentID,
		Targets:   map[string]string{second.CommentID: first.CommentID},
	}
	result, err = c.DeleteRoot("thread-1", thread.RootID, partial)
	if !errors.Is(err, impl.ErrMigrationIncomplete) {
		t.Fatalf("partial plan error = %v, want ErrMigrationIncomplete", err)
	}
	if len(result.Unmigrated) != 1 || result.Unmigrated[0] != third.CommentID {
		t.Fatalf("unmigrated replies = %v, want [%s]", result.Unmigrated, third.CommentID)
	}
	if _, err := c.DeleteRoot("thread-1", first.CommentID, partial); !errors.Is(err, impl.ErrNotRoot) {
		t.Fatalf("delete by reply error = %v, want ErrNotRoot", err)
	}
}

func TestDeleteRootMigratesAtomically(t *testing.T) {
	c := newThreadModule()
	thread := createThread(t, c, "thread-1")
	first := replyTo(t, c, "thread-1", thread.RootID, "bob", "one")
	second := replyTo(t, c, "thread-1", first.CommentID, "carol", "two")
	third := replyTo(t, c, "thread-1", thread.RootID, "dave", "three")
	if _, err := c.Resolve("thread-1", thread.RootID); err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}

	plan := impl.MigrationPlan{
		NewRootID: first.CommentID,
		Targets: map[string]string{
			second.CommentID: first.CommentID,
			third.CommentID:  first.CommentID,
		},
	}
	result, err := c.DeleteRoot("thread-1", thread.RootID, plan)
	if err != nil {
		t.Fatalf("DeleteRoot failed: %v", err)
	}
	if result.DeletedRootID != thread.RootID || result.NewRootID != first.CommentID {
		t.Fatalf("delete result = %+v, want root %q replaced by %q", result, thread.RootID, first.CommentID)
	}
	if result.Migrated != 2 || result.ReplyCount != 3 || result.ThreadState != impl.ThreadStateResolved {
		t.Fatalf("delete result = %+v, want 2 migrated, 3 replies, resolved state", result)
	}

	updated := threadRecord(t, c, "thread-1")
	if updated.RootID != first.CommentID || updated.ReplyCount != 3 {
		t.Fatalf("thread after delete = %+v, want new root with 3 replies", updated)
	}
	if updated.NextSeq != 5 || updated.Version != 2 {
		t.Fatalf("thread after delete = %+v, want next seq 5 and version 2", updated)
	}
	comments := c.Comments("thread-1")
	if len(comments) != 3 {
		t.Fatalf("comment count after delete = %d, want 3", len(comments))
	}
	for _, comment := range comments {
		if comment.CommentID == thread.RootID {
			t.Fatalf("deleted root %q still present", thread.RootID)
		}
	}
	newRoot := commentByID(t, c, "thread-1", first.CommentID)
	if newRoot.ParentID != "" || newRoot.Depth != 0 || newRoot.Seq != 2 {
		t.Fatalf("new root = %+v, want depth 0 and seq 2 preserved", newRoot)
	}
	for _, id := range []string{second.CommentID, third.CommentID} {
		comment := commentByID(t, c, "thread-1", id)
		if comment.ParentID != first.CommentID || comment.Depth != 1 {
			t.Fatalf("migrated reply = %+v, want parent %q at depth 1", comment, first.CommentID)
		}
	}
	if _, err := c.Reply("thread-1", first.CommentID, "erin", "late"); !errors.Is(err, impl.ErrThreadResolved) {
		t.Fatalf("reply after delete error = %v, want ErrThreadResolved", err)
	}
	reopened, err := c.Reopen("thread-1", first.CommentID)
	if err != nil {
		t.Fatalf("Reopen after delete failed: %v", err)
	}
	if reopened.State != impl.ThreadStateReopened || reopened.ReplyCount != 3 {
		t.Fatalf("reopened thread = %+v, want reopened with 3 replies", reopened)
	}
	next := replyTo(t, c, "thread-1", first.CommentID, "erin", "after migration")
	if next.Seq != 5 {
		t.Fatalf("reply seq after migration = %d, want 5", next.Seq)
	}
}

func TestMigrateRepliesAndInvalidPlans(t *testing.T) {
	c := newThreadModule()
	thread := createThread(t, c, "thread-1")
	first := replyTo(t, c, "thread-1", thread.RootID, "bob", "one")
	second := replyTo(t, c, "thread-1", first.CommentID, "carol", "two")
	third := replyTo(t, c, "thread-1", thread.RootID, "dave", "three")

	plan := impl.MigrationPlan{
		NewRootID: first.CommentID,
		Targets:   map[string]string{third.CommentID: first.CommentID},
	}
	result, err := c.MigrateReplies("thread-1", thread.RootID, plan)
	if err != nil {
		t.Fatalf("MigrateReplies failed: %v", err)
	}
	if result.Migrated != 1 || result.NewRootID != first.CommentID {
		t.Fatalf("migration result = %+v, want one reply migrated", result)
	}
	if updated := threadRecord(t, c, "thread-1"); updated.RootID != thread.RootID || updated.ReplyCount != 3 {
		t.Fatalf("thread after migration = %+v, want unchanged root and reply count", updated)
	}
	moved := commentByID(t, c, "thread-1", third.CommentID)
	if moved.ParentID != first.CommentID || moved.Depth != 2 {
		t.Fatalf("moved reply = %+v, want parent %q at depth 2", moved, first.CommentID)
	}

	cycle := impl.MigrationPlan{
		NewRootID: first.CommentID,
		Targets:   map[string]string{second.CommentID: second.CommentID},
	}
	if _, err := c.MigrateReplies("thread-1", thread.RootID, cycle); !errors.Is(err, impl.ErrMigrationCycle) {
		t.Fatalf("self parent error = %v, want ErrMigrationCycle", err)
	}
	unknown := impl.MigrationPlan{
		NewRootID: first.CommentID,
		Targets:   map[string]string{"comment-999": first.CommentID},
	}
	if _, err := c.MigrateReplies("thread-1", thread.RootID, unknown); !errors.Is(err, impl.ErrMigrationInvalid) {
		t.Fatalf("unknown target error = %v, want ErrMigrationInvalid", err)
	}
	toDeletedRoot := impl.MigrationPlan{
		NewRootID: first.CommentID,
		Targets:   map[string]string{third.CommentID: thread.RootID},
	}
	if _, err := c.MigrateReplies("thread-1", thread.RootID, toDeletedRoot); !errors.Is(err, impl.ErrMigrationInvalid) {
		t.Fatalf("target under old root error = %v, want ErrMigrationInvalid", err)
	}
	missingRoot := impl.MigrationPlan{NewRootID: "comment-999"}
	if _, err := c.MigrateReplies("thread-1", thread.RootID, missingRoot); !errors.Is(err, impl.ErrMigrationInvalid) {
		t.Fatalf("unknown new root error = %v, want ErrMigrationInvalid", err)
	}
	if _, err := c.MigrateReplies("thread-missing", thread.RootID, plan); !errors.Is(err, impl.ErrThreadNotFound) {
		t.Fatalf("unknown thread error = %v, want ErrThreadNotFound", err)
	}
	if after := commentByID(t, c, "thread-1", third.CommentID); after.ParentID != first.CommentID {
		t.Fatalf("reply parent changed to %q by rejected plan", after.ParentID)
	}
}

func TestSnapshotRestoreThreads(t *testing.T) {
	c := newThreadModule()
	thread := createThread(t, c, "thread-1")
	first := replyTo(t, c, "thread-1", thread.RootID, "bob", "one")
	second := replyTo(t, c, "thread-1", first.CommentID, "carol", "two")
	if _, err := c.Resolve("thread-1", thread.RootID); err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}

	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewCollabCommentThread(impl.ThreadConfig{MaxThreads: 4, MaxReplies: 8, MaxDepth: 4})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	record := threadRecord(t, restored, "thread-1")
	if record.State != impl.ThreadStateResolved || record.ReplyCount != 2 || record.NextSeq != 4 {
		t.Fatalf("restored thread = %+v, want resolved with 2 replies and next seq 4", record)
	}
	if got := commentCount(t, restored, "thread-1"); got != 3 {
		t.Fatalf("restored comment count = %d, want 3", got)
	}
	for _, id := range []string{thread.RootID, first.CommentID, second.CommentID} {
		if commentByID(t, restored, "thread-1", id).State != impl.CommentStateResolved {
			t.Fatalf("restored comment %q not resolved", id)
		}
	}
	parent := commentByID(t, restored, "thread-1", second.CommentID)
	if parent.ParentID != first.CommentID || parent.Depth != 2 || parent.Seq != 3 {
		t.Fatalf("restored reply = %+v, want parent %q depth 2 seq 3", parent, first.CommentID)
	}
	if _, err := restored.Reopen("thread-1", thread.RootID); err != nil {
		t.Fatalf("Reopen after restore failed: %v", err)
	}
	if commentByID(t, restored, "thread-1", second.CommentID).State != impl.CommentStateReopened {
		t.Fatal("reply not reopened after restore")
	}

	if err := restored.Restore([]byte(`{"threads":[{"thread_id":"thread-1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if state := threadRecord(t, restored, "thread-1").State; state != impl.ThreadStateReopened {
		t.Fatalf("thread state after malformed restore = %q, want reopened", state)
	}
}
