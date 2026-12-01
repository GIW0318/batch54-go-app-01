package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidKey      = errors.New("invalid cache key")
	ErrKeyNotFound     = errors.New("cache key not tracked")
	ErrKeyLimit        = errors.New("tracked key limit reached")
	ErrReplicaNotFound = errors.New("replica not found")
	ErrReplicaLimit    = errors.New("replica limit reached")
	ErrBudgetExhausted = errors.New("replica budget exhausted")
	ErrNotCandidate    = errors.New("key is not a promotion candidate")
	ErrNotConfirmed    = errors.New("hotness not confirmed for three windows")
	ErrMinimumReplicas = errors.New("cannot shrink below the primary replica")
	ErrHotKeyLimit     = errors.New("hot key limit reached")
	ErrBadSnapshot     = errors.New("malformed sizer snapshot")
)

// Hotness states of one cache key.
const (
	HotStateObserve   = "observe"
	HotStateCandidate = "candidate"
	HotStateHot       = "hot"
)

const (
	primaryReplicaID = "primary"
	snapshotFormat   = 1
)

// SizerConfig carries the hard limits and thresholds of the sizer.
type SizerConfig struct {
	Window             time.Duration
	PromoteRatio       float64
	DemoteRatio        float64
	ConfirmWindows     int
	MaxReplicasPerKey  int
	MaxTrackedKeys     int
	MaxHotKeys         int
	TotalReplicaBudget int
}

// WindowStat is one settled or in-progress observation window.
type WindowStat struct {
	Index  int64
	Hits   int
	Misses int
	Ratio  float64
}

// Replica is one read replica of a hot key.
type Replica struct {
	ReplicaID string
	Hits      int
	Misses    int
	Ratio     float64
}

// ReplicaSet is the current replica set of one key.
type ReplicaSet struct {
	Key      string
	State    string
	Replicas []Replica
}

// KeyHotness is the window history of one key.
type KeyHotness struct {
	Key     string
	State   string
	Windows []WindowStat
}

// BudgetStatus reports replica budget consumption and the waiting queue.
type BudgetStatus struct {
	Total     int
	Used      int
	Remaining int
	Waiting   []string
}

// windowBucket holds the counters of one fixed window slot.
type windowBucket struct {
	Index   int64
	Hits    int
	Misses  int
	Settled bool
}

// replicaCounters holds the read counters of one replica (primary or rN).
type replicaCounters struct {
	ID     string
	Hits   int
	Misses int
}

// keyLedger aggregates the windows, state and replicas of one tracked key.
type keyLedger struct {
	Key         string
	State       string
	NextReplica int
	ClosedUpTo  int64
	Windows     []*windowBucket
	Replicas    []*replicaCounters
}

// CacheHotSetSizer owns access windows and replica sets of hot cache keys.
type CacheHotSetSizer struct {
	mu      sync.Mutex
	cfg     SizerConfig
	now     time.Time
	keys    map[string]*keyLedger
	order   []string
	waiting []string
}

// NewCacheHotSetSizer builds an empty sizer with the given limits.
func NewCacheHotSetSizer(cfg SizerConfig) *CacheHotSetSizer {
	if cfg.Window <= 0 {
		cfg.Window = time.Minute
	}
	if cfg.PromoteRatio <= 0 {
		cfg.PromoteRatio = 0.2
	}
	if cfg.DemoteRatio <= 0 {
		cfg.DemoteRatio = 0.05
	}
	if cfg.ConfirmWindows <= 0 {
		cfg.ConfirmWindows = 3
	}
	return &CacheHotSetSizer{
		cfg:  cfg,
		keys: make(map[string]*keyLedger),
	}
}

// Config returns the limits the sizer was built with.
func (s *CacheHotSetSizer) Config() SizerConfig {
	return s.cfg
}

