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
	ErrInvalidKey       = errors.New("invalid cache key")
	ErrInvalidWatermark = errors.New("invalid watermark")
	ErrEntryNotFound    = errors.New("cache entry not found")
	ErrNotPromotable    = errors.New("entry cannot be promoted from its current segment")
	ErrProbationShare   = errors.New("probation share limit reached")
	ErrStateConflict    = errors.New("entry state conflict")
	ErrBadSnapshot      = errors.New("malformed admission snapshot")
)

// Entry segments.
const (
	SegmentObserving = "observing"
	SegmentProbation = "probation"
	SegmentOfficial  = "official"
	SegmentCooling   = "cooling"
)

// Watermark levels.
const (
	WatermarkRelaxed = "relaxed"
	WatermarkTight   = "tight"
	WatermarkReject  = "reject"
)

// Rejection reasons.
const (
	ReasonAdmitted        = "admitted"
	ReasonCooling         = "cooling"
	ReasonWatermarkTight  = "watermark_tight"
	ReasonWatermarkReject = "watermark_reject"
	ReasonCapacityFull    = "capacity_full"
)

// Watermark thresholds, in percent of capacity.
const (
	tightThresholdPercent  = 80
	rejectThresholdPercent = 95
)

// AdmissionConfig carries the hard limits of the policy.
type AdmissionConfig struct {
	Capacity              int
	ObserveAccesses       int
	ProbationHits         int
	ProbationSharePercent int
	Cooldown              time.Duration
	MaxRejections         int
}

// KeyEntry is one key of the cache together with its segment counters.
type KeyEntry struct {
	Key           string
	Segment       string
	Accesses      int
	Hits          int
	AdmittedAt    time.Time
	ChangedAt     time.Time
	CooldownUntil time.Time
	LastReason    string
}

// WatermarkState is the capacity snapshot seen by one admission decision.
type WatermarkState struct {
	Used     int
	Capacity int
	Level    string
}

// Admission is the outcome of one request for a key.
type Admission struct {
	Key       string
	Segment   string
	Admitted  bool
	Reason    string
	Watermark WatermarkState
}

// Rejection is the last rejection recorded for a key.
type Rejection struct {
	Key       string
	At        time.Time
	Reason    string
	Watermark WatermarkState
}

// CacheAdmissionPolicy manages the observing, probation, official and cooling segments.
type CacheAdmissionPolicy struct {
	mu         sync.Mutex
	cfg        AdmissionConfig
	clock      time.Time
	hasClock   bool
	watermark  WatermarkState
	entries    map[string]KeyEntry
	rejections map[string]Rejection
}

// NewCacheAdmissionPolicy builds an empty policy with the given limits.
func NewCacheAdmissionPolicy(cfg AdmissionConfig) *CacheAdmissionPolicy {
	return &CacheAdmissionPolicy{
		cfg:        cfg,
		entries:    make(map[string]KeyEntry),
		rejections: make(map[string]Rejection),
	}
}

// Config returns the limits the policy was built with.
func (p *CacheAdmissionPolicy) Config() AdmissionConfig {
	return p.cfg
}

// SetNow sets the clock used for cooldown and timestamps.
func (p *CacheAdmissionPolicy) SetNow(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.clock = now
	p.hasClock = true
}

func (p *CacheAdmissionPolicy) nowLocked() time.Time {
	if p.hasClock {
		return p.clock
	}
	return time.Now()
}

func watermarkLevel(used, capacity int) string {
	if capacity <= 0 {
		return WatermarkRelaxed
	}
	if used*100 < capacity*tightThresholdPercent {
		return WatermarkRelaxed
	}
	if used*100 < capacity*rejectThresholdPercent {
		return WatermarkTight
	}
	return WatermarkReject
}

// SetWatermark publishes the latest used and total capacity reading.
func (p *CacheAdmissionPolicy) SetWatermark(used, capacity int) error {
	if used < 0 || capacity <= 0 || used > capacity {
		return ErrInvalidWatermark
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.watermark = WatermarkState{Used: used, Capacity: capacity, Level: watermarkLevel(used, capacity)}
	return nil
}

// Watermark returns the latest capacity reading and its level.
func (p *CacheAdmissionPolicy) Watermark() WatermarkState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.watermark
}

func watermarkRejectionReason(level string) string {
	if level == WatermarkReject {
		return ReasonWatermarkReject
	}
	return ReasonWatermarkTight
}

