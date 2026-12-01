package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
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
	t.mu.Lock()
	defer t.mu.Unlock()

	if strings.TrimSpace(setID) == "" {
		return ConfigChangeSet{}, ErrInvalidSet
	}
	if _, exists := t.sets[setID]; exists {
		return ConfigChangeSet{}, ErrSetExists
	}
	if len(targets) == 0 {
		return ConfigChangeSet{}, ErrEmptySet
	}
	if len(targets) > t.cfg.MaxKeysPerSet {
		return ConfigChangeSet{}, ErrSetTooLarge
	}

	keys := make([]string, 0, len(targets))
	targetCopy := make(map[string]string, len(targets))
	for key, value := range targets {
		if strings.TrimSpace(key) == "" || strings.TrimSpace(value) == "" {
			return ConfigChangeSet{}, ErrInvalidKey
		}
		keys = append(keys, key)
		targetCopy[key] = value
	}
	sort.Strings(keys)

	t.nextSeq++
	set := &ConfigChangeSet{
		ID:      setID,
		Keys:    keys,
		Targets: targetCopy,
		State:   ChangeSetStateDraft,
		Seq:     t.nextSeq,
	}
	t.sets[setID] = set
	return cloneSet(set), nil
}

// Schedule plans one draft change set for a future effective time.
//
// Scheduling convention:
//  1. Only a draft is schedulable. The state is checked first, then the
//     requested version must be positive, and the effective time must be
//     strictly after the current time and no farther than MaxHorizon. The
//     pending-set cap and key reservations are checked before any mutation.
//  2. A key may be reserved by only one pending set. Reservation is checked
//     for every key before the set changes state, so a failed schedule leaves
//     the set as a draft and an earlier owner in place.
//  3. At advance time, eligible sets are ordered by effective time and then by
//     submission sequence. Version is scheduling metadata and never reorders
//     groups that have the same effective time.
//  4. A single-key operation that lands in the same millisecond as a set's
//     effective/application time loses to that earlier-submitted set and
//     receives ErrStateConflict.
func (t *ConfigChangeSetTimetable) Schedule(setID string, effectiveAt time.Time, version int) (ConfigChangeSet, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	set, ok := t.sets[setID]
	if !ok {
		return ConfigChangeSet{}, ErrInvalidSet
	}
	if set.State != ChangeSetStateDraft {
		return ConfigChangeSet{}, ErrStateConflict
	}
	if version <= 0 {
		return ConfigChangeSet{}, ErrInvalidVersion
	}
	if !effectiveAt.After(t.now) || t.cfg.MaxHorizon <= 0 || effectiveAt.After(t.now.Add(t.cfg.MaxHorizon)) {
		return ConfigChangeSet{}, ErrInvalidScheduleTime
	}
	if t.pendingCountLocked() >= t.cfg.MaxPendingSets {
		return ConfigChangeSet{}, ErrPendingLimit
	}
	for _, key := range set.Keys {
		if _, occupied := t.owners[key]; occupied {
			return ConfigChangeSet{}, ErrKeyConflict
		}
	}

	for _, key := range set.Keys {
		t.owners[key] = set.ID
	}
	set.EffectiveAt = effectiveAt
	set.Version = version
	set.State = ChangeSetStateScheduled
	return cloneSet(set), nil
}

// CancelSet cancels a scheduled change set and releases its keys.
func (t *ConfigChangeSetTimetable) CancelSet(setID string) (ConfigChangeSet, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	set, ok := t.sets[setID]
	if !ok {
		return ConfigChangeSet{}, ErrInvalidSet
	}
	if set.State != ChangeSetStateScheduled {
		return ConfigChangeSet{}, ErrStateConflict
	}
	t.releaseOwnersLocked(set)
	set.State = ChangeSetStateCanceled
	return cloneSet(set), nil
}

// ReviseKey revises one key immediately; a pending group holding it is invalidated.
func (t *ConfigChangeSetTimetable) ReviseKey(key, value string) (KeyRevision, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if strings.TrimSpace(key) == "" || strings.TrimSpace(value) == "" {
		return KeyRevision{}, ErrInvalidKey
	}

	invalidated := false
	if ownerID, ok := t.owners[key]; ok {
		set, exists := t.sets[ownerID]
		if exists && set.State == ChangeSetStateScheduled {
			if t.singleKeyConflictsWithPending(set) {
				return KeyRevision{}, ErrStateConflict
			}
			t.invalidateSetLocked(set)
			invalidated = true
		} else {
			delete(t.owners, key)
		}
	} else if t.singleKeyConflictsWithAppliedSet(key) {
		return KeyRevision{}, ErrStateConflict
	}

	revision := t.applyRevisionLocked(key, value)
	if invalidated {
		return revision, ErrChangeSetInvalidated
	}
	return revision, nil
}

