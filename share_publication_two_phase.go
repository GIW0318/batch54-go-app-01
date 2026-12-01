package task

import (
	"errors"
	"time"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidResource    = errors.New("invalid resource id")
	ErrResourceNotFound   = errors.New("resource not found")
	ErrStateConflict      = errors.New("publication state conflict")
	ErrNoChecks           = errors.New("no publication checks submitted")
	ErrTooManyChecks      = errors.New("too many publication checks")
	ErrChecksFailed       = errors.New("publication checks not passed")
	ErrIndexWriteFailed   = errors.New("public index write failed")
	ErrIndexExists        = errors.New("public index entry already exists")
	ErrIndexNotFound      = errors.New("public index entry not found")
	ErrIndexNotSearchable = errors.New("public index entry not searchable")
	ErrBadSnapshot        = errors.New("malformed publication snapshot")
)

// Resource visibility states.
const (
	VisibilityPrivate  = "private"
	VisibilityChecking = "checking"
	VisibilityPublic   = "public"
)

// Public index entry states.
const (
	IndexPending      = "pending"
	IndexSearchable   = "searchable"
	IndexRemoved      = "removed"
	IndexDeleteFailed = "delete_failed"
)

// Compensation task states.
const (
	CompensationPending = "pending"
	CompensationDone    = "done"
)

// PublishConfig carries the publication limits.
type PublishConfig struct {
	MaxChecks    int
	MaxResources int
}

// CheckItem is one publication check result.
type CheckItem struct {
	Name   string
	Passed bool
}

// Publication is the visibility record of one resource.
type Publication struct {
	ResourceID     string
	State          string
	Checks         []CheckItem
	ChecksPassed   bool
	RequestedAt    time.Time
	PublicAt       time.Time
	CompensationID string
}

// IndexEntry is the public index entry of one resource.
type IndexEntry struct {
	ResourceID  string
	State       string
	Digest      string
	WrittenAt   time.Time
	ConfirmedAt time.Time
}

// ReadResult reports whether a resource is visible on one read path.
type ReadResult struct {
	ResourceID string
	ByID       bool
	Search     bool
}

// CompensationTask is a pending index cleanup that could not finish inline.
type CompensationTask struct {
	ID         string
	ResourceID string
	Action     string
	State      string
	Attempts   int
	CreatedAt  time.Time
}

// SharePublicationTwoPhase publishes resources through an index first protocol.
type SharePublicationTwoPhase struct {
	cfg PublishConfig
}

// NewSharePublicationTwoPhase builds an empty publication store with the given limits.
func NewSharePublicationTwoPhase(cfg PublishConfig) *SharePublicationTwoPhase {
	return &SharePublicationTwoPhase{cfg: cfg}
}

// Config returns the limits the store was built with.
func (s *SharePublicationTwoPhase) Config() PublishConfig {
	return s.cfg
}

// SetNow moves the clock used for publication and index timestamps.
func (s *SharePublicationTwoPhase) SetNow(now time.Time) {
}

// SetIndexFault forces public index writes and deletes to fail.
func (s *SharePublicationTwoPhase) SetIndexFault(fail bool) {
}

// ApplyPublication opens the publication flow of one resource.
func (s *SharePublicationTwoPhase) ApplyPublication(resourceID string) (Publication, error) {
	return Publication{}, errNotImplemented
}

// RunChecks records the publication checks of a resource.
func (s *SharePublicationTwoPhase) RunChecks(resourceID string, checks []CheckItem) (Publication, error) {
	return Publication{}, errNotImplemented
}

// WriteIndex writes the public index entry in pending state.
func (s *SharePublicationTwoPhase) WriteIndex(resourceID string) (IndexEntry, error) {
	return IndexEntry{}, errNotImplemented
}

// ConfirmIndexSearchable marks the pending index entry as searchable.
func (s *SharePublicationTwoPhase) ConfirmIndexSearchable(resourceID string) (IndexEntry, error) {
	return IndexEntry{}, errNotImplemented
}

// CommitVisibility commits the public visibility after the index is searchable.
func (s *SharePublicationTwoPhase) CommitVisibility(resourceID string) (Publication, error) {
	return Publication{}, errNotImplemented
}

// Withdraw returns the resource to private and removes its index entry.
func (s *SharePublicationTwoPhase) Withdraw(resourceID string) (Publication, error) {
	return Publication{}, errNotImplemented
}

// ReadByID resolves the identifier read path of a resource.
func (s *SharePublicationTwoPhase) ReadByID(resourceID string) (ReadResult, error) {
	return ReadResult{}, errNotImplemented
}

// SearchRead resolves the search read path of a resource.
func (s *SharePublicationTwoPhase) SearchRead(resourceID string) (ReadResult, error) {
	return ReadResult{}, errNotImplemented
}

// IndexEntryOf returns the public index entry of a resource.
func (s *SharePublicationTwoPhase) IndexEntryOf(resourceID string) (IndexEntry, bool) {
	return IndexEntry{}, false
}

// PublicationState returns a copy of the publication record of a resource.
func (s *SharePublicationTwoPhase) PublicationState(resourceID string) (Publication, bool) {
	return Publication{}, false
}

// CompensationTasks lists the pending index cleanup tasks.
func (s *SharePublicationTwoPhase) CompensationTasks() []CompensationTask {
	return nil
}

// RetryCompensation retries one pending index cleanup task.
func (s *SharePublicationTwoPhase) RetryCompensation(taskID string) (CompensationTask, error) {
	return CompensationTask{}, errNotImplemented
}

// Snapshot serialises the publication store for recovery.
func (s *SharePublicationTwoPhase) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the publication store with a snapshot payload.
func (s *SharePublicationTwoPhase) Restore(data []byte) error {
	return errNotImplemented
}
