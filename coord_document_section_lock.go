package task

import (
	"encoding/json"
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidSection = errors.New("invalid section")
	ErrInvalidHolder  = errors.New("invalid holder")
	ErrSectionLimit   = errors.New("section limit reached")
	ErrLockHeld       = errors.New("section lock held")
	ErrLockExpired    = errors.New("section lock expired")
	ErrLockReleased   = errors.New("section lock released")
	ErrNotHolder      = errors.New("not the lock holder")
	ErrStaleEpoch     = errors.New("stale lock epoch")
	ErrGraceActive    = errors.New("forced release grace window active")
	ErrStateConflict  = errors.New("lock state conflict")
	ErrBadSnapshot    = errors.New("malformed lock table snapshot")
)

// Lock states of one document section.
const (
	LockStateFree      = "free"
	LockStateGranted   = "granted"
	LockStateNotice    = "notice"
	LockStateExpired   = "expired"
	LockStateReclaimed = "reclaimed"
)

// LockConfig carries the lease lifetime, the forced release window and the
// number of sections the coordinator keeps.
type LockConfig struct {
	LeaseTTL    time.Duration
	GraceWindow time.Duration
	MaxSections int
}

// SectionEditLock is the lock record of one document section.
type SectionEditLock struct {
	SectionID   string
	Holder      string
	SessionID   string
	Epoch       int
	State       string
	ExpiresAt   time.Time
	NoticeUntil time.Time
}

// LockGrant is returned when a section lock is granted.
type LockGrant struct {
	SectionID string
	Holder    string
	SessionID string
	Epoch     int
	State     string
	ExpiresAt time.Time
}

// SectionContent is the saved text of one section together with its version.
type SectionContent struct {
	SectionID string
	Content   string
	Version   int
	UpdatedBy string
}

// SaveResult reports the outcome of an accepted save.
type SaveResult struct {
	SectionID string
	Holder    string
	Epoch     int
	Version   int
	Content   string
}

// ReclaimNotice is delivered to the holder before a forced release.
type ReclaimNotice struct {
	SectionID   string
	Holder      string
	Epoch       int
	SubmitUntil time.Time
}

type lockSnapshot struct {
	Locks   map[string]SectionEditLock `json:"locks"`
	Content map[string]SectionContent  `json:"content"`
}

// CoordDocumentSectionLock grants, renews and reclaims per-section edit locks.
type CoordDocumentSectionLock struct {
	mu      sync.Mutex
	cfg     LockConfig
	now     time.Time
	locks   map[string]SectionEditLock
	content map[string]SectionContent
}

// NewCoordDocumentSectionLock builds an empty coordinator with the given limits.
func NewCoordDocumentSectionLock(cfg LockConfig) *CoordDocumentSectionLock {
	if cfg.LeaseTTL <= 0 {
		cfg.LeaseTTL = 30 * time.Second
	}
	if cfg.GraceWindow <= 0 {
		cfg.GraceWindow = 10 * time.Second
	}
	if cfg.MaxSections <= 0 {
		cfg.MaxSections = 1024
	}
	return &CoordDocumentSectionLock{
		cfg:     cfg,
		locks:   make(map[string]SectionEditLock),
		content: make(map[string]SectionContent),
	}
}

// Config returns the limits the coordinator was built with.
func (c *CoordDocumentSectionLock) Config() LockConfig {
	return c.cfg
}

// SetNow pins the coordinator clock for tests and replays.
func (c *CoordDocumentSectionLock) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

// Acquire grants the lock of one section to a holder session.
func (c *CoordDocumentSectionLock) Acquire(sectionID, holder, sessionID string) (LockGrant, error) {
	return LockGrant{}, errNotImplemented
}

// Heartbeat renews a held lock for one lease period.
func (c *CoordDocumentSectionLock) Heartbeat(sectionID, holder string, epoch int) (LockGrant, error) {
	return LockGrant{}, errNotImplemented
}

// Release gives a held lock back voluntarily.
func (c *CoordDocumentSectionLock) Release(sectionID, holder string, epoch int) error {
	return errNotImplemented
}

// SaveSection writes the section content when the caller still holds the lock
// at the supplied epoch.
func (c *CoordDocumentSectionLock) SaveSection(sectionID, holder string, epoch int, content string) (SaveResult, error) {
	return SaveResult{}, errNotImplemented
}

// BeginForcedRelease moves an active lock into the notification window.
func (c *CoordDocumentSectionLock) BeginForcedRelease(sectionID, adminID string) (ReclaimNotice, error) {
	return ReclaimNotice{}, errNotImplemented
}

// CompleteForcedRelease reclaims a lock after the notification window closed.
func (c *CoordDocumentSectionLock) CompleteForcedRelease(sectionID, adminID string) (SectionEditLock, error) {
	return SectionEditLock{}, errNotImplemented
}

// LockState returns one lock record.
func (c *CoordDocumentSectionLock) LockState(sectionID string) (SectionEditLock, bool) {
	return SectionEditLock{}, false
}

// Locks returns every lock record sorted by section identifier.
func (c *CoordDocumentSectionLock) Locks() []SectionEditLock {
	return nil
}

// Content returns the saved content of one section.
func (c *CoordDocumentSectionLock) Content(sectionID string) (SectionContent, bool) {
	return SectionContent{}, false
}

// Snapshot serialises the lock table and the saved content.
func (c *CoordDocumentSectionLock) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the lock table and the saved content with a snapshot.
func (c *CoordDocumentSectionLock) Restore(data []byte) error {
	return errNotImplemented
}

func encodeLockSnapshot(s lockSnapshot) ([]byte, error) {
	return json.Marshal(s)
}