// DeleteKey removes one key immediately; a pending group holding it is invalidated.
func (t *ConfigChangeSetTimetable) DeleteKey(key string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if strings.TrimSpace(key) == "" {
		return ErrInvalidKey
	}

	invalidated := false
	if ownerID, ok := t.owners[key]; ok {
		set, exists := t.sets[ownerID]
		if exists && set.State == ChangeSetStateScheduled {
			if t.singleKeyConflictsWithPending(set) {
				return ErrStateConflict
			}
			t.invalidateSetLocked(set)
			invalidated = true
		} else {
			delete(t.owners, key)
		}
	} else if t.singleKeyConflictsWithAppliedSet(key) {
		return ErrStateConflict
	}
	delete(t.values, key)
	if invalidated {
		return ErrChangeSetInvalidated
	}
	return nil
}

// Advance applies every scheduled change set that is due at the given time.
func (t *ConfigChangeSetTimetable) Advance(now time.Time) (AdvanceReport, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	due := make([]*ConfigChangeSet, 0)
	for _, set := range t.sets {
		if set.State == ChangeSetStateScheduled && !set.EffectiveAt.After(now) {
			due = append(due, set)
		}
	}
	sort.Slice(due, func(i, j int) bool {
		if due[i].EffectiveAt.Equal(due[j].EffectiveAt) {
			if due[i].Seq != due[j].Seq {
				return due[i].Seq < due[j].Seq
			}
			return due[i].ID < due[j].ID
		}
		return due[i].EffectiveAt.Before(due[j].EffectiveAt)
	})

	report := AdvanceReport{
		Applied: make([]string, 0, len(due)),
		Late:    make([]string, 0),
		Skipped: make([]string, 0),
	}
	for _, set := range due {
		if set.State != ChangeSetStateScheduled {
			continue
		}
		for _, key := range set.Keys {
			t.values[key] = set.Targets[key]
		}
		t.releaseOwnersLocked(set)
		set.State = ChangeSetStateApplied
		set.AppliedAt = now
		set.Late = now.After(set.EffectiveAt.Add(t.cfg.LateGrace))

		report.Applied = append(report.Applied, set.ID)
		if set.Late {
			report.Late = append(report.Late, set.ID)
		}
	}
	return report, nil
}

// Value returns the current value of one key.
func (t *ConfigChangeSetTimetable) Value(key string) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	value, ok := t.values[key]
	return value, ok
}

// Values returns a copy of every current value.
func (t *ConfigChangeSetTimetable) Values() map[string]string {
	t.mu.Lock()
	defer t.mu.Unlock()

	return copyStringMap(t.values)
}

// SetState returns a copy of one change set record.
func (t *ConfigChangeSetTimetable) SetState(setID string) (ConfigChangeSet, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	set, ok := t.sets[setID]
	if !ok {
		return ConfigChangeSet{}, false
	}
	return cloneSet(set), true
}

// PendingSets lists scheduled change sets ordered by effective time.
func (t *ConfigChangeSetTimetable) PendingSets() []ConfigChangeSet {
	t.mu.Lock()
	defer t.mu.Unlock()

	pending := make([]ConfigChangeSet, 0)
	for _, set := range t.sets {
		if set.State == ChangeSetStateScheduled {
			pending = append(pending, cloneSet(set))
		}
	}
	sortChangeSets(pending)
	return pending
}

// KeyOwner reports which scheduled change set currently owns a key.
func (t *ConfigChangeSetTimetable) KeyOwner(key string) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	owner, ok := t.owners[key]
	return owner, ok
}

// RebuildIndex rebuilds the key occupancy table from scheduled change sets.
func (t *ConfigChangeSetTimetable) RebuildIndex() error {
	t.mu.Lock()
	defer t.mu.Unlock()

	owners, err := indexScheduledSets(t.sets)
	if err != nil {
		return err
	}
	t.owners = owners
	return nil
}

type timetableSnapshot struct {
	FormatVersion int               `json:"format_version"`
	Sets          []ConfigChangeSet `json:"sets"`
	Values        map[string]string `json:"values"`
	Owners        map[string]string `json:"owners"`
	KeyRevisions  map[string]int64  `json:"key_revisions"`
	NextSeq       int64             `json:"next_seq"`
	Now           time.Time         `json:"now"`
}

