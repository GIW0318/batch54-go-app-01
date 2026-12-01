package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidSet           = errors.New("invalid config change set")
	ErrSetExists            = errors.New("config change set already exists")
	ErrEmptySet             = errors.New("config change set has no keys")
	ErrSetTooLarge          = errors.New("config change set exceeds the key limit")
	ErrInvalidKey           = errors.New("invalid config key")
	ErrStateConflict        = errors.New("config change set state conflict")
	ErrInvalidVersion       = errors.New("invalid config change set version")
	ErrStaleVersion         = errors.New("config change set version is stale")
	ErrInvalidScheduleTime  = errors.New("invalid config change set effective time")
	ErrPendingLimit         = errors.New("pending config change set limit reached")
	ErrKeyConflict          = errors.New("config key already belongs to a pending change set")
	ErrChangeSetInvalidated = errors.New("config change set invalidated by a single-key revision")
	ErrBadSnapshot          = errors.New("malformed config timetable snapshot")
)

// Change set states.
const (
	ChangeSetStateDraft       = "draft"
	ChangeSetStateScheduled   = "scheduled"
	ChangeSetStateApplying    = "applying"
	ChangeSetStateApplied     = "applied"
	ChangeSetStateInvalidated = "invalidated"
	ChangeSetStateCanceled    = "canceled"
)

// TimetableConfig carries the hard caps of the timetable.
type TimetableConfig struct {
	MaxKeysPerSet  int
	MaxPendingSets int
	MaxHorizon     time.Duration
	LateGrace      time.Duration
}

// ConfigChangeSet is one scheduled group of config keys.
type ConfigChangeSet struct {
	ID          string
	Keys        []string
	Targets     map[string]string
	EffectiveAt time.Time
	Version     int
	State       string
	Late        bool
	AppliedAt   time.Time
	Seq         int64
}

// AdvanceReport is the outcome of one advance pass.
type AdvanceReport struct {
	Applied []string
	Late    []string
	Skipped []string
}

// KeyRevision is the result of one single-key revision.
type KeyRevision struct {
	Key      string
	Value    string
	Revision int64
	At       time.Time
}

// ConfigChangeSetTimetable owns change sets, key occupancy and current values.
type ConfigChangeSetTimetable struct {
	mu          sync.Mutex
	cfg         TimetableConfig
	now         time.Time
	sets        map[string]*ConfigChangeSet
	values      map[string]string
	owners      map[string]string
	keyRevision map[string]int64
	nextSeq     int64
}

// NewConfigChangeSetTimetable creates an empty timetable with the given caps.
func NewConfigChangeSetTimetable(cfg TimetableConfig) *ConfigChangeSetTimetable {
	return &ConfigChangeSetTimetable{
		cfg:         cfg,
		sets:        make(map[string]*ConfigChangeSet),
		values:      make(map[string]string),
		owners:      make(map[string]string),
		keyRevision: make(map[string]int64),
	}
}

// Config returns the caps the timetable was built with.
func (t *ConfigChangeSetTimetable) Config() TimetableConfig {
	return t.cfg
}

// SetNow moves the timetable clock used for scheduling and advancing.
func (t *ConfigChangeSetTimetable) SetNow(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.now = now
}

// BuildSet creates a draft change set from a key to target value map.
func (t *ConfigChangeSetTimetable) BuildSet(setID string, targets map[string]string) (ConfigChangeSet, error) {
	return ConfigChangeSet{}, errNotImplemented
}

// Schedule plans one draft change set for a future effective time.
func (t *ConfigChangeSetTimetable) Schedule(setID string, effectiveAt time.Time, version int) (ConfigChangeSet, error) {
	return ConfigChangeSet{}, errNotImplemented
}

// CancelSet cancels a scheduled change set and releases its keys.
func (t *ConfigChangeSetTimetable) CancelSet(setID string) (ConfigChangeSet, error) {
	return ConfigChangeSet{}, errNotImplemented
}

// ReviseKey revises one key immediately; a pending group holding it is invalidated.
func (t *ConfigChangeSetTimetable) ReviseKey(key, value string) (KeyRevision, error) {
	return KeyRevision{}, errNotImplemented
}

// DeleteKey removes one key immediately; a pending group holding it is invalidated.
func (t *ConfigChangeSetTimetable) DeleteKey(key string) error {
	return errNotImplemented
}

// Advance applies every scheduled change set that is due at the given time.
func (t *ConfigChangeSetTimetable) Advance(now time.Time) (AdvanceReport, error) {
	return AdvanceReport{}, errNotImplemented
}

// Value returns the current value of one key.
func (t *ConfigChangeSetTimetable) Value(key string) (string, bool) {
	return "", false
}

// Values returns a copy of every current value.
func (t *ConfigChangeSetTimetable) Values() map[string]string {
	return nil
}

// SetState returns a copy of one change set record.
func (t *ConfigChangeSetTimetable) SetState(setID string) (ConfigChangeSet, bool) {
	return ConfigChangeSet{}, false
}

// PendingSets lists scheduled change sets ordered by effective time.
func (t *ConfigChangeSetTimetable) PendingSets() []ConfigChangeSet {
	return nil
}

// KeyOwner reports which scheduled change set currently owns a key.
func (t *ConfigChangeSetTimetable) KeyOwner(key string) (string, bool) {
	return "", false
}

// RebuildIndex rebuilds the key occupancy table from scheduled change sets.
func (t *ConfigChangeSetTimetable) RebuildIndex() error {
	return errNotImplemented
}

// Export serialises change sets, values and revisions for recovery.
func (t *ConfigChangeSetTimetable) Export() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the timetable content with a snapshot payload.
func (t *ConfigChangeSetTimetable) Restore(data []byte) error {
	return errNotImplemented
}
