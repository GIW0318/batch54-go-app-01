package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-event-03"
)

var creditBaseTime = time.Date(2026, 5, 11, 14, 30, 0, 0, time.UTC)

func newCreditManager() *impl.EventOutboundCredit {
	return impl.NewEventOutboundCredit(impl.CreditConfig{})
}

func registerCreditConn(t *testing.T, e *impl.EventOutboundCredit, connID string) {
	t.Helper()
	conn, err := e.RegisterConnection(connID)
	if err != nil {
		t.Fatalf("RegisterConnection(%q) failed: %v", connID, err)
	}
	if conn.ID != connID || conn.State != impl.ConnStateNormal {
		t.Fatalf("registered connection = %+v, want normal record for %q", conn, connID)
	}
}

func enqueueCreditMsg(t *testing.T, e *impl.EventOutboundCredit, connID, key, category, value string, size int64) impl.EnqueueResult {
	t.Helper()
	result, err := e.Enqueue(connID, key, category, value, size)
	if err != nil {
		t.Fatalf("Enqueue(%q,%q,%q) failed: %v", connID, key, category, err)
	}
	return result
}

func requireCreditBalance(t *testing.T, e *impl.EventOutboundCredit, connID string, stateCredit, eventCredit int) {
	t.Helper()
	balance, err := e.CreditBalance(connID)
	if err != nil {
		t.Fatalf("CreditBalance(%q) failed: %v", connID, err)
	}
	if balance.StateCredit != stateCredit || balance.EventCredit != eventCredit {
		t.Fatalf("CreditBalance(%q) = %+v, want state %d event %d", connID, balance, stateCredit, eventCredit)
	}
}

func requireConnState(t *testing.T, e *impl.EventOutboundCredit, connID, want string) {
	t.Helper()
	conn, ok := e.ConnectionState(connID)
	if !ok {
		t.Fatalf("ConnectionState(%q) missing", connID)
	}
	if conn.State != want {
		t.Fatalf("connection %q state = %q, want %q", connID, conn.State, want)
	}
}

func TestRegisterConnectionDefaults(t *testing.T) {
	e := newCreditManager()
	e.SetNow(creditBaseTime)

	conn, err := e.RegisterConnection("c-1")
	if err != nil {
		t.Fatalf("RegisterConnection(c-1) failed: %v", err)
	}
	if conn.ID != "c-1" || conn.State != impl.ConnStateNormal {
		t.Fatalf("new connection = %+v, want normal record for c-1", conn)
	}
	requireCreditBalance(t, e, "c-1", 256, 256)
	usage, err := e.QueueUsage("c-1")
	if err != nil {
		t.Fatalf("QueueUsage(c-1) failed: %v", err)
	}
	if usage.Entries != 0 || usage.Bytes != 0 {
		t.Fatalf("new connection usage = %+v, want empty", usage)
	}
	if _, err := e.RegisterConnection("c-1"); !errors.Is(err, impl.ErrConnExists) {
		t.Fatalf("duplicate register error = %v, want ErrConnExists", err)
	}
	if _, err := e.RegisterConnection("  "); !errors.Is(err, impl.ErrInvalidConnID) {
		t.Fatalf("blank register error = %v, want ErrInvalidConnID", err)
	}
}

func TestEnqueueStateCoalesces(t *testing.T) {
	e := newCreditManager()
	e.SetNow(creditBaseTime)
	registerCreditConn(t, e, "c-1")

	first := enqueueCreditMsg(t, e, "c-1", "stock", impl.MsgCategoryState, "v1", 10)
	if first.Merged {
		t.Fatal("first state message reported merged, want a new entry")
	}
	second := enqueueCreditMsg(t, e, "c-1", "stock", impl.MsgCategoryState, "v2", 10)
	if !second.Merged {
		t.Fatal("second state message not merged")
	}
	third := enqueueCreditMsg(t, e, "c-1", "stock", impl.MsgCategoryState, "v3", 10)
	if third.Entry.MergedCount != 3 {
		t.Fatalf("merged count = %d, want 3", third.Entry.MergedCount)
	}
	if third.Entry.Value != "v3" {
		t.Fatalf("merged value = %q, want v3", third.Entry.Value)
	}
	pending := e.Pending("c-1", 10)
	if len(pending) != 1 {
		t.Fatalf("pending entries = %d, want 1", len(pending))
	}
	requireCreditBalance(t, e, "c-1", 255, 256)
}