const timetableSnapshotVersion = 1

// Export serialises change sets, values and revisions for recovery.
func (t *ConfigChangeSetTimetable) Export() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	snapshot := timetableSnapshot{
		FormatVersion: timetableSnapshotVersion,
		Sets:          make([]ConfigChangeSet, 0, len(t.sets)),
		Values:        copyStringMap(t.values),
		Owners:        copyStringMap(t.owners),
		KeyRevisions:  copyRevisionMap(t.keyRevision),
		NextSeq:       t.nextSeq,
		Now:           t.now,
	}
	for _, set := range t.sets {
		snapshot.Sets = append(snapshot.Sets, cloneSet(set))
	}
	sort.Slice(snapshot.Sets, func(i, j int) bool {
		if snapshot.Sets[i].Seq != snapshot.Sets[j].Seq {
			return snapshot.Sets[i].Seq < snapshot.Sets[j].Seq
		}
		return snapshot.Sets[i].ID < snapshot.Sets[j].ID
	})
	return json.Marshal(snapshot)
}

// Restore replaces the timetable content with a snapshot payload.
func (t *ConfigChangeSetTimetable) Restore(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return ErrBadSnapshot
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var snapshot timetableSnapshot
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return ErrBadSnapshot
	}
	if snapshot.FormatVersion != timetableSnapshotVersion {
		return ErrBadSnapshot
	}

	sets, err := validateSnapshotSets(snapshot.Sets, t.cfg)
	if err != nil {
		return ErrBadSnapshot
	}
	owners, err := indexScheduledSets(sets)
	if err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Owners != nil && !sameStringMap(snapshot.Owners, owners) {
		return ErrBadSnapshot
	}
	values := copyStringMap(snapshot.Values)
	if values == nil {
		values = make(map[string]string)
	}
	for key, value := range values {
		if strings.TrimSpace(key) == "" || strings.TrimSpace(value) == "" {
			return ErrBadSnapshot
		}
	}
	keyRevisions := make(map[string]int64, len(snapshot.KeyRevisions))
	for key, revision := range snapshot.KeyRevisions {
		if strings.TrimSpace(key) == "" || revision < 0 {
			return ErrBadSnapshot
		}
		keyRevisions[key] = revision
	}

	nextSeq := snapshot.NextSeq
	if nextSeq < 0 {
		return ErrBadSnapshot
	}
	for _, set := range sets {
		if set.Seq > nextSeq {
			nextSeq = set.Seq
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	for setID, oldSet := range t.sets {
		if oldSet.State != ChangeSetStateApplied {
			continue
		}
		restored, ok := sets[setID]
		if !ok || restored.State != ChangeSetStateApplied {
			return ErrBadSnapshot
		}
	}

	t.sets = sets
	t.values = values
	t.owners = owners
	t.keyRevision = keyRevisions
	t.nextSeq = nextSeq
	t.now = snapshot.Now
	return nil
}

func (t *ConfigChangeSetTimetable) pendingCountLocked() int {
	count := 0
	for _, set := range t.sets {
		if set.State == ChangeSetStateScheduled {
			count++
		}
	}
	return count
}

func (t *ConfigChangeSetTimetable) releaseOwnersLocked(set *ConfigChangeSet) {
	for _, key := range set.Keys {
		if owner, ok := t.owners[key]; ok && owner == set.ID {
			delete(t.owners, key)
		}
	}
}

func (t *ConfigChangeSetTimetable) invalidateSetLocked(set *ConfigChangeSet) {
	t.releaseOwnersLocked(set)
	set.State = ChangeSetStateInvalidated
}

func (t *ConfigChangeSetTimetable) applyRevisionLocked(key, value string) KeyRevision {
	t.values[key] = value
	t.keyRevision[key]++
	return KeyRevision{
		Key:      key,
		Value:    value,
		Revision: t.keyRevision[key],
		At:       t.now,
	}
}

func (t *ConfigChangeSetTimetable) singleKeyConflictsWithPending(set *ConfigChangeSet) bool {
	return sameMillisecond(t.now, set.EffectiveAt) || !t.now.Before(set.EffectiveAt)
}

func (t *ConfigChangeSetTimetable) singleKeyConflictsWithAppliedSet(key string) bool {
	for _, set := range t.sets {
		if set.State != ChangeSetStateApplied {
			continue
		}
		if !sameMillisecond(t.now, set.EffectiveAt) && !sameMillisecond(t.now, set.AppliedAt) {
			continue
		}
		if _, ok := set.Targets[key]; ok {
			return true
		}
	}
	return false
}

func cloneSet(set *ConfigChangeSet) ConfigChangeSet {
	if set == nil {
		return ConfigChangeSet{}
	}
	return ConfigChangeSet{
		ID:          set.ID,
		Keys:        append([]string(nil), set.Keys...),
		Targets:     copyStringMap(set.Targets),
		EffectiveAt: set.EffectiveAt,
		Version:     set.Version,
		State:       set.State,
		Late:        set.Late,
		AppliedAt:   set.AppliedAt,
		Seq:         set.Seq,
	}
}

func copyStringMap(source map[string]string) map[string]string {
	if source == nil {
		return nil
	}
	result := make(map[string]string, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

func copyRevisionMap(source map[string]int64) map[string]int64 {
	result := make(map[string]int64, len(source))
	for key, revision := range source {
		result[key] = revision
	}
	return result
}

func sortChangeSets(sets []ConfigChangeSet) {
	sort.Slice(sets, func(i, j int) bool {
		if sets[i].EffectiveAt.Equal(sets[j].EffectiveAt) {
			if sets[i].Seq != sets[j].Seq {
				return sets[i].Seq < sets[j].Seq
			}
			return sets[i].ID < sets[j].ID
		}
		return sets[i].EffectiveAt.Before(sets[j].EffectiveAt)
	})
}

func indexScheduledSets(sets map[string]*ConfigChangeSet) (map[string]string, error) {
	owners := make(map[string]string)
	for _, set := range sets {
		if set.State != ChangeSetStateScheduled {
			continue
		}
		for _, key := range set.Keys {
			if _, exists := owners[key]; exists {
				return nil, ErrKeyConflict
			}
			owners[key] = set.ID
		}
	}
	return owners, nil
}

func validateSnapshotSets(records []ConfigChangeSet, cfg TimetableConfig) (map[string]*ConfigChangeSet, error) {
	sets := make(map[string]*ConfigChangeSet, len(records))
	pending := 0
	for _, record := range records {
		if strings.TrimSpace(record.ID) == "" {
			return nil, ErrInvalidSet
		}
		if _, exists := sets[record.ID]; exists {
			return nil, ErrSetExists
		}
		if len(record.Keys) == 0 {
			return nil, ErrEmptySet
		}
		if len(record.Keys) > cfg.MaxKeysPerSet {
			return nil, ErrSetTooLarge
		}
		if record.Targets == nil || len(record.Targets) != len(record.Keys) {
			return nil, ErrInvalidSet
		}

		keys := append([]string(nil), record.Keys...)
		sort.Strings(keys)
		for index, key := range keys {
			if strings.TrimSpace(key) == "" || strings.TrimSpace(record.Targets[key]) == "" {
				return nil, ErrInvalidKey
			}
			if index > 0 && keys[index-1] == key {
				return nil, ErrInvalidSet
			}
		}
		if len(record.Targets) != len(keys) {
			return nil, ErrInvalidSet
		}
		for key := range record.Targets {
			if strings.TrimSpace(key) == "" {
				return nil, ErrInvalidKey
			}
		}

		switch record.State {
		case ChangeSetStateDraft:
			if record.Version != 0 || !record.EffectiveAt.IsZero() || !record.AppliedAt.IsZero() {
				return nil, ErrStateConflict
			}
		case ChangeSetStateScheduled:
			if record.Version <= 0 || record.EffectiveAt.IsZero() || !record.AppliedAt.IsZero() {
				return nil, ErrStateConflict
			}
			pending++
		case ChangeSetStateApplied:
			if record.Version <= 0 || record.EffectiveAt.IsZero() || record.AppliedAt.IsZero() {
				return nil, ErrStateConflict
			}
		case ChangeSetStateInvalidated, ChangeSetStateCanceled:
			if record.Version <= 0 || record.EffectiveAt.IsZero() {
				return nil, ErrStateConflict
			}
		default:
			return nil, ErrStateConflict
		}
		if record.Seq < 0 {
			return nil, ErrInvalidSet
		}

		copyRecord := record
		copyRecord.Keys = keys
		copyRecord.Targets = copyStringMap(record.Targets)
		sets[record.ID] = &copyRecord
	}
	if pending > cfg.MaxPendingSets {
		return nil, ErrPendingLimit
	}
	return sets, nil
}

func sameStringMap(left, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		if right[key] != value {
			return false
		}
	}
	return true
}

func sameMillisecond(left, right time.Time) bool {
	return left.Truncate(time.Millisecond).Equal(right.Truncate(time.Millisecond))
}
