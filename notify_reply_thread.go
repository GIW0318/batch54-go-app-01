package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidNoticeID   = errors.New("invalid notice id")
	ErrInvalidMessageID  = errors.New("invalid message id")
	ErrInvalidReplyID    = errors.New("invalid reply id")
	ErrNoticeExists      = errors.New("notice already exists")
	ErrNoticeNotFound    = errors.New("notice not found")
	ErrMessageIDConflict = errors.New("message id already indexed")
	ErrMessageIDNotFound = errors.New("message id not found")
	ErrReplyNotFound     = errors.New("reply not found")
	ErrReplyNotPending   = errors.New("reply is not pending")
	ErrThreadClosed      = errors.New("thread is closed")
	ErrThreadFull        = errors.New("thread reply limit reached")
	ErrBadSnapshot       = errors.New("malformed thread snapshot")
)

// Thread lifecycle states.
const (
	ThreadStateAwaiting = "awaiting_reply"
	ThreadStateReplied  = "replied"
	ThreadStateClosed   = "closed"
)

// Reply attribution states.
const (
	ReplyStateThreaded = "threaded"
	ReplyStatePending  = "pending"
	ReplyStateArchived = "archived"
)

// Pending reasons recorded for unmatched replies.
const (
	PendingReasonNoParent     = "no_parent"
	PendingReasonThreadClosed = "thread_closed"
	PendingReasonThreadFull   = "thread_full"
	PendingReasonIDBudget     = "id_budget"
)

// snapshotSchema is the on-disk snapshot format version.
const snapshotSchema = 1

// ThreadConfig carries the retention and per-thread limits.
type ThreadConfig struct {
	MaxRepliesPerThread int
	MaxReplyMessageIDs  int
	MessageRetention    time.Duration
}

// Thread is one outgoing notice and its reply conversation.
type Thread struct {
	NoticeID   string
	Subject    string
	MessageID  string
	State      string
	ReplyCount int
	MessageIDs []string
	CreatedAt  time.Time
	ClosedAt   time.Time
}

// Reply is one inbound message considered for a thread.
type Reply struct {
	ReplyID    string
	NoticeID   string
	ParentID   string
	References []string
	Subject    string
	Channel    string
	State      string
	ReceivedAt time.Time
	BoundAt    time.Time
}

// PendingReply is one unmatched reply waiting in the pool.
type PendingReply struct {
	ReplyID    string
	ParentID   string
	References []string
	Subject    string
	Channel    string
	ReceivedAt time.Time
	Reason     string
}

// replyRecord is the durable reply record plus bookkeeping that is not part
// of the exported Reply value.
type replyRecord struct {
	Reply
	Reason          string
	CandidateNotice string
}

// threadState is the internal mutable thread. Thread.MessageIDs is the
// identifier table (anchor notice id followed by attached reply ids); born
// records when each identifier entered the table for retention enforcement.
type threadState struct {
	Thread
	born       map[string]time.Time
	replyOrder []string
}

// NotifyReplyThread owns notice threads, reply attribution and the pending pool.
type NotifyReplyThread struct {
	mu      sync.Mutex
	cfg     ThreadConfig
	now     time.Time
	threads map[string]*threadState
	index   map[string]string
	replies map[string]*replyRecord
}

// NewNotifyReplyThread builds an empty thread book with the given limits.
func NewNotifyReplyThread(cfg ThreadConfig) *NotifyReplyThread {
	return &NotifyReplyThread{
		cfg:     cfg,
		now:     time.Now(),
		threads: make(map[string]*threadState),
		index:   make(map[string]string),
		replies: make(map[string]*replyRecord),
	}
}

// Config returns the thread limits and message retention.
func (n *NotifyReplyThread) Config() ThreadConfig {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg
}

// SetNow moves the clock used for receipt and binding times.
func (n *NotifyReplyThread) SetNow(now time.Time) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.now = now
}

// clockLocked returns the current clock, falling back to wall time when the
// clock has never been initialised. The caller must hold n.mu.
func (n *NotifyReplyThread) clockLocked() time.Time {
	if n.now.IsZero() {
		return time.Now()
	}
	return n.now
}

