package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidThread       = errors.New("invalid thread")
	ErrThreadExists        = errors.New("thread already exists")
	ErrThreadNotFound      = errors.New("thread not found")
	ErrThreadLimit         = errors.New("thread limit reached")
	ErrInvalidComment      = errors.New("invalid comment")
	ErrCommentNotFound     = errors.New("comment not found")
	ErrNotRoot             = errors.New("comment is not the thread root")
	ErrThreadResolved      = errors.New("thread is resolved")
	ErrThreadClosed        = errors.New("thread is closed")
	ErrStateConflict       = errors.New("thread state conflict")
	ErrReplyLimit          = errors.New("reply limit reached")
	ErrDepthLimit          = errors.New("reply depth limit reached")
	ErrMigrationIncomplete = errors.New("reply migration incomplete")
	ErrMigrationInvalid    = errors.New("invalid migration target")
	ErrMigrationCycle      = errors.New("migration target forms a cycle")
	ErrBadSnapshot         = errors.New("malformed thread snapshot")
)

// Thread lifecycle states.
const (
	ThreadStateOpen     = "open"
	ThreadStateResolved = "resolved"
	ThreadStateReopened = "reopened"
	ThreadStateClosed   = "closed"
)

// Comment states follow the thread state.
const (
	CommentStateOpen     = "open"
	CommentStateResolved = "resolved"
	CommentStateReopened = "reopened"
	CommentStateClosed   = "closed"
)

// ThreadConfig carries the hard limits of the module.
type ThreadConfig struct {
	MaxThreads int
	MaxReplies int
	MaxDepth   int
}

// ThreadSpec is the creation payload of one comment thread.
type ThreadSpec struct {
	ThreadID   string
	DocumentID string
	Author     string
	Body       string
}

// Thread is one comment thread rooted at a single comment.
type Thread struct {
	ThreadID   string
	DocumentID string
	RootID     string
	State      string
	ReplyCount int
	NextSeq    int
	Version    int
}

// Comment is the root comment or one reply of a thread.
type Comment struct {
	CommentID string
	ThreadID  string
	ParentID  string
	Author    string
	Body      string
	Seq       int
	Depth     int
	State     string
}

// MigrationPlan names the new root and the new parent of every moved reply.
type MigrationPlan struct {
	NewRootID string
	Targets   map[string]string
}

// MigrationResult reports one reply migration.
type MigrationResult struct {
	ThreadID    string
	NewRootID   string
	Migrated    int
	Unmigrated  []string
	ThreadState string
}

// DeleteResult reports one root deletion after replies were migrated.
type DeleteResult struct {
	ThreadID      string
	DeletedRootID string
	NewRootID     string
	Migrated      int
	Unmigrated    []string
	ThreadState   string
	ReplyCount    int
}

type threadNode struct {
	record   Thread
	comments map[string]*Comment
}

// CollabCommentThread owns threads, root comments and reply trees.
type CollabCommentThread struct {
	mu      sync.RWMutex
	cfg     ThreadConfig
	threads map[string]*threadNode
}

// NewCollabCommentThread builds an empty module with the given limits.
func NewCollabCommentThread(cfg ThreadConfig) *CollabCommentThread {
	return &CollabCommentThread{
		cfg:     cfg,
		threads: make(map[string]*threadNode),
	}
}

// Config returns the limits the module was built with.
func (c *CollabCommentThread) Config() ThreadConfig {
	return c.cfg
}

