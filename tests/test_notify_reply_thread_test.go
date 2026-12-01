package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-notify-05"
)

var threadBaseTime = time.Date(2026, 7, 6, 8, 0, 0, 0, time.UTC)

func newThreadBook() *impl.NotifyReplyThread {
	return impl.NewNotifyReplyThread(impl.ThreadConfig{
		MaxRepliesPerThread: 5,
		MaxReplyMessageIDs:  4,
		MessageRetention:    30 * 24 * time.Hour,
	})
}

func sendThreadNotice(t *testing.T, n *impl.NotifyReplyThread, noticeID, subject, messageID string) impl.Thread {
	t.Helper()
	thread, err := n.SendNotice(noticeID, subject, messageID)
	if err != nil {
		t.Fatalf("SendNotice(%q,%q,%q) failed: %v", noticeID, subject, messageID, err)
	}
	return thread
}

func recordThreadReply(t *testing.T, n *impl.NotifyReplyThread, replyID, parentID string, references []string, subject, channel string) impl.Reply {
	t.Helper()
	reply, err := n.RecordReply(replyID, parentID, references, subject, channel)
	if err != nil {
		t.Fatalf("RecordReply(%q,%q,%v,%q,%q) failed: %v", replyID, parentID, references, subject, channel, err)
	}
	return reply
}

func mustThread(t *testing.T, n *impl.NotifyReplyThread, noticeID string) impl.Thread {
	t.Helper()
	thread, ok := n.GetThread(noticeID)
	if !ok {
		t.Fatalf("GetThread(%q) not found", noticeID)
	}
	return thread
}

func TestSendNoticeCreatesAwaitingThread(t *testing.T) {
	n := newThreadBook()
	n.SetNow(threadBaseTime)

	thread := sendThreadNotice(t, n, "notice-1", "Quarterly invoice", "msg-1")
	if thread.State != impl.ThreadStateAwaiting {
		t.Fatalf("new thread state = %q, want %q", thread.State, impl.ThreadStateAwaiting)
	}
	if thread.ReplyCount != 0 {
		t.Fatalf("new thread reply count = %d, want 0", thread.ReplyCount)
	}
	if len(thread.MessageIDs) != 1 || thread.MessageIDs[0] != "msg-1" {
		t.Fatalf("new thread message ids = %v, want [msg-1]", thread.MessageIDs)
	}
	if !thread.CreatedAt.Equal(threadBaseTime) {
		t.Fatalf("thread created at = %v, want %v", thread.CreatedAt, threadBaseTime)
	}
	if got := n.ThreadCount(); got != 1 {
		t.Fatalf("ThreadCount = %d, want 1", got)
	}
	if _, err := n.SendNotice("notice-1", "again", "msg-2"); !errors.Is(err, impl.ErrNoticeExists) {
		t.Fatalf("duplicate notice error = %v, want ErrNoticeExists", err)
	}
	if _, err := n.SendNotice("  ", "blank", "msg-3"); !errors.Is(err, impl.ErrInvalidNoticeID) {
		t.Fatalf("blank notice error = %v, want ErrInvalidNoticeID", err)
	}
	if _, err := n.SendNotice("notice-3", "blank", " "); !errors.Is(err, impl.ErrInvalidMessageID) {
		t.Fatalf("blank message id error = %v, want ErrInvalidMessageID", err)
	}
}

func TestSendNoticeRejectsSharedMessageID(t *testing.T) {
	n := newThreadBook()
	n.SetNow(threadBaseTime)
	sendThreadNotice(t, n, "notice-1", "First", "msg-1")

	if _, err := n.SendNotice("notice-2", "Second", "msg-1"); !errors.Is(err, impl.ErrMessageIDConflict) {
		t.Fatalf("shared message id error = %v, want ErrMessageIDConflict", err)
	}
	if got := n.ThreadCount(); got != 1 {
		t.Fatalf("ThreadCount after shared message = %d, want 1", got)
	}
}