// SendNotice registers an outgoing notice with its message id.
func (n *NotifyReplyThread) SendNotice(noticeID, subject, messageID string) (Thread, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if strings.TrimSpace(noticeID) == "" {
		return Thread{}, ErrInvalidNoticeID
	}
	if strings.TrimSpace(messageID) == "" {
		return Thread{}, ErrInvalidMessageID
	}
	if _, exists := n.threads[noticeID]; exists {
		return Thread{}, ErrNoticeExists
	}
	if _, exists := n.index[messageID]; exists {
		return Thread{}, ErrMessageIDConflict
	}

	now := n.clockLocked()
	thread := &threadState{
		Thread: Thread{
			NoticeID:   noticeID,
			Subject:    subject,
			MessageID:  messageID,
			State:      ThreadStateAwaiting,
			ReplyCount: 0,
			MessageIDs: []string{messageID},
			CreatedAt:  now,
		},
		born: map[string]time.Time{messageID: now},
	}
	n.threads[noticeID] = thread
	n.index[messageID] = noticeID

	return threadView(thread), nil
}

// RecordReply attributes an inbound reply by direct parent and reference chain.
func (n *NotifyReplyThread) RecordReply(replyID, parentID string, references []string, subject, channel string) (Reply, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if strings.TrimSpace(replyID) == "" {
		return Reply{}, ErrInvalidReplyID
	}
	// Reply identity is the sole deduplication key: the same reply id arriving
	// from another channel returns the first record untouched.
	if existing, ok := n.replies[replyID]; ok {
		return replyView(existing), nil
	}

	record := &replyRecord{
		Reply: Reply{
			ReplyID:    replyID,
			ParentID:   parentID,
			References: cloneStrings(references),
			Subject:    subject,
			Channel:    channel,
			ReceivedAt: n.clockLocked(),
		},
	}

	candidate, _, found := n.matchLocked(record)
	if !found {
		record.State = ReplyStatePending
		record.Reason = PendingReasonNoParent
		n.replies[replyID] = record
		return replyView(record), nil
	}

	if reason := n.admissionReasonLocked(candidate); reason != "" {
		record.State = ReplyStatePending
		record.Reason = reason
		record.NoticeID = candidate.NoticeID
		record.CandidateNotice = candidate.NoticeID
		n.replies[replyID] = record
		return replyView(record), nil
	}

	n.attachLocked(record, candidate, n.clockLocked())
	n.replies[replyID] = record
	return replyView(record), nil
}

// ResolveThread binds pending replies whose identifier chain contains a
// newly known message id back to the thread that owns it.
func (n *NotifyReplyThread) ResolveThread(messageID string) (int, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if strings.TrimSpace(messageID) == "" {
		return 0, ErrMessageIDNotFound
	}
	noticeID, ok := n.index[messageID]
	if !ok {
		return 0, ErrMessageIDNotFound
	}
	thread := n.threads[noticeID]
	if thread == nil {
		return 0, ErrMessageIDNotFound
	}

	pending := make([]*replyRecord, 0)
	for _, record := range n.replies {
		if record.State != ReplyStatePending {
			continue
		}
		if chainContains(record, messageID) {
			pending = append(pending, record)
		}
	}
	sortPendingRecords(pending)

	now := n.clockLocked()
	bound := 0
	for _, record := range pending {
		n.attachLocked(record, thread, now)
		bound++
	}
	return bound, nil
}

// BindOrphan binds one pending reply to a thread by operator action.
func (n *NotifyReplyThread) BindOrphan(replyID, noticeID string) (Reply, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	record, ok := n.replies[replyID]
	if !ok {
		return Reply{}, ErrReplyNotFound
	}
	if record.State != ReplyStatePending {
		return Reply{}, ErrReplyNotPending
	}
	thread, ok := n.threads[noticeID]
	if !ok {
		return Reply{}, ErrNoticeNotFound
	}

	n.attachLocked(record, thread, n.clockLocked())
	return replyView(record), nil
}