func (p *CacheAdmissionPolicy) recordRejectionLocked(key, reason string, wm WatermarkState) {
	if p.cfg.MaxRejections <= 0 {
		return
	}
	if _, ok := p.rejections[key]; !ok && len(p.rejections) >= p.cfg.MaxRejections {
		oldestKey := ""
		var oldestAt time.Time
		first := true
		for k, r := range p.rejections {
			if first || r.At.Before(oldestAt) {
				oldestKey, oldestAt, first = k, r.At, false
			}
		}
		delete(p.rejections, oldestKey)
	}
	p.rejections[key] = Rejection{Key: key, At: p.nowLocked(), Reason: reason, Watermark: wm}
}

// Admit decides whether one request for a key enters or stays admitted.
func (p *CacheAdmissionPolicy) Admit(key string) (Admission, error) {
	if strings.TrimSpace(key) == "" {
		return Admission{}, ErrInvalidKey
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	wm := p.watermark

	if entry, ok := p.entries[key]; ok {
		switch entry.Segment {
		case SegmentOfficial:
			return Admission{Key: key, Segment: entry.Segment, Admitted: true, Reason: ReasonAdmitted, Watermark: wm}, nil
		case SegmentCooling:
			p.recordRejectionLocked(key, ReasonCooling, wm)
			return Admission{Key: key, Segment: entry.Segment, Admitted: false, Reason: ReasonCooling, Watermark: wm}, nil
		default:
			if wm.Level == WatermarkTight || wm.Level == WatermarkReject {
				reason := watermarkRejectionReason(wm.Level)
				p.recordRejectionLocked(key, reason, wm)
				return Admission{Key: key, Segment: entry.Segment, Admitted: false, Reason: reason, Watermark: wm}, nil
			}
			return Admission{Key: key, Segment: entry.Segment, Admitted: true, Reason: ReasonAdmitted, Watermark: wm}, nil
		}
	}

	if wm.Level == WatermarkTight || wm.Level == WatermarkReject {
		reason := watermarkRejectionReason(wm.Level)
		p.recordRejectionLocked(key, reason, wm)
		return Admission{Key: key, Admitted: false, Reason: reason, Watermark: wm}, nil
	}
	if p.cfg.Capacity > 0 && len(p.entries) >= p.cfg.Capacity {
		p.recordRejectionLocked(key, ReasonCapacityFull, wm)
		return Admission{Key: key, Admitted: false, Reason: ReasonCapacityFull, Watermark: wm}, nil
	}
	now := p.nowLocked()
	p.entries[key] = KeyEntry{
		Key:        key,
		Segment:    SegmentObserving,
		AdmittedAt: now,
		ChangedAt:  now,
		LastReason: ReasonAdmitted,
	}
	return Admission{Key: key, Segment: SegmentObserving, Admitted: true, Reason: ReasonAdmitted, Watermark: wm}, nil
}

// RecordAccess records one access or hit of an existing key.
func (p *CacheAdmissionPolicy) RecordAccess(key string) (KeyEntry, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.entries[key]
	if !ok {
		return KeyEntry{}, ErrEntryNotFound
	}
	switch entry.Segment {
	case SegmentObserving:
		entry.Accesses++
		entry.ChangedAt = p.nowLocked()
	case SegmentProbation, SegmentOfficial:
		entry.Hits++
		entry.ChangedAt = p.nowLocked()
	}
	p.entries[key] = entry
	return entry, nil
}

func (p *CacheAdmissionPolicy) probationShareReachedLocked() bool {
	if p.cfg.Capacity <= 0 || p.cfg.ProbationSharePercent <= 0 {
		return false
	}
	limit := p.cfg.Capacity * p.cfg.ProbationSharePercent / 100
	count := 0
	for _, entry := range p.entries {
		if entry.Segment == SegmentProbation {
			count++
		}
	}
	return count >= limit
}

// PromoteProbation moves an observed key into the probation segment.
func (p *CacheAdmissionPolicy) PromoteProbation(key string) (KeyEntry, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.entries[key]
	if !ok {
		return KeyEntry{}, ErrEntryNotFound
	}
	if entry.Segment != SegmentObserving || entry.Accesses < p.cfg.ObserveAccesses {
		return KeyEntry{}, ErrNotPromotable
	}
	if p.probationShareReachedLocked() {
		return KeyEntry{}, ErrProbationShare
	}
	entry.Segment = SegmentProbation
	entry.Hits = 0
	entry.ChangedAt = p.nowLocked()
	p.entries[key] = entry
	return entry, nil
}

// PromoteOfficial moves a probation key into the official segment.
func (p *CacheAdmissionPolicy) PromoteOfficial(key string) (KeyEntry, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.entries[key]
	if !ok {
		return KeyEntry{}, ErrEntryNotFound
	}
	if entry.Segment != SegmentProbation || entry.Hits < p.cfg.ProbationHits {
		return KeyEntry{}, ErrNotPromotable
	}
	entry.Segment = SegmentOfficial
	entry.ChangedAt = p.nowLocked()
	p.entries[key] = entry
	return entry, nil
}

// Demote moves an official or probation key into cooling.
func (p *CacheAdmissionPolicy) Demote(key, reason string) (KeyEntry, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.entries[key]
	if !ok {
		return KeyEntry{}, ErrEntryNotFound
	}
	if entry.Segment != SegmentOfficial && entry.Segment != SegmentProbation {
		return KeyEntry{}, ErrStateConflict
	}
	now := p.nowLocked()
	entry.Segment = SegmentCooling
	entry.LastReason = reason
	entry.CooldownUntil = now.Add(p.cfg.Cooldown)
	entry.ChangedAt = now
	p.entries[key] = entry
	return entry, nil
}

// Evict removes one key from the policy.
func (p *CacheAdmissionPolicy) Evict(key string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.entries[key]; !ok {
		return ErrEntryNotFound
	}
	delete(p.entries, key)
	return nil
}

// RejectionReason returns the last rejection recorded for a key.
func (p *CacheAdmissionPolicy) RejectionReason(key string) (Rejection, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	rejection, ok := p.rejections[key]
	return rejection, ok
}

// PurgeCooling returns every cooling key whose cooldown has elapsed to observing.
func (p *CacheAdmissionPolicy) PurgeCooling(now time.Time) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	purged := 0
	for key, entry := range p.entries {
		if entry.Segment != SegmentCooling {
			continue
		}
		if entry.CooldownUntil.IsZero() || entry.CooldownUntil.After(now) {
			continue
		}
		entry.Segment = SegmentObserving
		entry.Accesses = 0
		entry.Hits = 0
		entry.CooldownUntil = time.Time{}
		entry.ChangedAt = now
		p.entries[key] = entry
		purged++
	}
	return purged, nil
}