// SetNow moves the sizer clock that selects the current window.
func (s *CacheHotSetSizer) SetNow(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

func (s *CacheHotSetSizer) clockLocked() time.Time {
	if s.now.IsZero() {
		return time.Now()
	}
	return s.now
}

// windowIndex maps a time to its fixed window slot. Slots are half-open
// [index*Window, (index+1)*Window) aligned to the Unix epoch.
func (s *CacheHotSetSizer) windowIndex(t time.Time) int64 {
	return t.UnixNano() / int64(s.cfg.Window)
}

func hitRatio(hits, misses int) float64 {
	total := hits + misses
	if total == 0 {
		return 0
	}
	return float64(hits) / float64(total)
}

// bucket returns the window with the given index, inserting it at the sorted
// position when create is true.
func (k *keyLedger) bucket(index int64, create bool) *windowBucket {
	pos := sort.Search(len(k.Windows), func(i int) bool {
		return k.Windows[i].Index >= index
	})
	if pos < len(k.Windows) && k.Windows[pos].Index == index {
		return k.Windows[pos]
	}
	if !create {
		return nil
	}
	bucket := &windowBucket{Index: index}
	k.Windows = append(k.Windows, nil)
	copy(k.Windows[pos+1:], k.Windows[pos:])
	k.Windows[pos] = bucket
	return bucket
}

func (k *keyLedger) findReplica(id string) *replicaCounters {
	for _, replica := range k.Replicas {
		if replica.ID == id {
			return replica
		}
	}
	return nil
}

// budgetUsedLocked counts attached non-primary replicas across all keys.
func (s *CacheHotSetSizer) budgetUsedLocked() int {
	used := 0
	for _, key := range s.order {
		k := s.keys[key]
		for pos, replica := range k.Replicas {
			if pos == 0 && replica.ID == primaryReplicaID {
				continue
			}
			used++
		}
	}
	return used
}

func (s *CacheHotSetSizer) settledWindowsLocked(k *keyLedger) []*windowBucket {
	settled := make([]*windowBucket, 0, len(k.Windows))
	for _, w := range k.Windows {
		if w.Settled {
			settled = append(settled, w)
		}
	}
	return settled
}

// confirmedLocked reports whether the last ConfirmWindows settled windows all
// have a hit ratio strictly above the promotion threshold.
func (s *CacheHotSetSizer) confirmedLocked(k *keyLedger) bool {
	settled := s.settledWindowsLocked(k)
	need := s.cfg.ConfirmWindows
	if len(settled) < need {
		return false
	}
	for _, w := range settled[len(settled)-need:] {
		if hitRatio(w.Hits, w.Misses) <= s.cfg.PromoteRatio {
			return false
		}
	}
	return true
}

// trailingCoolStreakLocked counts consecutive trailing settled windows whose
// ratio is strictly below the demotion threshold.
func (s *CacheHotSetSizer) trailingCoolStreakLocked(k *keyLedger) int {
	streak := 0
	for pos := len(k.Windows) - 1; pos >= 0; pos-- {
		w := k.Windows[pos]
		if !w.Settled {
			continue
		}
		if hitRatio(w.Hits, w.Misses) < s.cfg.DemoteRatio {
			streak++
			continue
		}
		break
	}
	return streak
}

// queuePriorityLocked is the latest settled window ratio used to order the
// budget waiting queue from highest hit ratio to lowest.
func (s *CacheHotSetSizer) queuePriorityLocked(key string) float64 {
	k := s.keys[key]
	if k == nil {
		return -1
	}
	for pos := len(k.Windows) - 1; pos >= 0; pos-- {
		if k.Windows[pos].Settled {
			return hitRatio(k.Windows[pos].Hits, k.Windows[pos].Misses)
		}
	}
	if len(k.Windows) > 0 {
		w := k.Windows[len(k.Windows)-1]
		return hitRatio(w.Hits, w.Misses)
	}
	return 0
}

// sortWaitingLocked keeps the queue ordered by ratio descending; the sort is
// stable so equal ratios keep enqueue order.
func (s *CacheHotSetSizer) sortWaitingLocked() {
	sort.SliceStable(s.waiting, func(i, j int) bool {
		return s.queuePriorityLocked(s.waiting[i]) > s.queuePriorityLocked(s.waiting[j])
	})
}

func (s *CacheHotSetSizer) enqueueWaitingLocked(key string) {
	for _, queued := range s.waiting {
		if queued == key {
			return
		}
	}
	s.waiting = append(s.waiting, key)
	s.sortWaitingLocked()
}

func (s *CacheHotSetSizer) removeWaitingLocked(key string) {
	kept := make([]string, 0, len(s.waiting))
	for _, queued := range s.waiting {
		if queued != key {
			kept = append(kept, queued)
		}
	}
	s.waiting = kept
}

// addReplicaLocked appends the next read replica with the sequential rN id.
func (k *keyLedger) addReplicaLocked() *replicaCounters {
	k.NextReplica++
	replica := &replicaCounters{ID: fmt.Sprintf("r%d", k.NextReplica)}
	k.Replicas = append(k.Replicas, replica)
	return replica
}

// drainWaitingLocked allocates released budget to waiters in ratio priority
// order. It must be called with the mutex held.
func (s *CacheHotSetSizer) drainWaitingLocked() {
	for len(s.waiting) > 0 {
		s.sortWaitingLocked()
		if s.budgetUsedLocked() >= s.cfg.TotalReplicaBudget {
			return
		}
		served := -1
		for pos, key := range s.waiting {
			k := s.keys[key]
			if k == nil {
				continue
			}
			if k.State != HotStateHot || !s.confirmedLocked(k) {
				continue
			}
			if len(k.Replicas) >= s.cfg.MaxReplicasPerKey {
				continue
			}
			k.addReplicaLocked()
			s.removeWaitingLocked(key)
			served = pos
			break
		}
		if served == -1 {
			return
		}
	}
}

func (s *CacheHotSetSizer) replicaViewsLocked(k *keyLedger) []Replica {
	views := make([]Replica, 0, len(k.Replicas))
	for _, replica := range k.Replicas {
		views = append(views, Replica{
			ReplicaID: replica.ID,
			Hits:      replica.Hits,
			Misses:    replica.Misses,
			Ratio:     hitRatio(replica.Hits, replica.Misses),
		})
	}
	return views
}

func (s *CacheHotSetSizer) replicaSetViewLocked(k *keyLedger) ReplicaSet {
	return ReplicaSet{
		Key:      k.Key,
		State:    k.State,
		Replicas: s.replicaViewsLocked(k),
	}
}

func (s *CacheHotSetSizer) windowStatsViewLocked(k *keyLedger) []WindowStat {
	stats := make([]WindowStat, 0, len(k.Windows))
	for _, w := range k.Windows {
		stats = append(stats, WindowStat{
			Index:  w.Index,
			Hits:   w.Hits,
			Misses: w.Misses,
			Ratio:  hitRatio(w.Hits, w.Misses),
		})
	}
	return stats
}

// RegisterAccess records one hit or miss for a key, optionally on one replica.
func (s *CacheHotSetSizer) RegisterAccess(key, replicaID string, hit bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(key) == "" {
		return ErrInvalidKey
	}

	k, exists := s.keys[key]
	if !exists {
		if len(s.order) >= s.cfg.MaxTrackedKeys {
			return ErrKeyLimit
		}
		index := s.windowIndex(s.clockLocked())
		k = &keyLedger{
			Key:        key,
			State:      HotStateObserve,
			ClosedUpTo: index - 1,
			Replicas:   []*replicaCounters{{ID: primaryReplicaID}},
		}
		k.bucket(index, true)
		s.keys[key] = k
		s.order = append(s.order, key)
	}

	if replicaID == "" {
		replicaID = primaryReplicaID
	}
	replica := k.findReplica(replicaID)
	if replica == nil {
		return ErrReplicaNotFound
	}

	index := s.windowIndex(s.clockLocked())
	window := k.bucket(index, true)
	if hit {
		window.Hits++
		replica.Hits++
	} else {
		window.Misses++
		replica.Misses++
	}
	return nil
}

// WindowStats returns the window history of one key, oldest first.
func (s *CacheHotSetSizer) WindowStats(key string) ([]WindowStat, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, ok := s.keys[key]
	if !ok {
		return nil, ErrKeyNotFound
	}
	return s.windowStatsViewLocked(k), nil
}

// SettleWindow closes every window that ended before now and advances the
// observe->candidate and hot->observe state machines in the same critical
// section as access registration.
func (s *CacheHotSetSizer) SettleWindow(now time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	currentIndex := s.windowIndex(now)
	lastEnded := currentIndex - 1
	candidatePromotions := 0
	budgetReleased := false

	for _, key := range s.order {
		k := s.keys[key]

		for index := k.ClosedUpTo + 1; index <= lastEnded; index++ {
			window := k.bucket(index, true)
			window.Settled = true
			k.ClosedUpTo = index
		}

		switch k.State {
		case HotStateObserve:
			if s.confirmedLocked(k) {
				k.State = HotStateCandidate
				candidatePromotions++
			}
		case HotStateHot:
			if s.trailingCoolStreakLocked(k) >= 2 {
				k.State = HotStateObserve
				if len(k.Replicas) > 1 {
					k.Replicas = k.Replicas[:1]
					budgetReleased = true
				}
				s.removeWaitingLocked(key)
			}
		}
	}

	if budgetReleased {
		s.drainWaitingLocked()
	}
	return candidatePromotions, nil
}

// Promote moves a confirmed candidate into hot state with only the primary.
func (s *CacheHotSetSizer) Promote(key string) (KeyHotness, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	k, ok := s.keys[key]
	if !ok {
		return KeyHotness{}, ErrKeyNotFound
	}
	if k.State != HotStateCandidate {
		return KeyHotness{}, ErrNotCandidate
	}

	hotKeys := 0
	for _, existing := range s.keys {
		if existing.State == HotStateHot {
			hotKeys++
		}
	}
	if hotKeys >= s.cfg.MaxHotKeys {
		return KeyHotness{}, ErrHotKeyLimit
	}

	k.State = HotStateHot
	budgetReleased := false
	if len(k.Replicas) != 1 || k.Replicas[0].ID != primaryReplicaID {
		primary := &replicaCounters{ID: primaryReplicaID}
		if len(k.Replicas) > 0 && k.Replicas[0].ID == primaryReplicaID {
			primary = k.Replicas[0]
		}
		if len(k.Replicas) > 1 {
			budgetReleased = true
		}
		k.Replicas = []*replicaCounters{primary}
	}
	if budgetReleased {
		s.drainWaitingLocked()
	}

	return KeyHotness{
		Key:     k.Key,
		State:   k.State,
		Windows: s.windowStatsViewLocked(k),
	}, nil
}

// ExpandOne adds exactly one read replica to a hot key whose last three settled
// windows confirm the promotion ratio.
func (s *CacheHotSetSizer) ExpandOne(key string) (ReplicaSet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	k, ok := s.keys[key]
	if !ok {
		return ReplicaSet{}, ErrKeyNotFound
	}
	if k.State != HotStateHot || !s.confirmedLocked(k) {
		return ReplicaSet{}, ErrNotConfirmed
	}
	if len(k.Replicas) >= s.cfg.MaxReplicasPerKey {
		return ReplicaSet{}, ErrReplicaLimit
	}
	if s.budgetUsedLocked() >= s.cfg.TotalReplicaBudget {
		s.enqueueWaitingLocked(key)
		return ReplicaSet{}, ErrBudgetExhausted
	}

	k.addReplicaLocked()
	s.removeWaitingLocked(key)
	s.drainWaitingLocked()
	return s.replicaSetViewLocked(k), nil
}

// ShrinkOne removes the non-primary replica with the lowest hit ratio; ties
// are broken by replica id ascending. The primary is never removed.
func (s *CacheHotSetSizer) ShrinkOne(key string) (ReplicaSet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	k, ok := s.keys[key]
	if !ok {
		return ReplicaSet{}, ErrKeyNotFound
	}
	if len(k.Replicas) <= 1 {
		return ReplicaSet{}, ErrMinimumReplicas
	}

	target := 1
	for pos := 2; pos < len(k.Replicas); pos++ {
		best := k.Replicas[target]
		candidate := k.Replicas[pos]
		bestRatio := hitRatio(best.Hits, best.Misses)
		candidateRatio := hitRatio(candidate.Hits, candidate.Misses)
		if candidateRatio < bestRatio ||
			(candidateRatio == bestRatio && candidate.ID < best.ID) {
			target = pos
		}
	}

	k.Replicas = append(k.Replicas[:target], k.Replicas[target+1:]...)
	s.drainWaitingLocked()
	return s.replicaSetViewLocked(k), nil
}

// ReplicaSet returns the current replica set of one key.
func (s *CacheHotSetSizer) ReplicaSet(key string) (ReplicaSet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, ok := s.keys[key]
	if !ok {
		return ReplicaSet{}, ErrKeyNotFound
	}
	return s.replicaSetViewLocked(k), nil
}

// BudgetRemaining reports total/used/remaining budget and the waiting keys.
func (s *CacheHotSetSizer) BudgetRemaining() BudgetStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sortWaitingLocked()
	used := s.budgetUsedLocked()
	return BudgetStatus{
		Total:     s.cfg.TotalReplicaBudget,
		Used:      used,
		Remaining: s.cfg.TotalReplicaBudget - used,
		Waiting:   append(make([]string, 0, len(s.waiting)), s.waiting...),
	}
}