func TestEnqueueEventKeepsOrder(t *testing.T) {
	e := newCreditManager()
	e.SetNow(creditBaseTime)
	registerCreditConn(t, e, "c-1")

	enqueueCreditMsg(t, e, "c-1", "e1", impl.MsgCategoryEvent, "one", 10)
	enqueueCreditMsg(t, e, "c-1", "e2", impl.MsgCategoryEvent, "two", 20)
	enqueueCreditMsg(t, e, "c-1", "e3", impl.MsgCategoryEvent, "three", 30)

	pending := e.Pending("c-1", 10)
	if len(pending) != 3 {
		t.Fatalf("pending entries = %d, want 3", len(pending))
	}
	for i, wantSeq := range []int{1, 2, 3} {
		if pending[i].Seq != wantSeq {
			t.Fatalf("pending[%d].Seq = %d, want %d", i, pending[i].Seq, wantSeq)
		}
		if pending[i].State != impl.EntryStatePending {
			t.Fatalf("pending[%d].State = %q, want pending", i, pending[i].State)
		}
	}
	usage, err := e.QueueUsage("c-1")
	if err != nil {
		t.Fatalf("QueueUsage(c-1) failed: %v", err)
	}
	if usage.Entries != 3 || usage.Bytes != 60 {
		t.Fatalf("usage = %+v, want 3 entries and 60 bytes", usage)
	}
	requireCreditBalance(t, e, "c-1", 256, 253)
}

func TestStateCreditLowPausesState(t *testing.T) {
	e := impl.NewEventOutboundCredit(impl.CreditConfig{CreditLimit: 10})
	e.SetNow(creditBaseTime)
	registerCreditConn(t, e, "c-1")

	for i := 0; i < 9; i++ {
		enqueueCreditMsg(t, e, "c-1", "state-"+string(rune('a'+i)), impl.MsgCategoryState, "v", 1)
	}
	requireCreditBalance(t, e, "c-1", 1, 10)
	requireConnState(t, e, "c-1", impl.ConnStateLimited)
	if _, err := e.Enqueue("c-1", "state-z", impl.MsgCategoryState, "v", 1); !errors.Is(err, impl.ErrStatePaused) {
		t.Fatalf("state enqueue under low credit error = %v, want ErrStatePaused", err)
	}
	if _, err := e.Enqueue("c-1", "evt-1", impl.MsgCategoryEvent, "v", 1); err != nil {
		t.Fatalf("event enqueue under low state credit failed: %v", err)
	}
	requireCreditBalance(t, e, "c-1", 1, 9)
}

func TestEventCreditExhaustedCongests(t *testing.T) {
	e := impl.NewEventOutboundCredit(impl.CreditConfig{CreditLimit: 2})
	e.SetNow(creditBaseTime)
	registerCreditConn(t, e, "c-1")

	enqueueCreditMsg(t, e, "c-1", "e1", impl.MsgCategoryEvent, "one", 1)
	enqueueCreditMsg(t, e, "c-1", "e2", impl.MsgCategoryEvent, "two", 1)
	requireCreditBalance(t, e, "c-1", 2, 0)
	requireConnState(t, e, "c-1", impl.ConnStateCongested)
	if _, err := e.Enqueue("c-1", "e3", impl.MsgCategoryEvent, "three", 1); !errors.Is(err, impl.ErrCreditExhausted) {
		t.Fatalf("event enqueue after exhaustion error = %v, want ErrCreditExhausted", err)
	}
	if got := len(e.Pending("c-1", 10)); got != 2 {
		t.Fatalf("pending entries after exhaustion = %d, want 2", got)
	}
}

