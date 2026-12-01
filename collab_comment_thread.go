package task

import (
	"errors"
)

var (
	errNotImplemented = errors.New("not implemented")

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

// CollabCommentThread owns threads, root comments and reply trees.
type CollabCommentThread struct {
	cfg ThreadConfig
}

// NewCollabCommentThread builds an empty module with the given limits.
func NewCollabCommentThread(cfg ThreadConfig) *CollabCommentThread {
	return &CollabCommentThread{cfg: cfg}
}

// Config returns the limits the module was built with.
func (c *CollabCommentThread) Config() ThreadConfig {
	return c.cfg
}

// CreateThread creates a thread with its root comment.
func (c *CollabCommentThread) CreateThread(spec ThreadSpec) (Thread, error) {
	return Thread{}, errNotImplemented
}

// Reply appends one reply under an existing comment.
func (c *CollabCommentThread) Reply(threadID, parentID, author, body string) (Comment, error) {
	return Comment{}, errNotImplemented
}

// Resolve marks the whole thread resolved through its root comment.
func (c *CollabCommentThread) Resolve(threadID, commentID string) (Thread, error) {
	return Thread{}, errNotImplemented
}

// Reopen returns a resolved thread and its replies to the open meaning.
func (c *CollabCommentThread) Reopen(threadID, commentID string) (Thread, error) {
	return Thread{}, errNotImplemented
}

// Close ends a resolved or reopened thread.
func (c *CollabCommentThread) Close(threadID string) (Thread, error) {
	return Thread{}, errNotImplemented
}

// DeleteRoot migrates replies and deletes the root in one commit.
func (c *CollabCommentThread) DeleteRoot(threadID, rootID string, plan MigrationPlan) (DeleteResult, error) {
	return DeleteResult{}, errNotImplemented
}

// MigrateReplies reparents replies without deleting the current root.
func (c *CollabCommentThread) MigrateReplies(threadID, rootID string, plan MigrationPlan) (MigrationResult, error) {
	return MigrationResult{}, errNotImplemented
}

// GetThread returns one thread record.
func (c *CollabCommentThread) GetThread(threadID string) (Thread, bool) {
	return Thread{}, false
}

// Comments returns every comment of a thread in reply order.
func (c *CollabCommentThread) Comments(threadID string) []Comment {
	return nil
}

// Snapshot serialises threads and comment trees for recovery.
func (c *CollabCommentThread) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the module content with a snapshot payload.
func (c *CollabCommentThread) Restore(data []byte) error {
	return errNotImplemented
}