func TestDirectParentReplyAttaches(t *testing.T) {
	n := newThreadBook()
	n.SetNow(threadBaseTime)
	sendThreadNotice(t, n, "notice-1", "Quarterly invoice", "msg-1")

	reply := recordThreadReply(t, n, "reply-1", "msg-1", nil, "Re: Quarterly invoice", "email")
	if reply.State != impl.ReplyStateThreaded {
		t.Fatalf("reply state = %q, want %q", reply.State, impl.ReplyStateThreaded)
	}
	if reply.NoticeID != "notice-1" {
		t.Fatalf("reply notice = %q, want notice-1", reply.NoticeID)
	}
	if !reply.BoundAt.Equal(threadBaseTime) {
		t.Fatalf("reply bound at = %v, want %v", reply.BoundAt, threadBaseTime)
	}
	thread := mustThread(t, n, "notice-1")
	if thread.ReplyCount != 1 || thread.State != impl.ThreadStateReplied {
		t.Fatalf("thread after reply = %+v, want replied with one reply", thread)
	}
	replies, err := n.Replies("notice-1")
	if err != nil {
		t.Fatalf("Replies failed: %v", err)
	}
	if len(replies) != 1 || replies[0].ReplyID != "reply-1" {
		t.Fatalf("thread replies = %+v, want [reply-1]", replies)
	}
	if got := len(n.ListPending()); got != 0 {
		t.Fatalf("pending count = %d, want 0", got)
	}
}

func TestDuplicateReplyAcrossChannelsCountsOnce(t *testing.T) {
	n := newThreadBook()
	n.SetNow(threadBaseTime)
	sendThreadNotice(t, n, "notice-1", "Quarterly invoice", "msg-1")

	first := recordThreadReply(t, n, "reply-1", "msg-1", nil, "Re: Quarterly invoice", "email")
	n.SetNow(threadBaseTime.Add(time.Minute))
	second := recordThreadReply(t, n, "reply-1", "msg-1", nil, "Re: Quarterly invoice", "web")
	if first.ReplyID != second.ReplyID || second.Channel != "email" {
		t.Fatalf("duplicate reply = %+v, want original email record", second)
	}
	if got := mustThread(t, n, "notice-1").ReplyCount; got != 1 {
		t.Fatalf("thread reply count = %d, want 1", got)
	}
	replies, err := n.Replies("notice-1")
	if err != nil {
		t.Fatalf("Replies failed: %v", err)
	}
	if len(replies) != 1 {
		t.Fatalf("thread reply records = %d, want 1", len(replies))
	}
	if got := len(n.ListPending()); got != 0 {
		t.Fatalf("pending count = %d, want 0", got)
	}
}

func TestUnknownParentGoesPending(t *testing.T) {
	n := newThreadBook()
	n.SetNow(threadBaseTime)
	sendThreadNotice(t, n, "notice-1", "Quarterly invoice", "msg-1")

	reply := recordThreadReply(t, n, "reply-1", "msg-other", nil, "Re: elsewhere", "email")
	if reply.State != impl.ReplyStatePending {
		t.Fatalf("unmatched reply state = %q, want %q", reply.State, impl.ReplyStatePending)
	}
	pending := n.ListPending()
	if len(pending) != 1 || pending[0].ReplyID != "reply-1" {
		t.Fatalf("pending = %+v, want [reply-1]", pending)
	}
	if pending[0].Reason != impl.PendingReasonNoParent {
		t.Fatalf("pending reason = %q, want %q", pending[0].Reason, impl.PendingReasonNoParent)
	}
	if got := n.ThreadCount(); got != 1 {
		t.Fatalf("ThreadCount after unmatched reply = %d, want 1", got)
	}
	if got := mustThread(t, n, "notice-1").ReplyCount; got != 0 {
		t.Fatalf("matched thread reply count = %d, want 0", got)
	}
}

