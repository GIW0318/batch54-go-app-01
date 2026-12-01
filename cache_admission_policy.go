package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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
	cfg AdmissionConfig
}

// NewCacheAdmissionPolicy builds an empty policy with the given limits.
func NewCacheAdmissionPolicy(cfg AdmissionConfig) *CacheAdmissionPolicy {
	return &CacheAdmissionPolicy{cfg: cfg}
}

// Config returns the limits the policy was built with.
func (p *CacheAdmissionPolicy) Config() AdmissionConfig {
	return p.cfg
}

// SetNow sets the clock used for cooldown and timestamps.
func (p *CacheAdmissionPolicy) SetNow(now time.Time) {
}

// SetWatermark publishes the latest used and total capacity reading.
func (p *CacheAdmissionPolicy) SetWatermark(used, capacity int) error {
	return errNotImplemented
}

// Watermark returns the latest capacity reading and its level.
func (p *CacheAdmissionPolicy) Watermark() WatermarkState {
	return WatermarkState{}
}

// Admit decides whether one request for a key enters or stays admitted.
func (p *CacheAdmissionPolicy) Admit(key string) (Admission, error) {
	return Admission{}, errNotImplemented
}

// RecordAccess records one access or hit of an existing key.
func (p *CacheAdmissionPolicy) RecordAccess(key string) (KeyEntry, error) {
	return KeyEntry{}, errNotImplemented
}

// PromoteProbation moves an observed key into the probation segment.
func (p *CacheAdmissionPolicy) PromoteProbation(key string) (KeyEntry, error) {
	return KeyEntry{}, errNotImplemented
}

// PromoteOfficial moves a probation key into the official segment.
func (p *CacheAdmissionPolicy) PromoteOfficial(key string) (KeyEntry, error) {
	return KeyEntry{}, errNotImplemented
}

// Demote moves an official or probation key into cooling.
func (p *CacheAdmissionPolicy) Demote(key, reason string) (KeyEntry, error) {
	return KeyEntry{}, errNotImplemented
}

// Evict removes one key from the policy.
func (p *CacheAdmissionPolicy) Evict(key string) error {
	return errNotImplemented
}

// RejectionReason returns the last rejection recorded for a key.
func (p *CacheAdmissionPolicy) RejectionReason(key string) (Rejection, bool) {
	return Rejection{}, false
}

// PurgeCooling returns every cooling key whose cooldown has elapsed to observing.
func (p *CacheAdmissionPolicy) PurgeCooling(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// Segment returns the current entry of one key.
func (p *CacheAdmissionPolicy) Segment(key string) (KeyEntry, bool) {
	return KeyEntry{}, false
}

// Entries returns every key sorted by identifier.
func (p *CacheAdmissionPolicy) Entries() []KeyEntry {
	return nil
}

// Snapshot serialises entries and the last watermark reading.
func (p *CacheAdmissionPolicy) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the policy content with a snapshot payload.
func (p *CacheAdmissionPolicy) Restore(data []byte) error {
	return errNotImplemented
}