// WaitingForBudget lists queued keys, highest hit ratio first.
func (s *CacheHotSetSizer) WaitingForBudget() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sortWaitingLocked()
	return append(make([]string, 0, len(s.waiting)), s.waiting...)
}

// SweepCool removes observed keys that had no access in the recent windows and
// carry no attached replica. Candidates and hot keys are never swept.
func (s *CacheHotSetSizer) SweepCool(now time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	lookback := s.cfg.ConfirmWindows
	if lookback <= 0 {
		lookback = 3
	}
	currentIndex := s.windowIndex(now)
	startIndex := currentIndex - int64(lookback) + 1

	removed := 0
	keptOrder := make([]string, 0, len(s.order))
	for _, key := range s.order {
		k := s.keys[key]
		if k.State != HotStateObserve || len(k.Replicas) > 1 {
			keptOrder = append(keptOrder, key)
			continue
		}

		idle := true
		for index := startIndex; index <= currentIndex; index++ {
			w := k.bucket(index, false)
			if w != nil && w.Hits+w.Misses > 0 {
				idle = false
				break
			}
		}
		if !idle {
			keptOrder = append(keptOrder, key)
			continue
		}

		delete(s.keys, key)
		s.removeWaitingLocked(key)
		removed++
	}
	s.order = keptOrder
	return removed, nil
}