func TestConfirmReturnsCreditOnce(t *testing.T) {
	e := newCreditManager()
	e.SetNow(creditBaseTime)
	registerCreditConn(t, e, "c-1")
	enqueueCreditMsg(t, e, "c-1", "e1", impl.MsgCategoryEvent, "one", 10)

	if _, err := e.MarkSent("c-1", 1); err != nil {
		t.Fatalf("MarkSent(c-1,1) failed: %v", err)
	}
	ack, err := e.ConfirmSent("c-1", 1)
	if err != nil {
		t.Fatalf("ConfirmSent(c-1,1) failed: %v", err)
	}
	if !ack.Returned || !ack.Settled {
		t.Fatalf("ack result = %+v, want settled with returned credit", ack)
	}
	requireCreditBalance(t, e, "c-1", 256, 256)
	if _, err := e.ConfirmSent("c-1", 1); !errors.Is(err, impl.ErrAlreadySettled) {
		t.Fatalf("second confirm error = %v, want ErrAlreadySettled", err)
	}
	requireCreditBalance(t, e, "c-1", 256, 256)
}

func TestConfirmRequiresSent(t *testing.T) {
	e := newCreditManager()
	e.SetNow(creditBaseTime)
	registerCreditConn(t, e, "c-1")
	enqueueCreditMsg(t, e, "c-1", "e1", impl.MsgCategoryEvent, "one", 10)

	if _, err := e.ConfirmSent("c-1", 1); !errors.Is(err, impl.ErrNotSent) {
		t.Fatalf("confirm pending entry error = %v, want ErrNotSent", err)
	}
	requireCreditBalance(t, e, "c-1", 256, 255)
	if got := len(e.Pending("c-1", 10)); got != 1 {
		t.Fatalf("pending entries = %d, want 1", got)
	}
}

func TestMarkSentTwiceRejected(t *testing.T) {
	e := newCreditManager()
	e.SetNow(creditBaseTime)
	registerCreditConn(t, e, "c-1")
	enqueueCreditMsg(t, e, "c-1", "e1", impl.MsgCategoryEvent, "one", 10)

	entry, err := e.MarkSent("c-1", 1)
	if err != nil {
		t.Fatalf("MarkSent(c-1,1) failed: %v", err)
	}
	if entry.State != impl.EntryStateSent || entry.SentAt.IsZero() {
		t.Fatalf("sent entry = %+v, want sent with timestamp", entry)
	}
	if _, err := e.MarkSent("c-1", 1); !errors.Is(err, impl.ErrAlreadySent) {
		t.Fatalf("second MarkSent error = %v, want ErrAlreadySent", err)
	}
}

func TestEntryCapTriggersDegrade(t *testing.T) {
	e := impl.NewEventOutboundCredit(impl.CreditConfig{MaxEntries: 2, MaxBytes: 1 << 20})
	e.SetNow(creditBaseTime)
	registerCreditConn(t, e, "c-1")

	enqueueCreditMsg(t, e, "c-1", "e1", impl.MsgCategoryEvent, "one", 10)
	enqueueCreditMsg(t, e, "c-1", "e2", impl.MsgCategoryEvent, "two", 10)
	if _, err := e.Enqueue("c-1", "e3", impl.MsgCategoryEvent, "three", 10); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("enqueue over entry cap error = %v, want ErrQueueFull", err)
	}
	requireConnState(t, e, "c-1", impl.ConnStateCongested)
	if got := len(e.Pending("c-1", 10)); got != 2 {
		t.Fatalf("pending entries = %d, want the two existing entries", got)
	}
	requireCreditBalance(t, e, "c-1", 256, 254)
}