// CloseThread closes a thread without dropping already recorded replies.
func (n *NotifyReplyThread) CloseThread(noticeID string) (Thread, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	thread, ok := n.threads[noticeID]
	if !ok {
		return Thread{}, ErrNoticeNotFound
	}
	if thread.State == ThreadStateClosed {
		return threadView(thread), ErrThreadClosed
	}

	thread.State = ThreadStateClosed
	thread.ClosedAt = n.clockLocked()
	return threadView(thread), nil
}

// GetThread returns a copy of one thread.
func (n *NotifyReplyThread) GetThread(noticeID string) (Thread, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()

	thread, ok := n.threads[noticeID]
	if !ok {
		return Thread{}, false
	}
	return threadView(thread), true
}

// GetReply returns a copy of one reply record.
func (n *NotifyReplyThread) GetReply(replyID string) (Reply, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()

	record, ok := n.replies[replyID]
	if !ok {
		return Reply{}, false
	}
	return replyView(record), true
}

// Replies returns the threaded replies of a notice in binding order.
func (n *NotifyReplyThread) Replies(noticeID string) ([]Reply, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	thread, ok := n.threads[noticeID]
	if !ok {
		return nil, ErrNoticeNotFound
	}

	replies := make([]Reply, 0, len(thread.replyOrder))
	for _, replyID := range thread.replyOrder {
		record, ok := n.replies[replyID]
		if !ok || record.State != ReplyStateThreaded {
			continue
		}
		replies = append(replies, replyView(record))
	}
	sort.SliceStable(replies, func(i, j int) bool {
		return replies[i].BoundAt.Before(replies[j].BoundAt)
	})
	return replies, nil
}

// ListPending returns the unmatched replies in receipt order, tie-broken by
// reply id ascending.
func (n *NotifyReplyThread) ListPending() []PendingReply {
	n.mu.Lock()
	defer n.mu.Unlock()

	pending := make([]*replyRecord, 0)
	for _, record := range n.replies {
		if record.State == ReplyStatePending {
			pending = append(pending, record)
		}
	}
	sortPendingRecords(pending)

	result := make([]PendingReply, 0, len(pending))
	for _, record := range pending {
		result = append(result, PendingReply{
			ReplyID:    record.ReplyID,
			ParentID:   record.ParentID,
			References: cloneStrings(record.References),
			Subject:    record.Subject,
			Channel:    record.Channel,
			ReceivedAt: record.ReceivedAt,
			Reason:     record.Reason,
		})
	}
	return result
}

// ThreadCount reports how many notice threads exist.
func (n *NotifyReplyThread) ThreadCount() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.threads)
}

// Expire removes message identifiers older than the retention window. Pending
// replies whose parent identifier was cleaned in this pass are archived rather
// than dropped. The returned count is the number of identifiers removed.
func (n *NotifyReplyThread) Expire(now time.Time) (int, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	retention := n.cfg.MessageRetention
	removed := make(map[string]struct{})
	removedCount := 0

	for _, thread := range n.threads {
		kept := make([]string, 0, len(thread.MessageIDs))
		for _, messageID := range thread.MessageIDs {
			born, indexed := thread.born[messageID]
			expired := retention > 0 && indexed && !now.Before(born.Add(retention))
			if !expired {
				kept = append(kept, messageID)
				continue
			}
			removed[messageID] = struct{}{}
			removedCount++
			delete(thread.born, messageID)
			delete(n.index, messageID)
		}
		thread.MessageIDs = kept
	}

	for _, record := range n.replies {
		if record.State != ReplyStatePending {
			continue
		}
		if chainIntersects(record, removed) {
			record.State = ReplyStateArchived
		}
	}

	return removedCount, nil
}