// snapshotFile is the versioned, JSON-serialised full sizer state.
type snapshotFile struct {
	Version int           `json:"version"`
	Keys    []snapshotKey `json:"keys"`
	Waiting []string      `json:"waiting"`
}

type snapshotKey struct {
	Key         string            `json:"key"`
	State       string            `json:"state"`
	NextReplica int               `json:"next_replica"`
	ClosedUpTo  int64             `json:"closed_up_to"`
	Windows     []snapshotWindow  `json:"windows"`
	Replicas    []snapshotReplica `json:"replicas"`
}

type snapshotWindow struct {
	Index   int64 `json:"index"`
	Hits    int   `json:"hits"`
	Misses  int   `json:"misses"`
	Settled bool  `json:"settled"`
}

type snapshotReplica struct {
	ID     string `json:"id"`
	Hits   int    `json:"hits"`
	Misses int    `json:"misses"`
}

// Snapshot serialises windows, states, replica sets, budget usage and queue
// under the lock so no half-updated replica set can be exported.
func (s *CacheHotSetSizer) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	payload := snapshotFile{
		Version: snapshotFormat,
		Waiting: append(make([]string, 0, len(s.waiting)), s.waiting...),
	}
	for _, key := range s.order {
		k := s.keys[key]
		sk := snapshotKey{
			Key:         k.Key,
			State:       k.State,
			NextReplica: k.NextReplica,
			ClosedUpTo:  k.ClosedUpTo,
		}
		for _, w := range k.Windows {
			sk.Windows = append(sk.Windows, snapshotWindow{
				Index: w.Index, Hits: w.Hits, Misses: w.Misses, Settled: w.Settled,
			})
		}
		for _, r := range k.Replicas {
			sk.Replicas = append(sk.Replicas, snapshotReplica{
				ID: r.ID, Hits: r.Hits, Misses: r.Misses,
			})
		}
		payload.Keys = append(payload.Keys, sk)
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore validates the payload into a brand-new state and only swaps it in
// after every check passes; a malformed payload leaves the sizer untouched.
func (s *CacheHotSetSizer) Restore(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var payload snapshotFile
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshot(&payload); err != nil {
		return err
	}

	keys := make(map[string]*keyLedger, len(payload.Keys))
	order := make([]string, 0, len(payload.Keys))
	for _, sk := range payload.Keys {
		k := &keyLedger{
			Key:         sk.Key,
			State:       sk.State,
			NextReplica: sk.NextReplica,
			ClosedUpTo:  sk.ClosedUpTo,
		}
		for _, w := range sk.Windows {
			k.Windows = append(k.Windows, &windowBucket{
				Index: w.Index, Hits: w.Hits, Misses: w.Misses, Settled: w.Settled,
			})
		}
		sort.SliceStable(k.Windows, func(i, j int) bool {
			return k.Windows[i].Index < k.Windows[j].Index
		})
		for _, r := range sk.Replicas {
			k.Replicas = append(k.Replicas, &replicaCounters{
				ID: r.ID, Hits: r.Hits, Misses: r.Misses,
			})
		}
		keys[k.Key] = k
		order = append(order, k.Key)
	}

	s.keys = keys
	s.order = order
	s.waiting = append(make([]string, 0, len(payload.Waiting)), payload.Waiting...)
	s.sortWaitingLocked()
	return nil
}

func validateSnapshot(p *snapshotFile) error {
	if p.Version != snapshotFormat {
		return fmt.Errorf("%w: unsupported version %d", ErrBadSnapshot, p.Version)
	}
	seenKeys := make(map[string]bool, len(p.Keys))
	for _, k := range p.Keys {
		if strings.TrimSpace(k.Key) == "" {
			return fmt.Errorf("%w: empty key", ErrBadSnapshot)
		}
		if seenKeys[k.Key] {
			return fmt.Errorf("%w: duplicate key %q", ErrBadSnapshot, k.Key)
		}
		seenKeys[k.Key] = true

		switch k.State {
		case HotStateObserve, HotStateCandidate, HotStateHot:
		default:
			return fmt.Errorf("%w: unknown state %q", ErrBadSnapshot, k.State)
		}

		if len(k.Replicas) == 0 || k.Replicas[0].ID != primaryReplicaID {
			return fmt.Errorf("%w: key %q missing primary replica", ErrBadSnapshot, k.Key)
		}
		seenReplicas := make(map[string]bool, len(k.Replicas))
		for _, r := range k.Replicas {
			if r.ID == "" || seenReplicas[r.ID] {
				return fmt.Errorf("%w: invalid replica %q for key %q", ErrBadSnapshot, r.ID, k.Key)
			}
			seenReplicas[r.ID] = true
			if r.Hits < 0 || r.Misses < 0 {
				return fmt.Errorf("%w: negative counters for replica %q", ErrBadSnapshot, r.ID)
			}
		}

		seenWindows := make(map[int64]bool, len(k.Windows))
		for _, w := range k.Windows {
			if seenWindows[w.Index] {
				return fmt.Errorf("%w: duplicate window %d for key %q", ErrBadSnapshot, w.Index, k.Key)
			}
			seenWindows[w.Index] = true
			if w.Hits < 0 || w.Misses < 0 {
				return fmt.Errorf("%w: negative window counters for key %q", ErrBadSnapshot, k.Key)
			}
		}
	}

	seenWaiting := make(map[string]bool, len(p.Waiting))
	for _, key := range p.Waiting {
		if seenWaiting[key] {
			return fmt.Errorf("%w: duplicate waiting key %q", ErrBadSnapshot, key)
		}
		seenWaiting[key] = true
		if !seenKeys[key] {
			return fmt.Errorf("%w: waiting key %q is not tracked", ErrBadSnapshot, key)
		}
	}
	return nil
}