func TestQueueUsageCountsBytes(t *testing.T) {
	e := newCreditManager()
	e.SetNow(creditBaseTime)
	registerCreditConn(t, e, "c-1")

	enqueueCreditMsg(t, e, "c-1", "e1", impl.MsgCategoryEvent, "one", 100)
	enqueueCreditMsg(t, e, "c-1", "e2", impl.MsgCategoryEvent, "two", 150)
	enqueueCreditMsg(t, e, "c-1", "s1", impl.MsgCategoryState, "state", 30)

	usage, err := e.QueueUsage("c-1")
	if err != nil {
		t.Fatalf("QueueUsage(c-1) failed: %v", err)
	}
	if usage.Entries != 3 || usage.Bytes != 280 {
		t.Fatalf("usage = %+v, want 3 entries and 280 bytes", usage)
	}
}

func TestClosingRejectsNewEntries(t *testing.T) {
	e := newCreditManager()
	e.SetNow(creditBaseTime)
	registerCreditConn(t, e, "c-1")
	enqueueCreditMsg(t, e, "c-1", "e1", impl.MsgCategoryEvent, "one", 10)
	enqueueCreditMsg(t, e, "c-1", "e2", impl.MsgCategoryEvent, "two", 10)

	conn, err := e.CloseConnection("c-1")
	if err != nil {
		t.Fatalf("CloseConnection(c-1) failed: %v", err)
	}
	if conn.State != impl.ConnStateClosing {
		t.Fatalf("closing state = %q, want closing", conn.State)
	}
	if want := creditBaseTime.Add(10 * time.Second); !conn.CloseDeadline.Equal(want) {
		t.Fatalf("close deadline = %v, want %v", conn.CloseDeadline, want)
	}
	if _, err := e.Enqueue("c-1", "e3", impl.MsgCategoryEvent, "three", 10); !errors.Is(err, impl.ErrConnectionClosing) {
		t.Fatalf("enqueue while closing error = %v, want ErrConnectionClosing", err)
	}
	if got := len(e.Pending("c-1", 10)); got != 2 {
		t.Fatalf("pending entries while closing = %d, want 2", got)
	}
	if _, err := e.MarkSent("c-1", 1); err != nil {
		t.Fatalf("MarkSent of existing entry while closing failed: %v", err)
	}
}

func TestExpireClosingAfterHandshake(t *testing.T) {
	e := newCreditManager()
	e.SetNow(creditBaseTime)
	registerCreditConn(t, e, "c-1")
	if _, err := e.CloseConnection("c-1"); err != nil {
		t.Fatalf("CloseConnection(c-1) failed: %v", err)
	}

	e.SetNow(creditBaseTime.Add(9 * time.Second))
	closed, err := e.ExpireClosing(creditBaseTime.Add(9 * time.Second))
	if err != nil {
		t.Fatalf("ExpireClosing before deadline failed: %v", err)
	}
	if closed != 0 {
		t.Fatalf("closed before deadline = %d, want 0", closed)
	}
	requireConnState(t, e, "c-1", impl.ConnStateClosing)

	e.SetNow(creditBaseTime.Add(10 * time.Second))
	closed, err = e.ExpireClosing(creditBaseTime.Add(10 * time.Second))
	if err != nil {
		t.Fatalf("ExpireClosing at deadline failed: %v", err)
	}
	if closed != 1 {
		t.Fatalf("closed at deadline = %d, want 1", closed)
	}
	requireConnState(t, e, "c-1", impl.ConnStateClosed)
	if _, err := e.Enqueue("c-1", "e1", impl.MsgCategoryEvent, "one", 10); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("enqueue after close error = %v, want ErrConnectionClosed", err)
	}
	closed, err = e.ExpireClosing(creditBaseTime.Add(11 * time.Second))
	if err != nil {
		t.Fatalf("second ExpireClosing failed: %v", err)
	}
	if closed != 0 {
		t.Fatalf("second expiration count = %d, want 0", closed)
	}
}