// Snapshot serialises the thread book for recovery.
func (n *NotifyReplyThread) Snapshot() ([]byte, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	payload := snapshotData{
		Schema:  snapshotSchema,
		Threads: make([]snapshotThread, 0, len(n.threads)),
		Index:   make(map[string]string, len(n.index)),
		Replies: make([]snapshotReply, 0, len(n.replies)),
		Pending: make([]snapshotPending, 0),
	}

	for _, thread := range n.threads {
		st := snapshotThread{
			NoticeID:   thread.NoticeID,
			Subject:    thread.Subject,
			MessageID:  thread.MessageID,
			State:      thread.State,
			ReplyCount: thread.ReplyCount,
			MessageIDs: cloneStrings(thread.MessageIDs),
			CreatedAt:  thread.CreatedAt,
			ClosedAt:   thread.ClosedAt,
			Born:       make(map[string]time.Time, len(thread.born)),
			ReplyOrder: cloneStrings(thread.replyOrder),
		}
		for messageID, born := range thread.born {
			st.Born[messageID] = born
		}
		payload.Threads = append(payload.Threads, st)
	}
	sort.Slice(payload.Threads, func(i, j int) bool {
		return payload.Threads[i].NoticeID < payload.Threads[j].NoticeID
	})

	for messageID, noticeID := range n.index {
		payload.Index[messageID] = noticeID
	}

	for _, record := range n.replies {
		payload.Replies = append(payload.Replies, snapshotReply{
			ReplyID:    record.ReplyID,
			NoticeID:   record.NoticeID,
			ParentID:   record.ParentID,
			References: cloneStrings(record.References),
			Subject:    record.Subject,
			Channel:    record.Channel,
			State:      record.State,
			ReceivedAt: record.ReceivedAt,
			BoundAt:    record.BoundAt,
			Reason:     record.Reason,
		})
		if record.State == ReplyStatePending {
			payload.Pending = append(payload.Pending, snapshotPending{
				ReplyID:    record.ReplyID,
				ParentID:   record.ParentID,
				References: cloneStrings(record.References),
				Subject:    record.Subject,
				Channel:    record.Channel,
				ReceivedAt: record.ReceivedAt,
				Reason:     record.Reason,
			})
		}
	}
	sort.Slice(payload.Replies, func(i, j int) bool {
		return payload.Replies[i].ReplyID < payload.Replies[j].ReplyID
	})
	sort.Slice(payload.Pending, func(i, j int) bool {
		if !payload.Pending[i].ReceivedAt.Equal(payload.Pending[j].ReceivedAt) {
			return payload.Pending[i].ReceivedAt.Before(payload.Pending[j].ReceivedAt)
		}
		return payload.Pending[i].ReplyID < payload.Pending[j].ReplyID
	})

	return json.Marshal(payload)
}

