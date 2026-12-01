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

func (c *CoordDocumentSectionLock) clock() time.Time {
	if c.now.IsZero() {
		return time.Now()
	}
	return c.now
}

func grantOf(lock SectionEditLock) LockGrant {
	return LockGrant{
		SectionID: lock.SectionID,
		Holder:    lock.Holder,
		SessionID: lock.SessionID,
		Epoch:     lock.Epoch,
		State:     lock.State,
		ExpiresAt: lock.ExpiresAt,
	}
}

// Acquire grants the lock of one section to a holder session.
func (c *CoordDocumentSectionLock) Acquire(sectionID, holder, sessionID string) (LockGrant, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(sectionID) == "" {
		return LockGrant{}, ErrInvalidSection
	}
	if strings.TrimSpace(holder) == "" || strings.TrimSpace(sessionID) == "" {
		return LockGrant{}, ErrInvalidHolder
	}

	now := c.clock()
	lock, ok := c.locks[sectionID]
	if ok {
		switch lock.State {
		case LockStateGranted:
			if now.Before(lock.ExpiresAt) {
				if lock.Holder == holder && lock.SessionID == sessionID {
					lock.ExpiresAt = now.Add(c.cfg.LeaseTTL)
					c.locks[sectionID] = lock
					return grantOf(lock), nil
				}
				return LockGrant{}, ErrLockHeld
			}
		case LockStateNotice:
			if lock.Holder == holder && lock.SessionID == sessionID {
				return grantOf(lock), nil
			}
			return LockGrant{}, ErrLockHeld
		}
		lock.Epoch++
	} else {
		if len(c.locks) >= c.cfg.MaxSections {
			return LockGrant{}, ErrSectionLimit
		}
		lock = SectionEditLock{SectionID: sectionID, Epoch: 1}
	}

	lock.Holder = holder
	lock.SessionID = sessionID
	lock.State = LockStateGranted
	lock.ExpiresAt = now.Add(c.cfg.LeaseTTL)
	lock.NoticeUntil = time.Time{}
	c.locks[sectionID] = lock
	if _, ok := c.content[sectionID]; !ok {
		c.content[sectionID] = SectionContent{SectionID: sectionID}
	}
	return grantOf(lock), nil
}

// Heartbeat renews a held lock for one lease period.
func (c *CoordDocumentSectionLock) Heartbeat(sectionID, holder string, epoch int) (LockGrant, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	lock, ok := c.locks[sectionID]
	if !ok || lock.Holder == "" || lock.Holder != holder {
		return LockGrant{}, ErrNotHolder
	}
	if epoch != lock.Epoch {
		return LockGrant{}, ErrStaleEpoch
	}

	now := c.clock()
	switch lock.State {
	case LockStateGranted:
		if !now.Before(lock.ExpiresAt) {
			lock.State = LockStateExpired
			c.locks[sectionID] = lock
			return LockGrant{}, ErrLockExpired
		}
	case LockStateNotice:
		if !lock.NoticeUntil.IsZero() && !now.Before(lock.NoticeUntil) {
			return LockGrant{}, ErrLockExpired
		}
	case LockStateExpired:
		return LockGrant{}, ErrLockExpired
	default:
		return LockGrant{}, ErrLockReleased
	}

	lock.ExpiresAt = now.Add(c.cfg.LeaseTTL)
	c.locks[sectionID] = lock
	return grantOf(lock), nil
}

// Release gives a held lock back voluntarily.
func (c *CoordDocumentSectionLock) Release(sectionID, holder string, epoch int) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	lock, ok := c.locks[sectionID]
	if !ok {
		return ErrLockReleased
	}
	switch lock.State {
	case LockStateFree, LockStateReclaimed:
		return ErrLockReleased
	case LockStateExpired:
		return ErrLockExpired
	}
	if lock.Holder != holder {
		return ErrNotHolder
	}
	if epoch != lock.Epoch {
		return ErrStaleEpoch
	}
	if lock.State == LockStateGranted && !c.clock().Before(lock.ExpiresAt) {
		lock.State = LockStateExpired
		c.locks[sectionID] = lock
		return ErrLockExpired
	}

	lock.Holder = ""
	lock.SessionID = ""
	lock.State = LockStateFree
	lock.ExpiresAt = time.Time{}
	lock.NoticeUntil = time.Time{}
	c.locks[sectionID] = lock
	return nil
}

