package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidPackageID = errors.New("invalid package id")
	ErrPackageExists    = errors.New("archive package already exists")
	ErrPackageNotFound  = errors.New("archive package not found")
	ErrInvalidCategory  = errors.New("invalid event category")
	ErrInvalidEventID   = errors.New("invalid event id")
	ErrInvalidEventSize = errors.New("invalid event size")
	ErrEventOutOfOrder  = errors.New("event id out of order")
	ErrPackageSealed    = errors.New("archive package already sealed")
	ErrArchiveDestroyed = errors.New("archive package destroyed")
	ErrPackageEmpty     = errors.New("archive package has no events")
	ErrArchiveOverlap   = errors.New("event range overlaps a sealed package")
	ErrPackageSizeLimit = errors.New("archive package size limit reached")
	ErrDigestMismatch   = errors.New("archive digest mismatch")
	ErrRetentionActive  = errors.New("archive retention period still active")
	ErrRetentionExpired = errors.New("archive retention period expired")
	ErrArchiveState     = errors.New("archive package state conflict")
	ErrReplayLimit      = errors.New("concurrent replay limit reached")
	ErrReplayExists     = errors.New("replay handle already exists")
	ErrReplayNotFound   = errors.New("replay handle not found")
	ErrReplayState      = errors.New("replay handle state conflict")
	ErrReplayActive     = errors.New("archive still has active replays")
	ErrBadSnapshot      = errors.New("malformed archive snapshot")
)

// Archive package states.
const (
	ArchiveStateBuilding  = "building"
	ArchiveStateSealed    = "sealed"
	ArchiveStateDestroyed = "destroyed"
)

// Replay handle states.
const (
	ReplayStateExecuting = "executing"
	ReplayStateCompleted = "completed"
	ReplayStateAborted   = "aborted"
)

// ArchiveConfig carries the limits and retention table of the archive service.
type ArchiveConfig struct {
	MaxPackageBytes      int64
	MaxConcurrentReplays int
	RetentionDays        map[string]int
}

// ArchivePackage is one immutable range of business events.
type ArchivePackage struct {
	PackageID     string
	Category      string
	State         string
	FromEventID   int64
	ToEventID     int64
	EventCount    int
	TotalBytes    int64
	Digest        string
	SealedAt      time.Time
	RetentionDays int
	ExpiresAt     time.Time
	DestroyedAt   time.Time
}

// DigestReport is the result of recomputing and comparing an archive digest.
type DigestReport struct {
	PackageID   string
	Valid       bool
	Digest      string
	FromEventID int64
	ToEventID   int64
	EventCount  int
	Reason      string
}

// ReplayHandle is one read-only replay of a sealed archive.
type ReplayHandle struct {
	HandleID    string
	PackageID   string
	State       string
	RequestedAt time.Time
	StartedAt   time.Time
	FinishedAt  time.Time
	AbortReason string
}

// DestroyResult is the audit record of one destroy attempt.
type DestroyResult struct {
	PackageID     string
	Destroyed     bool
	Reason        string
	ActiveReplays int
	At            time.Time
}

// RetentionInfo describes the retention window of one archive package.
type RetentionInfo struct {
	PackageID     string
	Category      string
	RetentionDays int
	SealedAt      time.Time
	ExpiresAt     time.Time
	Expired       bool
	Remaining     time.Duration
}

// EventArchiveReplay owns archive packages, their digests and replay handles.
type EventArchiveReplay struct {
	mu  sync.Mutex
	cfg ArchiveConfig
}

// NewEventArchiveReplay builds an empty archive service with the given limits.
func NewEventArchiveReplay(cfg ArchiveConfig) *EventArchiveReplay {
	return &EventArchiveReplay{cfg: cfg}
}

// Config returns the limits the service was built with.
func (a *EventArchiveReplay) Config() ArchiveConfig {
	return a.cfg
}

// SetNow moves the service clock used for sealing, retention and destroy checks.
func (a *EventArchiveReplay) SetNow(now time.Time) {
}

// CreateArchive starts a building package for one event category.
func (a *EventArchiveReplay) CreateArchive(packageID, category string) (ArchivePackage, error) {
	return ArchivePackage{}, errNotImplemented
}

// AppendEvent appends one event id and its stored size to a building package.
func (a *EventArchiveReplay) AppendEvent(packageID string, eventID, size int64) (ArchivePackage, error) {
	return ArchivePackage{}, errNotImplemented
}

// SealArchive freezes a package, computes its digest and fixes its retention window.
func (a *EventArchiveReplay) SealArchive(packageID string) (ArchivePackage, error) {
	return ArchivePackage{}, errNotImplemented
}

// VerifyDigest recomputes the range digest and compares it with the sealed value.
func (a *EventArchiveReplay) VerifyDigest(packageID string) (DigestReport, error) {
	return DigestReport{}, errNotImplemented
}

// RequestReplay validates an archive and opens a read-only replay handle.
func (a *EventArchiveReplay) RequestReplay(packageID, handleID string) (ReplayHandle, error) {
	return ReplayHandle{}, errNotImplemented
}

// ReplayState returns a copy of one replay handle.
func (a *EventArchiveReplay) ReplayState(handleID string) (ReplayHandle, bool) {
	return ReplayHandle{}, false
}

// ReleaseReplay completes a replay handle and frees its concurrency slot.
func (a *EventArchiveReplay) ReleaseReplay(handleID string) (ReplayHandle, error) {
	return ReplayHandle{}, errNotImplemented
}

// AbortReplay aborts a replay handle and frees its concurrency slot.
func (a *EventArchiveReplay) AbortReplay(handleID, reason string) (ReplayHandle, error) {
	return ReplayHandle{}, errNotImplemented
}

// DestroyArchive destroys an expired archive when no replay is active.
func (a *EventArchiveReplay) DestroyArchive(packageID string) (DestroyResult, error) {
	return DestroyResult{}, errNotImplemented
}

// Retention returns the retention window of one archive package.
func (a *EventArchiveReplay) Retention(packageID string) (RetentionInfo, error) {
	return RetentionInfo{}, errNotImplemented
}

// ArchiveState returns a copy of one archive package.
func (a *EventArchiveReplay) ArchiveState(packageID string) (ArchivePackage, bool) {
	return ArchivePackage{}, false
}

// ListArchives returns archive packages of one category ordered by creation.
func (a *EventArchiveReplay) ListArchives(category string) []ArchivePackage {
	return nil
}

// Snapshot serialises the archive service for recovery.
func (a *EventArchiveReplay) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the archive content with a snapshot payload.
func (a *EventArchiveReplay) Restore(data []byte) error {
	return errNotImplemented
}