// Restore replaces the thread book with a snapshot payload. The payload is
// fully parsed and validated into fresh state before the live book is swapped,
// so a corrupt payload leaves the existing data untouched.
func (n *NotifyReplyThread) Restore(data []byte) error {
	var payload snapshotData
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Schema != snapshotSchema {
		return ErrBadSnapshot
	}

	threads := make(map[string]*threadState, len(payload.Threads))
	for _, st := range payload.Threads {
		if strings.TrimSpace(st.NoticeID) == "" {
			return ErrBadSnapshot
		}
		if _, dup := threads[st.NoticeID]; dup {
			return ErrBadSnapshot
		}
		if !validThreadState(st.State) {
			return ErrBadSnapshot
		}
		if st.ReplyCount < 0 || st.ReplyCount != len(st.ReplyOrder) {
			return ErrBadSnapshot
		}
		born := make(map[string]time.Time, len(st.Born))
		for messageID, at := range st.Born {
			born[messageID] = at
		}
		for _, messageID := range st.MessageIDs {
			if _, ok := born[messageID]; !ok {
				born[messageID] = st.CreatedAt
			}
		}
		threads[st.NoticeID] = &threadState{
			Thread: Thread{
				NoticeID:   st.NoticeID,
				Subject:    st.Subject,
				MessageID:  st.MessageID,
				State:      st.State,
				ReplyCount: st.ReplyCount,
				MessageIDs: cloneStrings(st.MessageIDs),
				CreatedAt:  st.CreatedAt,
				ClosedAt:   st.ClosedAt,
			},
			born:       born,
			replyOrder: cloneStrings(st.ReplyOrder),
		}
	}

	replies := make(map[string]*replyRecord, len(payload.Replies))
	for _, sr := range payload.Replies {
		if strings.TrimSpace(sr.ReplyID) == "" {
			return ErrBadSnapshot
		}
		if _, dup := replies[sr.ReplyID]; dup {
			return ErrBadSnapshot
		}
		if !validReplyState(sr.State) {
			return ErrBadSnapshot
		}
		if sr.State == ReplyStatePending && !validPendingReason(sr.Reason) {
			return ErrBadSnapshot
		}
		if sr.State == ReplyStateThreaded {
			thread, ok := threads[sr.NoticeID]
			if !ok {
				return ErrBadSnapshot
			}
			if !containsString(thread.replyOrder, sr.ReplyID) {
				return ErrBadSnapshot
			}
		}
		replies[sr.ReplyID] = &replyRecord{
			Reply: Reply{
				ReplyID:    sr.ReplyID,
				NoticeID:   sr.NoticeID,
				ParentID:   sr.ParentID,
				References: cloneStrings(sr.References),
				Subject:    sr.Subject,
				Channel:    sr.Channel,
				State:      sr.State,
				ReceivedAt: sr.ReceivedAt,
				BoundAt:    sr.BoundAt,
			},
			Reason: sr.Reason,
		}
	}

	index := make(map[string]string)
	for noticeID, thread := range threads {
		for _, messageID := range thread.MessageIDs {
			if owner, exists := index[messageID]; exists && owner != noticeID {
				return ErrBadSnapshot
			}
			index[messageID] = noticeID
		}
		for _, replyID := range thread.replyOrder {
			record, ok := replies[replyID]
			if !ok || record.State != ReplyStateThreaded || record.NoticeID != noticeID {
				return ErrBadSnapshot
			}
		}
	}

	pendingSeen := make(map[string]bool)
	for _, pp := range payload.Pending {
		record, ok := replies[pp.ReplyID]
		if !ok || record.State != ReplyStatePending {
			return ErrBadSnapshot
		}
		if record.Reason != pp.Reason || !record.ReceivedAt.Equal(pp.ReceivedAt) {
			return ErrBadSnapshot
		}
		pendingSeen[pp.ReplyID] = true
	}
	for replyID, record := range replies {
		if record.State == ReplyStatePending && !pendingSeen[replyID] {
			return ErrBadSnapshot
		}
	}

	n.mu.Lock()
	n.threads = threads
	n.index = index
	n.replies = replies
	n.mu.Unlock()
	return nil
}

// snapshotData is the serialised whole book.
type snapshotData struct {
	Schema  int               `json:"schema"`
	Threads []snapshotThread  `json:"threads"`
	Index   map[string]string `json:"message_index"`
	Replies []snapshotReply   `json:"replies"`
	Pending []snapshotPending `json:"pending"`
}

type snapshotThread struct {
	NoticeID   string               `json:"notice_id"`
	Subject    string               `json:"subject"`
	MessageID  string               `json:"message_id"`
	State      string               `json:"state"`
	ReplyCount int                  `json:"reply_count"`
	MessageIDs []string             `json:"message_ids"`
	CreatedAt  time.Time            `json:"created_at"`
	ClosedAt   time.Time            `json:"closed_at"`
	Born       map[string]time.Time `json:"message_born"`
	ReplyOrder []string             `json:"reply_order"`
}

type snapshotReply struct {
	ReplyID    string    `json:"reply_id"`
	NoticeID   string    `json:"notice_id"`
	ParentID   string    `json:"parent_id"`
	References []string  `json:"references"`
	Subject    string    `json:"subject"`
	Channel    string    `json:"channel"`
	State      string    `json:"state"`
	ReceivedAt time.Time `json:"received_at"`
	BoundAt    time.Time `json:"bound_at"`
	Reason     string    `json:"reason"`
}

type snapshotPending struct {
	ReplyID    string    `json:"reply_id"`
	ParentID   string    `json:"parent_id"`
	References []string  `json:"references"`
	Subject    string    `json:"subject"`
	Channel    string    `json:"channel"`
	ReceivedAt time.Time `json:"received_at"`
	Reason     string    `json:"reason"`
}