// CreateThread creates a thread with its root comment.
func (c *CollabCommentThread) CreateThread(spec ThreadSpec) (Thread, error) {
	if blank(spec.ThreadID) || blank(spec.DocumentID) || blank(spec.Author) {
		return Thread{}, ErrInvalidThread
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.threads == nil {
		c.threads = make(map[string]*threadNode)
	}
	if _, ok := c.threads[spec.ThreadID]; ok {
		return Thread{}, ErrThreadExists
	}
	if len(c.threads) >= c.cfg.MaxThreads {
		return Thread{}, ErrThreadLimit
	}

	rootID := makeCommentID(spec.ThreadID, 1, nil)
	root := &Comment{
		CommentID: rootID,
		ThreadID:  spec.ThreadID,
		Author:    spec.Author,
		Body:      spec.Body,
		Seq:       1,
		Depth:     0,
		State:     CommentStateOpen,
	}
	node := &threadNode{
		record: Thread{
			ThreadID:   spec.ThreadID,
			DocumentID: spec.DocumentID,
			RootID:     rootID,
			State:      ThreadStateOpen,
			ReplyCount: 0,
			NextSeq:    2,
			Version:    1,
		},
		comments: map[string]*Comment{rootID: root},
	}
	c.threads[spec.ThreadID] = node
	return node.record, nil
}

// Reply appends one reply under an existing comment.
func (c *CollabCommentThread) Reply(threadID, parentID, author, body string) (Comment, error) {
	if blank(author) || blank(body) {
		return Comment{}, ErrInvalidComment
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	node, ok := c.threads[threadID]
	if !ok {
		return Comment{}, ErrThreadNotFound
	}
	switch node.record.State {
	case ThreadStateResolved:
		return Comment{}, ErrThreadResolved
	case ThreadStateClosed:
		return Comment{}, ErrThreadClosed
	}

	parent, ok := node.comments[parentID]
	if !ok {
		return Comment{}, ErrCommentNotFound
	}
	if node.record.ReplyCount >= c.cfg.MaxReplies {
		return Comment{}, ErrReplyLimit
	}
	depth := parent.Depth + 1
	if depth > c.cfg.MaxDepth {
		return Comment{}, ErrDepthLimit
	}

	seq := node.record.NextSeq
	comment := &Comment{
		CommentID: makeCommentID(threadID, seq, node.comments),
		ThreadID:  threadID,
		ParentID:  parentID,
		Author:    author,
		Body:      body,
		Seq:       seq,
		Depth:     depth,
		State:     node.record.State,
	}
	node.comments[comment.CommentID] = comment
	node.record.NextSeq++
	node.record.ReplyCount++
	return *comment, nil
}

// Resolve marks the whole thread resolved through its root comment.
func (c *CollabCommentThread) Resolve(threadID, commentID string) (Thread, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	node, ok := c.threads[threadID]
	if !ok {
		return Thread{}, ErrThreadNotFound
	}
	if node.record.State == ThreadStateClosed {
		return Thread{}, ErrThreadClosed
	}
	if _, ok := node.comments[commentID]; !ok {
		return Thread{}, ErrCommentNotFound
	}
	if commentID != node.record.RootID {
		return Thread{}, ErrNotRoot
	}
	if node.record.State != ThreadStateOpen && node.record.State != ThreadStateReopened {
		return Thread{}, ErrStateConflict
	}

	setCommentState(node, CommentStateResolved)
	node.record.State = ThreadStateResolved
	return node.record, nil
}

// Reopen returns a resolved thread and its replies to the open meaning.
func (c *CollabCommentThread) Reopen(threadID, commentID string) (Thread, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	node, ok := c.threads[threadID]
	if !ok {
		return Thread{}, ErrThreadNotFound
	}
	if node.record.State == ThreadStateClosed {
		return Thread{}, ErrThreadClosed
	}
	if _, ok := node.comments[commentID]; !ok {
		return Thread{}, ErrCommentNotFound
	}
	if commentID != node.record.RootID {
		return Thread{}, ErrNotRoot
	}
	if node.record.State != ThreadStateResolved {
		return Thread{}, ErrStateConflict
	}

	setCommentState(node, CommentStateReopened)
	node.record.State = ThreadStateReopened
	return node.record, nil
}

// Close ends a resolved or reopened thread.
func (c *CollabCommentThread) Close(threadID string) (Thread, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	node, ok := c.threads[threadID]
	if !ok {
		return Thread{}, ErrThreadNotFound
	}
	if node.record.State == ThreadStateClosed {
		return Thread{}, ErrThreadClosed
	}
	if node.record.State != ThreadStateResolved && node.record.State != ThreadStateReopened {
		return Thread{}, ErrStateConflict
	}

	setCommentState(node, CommentStateClosed)
	node.record.State = ThreadStateClosed
	return node.record, nil
}

// DeleteRoot migrates replies and deletes the root in one commit.
func (c *CollabCommentThread) DeleteRoot(threadID, rootID string, plan MigrationPlan) (DeleteResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	node, ok := c.threads[threadID]
	if !ok {
		return DeleteResult{}, ErrThreadNotFound
	}
	if err := validateCurrentRoot(node, rootID); err != nil {
		return DeleteResult{}, err
	}

	unmigrated := unmigratedReplies(node, plan)
	if blank(plan.NewRootID) || len(unmigrated) > 0 {
		return DeleteResult{Unmigrated: unmigrated}, ErrMigrationIncomplete
	}

	next, migrated, err := c.buildMigratedNode(node, rootID, plan, true)
	if err != nil {
		return DeleteResult{}, err
	}
	next.record.Version++
	c.threads[threadID] = next

	return DeleteResult{
		ThreadID:      threadID,
		DeletedRootID: rootID,
		NewRootID:     next.record.RootID,
		Migrated:      migrated,
		ThreadState:   next.record.State,
		ReplyCount:    next.record.ReplyCount,
	}, nil
}

// MigrateReplies reparents replies without deleting the current root.
func (c *CollabCommentThread) MigrateReplies(threadID, rootID string, plan MigrationPlan) (MigrationResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	node, ok := c.threads[threadID]
	if !ok {
		return MigrationResult{}, ErrThreadNotFound
	}
	if err := validateCurrentRoot(node, rootID); err != nil {
		return MigrationResult{}, err
	}

	next, migrated, err := c.buildMigratedNode(node, rootID, plan, false)
	if err != nil {
		return MigrationResult{}, err
	}
	c.threads[threadID] = next

	return MigrationResult{
		ThreadID:    threadID,
		NewRootID:   plan.NewRootID,
		Migrated:    migrated,
		Unmigrated:  unmigratedForMigration(node, plan),
		ThreadState: next.record.State,
	}, nil
}

// GetThread returns one thread record.
func (c *CollabCommentThread) GetThread(threadID string) (Thread, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	node, ok := c.threads[threadID]
	if !ok {
		return Thread{}, false
	}
	return node.record, true
}

// Comments returns every comment of a thread in reply order.
func (c *CollabCommentThread) Comments(threadID string) []Comment {
	c.mu.RLock()
	defer c.mu.RUnlock()

	node, ok := c.threads[threadID]
	if !ok {
		return nil
	}
	ordered := orderedComments(node)
	result := make([]Comment, 0, len(ordered))
	for _, comment := range ordered {
		result = append(result, *comment)
	}
	return result
}

type commentSnapshot struct {
	CommentID string `json:"comment_id"`
	ThreadID  string `json:"thread_id"`
	ParentID  string `json:"parent_id"`
	Author    string `json:"author"`
	Body      string `json:"body"`
	Seq       int    `json:"seq"`
	Depth     int    `json:"depth"`
	State     string `json:"state"`
}

type threadSnapshot struct {
	ThreadID   string            `json:"thread_id"`
	DocumentID string            `json:"document_id"`
	RootID     string            `json:"root_id"`
	State      string            `json:"state"`
	ReplyCount int               `json:"reply_count"`
	NextSeq    int               `json:"next_seq"`
	Version    int               `json:"version"`
	Comments   []commentSnapshot `json:"comments"`
}

type snapshotEnvelope struct {
	Threads json.RawMessage `json:"threads"`
}

// Snapshot serialises threads and comment trees for recovery.
func (c *CollabCommentThread) Snapshot() ([]byte, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	threadIDs := make([]string, 0, len(c.threads))
	for threadID := range c.threads {
		threadIDs = append(threadIDs, threadID)
	}
	sort.Strings(threadIDs)

	snapshot := struct {
		Threads []threadSnapshot `json:"threads"`
	}{Threads: make([]threadSnapshot, 0, len(threadIDs))}
	for _, threadID := range threadIDs {
		node := c.threads[threadID]
		entry := threadSnapshot{
			ThreadID:   node.record.ThreadID,
			DocumentID: node.record.DocumentID,
			RootID:     node.record.RootID,
			State:      node.record.State,
			ReplyCount: node.record.ReplyCount,
			NextSeq:    node.record.NextSeq,
			Version:    node.record.Version,
			Comments:   make([]commentSnapshot, 0, len(node.comments)),
		}
		for _, comment := range orderedComments(node) {
			entry.Comments = append(entry.Comments, commentSnapshot{
				CommentID: comment.CommentID,
				ThreadID:  comment.ThreadID,
				ParentID:  comment.ParentID,
				Author:    comment.Author,
				Body:      comment.Body,
				Seq:       comment.Seq,
				Depth:     comment.Depth,
				State:     comment.State,
			})
		}
		snapshot.Threads = append(snapshot.Threads, entry)
	}
	return json.Marshal(snapshot)
}

// Restore replaces the module content with a snapshot payload.
func (c *CollabCommentThread) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil || len(envelope.Threads) == 0 {
		return ErrBadSnapshot
	}
	if bytes.Equal(bytes.TrimSpace(envelope.Threads), []byte("null")) {
		return ErrBadSnapshot
	}

	var entries []threadSnapshot
	if err := json.Unmarshal(envelope.Threads, &entries); err != nil {
		return ErrBadSnapshot
	}

	restored := make(map[string]*threadNode, len(entries))
	commentIDs := make(map[string]struct{})
	for _, entry := range entries {
		node, err := restoreThread(entry, commentIDs)
		if err != nil {
			return ErrBadSnapshot
		}
		if _, exists := restored[node.record.ThreadID]; exists {
			return ErrBadSnapshot
		}
		restored[node.record.ThreadID] = node
	}

	c.mu.Lock()
	c.threads = restored
	c.mu.Unlock()
	return nil
}

func blank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func makeCommentID(threadID string, seq int, existing map[string]*Comment) string {
	base := fmt.Sprintf("%s#comment-%d", threadID, seq)
	if existing == nil {
		return base
	}
	candidate := base
	for suffix := 1; ; suffix++ {
		if _, ok := existing[candidate]; !ok {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d", base, suffix)
	}
}

func setCommentState(node *threadNode, state string) {
	for _, comment := range node.comments {
		comment.State = state
	}
}

func orderedComments(node *threadNode) []*Comment {
	ordered := make([]*Comment, 0, len(node.comments))
	if root, ok := node.comments[node.record.RootID]; ok {
		ordered = append(ordered, root)
	}

	replies := make([]*Comment, 0, len(node.comments)-len(ordered))
	for _, comment := range node.comments {
		if comment.CommentID != node.record.RootID {
			replies = append(replies, comment)
		}
	}
	sort.Slice(replies, func(i, j int) bool {
		if replies[i].Seq == replies[j].Seq {
			return replies[i].CommentID < replies[j].CommentID
		}
		return replies[i].Seq < replies[j].Seq
	})
	return append(ordered, replies...)
}

func cloneThreadNode(node *threadNode) *threadNode {
	clone := &threadNode{
		record:   node.record,
		comments: make(map[string]*Comment, len(node.comments)),
	}
	for id, comment := range node.comments {
		copied := *comment
		clone.comments[id] = &copied
	}
	return clone
}

func validateCurrentRoot(node *threadNode, rootID string) error {
	if _, ok := node.comments[rootID]; !ok {
		return ErrCommentNotFound
	}
	if rootID != node.record.RootID {
		return ErrNotRoot
	}
	return nil
}

func unmigratedReplies(node *threadNode, plan MigrationPlan) []string {
	var unmigrated []string
	missingRoot := blank(plan.NewRootID)
	for _, comment := range orderedComments(node) {
		if comment.CommentID == node.record.RootID {
			continue
		}
		if missingRoot || comment.CommentID == plan.NewRootID {
			if missingRoot {
				unmigrated = append(unmigrated, comment.CommentID)
			}
			continue
		}
		parentID, ok := plan.Targets[comment.CommentID]
		if !ok || blank(parentID) {
			unmigrated = append(unmigrated, comment.CommentID)
		}
	}
	return unmigrated
}

func unmigratedForMigration(node *threadNode, plan MigrationPlan) []string {
	var unmigrated []string
	for _, comment := range orderedComments(node) {
		if comment.CommentID == node.record.RootID || comment.CommentID == plan.NewRootID {
			continue
		}
		if _, ok := plan.Targets[comment.CommentID]; !ok {
			unmigrated = append(unmigrated, comment.CommentID)
		}
	}
	return unmigrated
}

func (c *CollabCommentThread) buildMigratedNode(node *threadNode, rootID string, plan MigrationPlan, deleteRoot bool) (*threadNode, int, error) {
	newRoot, ok := node.comments[plan.NewRootID]
	if !ok || newRoot.CommentID == node.record.RootID {
		return nil, 0, ErrMigrationInvalid
	}

	for replyID, parentID := range plan.Targets {
		if deleteRoot && replyID == plan.NewRootID {
			if parentID != "" {
				return nil, 0, ErrMigrationInvalid
			}
			continue
		}
		reply, ok := node.comments[replyID]
		if !ok || reply.CommentID == node.record.RootID {
			return nil, 0, ErrMigrationInvalid
		}
		if parentID == rootID {
			return nil, 0, ErrMigrationInvalid
		}
		if _, ok := node.comments[parentID]; !ok {
			return nil, 0, ErrMigrationInvalid
		}
	}

	next := cloneThreadNode(node)
	if deleteRoot {
		delete(next.comments, rootID)
		next.record.RootID = plan.NewRootID
		for commentID, comment := range next.comments {
			if commentID == plan.NewRootID {
				comment.ParentID = ""
				continue
			}
			if parentID, ok := plan.Targets[commentID]; ok {
				comment.ParentID = parentID
			}
		}
	} else {
		for commentID, parentID := range plan.Targets {
			next.comments[commentID].ParentID = parentID
		}
	}

	if err := c.recomputeDepths(next); err != nil {
		return nil, 0, err
	}

	migrated := len(plan.Targets)
	if deleteRoot {
		if _, ok := plan.Targets[plan.NewRootID]; ok {
			migrated--
		}
	}
	return next, migrated, nil
}

func (c *CollabCommentThread) recomputeDepths(node *threadNode) error {
	root, ok := node.comments[node.record.RootID]
	if !ok || root.ParentID != "" {
		return ErrMigrationInvalid
	}

	children := make(map[string][]string, len(node.comments))
	for commentID, comment := range node.comments {
		if commentID == node.record.RootID {
			continue
		}
		if comment.ParentID == "" {
			return ErrMigrationInvalid
		}
		if _, ok := node.comments[comment.ParentID]; !ok {
			return ErrMigrationInvalid
		}
		children[comment.ParentID] = append(children[comment.ParentID], commentID)
	}

	depths := map[string]int{node.record.RootID: 0}
	queue := []string{node.record.RootID}
	for len(queue) > 0 {
		parentID := queue[0]
		queue = queue[1:]
		for _, childID := range children[parentID] {
			if _, seen := depths[childID]; seen {
				return ErrMigrationCycle
			}
			depth := depths[parentID] + 1
			depths[childID] = depth
			queue = append(queue, childID)
		}
	}
	if len(depths) != len(node.comments) {
		return ErrMigrationCycle
	}

	for commentID, depth := range depths {
		if depth > c.cfg.MaxDepth {
			return ErrDepthLimit
		}
		node.comments[commentID].Depth = depth
	}
	return nil
}

func restoreThread(entry threadSnapshot, commentIDs map[string]struct{}) (*threadNode, error) {
	if blank(entry.ThreadID) || blank(entry.DocumentID) || blank(entry.RootID) || !validState(entry.State) {
		return nil, ErrBadSnapshot
	}
	if entry.ReplyCount < 0 || entry.NextSeq < 2 || entry.Version < 1 || len(entry.Comments) == 0 {
		return nil, ErrBadSnapshot
	}
	if entry.ReplyCount < len(entry.Comments)-1 {
		return nil, ErrBadSnapshot
	}

	comments := make(map[string]*Comment, len(entry.Comments))
	seqs := make(map[int]struct{}, len(entry.Comments))
	maxSeq := 0
	for _, item := range entry.Comments {
		if blank(item.CommentID) || item.ThreadID != entry.ThreadID || item.Seq < 1 || item.Depth < 0 || item.State != entry.State {
			return nil, ErrBadSnapshot
		}
		if _, exists := comments[item.CommentID]; exists {
			return nil, ErrBadSnapshot
		}
		if _, exists := commentIDs[item.CommentID]; exists {
			return nil, ErrBadSnapshot
		}
		if _, exists := seqs[item.Seq]; exists {
			return nil, ErrBadSnapshot
		}
		commentIDs[item.CommentID] = struct{}{}
		seqs[item.Seq] = struct{}{}
		if item.Seq > maxSeq {
			maxSeq = item.Seq
		}
		comment := &Comment{
			CommentID: item.CommentID,
			ThreadID:  item.ThreadID,
			ParentID:  item.ParentID,
			Author:    item.Author,
			Body:      item.Body,
			Seq:       item.Seq,
			Depth:     item.Depth,
			State:     item.State,
		}
		comments[item.CommentID] = comment
	}
	if maxSeq >= entry.NextSeq {
		return nil, ErrBadSnapshot
	}

	root, ok := comments[entry.RootID]
	if !ok || root.ParentID != "" || root.Depth != 0 {
		return nil, ErrBadSnapshot
	}
	for commentID, comment := range comments {
		if commentID == entry.RootID {
			continue
		}
		if comment.ParentID == "" {
			return nil, ErrBadSnapshot
		}
		if _, ok := comments[comment.ParentID]; !ok {
			return nil, ErrBadSnapshot
		}
	}

	node := &threadNode{
		record: Thread{
			ThreadID:   entry.ThreadID,
			DocumentID: entry.DocumentID,
			RootID:     entry.RootID,
			State:      entry.State,
			ReplyCount: entry.ReplyCount,
			NextSeq:    entry.NextSeq,
			Version:    entry.Version,
		},
		comments: comments,
	}
	if err := validateRestoredTree(node); err != nil {
		return nil, err
	}
	return node, nil
}

func validateRestoredTree(node *threadNode) error {
	children := make(map[string][]string, len(node.comments))
	for commentID, comment := range node.comments {
		if commentID == node.record.RootID {
			continue
		}
		children[comment.ParentID] = append(children[comment.ParentID], commentID)
	}

	depths := map[string]int{node.record.RootID: 0}
	queue := []string{node.record.RootID}
	for len(queue) > 0 {
		parentID := queue[0]
		queue = queue[1:]
		for _, childID := range children[parentID] {
			if _, seen := depths[childID]; seen {
				return ErrBadSnapshot
			}
			depths[childID] = depths[parentID] + 1
			queue = append(queue, childID)
		}
	}
	if len(depths) != len(node.comments) {
		return ErrBadSnapshot
	}
	for commentID, depth := range depths {
		if node.comments[commentID].Depth != depth {
			return ErrBadSnapshot
		}
	}
	return nil
}

func validState(state string) bool {
	switch state {
	case ThreadStateOpen, ThreadStateResolved, ThreadStateReopened, ThreadStateClosed:
		return true
	default:
		return false
	}
}