func TestSubjectAloneDoesNotRoute(t *testing.T) {
	n := newThreadBook()
	n.SetNow(threadBaseTime)
	sendThreadNotice(t, n, "notice-1", "Quarterly invoice", "msg-1")

	reply := recordThreadReply(t, n, "reply-1", "msg-other", nil, "Quarterly invoice", "email")
	if reply.State != impl.ReplyStatePending {
		t.Fatalf("subject-matched reply state = %q, want pending", reply.State)
	}
	if got := mustThread(t, n, "notice-1").ReplyCount; got != 0 {
		t.Fatalf("thread reply count after subject match = %d, want 0", got)
	}
}

func TestReferenceChainRoutesToKnownAncestor(t *testing.T) {
	n := newThreadBook()
	n.SetNow(threadBaseTime)
	sendThreadNotice(t, n, "notice-1", "Quarterly invoice", "msg-1")
	recordThreadReply(t, n, "reply-1", "msg-1", nil, "Re: Quarterly invoice", "email")

	reply := recordThreadReply(t, n, "reply-2", "msg-unknown", []string{"msg-other", "reply-1"}, "Re: Quarterly invoice", "web")
	if reply.State != impl.ReplyStateThreaded || reply.NoticeID != "notice-1" {
		t.Fatalf("reference reply = %+v, want threaded on notice-1", reply)
	}
	thread := mustThread(t, n, "notice-1")
	if thread.ReplyCount != 2 {
		t.Fatalf("thread reply count after reference chain = %d, want 2", thread.ReplyCount)
	}
	replies, err := n.Replies("notice-1")
	if err != nil {
		t.Fatalf("Replies failed: %v", err)
	}
	if len(replies) != 2 || replies[1].ReplyID != "reply-2" {
		t.Fatalf("thread replies = %+v, want [reply-1 reply-2]", replies)
	}
}

func TestLateParentResolvesPendingReply(t *testing.T) {
	n := newThreadBook()
	n.SetNow(threadBaseTime)
	recordThreadReply(t, n, "reply-1", "msg-2", nil, "Re: late notice", "email")
	if got := len(n.ListPending()); got != 1 {
		t.Fatalf("pending before notice = %d, want 1", got)
	}

	sendThreadNotice(t, n, "notice-2", "Late notice", "msg-2")
	bound, err := n.ResolveThread("msg-2")
	if err != nil {
		t.Fatalf("ResolveThread failed: %v", err)
	}
	if bound != 1 {
		t.Fatalf("ResolveThread bound = %d, want 1", bound)
	}
	if got := len(n.ListPending()); got != 0 {
		t.Fatalf("pending after resolve = %d, want 0", got)
	}
	reply, ok := n.GetReply("reply-1")
	if !ok || reply.State != impl.ReplyStateThreaded || reply.NoticeID != "notice-2" {
		t.Fatalf("resolved reply = %+v ok=%v, want threaded on notice-2", reply, ok)
	}
	if got := mustThread(t, n, "notice-2").ReplyCount; got != 1 {
		t.Fatalf("thread reply count after resolve = %d, want 1", got)
	}
}

func TestResolveUnknownMessageRejected(t *testing.T) {
	n := newThreadBook()
	n.SetNow(threadBaseTime)
	sendThreadNotice(t, n, "notice-1", "Quarterly invoice", "msg-1")
	recordThreadReply(t, n, "reply-1", "msg-other", nil, "Re: elsewhere", "email")

	if _, err := n.ResolveThread("msg-none"); !errors.Is(err, impl.ErrMessageIDNotFound) {
		t.Fatalf("ResolveThread(unknown) error = %v, want ErrMessageIDNotFound", err)
	}
	if got := len(n.ListPending()); got != 1 {
		t.Fatalf("pending after unknown resolve = %d, want 1", got)
	}
}