// matchLocked resolves the candidate thread for a reply: direct parent first,
// then the reference chain scanned from the newest reference backwards.
// The caller must hold n.mu.
func (n *NotifyReplyThread) matchLocked(record *replyRecord) (*threadState, string, bool) {
	if record.ParentID != "" {
		if noticeID, ok := n.index[record.ParentID]; ok {
			if thread := n.threads[noticeID]; thread != nil {
				return thread, record.ParentID, true
			}
		}
	}
	for i := len(record.References) - 1; i >= 0; i-- {
		messageID := record.References[i]
		if messageID == "" {
			continue
		}
		if noticeID, ok := n.index[messageID]; ok {
			if thread := n.threads[noticeID]; thread != nil {
				return thread, messageID, true
			}
		}
	}
	return nil, "", false
}

// admissionReasonLocked returns the pending reason when the candidate thread
// cannot accept the reply, or "" when attribution is allowed.
func (n *NotifyReplyThread) admissionReasonLocked(thread *threadState) string {
	if thread.State == ThreadStateClosed {
		return PendingReasonThreadClosed
	}
	if n.cfg.MaxRepliesPerThread > 0 && thread.ReplyCount >= n.cfg.MaxRepliesPerThread {
		return PendingReasonThreadFull
	}
	if n.cfg.MaxReplyMessageIDs > 0 && n.retainedReplyIDCountLocked(thread) >= n.cfg.MaxReplyMessageIDs {
		return PendingReasonIDBudget
	}
	return ""
}

// retainedReplyIDCountLocked counts reply identifiers that are still present
// in the thread identifier table (retention cleanup may have removed old ones).
func (n *NotifyReplyThread) retainedReplyIDCountLocked(thread *threadState) int {
	count := 0
	for _, replyID := range thread.replyOrder {
		if _, alive := thread.born[replyID]; alive {
			count++
		}
	}
	return count
}

// attachLocked attributes a reply to a thread: state/count/index/order all move
// in the same critical section. The caller must hold n.mu.
func (n *NotifyReplyThread) attachLocked(record *replyRecord, thread *threadState, boundAt time.Time) {
	record.State = ReplyStateThreaded
	record.NoticeID = thread.NoticeID
	record.BoundAt = boundAt
	record.Reason = ""
	record.CandidateNotice = ""

	thread.ReplyCount++
	thread.State = ThreadStateReplied
	thread.replyOrder = append(thread.replyOrder, record.ReplyID)
	thread.MessageIDs = append(thread.MessageIDs, record.ReplyID)
	thread.born[record.ReplyID] = boundAt
	n.index[record.ReplyID] = thread.NoticeID
}

func threadView(thread *threadState) Thread {
	view := thread.Thread
	view.MessageIDs = cloneStrings(thread.MessageIDs)
	return view
}

func replyView(record *replyRecord) Reply {
	view := record.Reply
	view.References = cloneStrings(record.References)
	return view
}

func sortPendingRecords(records []*replyRecord) {
	sort.SliceStable(records, func(i, j int) bool {
		if !records[i].ReceivedAt.Equal(records[j].ReceivedAt) {
			return records[i].ReceivedAt.Before(records[j].ReceivedAt)
		}
		return records[i].ReplyID < records[j].ReplyID
	})
}

func chainContains(record *replyRecord, messageID string) bool {
	if record.ParentID == messageID {
		return true
	}
	return containsString(record.References, messageID)
}

func chainIntersects(record *replyRecord, ids map[string]struct{}) bool {
	if _, ok := ids[record.ParentID]; ok {
		return true
	}
	for _, ref := range record.References {
		if _, ok := ids[ref]; ok {
			return true
		}
	}
	return false
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string(nil), values...)
}

func validThreadState(state string) bool {
	switch state {
	case ThreadStateAwaiting, ThreadStateReplied, ThreadStateClosed:
		return true
	default:
		return false
	}
}

func validReplyState(state string) bool {
	switch state {
	case ReplyStateThreaded, ReplyStatePending, ReplyStateArchived:
		return true
	default:
		return false
	}
}

func validPendingReason(reason string) bool {
	switch reason {
	case PendingReasonNoParent, PendingReasonThreadClosed, PendingReasonThreadFull, PendingReasonIDBudget:
		return true
	default:
		return false
	}
}