// SaveSection writes the section content when the caller still holds the lock
// at the supplied epoch.
func (c *CoordDocumentSectionLock) SaveSection(sectionID, holder string, epoch int, content string) (SaveResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	lock, ok := c.locks[sectionID]
	if !ok {
		return SaveResult{}, ErrNotHolder
	}
	if epoch != lock.Epoch {
		return SaveResult{}, ErrStaleEpoch
	}
	switch lock.State {
	case LockStateFree, LockStateReclaimed:
		return SaveResult{}, ErrLockReleased
	case LockStateExpired:
		return SaveResult{}, ErrLockExpired
	}
	if lock.Holder != holder {
		return SaveResult{}, ErrNotHolder
	}
	now := c.clock()
	if lock.State == LockStateGranted && !now.Before(lock.ExpiresAt) {
		lock.State = LockStateExpired
		c.locks[sectionID] = lock
		return SaveResult{}, ErrLockExpired
	}
	if lock.State == LockStateNotice && !lock.NoticeUntil.IsZero() && !now.Before(lock.NoticeUntil) {
		return SaveResult{}, ErrLockExpired
	}

	saved := c.content[sectionID]
	saved.SectionID = sectionID
	saved.Content = content
	saved.Version++
	saved.UpdatedBy = holder
	c.content[sectionID] = saved
	return SaveResult{
		SectionID: sectionID,
		Holder:    holder,
		Epoch:     epoch,
		Version:   saved.Version,
		Content:   content,
	}, nil
}

// BeginForcedRelease moves an active lock into the notification window.
func (c *CoordDocumentSectionLock) BeginForcedRelease(sectionID, adminID string) (ReclaimNotice, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	lock, ok := c.locks[sectionID]
	if !ok {
		return ReclaimNotice{}, ErrLockReleased
	}
	switch lock.State {
	case LockStateNotice:
		return ReclaimNotice{}, ErrStateConflict
	case LockStateFree, LockStateReclaimed:
		return ReclaimNotice{}, ErrLockReleased
	case LockStateExpired:
		return ReclaimNotice{}, ErrLockExpired
	}
	if !c.clock().Before(lock.ExpiresAt) {
		lock.State = LockStateExpired
		c.locks[sectionID] = lock
		return ReclaimNotice{}, ErrLockExpired
	}

	lock.State = LockStateNotice
	lock.NoticeUntil = c.clock().Add(c.cfg.GraceWindow)
	c.locks[sectionID] = lock
	return ReclaimNotice{
		SectionID:   sectionID,
		Holder:      lock.Holder,
		Epoch:       lock.Epoch,
		SubmitUntil: lock.NoticeUntil,
	}, nil
}

// CompleteForcedRelease reclaims a lock after the notification window closed.
func (c *CoordDocumentSectionLock) CompleteForcedRelease(sectionID, adminID string) (SectionEditLock, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	lock, ok := c.locks[sectionID]
	if !ok {
		return SectionEditLock{}, ErrLockReleased
	}
	if lock.State != LockStateNotice {
		return SectionEditLock{}, ErrStateConflict
	}
	if c.clock().Before(lock.NoticeUntil) {
		return SectionEditLock{}, ErrGraceActive
	}

	lock.Epoch++
	lock.Holder = ""
	lock.SessionID = ""
	lock.State = LockStateReclaimed
	lock.ExpiresAt = time.Time{}
	lock.NoticeUntil = time.Time{}
	c.locks[sectionID] = lock
	return lock, nil
}

// LockState returns one lock record.
func (c *CoordDocumentSectionLock) LockState(sectionID string) (SectionEditLock, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	lock, ok := c.locks[sectionID]
	return lock, ok
}

// Locks returns every lock record sorted by section identifier.
func (c *CoordDocumentSectionLock) Locks() []SectionEditLock {
	c.mu.Lock()
	defer c.mu.Unlock()
	locks := make([]SectionEditLock, 0, len(c.locks))
	for _, lock := range c.locks {
		locks = append(locks, lock)
	}
	sort.Slice(locks, func(i, j int) bool { return locks[i].SectionID < locks[j].SectionID })
	return locks
}

// Content returns the saved content of one section.
func (c *CoordDocumentSectionLock) Content(sectionID string) (SectionContent, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	content, ok := c.content[sectionID]
	return content, ok
}

// Snapshot serialises the lock table and the saved content.
func (c *CoordDocumentSectionLock) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return encodeLockSnapshot(lockSnapshot{Locks: c.locks, Content: c.content})
}

// Restore replaces the lock table and the saved content with a snapshot.
func (c *CoordDocumentSectionLock) Restore(data []byte) error {
	var snap lockSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Locks == nil {
		snap.Locks = make(map[string]SectionEditLock)
	}
	if snap.Content == nil {
		snap.Content = make(map[string]SectionContent)
	}
	for id, lock := range snap.Locks {
		if lock.SectionID == "" {
			lock.SectionID = id
			snap.Locks[id] = lock
		}
	}
	for id, content := range snap.Content {
		if content.SectionID == "" {
			content.SectionID = id
			snap.Content[id] = content
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.locks = snap.Locks
	c.content = snap.Content
	return nil
}

func encodeLockSnapshot(s lockSnapshot) ([]byte, error) {
	return json.Marshal(s)
}