func TestBindOrphanManual(t *testing.T) {
	n := newThreadBook()
	n.SetNow(threadBaseTime)
	sendThreadNotice(t, n, "notice-1", "Quarterly invoice", "msg-1")
	recordThreadReply(t, n, "reply-1", "msg-other", nil, "Re: elsewhere", "email")

	reply, err := n.BindOrphan("reply-1", "notice-1")
	if err != nil {
		t.Fatalf("BindOrphan failed: %v", err)
	}
	if reply.State != impl.ReplyStateThreaded || reply.NoticeID != "notice-1" {
		t.Fatalf("bound reply = %+v, want threaded on notice-1", reply)
	}
	if got := mustThread(t, n, "notice-1").ReplyCount; got != 1 {
		t.Fatalf("thread reply count after bind = %d, want 1", got)
	}
	if _, err := n.BindOrphan("reply-1", "notice-1"); !errors.Is(err, impl.ErrReplyNotPending) {
		t.Fatalf("second BindOrphan error = %v, want ErrReplyNotPending", err)
	}

	recordThreadReply(t, n, "reply-2", "msg-other", nil, "Re: elsewhere", "email")
	if _, err := n.BindOrphan("reply-2", "notice-missing"); !errors.Is(err, impl.ErrNoticeNotFound) {
		t.Fatalf("bind to unknown notice error = %v, want ErrNoticeNotFound", err)
	}
	if got := len(n.ListPending()); got != 1 {
		t.Fatalf("pending after failed bind = %d, want 1", got)
	}
}

func TestClosedThreadSendsRepliesToPending(t *testing.T) {
	n := newThreadBook()
	n.SetNow(threadBaseTime)
	sendThreadNotice(t, n, "notice-1", "Quarterly invoice", "msg-1")
	recordThreadReply(t, n, "reply-1", "msg-1", nil, "Re: Quarterly invoice", "email")

	closed, err := n.CloseThread("notice-1")
	if err != nil {
		t.Fatalf("CloseThread failed: %v", err)
	}
	if closed.State != impl.ThreadStateClosed {
		t.Fatalf("closed thread state = %q, want closed", closed.State)
	}
	if !closed.ClosedAt.Equal(threadBaseTime) {
		t.Fatalf("closed at = %v, want %v", closed.ClosedAt, threadBaseTime)
	}
	reply := recordThreadReply(t, n, "reply-2", "msg-1", nil, "Re: Quarterly invoice", "web")
	if reply.State != impl.ReplyStatePending {
		t.Fatalf("reply to closed thread state = %q, want pending", reply.State)
	}
	pending := n.ListPending()
	if len(pending) != 1 || pending[0].Reason != impl.PendingReasonThreadClosed {
		t.Fatalf("pending after closed thread = %+v, want thread_closed", pending)
	}
	if got := mustThread(t, n, "notice-1").ReplyCount; got != 1 {
		t.Fatalf("closed thread reply count = %d, want 1", got)
	}
	if _, err := n.CloseThread("notice-1"); !errors.Is(err, impl.ErrThreadClosed) {
		t.Fatalf("second CloseThread error = %v, want ErrThreadClosed", err)
	}
}

func TestReplyCapOverflowGoesPending(t *testing.T) {
	n := impl.NewNotifyReplyThread(impl.ThreadConfig{
		MaxRepliesPerThread: 1,
		MaxReplyMessageIDs:  4,
		MessageRetention:    30 * 24 * time.Hour,
	})
	n.SetNow(threadBaseTime)
	sendThreadNotice(t, n, "notice-1", "Quarterly invoice", "msg-1")
	recordThreadReply(t, n, "reply-1", "msg-1", nil, "Re: Quarterly invoice", "email")

	reply := recordThreadReply(t, n, "reply-2", "msg-1", nil, "Re: Quarterly invoice", "web")
	if reply.State != impl.ReplyStatePending {
		t.Fatalf("overflow reply state = %q, want pending", reply.State)
	}
	pending := n.ListPending()
	if len(pending) != 1 || pending[0].Reason != impl.PendingReasonThreadFull {
		t.Fatalf("pending after reply cap = %+v, want thread_full", pending)
	}
	if got := mustThread(t, n, "notice-1").ReplyCount; got != 1 {
		t.Fatalf("thread reply count at cap = %d, want 1", got)
	}
}