// Segment returns the current entry of one key.
func (p *CacheAdmissionPolicy) Segment(key string) (KeyEntry, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.entries[key]
	return entry, ok
}

// Entries returns every key sorted by identifier.
func (p *CacheAdmissionPolicy) Entries() []KeyEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	entries := make([]KeyEntry, 0, len(p.entries))
	for _, entry := range p.entries {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Key < entries[j].Key })
	return entries
}

type snapshotPayload struct {
	Entries    []KeyEntry           `json:"entries"`
	Watermark  WatermarkState       `json:"watermark"`
	Rejections map[string]Rejection `json:"rejections,omitempty"`
	Now        time.Time            `json:"now"`
	HasClock   bool                 `json:"has_clock"`
}

// Snapshot serialises entries and the last watermark reading.
func (p *CacheAdmissionPolicy) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entries := make([]KeyEntry, 0, len(p.entries))
	for _, entry := range p.entries {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Key < entries[j].Key })
	rejections := make(map[string]Rejection, len(p.rejections))
	for key, rejection := range p.rejections {
		rejections[key] = rejection
	}
	payload := snapshotPayload{
		Entries:    entries,
		Watermark:  p.watermark,
		Rejections: rejections,
		Now:        p.clock,
		HasClock:   p.hasClock,
	}
	return json.Marshal(payload)
}

func validSegment(segment string) bool {
	switch segment {
	case SegmentObserving, SegmentProbation, SegmentOfficial, SegmentCooling:
		return true
	}
	return false
}

// Restore replaces the policy content with a snapshot payload.
func (p *CacheAdmissionPolicy) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	entries := make(map[string]KeyEntry, len(payload.Entries))
	for _, entry := range payload.Entries {
		if strings.TrimSpace(entry.Key) == "" || !validSegment(entry.Segment) {
			return ErrBadSnapshot
		}
		entries[entry.Key] = entry
	}
	wm := payload.Watermark
	if wm.Used < 0 || wm.Capacity < 0 {
		return ErrBadSnapshot
	}
	switch wm.Level {
	case "", WatermarkRelaxed, WatermarkTight, WatermarkReject:
	default:
		return ErrBadSnapshot
	}
	rejections := payload.Rejections
	if rejections == nil {
		rejections = make(map[string]Rejection)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.entries = entries
	p.watermark = wm
	p.rejections = rejections
	p.clock = payload.Now
	p.hasClock = payload.HasClock
	return nil
}