func TestMergedStateKeepsSingleCredit(t *testing.T) {
	e := newCreditManager()
	e.SetNow(creditBaseTime)
	registerCreditConn(t, e, "c-1")

	enqueueCreditMsg(t, e, "c-1", "stock", impl.MsgCategoryState, "v1", 40)
	enqueueCreditMsg(t, e, "c-1", "stock", impl.MsgCategoryState, "v2", 40)
	result := enqueueCreditMsg(t, e, "c-1", "stock", impl.MsgCategoryState, "v3", 40)

	if result.Entry.MergedCount != 3 {
		t.Fatalf("merged count = %d, want 3", result.Entry.MergedCount)
	}
	usage, err := e.QueueUsage("c-1")
	if err != nil {
		t.Fatalf("QueueUsage(c-1) failed: %v", err)
	}
	if usage.Entries != 1 || usage.Bytes != 40 {
		t.Fatalf("usage after merging = %+v, want one entry and 40 bytes", usage)
	}
	requireCreditBalance(t, e, "c-1", 255, 256)
}

func TestCategoryCreditsSeparate(t *testing.T) {
	e := newCreditManager()
	e.SetNow(creditBaseTime)
	registerCreditConn(t, e, "c-1")

	enqueueCreditMsg(t, e, "c-1", "s1", impl.MsgCategoryState, "state", 10)
	enqueueCreditMsg(t, e, "c-1", "e1", impl.MsgCategoryEvent, "event", 10)
	requireCreditBalance(t, e, "c-1", 255, 255)

	stateEntry := e.Pending("c-1", 10)[0]
	eventEntry := e.Pending("c-1", 10)[1]
	if _, err := e.MarkSent("c-1", eventEntry.Seq); err != nil {
		t.Fatalf("MarkSent(event) failed: %v", err)
	}
	if _, err := e.ConfirmSent("c-1", eventEntry.Seq); err != nil {
		t.Fatalf("ConfirmSent(event) failed: %v", err)
	}
	requireCreditBalance(t, e, "c-1", 255, 256)

	if _, err := e.MarkSent("c-1", stateEntry.Seq); err != nil {
		t.Fatalf("MarkSent(state) failed: %v", err)
	}
	if _, err := e.ConfirmSent("c-1", stateEntry.Seq); err != nil {
		t.Fatalf("ConfirmSent(state) failed: %v", err)
	}
	requireCreditBalance(t, e, "c-1", 256, 256)
}

func TestInvalidInputs(t *testing.T) {
	e := newCreditManager()
	e.SetNow(creditBaseTime)

	if _, err := e.RegisterConnection(""); !errors.Is(err, impl.ErrInvalidConnID) {
		t.Fatalf("blank connection error = %v, want ErrInvalidConnID", err)
	}
	if _, err := e.Enqueue("missing", "k", impl.MsgCategoryEvent, "v", 1); !errors.Is(err, impl.ErrConnNotFound) {
		t.Fatalf("unknown connection enqueue error = %v, want ErrConnNotFound", err)
	}
	registerCreditConn(t, e, "c-1")
	if _, err := e.Enqueue("c-1", "k", "notice", "v", 1); !errors.Is(err, impl.ErrInvalidCategory) {
		t.Fatalf("bad category error = %v, want ErrInvalidCategory", err)
	}
	if _, err := e.Enqueue("c-1", "k", impl.MsgCategoryEvent, "v", 0); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("zero size error = %v, want ErrInvalidSize", err)
	}
	if _, err := e.Enqueue("c-1", "k", impl.MsgCategoryEvent, "v", 2<<20); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("oversized message error = %v, want ErrInvalidSize", err)
	}
	if _, err := e.MarkSent("c-1", 99); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("unknown entry MarkSent error = %v, want ErrEntryNotFound", err)
	}
}