func TestReplyMessageIDBudgetOverflow(t *testing.T) {
	n := impl.NewNotifyReplyThread(impl.ThreadConfig{
		MaxRepliesPerThread: 5,
		MaxReplyMessageIDs:  1,
		MessageRetention:    30 * 24 * time.Hour,
	})
	n.SetNow(threadBaseTime)
	sendThreadNotice(t, n, "notice-1", "Quarterly invoice", "msg-1")
	recordThreadReply(t, n, "reply-1", "msg-1", nil, "Re: Quarterly invoice", "email")

	reply := recordThreadReply(t, n, "reply-2", "reply-1", nil, "Re: Quarterly invoice", "web")
	if reply.State != impl.ReplyStatePending {
		t.Fatalf("id-budget reply state = %q, want pending", reply.State)
	}
	pending := n.ListPending()
	if len(pending) != 1 || pending[0].Reason != impl.PendingReasonIDBudget {
		t.Fatalf("pending after id budget = %+v, want id_budget", pending)
	}
	if got := mustThread(t, n, "notice-1").ReplyCount; got != 1 {
		t.Fatalf("thread reply count after id budget = %d, want 1", got)
	}
}

func TestPendingListOrderedByReceipt(t *testing.T) {
	n := newThreadBook()
	n.SetNow(threadBaseTime)
	sendThreadNotice(t, n, "notice-1", "Quarterly invoice", "msg-1")
	recordThreadReply(t, n, "reply-1", "msg-x", nil, "first", "email")
	n.SetNow(threadBaseTime.Add(2 * time.Minute))
	recordThreadReply(t, n, "reply-2", "msg-y", nil, "second", "web")

	pending := n.ListPending()
	if len(pending) != 2 {
		t.Fatalf("pending count = %d, want 2", len(pending))
	}
	if pending[0].ReplyID != "reply-1" || pending[1].ReplyID != "reply-2" {
		t.Fatalf("pending order = [%s %s], want [reply-1 reply-2]", pending[0].ReplyID, pending[1].ReplyID)
	}
	if !pending[1].ReceivedAt.Equal(threadBaseTime.Add(2 * time.Minute)) {
		t.Fatalf("second pending received at = %v, want %v", pending[1].ReceivedAt, threadBaseTime.Add(2*time.Minute))
	}
}

func TestSnapshotRestoreKeepsThreadsAndPending(t *testing.T) {
	n := newThreadBook()
	n.SetNow(threadBaseTime)
	sendThreadNotice(t, n, "notice-1", "Quarterly invoice", "msg-1")
	recordThreadReply(t, n, "reply-1", "msg-1", nil, "Re: Quarterly invoice", "email")
	recordThreadReply(t, n, "reply-2", "msg-2", nil, "Re: late notice", "web")
	sendThreadNotice(t, n, "notice-2", "Late notice", "msg-2")

	data, err := n.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newThreadBook()
	restored.SetNow(threadBaseTime.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.ThreadCount(); got != 2 {
		t.Fatalf("restored ThreadCount = %d, want 2", got)
	}
	if got := len(restored.ListPending()); got != 1 {
		t.Fatalf("restored pending = %d, want 1", got)
	}
	if got := mustThread(t, restored, "notice-1").ReplyCount; got != 1 {
		t.Fatalf("restored thread reply count = %d, want 1", got)
	}
	bound, err := restored.ResolveThread("msg-2")
	if err != nil {
		t.Fatalf("restored ResolveThread failed: %v", err)
	}
	if bound != 1 {
		t.Fatalf("restored ResolveThread bound = %d, want 1", bound)
	}
	if got := mustThread(t, restored, "notice-2").ReplyCount; got != 1 {
		t.Fatalf("restored notice-2 reply count = %d, want 1", got)
	}

	if err := restored.Restore([]byte(`{"threads":[{"notice_id":"notice-1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.ThreadCount(); got != 2 {
		t.Fatalf("ThreadCount after malformed restore = %d, want 2", got)
	}
}
