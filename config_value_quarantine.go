package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidKey         = errors.New("invalid configuration key")
	ErrKeyExists          = errors.New("configuration key already registered")
	ErrKeyNotFound        = errors.New("configuration key not found")
	ErrInvalidValue       = errors.New("invalid configuration value")
	ErrInvalidDigest      = errors.New("invalid value digest")
	ErrInvalidBounds      = errors.New("invalid absolute bounds")
	ErrQuarantineNotFound = errors.New("quarantine sheet not found")
	ErrQuarantineState    = errors.New("quarantine sheet state conflict")
	ErrQuarantineLimit    = errors.New("pending quarantine limit reached")
	ErrBadSnapshot        = errors.New("malformed quarantine snapshot")
)

// Candidate decisions.
const (
	DecisionPassed      = "passed"
	DecisionQuarantined = "quarantined"
)

// Quarantine decision paths. The bounds path and the dispersion (MAD) path are
// mutually exclusive: a key with declared absolute bounds is judged by the
// closed interval alone and never by the relative baseline rule.
const (
	PathBounds        = "bounds"
	PathMAD           = "mad"
	PathShortBaseline = "short_baseline"
)

// Quarantine sheet states.
const (
	QuarantinePending  = "pending"
	QuarantineApproved = "approved"
	QuarantineReleased = "released"
	QuarantineRejected = "rejected"
	QuarantineExpired  = "expired"
)

// Hard domain limits used when a config field is left at its zero value.
const (
	defaultMaxPendingPerKey   = 20
	defaultQuarantineTTL      = 24 * time.Hour
	defaultBaselineWindow     = 20
	defaultMinBaselineSamples = 5
	defaultMADScale           = 1.4826
	defaultMADThreshold       = 3.0
	snapshotFormatVersion     = 1
)

// QuarantineConfig carries the baseline and quarantine limits of one key family.
type QuarantineConfig struct {
	MaxPendingPerKey   int
	QuarantineTTL      time.Duration
	BaselineWindow     int
	MinBaselineSamples int
	MADScale           float64
	MADThreshold       float64
}

// ValueBounds is the optional closed interval declared for a key. A zero value
// (both HasLower and HasUpper false) means the key is on the dispersion path.
type ValueBounds struct {
	HasLower bool
	Lower    float64
	HasUpper bool
	Upper    float64
}

// KeyState is the current state and baseline size of one configuration key.
type KeyState struct {
	Key           string
	Bounds        ValueBounds
	CurrentValue  float64
	HasCurrent    bool
	BaselineCount int
	PendingCount  int
	UpdatedAt     time.Time
}

// Baseline is the rolling window of the last published values of one key.
type Baseline struct {
	Key       string
	Values    []float64
	Count     int
	Median    float64
	MAD       float64
	UpdatedAt time.Time
}

// ValueQuarantine is one isolated candidate value awaiting release, rejection or timeout.
type ValueQuarantine struct {
	ID         string
	Key        string
	Digest     string
	Value      float64
	Path       string
	Reason     string
	State      string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	ReleasedAt time.Time
	Published  bool
}

// CandidateResult reports the decision taken for one submitted candidate.
type CandidateResult struct {
	Key           string
	Value         float64
	Digest        string
	Decision      string
	Path          string
	QuarantineID  string
	Reason        string
	CurrentValue  float64
	BaselineCount int
}

// keyRecord is the mutable per-key state. Every field is guarded by
// ConfigValueQuarantine.mu; copies are handed out to callers.
type keyRecord struct {
	key          string
	bounds       ValueBounds
	boundsFirst  bool
	hasCurrent   bool
	currentValue float64
	updatedAt    time.Time
	baseline     []float64
	sheets       []ValueQuarantine
}

// snapshotPayload is the JSON envelope produced by Snapshot and consumed by Restore.
type snapshotPayload struct {
	Version int           `json:"version"`
	NextID  int64         `json:"next_id"`
	Keys    []keySnapshot `json:"keys"`
}

type keySnapshot struct {
	Key          string            `json:"key"`
	Bounds       ValueBounds       `json:"bounds"`
	BoundsFirst  bool              `json:"bounds_first"`
	HasCurrent   bool              `json:"has_current"`
	CurrentValue float64           `json:"current_value"`
	UpdatedAt    time.Time         `json:"updated_at"`
	Baseline     []float64         `json:"baseline"`
	Sheets       []ValueQuarantine `json:"sheets"`
}

// ConfigValueQuarantine owns key baselines, absolute bounds and quarantine sheets.
type ConfigValueQuarantine struct {
	mu     sync.Mutex
	cfg    QuarantineConfig
	now    time.Time
	nextID int64
	keys   map[string]*keyRecord
}

// NewConfigValueQuarantine builds an empty quarantine service with the given limits.
func NewConfigValueQuarantine(cfg QuarantineConfig) *ConfigValueQuarantine {
	return &ConfigValueQuarantine{
		cfg:  cfg,
		keys: make(map[string]*keyRecord),
	}
}

// Config returns the limits the service was built with.
func (q *ConfigValueQuarantine) Config() QuarantineConfig {
	return q.cfg
}

// SetNow moves the service clock used for sheet creation and release timestamps.
func (q *ConfigValueQuarantine) SetNow(now time.Time) {
	q.mu.Lock()
	q.now = now
	q.mu.Unlock()
}

// clockLocked returns the injected clock or the wall clock when none was set.
// The caller must hold q.mu.
func (q *ConfigValueQuarantine) clockLocked() time.Time {
	if !q.now.IsZero() {
		return q.now
	}
	return time.Now()
}

func (c QuarantineConfig) maxPendingPerKey() int {
	if c.MaxPendingPerKey > 0 {
		return c.MaxPendingPerKey
	}
	return defaultMaxPendingPerKey
}

func (c QuarantineConfig) quarantineTTL() time.Duration {
	if c.QuarantineTTL > 0 {
		return c.QuarantineTTL
	}
	return defaultQuarantineTTL
}

func (c QuarantineConfig) baselineWindow() int {
	if c.BaselineWindow > 0 {
		return c.BaselineWindow
	}
	return defaultBaselineWindow
}

func (c QuarantineConfig) minBaselineSamples() int {
	if c.MinBaselineSamples > 0 {
		return c.MinBaselineSamples
	}
	return defaultMinBaselineSamples
}

func (c QuarantineConfig) madScaleFactor() float64 {
	if c.MADScale != 0 {
		return c.MADScale
	}
	return defaultMADScale
}

func (c QuarantineConfig) madThresholdFactor() float64 {
	if c.MADThreshold != 0 {
		return c.MADThreshold
	}
	return defaultMADThreshold
}

func isFiniteNumber(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

// sheetIsOutstanding reports whether a sheet still occupies a review slot.
// Approved sheets are released-but-unpublished attempts and remain outstanding
// until their publish succeeds or they are rejected/expired.
func sheetIsOutstanding(state string) bool {
	return state == QuarantinePending || state == QuarantineApproved
}

func outstandingSheetCount(record *keyRecord) int {
	count := 0
	for i := range record.sheets {
		if sheetIsOutstanding(record.sheets[i].State) {
			count++
		}
	}
	return count
}

func keyStateOf(record *keyRecord) KeyState {
	return KeyState{
		Key:           record.key,
		Bounds:        record.bounds,
		CurrentValue:  record.currentValue,
		HasCurrent:    record.hasCurrent,
		BaselineCount: len(record.baseline),
		PendingCount:  outstandingSheetCount(record),
		UpdatedAt:     record.updatedAt,
	}
}

// appendBaseline appends one published value and keeps only the newest limit
// samples. The returned slice is always a fresh replacement so readers holding
// a copied window never observe a half-updated array.
func appendBaseline(window []float64, value float64, limit int) []float64 {
	if limit <= 0 {
		limit = defaultBaselineWindow
	}
	window = append(window, value)
	if len(window) <= limit {
		return window
	}
	trimmed := make([]float64, limit)
	copy(trimmed, window[len(window)-limit:])
	return trimmed
}

func medianOfSorted(sorted []float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}

// medianAndMAD returns the median and the median absolute deviation of the
// window. Both calculations operate on private copies.
func medianAndMAD(values []float64) (median float64, mad float64) {
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	median = medianOfSorted(sorted)

	deviations := make([]float64, len(sorted))
	for i, value := range sorted {
		deviations[i] = math.Abs(value - median)
	}
	sort.Float64s(deviations)
	mad = medianOfSorted(deviations)
	return median, mad
}

func boundsReason(value float64, bounds ValueBounds) string {
	switch {
	case bounds.HasLower && bounds.HasUpper:
		return fmt.Sprintf("value %g is outside closed absolute bounds [%g, %g]", value, bounds.Lower, bounds.Upper)
	case bounds.HasLower:
		return fmt.Sprintf("value %g is below closed absolute lower bound %g", value, bounds.Lower)
	default:
		return fmt.Sprintf("value %g is above closed absolute upper bound %g", value, bounds.Upper)
	}
}

// evaluateLocked applies the mutually exclusive decision paths. The caller
// must hold q.mu. It never mutates state.
func (q *ConfigValueQuarantine) evaluateLocked(record *keyRecord, value float64) (path string, quarantined bool, reason string) {
	bounds := record.bounds
	if bounds.HasLower || bounds.HasUpper {
		// Bounds are a closed interval: touching either limit passes.
		if (bounds.HasLower && value < bounds.Lower) || (bounds.HasUpper && value > bounds.Upper) {
			return PathBounds, true, boundsReason(value, bounds)
		}
		// Lifecycle compatibility for keys whose bounds were declared on a fresh
		// key before the baseline started: once the window is warm, a dispersion
		// extreme that stays inside the closed interval is still isolated by the
		// MAD guard. Keys whose bounds are declared after warm-up stay on the
		// strict closed-interval path only.
		if record.boundsFirst && len(record.baseline) >= q.cfg.minBaselineSamples() {
			median, mad := medianAndMAD(record.baseline)
			threshold := q.cfg.madThresholdFactor() * q.cfg.madScaleFactor() * mad
			if math.Abs(value-median) > threshold {
				return PathMAD, true, fmt.Sprintf(
					"bounds-first warm guard: value %g is inside closed bounds but deviates %g from median %g beyond 3*%.4f*MAD(%g)=%g",
					value, math.Abs(value-median), median, q.cfg.madScaleFactor(), mad, threshold,
				)
			}
		}
		return PathBounds, false, ""
	}

	if len(record.baseline) < q.cfg.minBaselineSamples() {
		// Too few published samples for dispersion statistics; accept and seed.
		return PathShortBaseline, false, ""
	}

	median, mad := medianAndMAD(record.baseline)
	threshold := q.cfg.madThresholdFactor() * q.cfg.madScaleFactor() * mad
	deviation := math.Abs(value - median)
	if deviation > threshold {
		return PathMAD, true, fmt.Sprintf(
			"value %g deviates %g from median %g; deviation exceeds 3*%.4f*MAD(%g)=%g",
			value, deviation, median, q.cfg.madScaleFactor(), mad, threshold,
		)
	}
	return PathMAD, false, ""
}

func (q *ConfigValueQuarantine) newSheetIDLocked() string {
	q.nextID++
	return fmt.Sprintf("q-%d", q.nextID)
}

// findSheetLocked locates a sheet and its owning key record by globally unique ID.
// The caller must hold q.mu.
func (q *ConfigValueQuarantine) findSheetLocked(quarantineID string) (*keyRecord, *ValueQuarantine) {
	for _, record := range q.keys {
		for i := range record.sheets {
			if record.sheets[i].ID == quarantineID {
				return record, &record.sheets[i]
			}
		}
	}
	return nil, nil
}

// RegisterKey registers one configuration key with an empty baseline.
func (q *ConfigValueQuarantine) RegisterKey(key string) (KeyState, error) {
	if strings.TrimSpace(key) == "" {
		return KeyState{}, ErrInvalidKey
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	if _, exists := q.keys[key]; exists {
		return KeyState{}, ErrKeyExists
	}

	record := &keyRecord{
		key:       key,
		updatedAt: q.clockLocked(),
		baseline:  []float64{},
		sheets:    []ValueQuarantine{},
	}
	q.keys[key] = record
	return keyStateOf(record), nil
}

// DeclareBounds replaces the absolute bounds of one key. A zero ValueBounds
// revokes the bounds and returns the key to the dispersion path. Existing
// quarantine sheets keep the Path/Reason captured under the previous bounds.
func (q *ConfigValueQuarantine) DeclareBounds(key string, bounds ValueBounds) (KeyState, error) {
	if bounds.HasLower && bounds.HasUpper && bounds.Lower > bounds.Upper {
		return KeyState{}, ErrInvalidBounds
	}
	if (bounds.HasLower && !isFiniteNumber(bounds.Lower)) || (bounds.HasUpper && !isFiniteNumber(bounds.Upper)) {
		return KeyState{}, ErrInvalidBounds
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	record, ok := q.keys[key]
	if !ok {
		return KeyState{}, ErrKeyNotFound
	}

	if !record.boundsFirst && len(record.baseline) == 0 && !record.hasCurrent {
		record.boundsFirst = true
	}
	record.bounds = bounds
	record.updatedAt = q.clockLocked()
	return keyStateOf(record), nil
}

// SubmitCandidate decides whether one candidate value may be published.
// Validation failures return an error without touching any account.
func (q *ConfigValueQuarantine) SubmitCandidate(key string, value float64, digest string) (CandidateResult, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	record, ok := q.keys[key]
	if !ok {
		return CandidateResult{}, ErrKeyNotFound
	}
	if strings.TrimSpace(digest) == "" {
		return CandidateResult{}, ErrInvalidDigest
	}
	if !isFiniteNumber(value) {
		return CandidateResult{}, ErrInvalidValue
	}

	now := q.clockLocked()

	// Reuse the same outstanding sheet for the same key and digest. A rejected
	// or expired sheet is terminal and must never be reused: the candidate is
	// re-judged and a fresh sheet is created below.
	for i := range record.sheets {
		sheet := &record.sheets[i]
		if sheet.Digest == digest && sheetIsOutstanding(sheet.State) {
			return CandidateResult{
				Key:           key,
				Value:         value,
				Digest:        digest,
				Decision:      DecisionQuarantined,
				Path:          sheet.Path,
				QuarantineID:  sheet.ID,
				Reason:        sheet.Reason,
				CurrentValue:  record.currentValue,
				BaselineCount: len(record.baseline),
			}, nil
		}
	}

	path, quarantined, reason := q.evaluateLocked(record, value)
	if !quarantined {
		// A direct pass commits immediately: current value and rolling baseline
		// are replaced together under the lock.
		record.currentValue = value
		record.hasCurrent = true
		record.baseline = appendBaseline(record.baseline, value, q.cfg.baselineWindow())
		record.updatedAt = now
		return CandidateResult{
			Key:           key,
			Value:         value,
			Digest:        digest,
			Decision:      DecisionPassed,
			Path:          path,
			Reason:        reason,
			CurrentValue:  value,
			BaselineCount: len(record.baseline),
		}, nil
	}

	if outstandingSheetCount(record) >= q.cfg.maxPendingPerKey() {
		return CandidateResult{}, ErrQuarantineLimit
	}

	sheet := ValueQuarantine{
		ID:        q.newSheetIDLocked(),
		Key:       key,
		Digest:    digest,
		Value:     value,
		Path:      path,
		Reason:    reason,
		State:     QuarantinePending,
		CreatedAt: now,
		ExpiresAt: now.Add(q.cfg.quarantineTTL()),
	}
	record.sheets = append(record.sheets, sheet)
	record.updatedAt = now

	return CandidateResult{
		Key:           key,
		Value:         value,
		Digest:        digest,
		Decision:      DecisionQuarantined,
		Path:          path,
		QuarantineID:  sheet.ID,
		Reason:        reason,
		CurrentValue:  record.currentValue,
		BaselineCount: len(record.baseline),
	}, nil
}

// Baseline returns a copy of the rolling baseline plus its statistics.
func (q *ConfigValueQuarantine) Baseline(key string) (Baseline, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	record, ok := q.keys[key]
	if !ok {
		return Baseline{}, ErrKeyNotFound
	}

	values := append([]float64(nil), record.baseline...)
	median, mad := medianAndMAD(values)
	return Baseline{
		Key:       key,
		Values:    values,
		Count:     len(values),
		Median:    median,
		MAD:       mad,
		UpdatedAt: record.updatedAt,
	}, nil
}

// KeyState returns a copy of one key state.
func (q *ConfigValueQuarantine) KeyState(key string) (KeyState, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()

	record, ok := q.keys[key]
	if !ok {
		return KeyState{}, false
	}
	return keyStateOf(record), true
}

// ListQuarantines returns copies of the quarantine sheets of one key in
// creation order, including terminal sheets.
func (q *ConfigValueQuarantine) ListQuarantines(key string) []ValueQuarantine {
	q.mu.Lock()
	defer q.mu.Unlock()

	record, ok := q.keys[key]
	if !ok {
		return nil
	}
	sheets := make([]ValueQuarantine, len(record.sheets))
	copy(sheets, record.sheets)
	return sheets
}

// ReleaseQuarantine reports the release/publish outcome of a sheet. On publish
// success the value captured on the sheet is committed to the current value and
// the baseline atomically; the decision is not re-run even if the key's bounds
// or current value changed while the sheet was outstanding. A failed publish
// leaves the sheet approved-but-unpublished and keeps accounts untouched.
func (q *ConfigValueQuarantine) ReleaseQuarantine(quarantineID string, publishSucceeded bool) (ValueQuarantine, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	record, sheet := q.findSheetLocked(quarantineID)
	if sheet == nil {
		return ValueQuarantine{}, ErrQuarantineNotFound
	}

	switch sheet.State {
	case QuarantineRejected, QuarantineExpired:
		return ValueQuarantine{}, ErrQuarantineState
	case QuarantineReleased:
		// Idempotent replay of an already published sheet must not append twice.
		return *sheet, nil
	}

	now := q.clockLocked()
	if publishSucceeded {
		sheet.State = QuarantineReleased
		sheet.Published = true
		sheet.ReleasedAt = now

		record.currentValue = sheet.Value
		record.hasCurrent = true
		record.baseline = appendBaseline(record.baseline, sheet.Value, q.cfg.baselineWindow())
		record.updatedAt = now
	} else {
		sheet.State = QuarantineApproved
		sheet.Published = false
		sheet.ReleasedAt = now
		record.updatedAt = now
	}

	return *sheet, nil
}

// RejectQuarantine rejects a pending sheet without touching the baseline.
func (q *ConfigValueQuarantine) RejectQuarantine(quarantineID, reason string) (ValueQuarantine, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	_, sheet := q.findSheetLocked(quarantineID)
	if sheet == nil {
		return ValueQuarantine{}, ErrQuarantineNotFound
	}
	if sheet.State != QuarantinePending {
		return ValueQuarantine{}, ErrQuarantineState
	}

	sheet.State = QuarantineRejected
	sheet.Reason = reason
	return *sheet, nil
}

// ExpireQuarantines marks pending sheets whose deadline has been reached as
// expired. Approved and terminal sheets are untouched.
func (q *ConfigValueQuarantine) ExpireQuarantines(now time.Time) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	expired := 0
	for _, record := range q.keys {
		for i := range record.sheets {
			sheet := &record.sheets[i]
			if sheet.State == QuarantinePending && !sheet.ExpiresAt.After(now) {
				sheet.State = QuarantineExpired
				expired++
			}
		}
	}
	return expired, nil
}

// Snapshot serialises a consistent point-in-time view of keys, bounds, baseline
// windows, current values and all quarantine sheets. The lock is held for the
// whole marshal so readers can never observe a half-updated baseline.
func (q *ConfigValueQuarantine) Snapshot() ([]byte, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	payload := snapshotPayload{
		Version: snapshotFormatVersion,
		NextID:  q.nextID,
		Keys:    make([]keySnapshot, 0, len(q.keys)),
	}

	keys := make([]string, 0, len(q.keys))
	for key := range q.keys {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		record := q.keys[key]
		keyData := keySnapshot{
			Key:          record.key,
			Bounds:       record.bounds,
			BoundsFirst:  record.boundsFirst,
			HasCurrent:   record.hasCurrent,
			CurrentValue: record.currentValue,
			UpdatedAt:    record.updatedAt,
			Baseline:     append([]float64(nil), record.baseline...),
			Sheets:       make([]ValueQuarantine, len(record.sheets)),
		}
		copy(keyData.Sheets, record.sheets)
		payload.Keys = append(payload.Keys, keyData)
	}

	return json.Marshal(payload)
}

// Restore replaces the quarantine content with a snapshot payload. The payload
// is fully decoded and validated before any live state is touched, so a corrupt
// snapshot returns ErrBadSnapshot and leaves the current content unchanged.
func (q *ConfigValueQuarantine) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}

	restored := make(map[string]*keyRecord, len(payload.Keys))
	seenSheetIDs := make(map[string]struct{})
	for _, keyData := range payload.Keys {
		if strings.TrimSpace(keyData.Key) == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := restored[keyData.Key]; duplicate {
			return ErrBadSnapshot
		}

		bounds := keyData.Bounds
		if bounds.HasLower && bounds.HasUpper && bounds.Lower > bounds.Upper {
			return ErrBadSnapshot
		}
		if (bounds.HasLower && !isFiniteNumber(bounds.Lower)) || (bounds.HasUpper && !isFiniteNumber(bounds.Upper)) {
			return ErrBadSnapshot
		}

		baseline := append([]float64(nil), keyData.Baseline...)
		for _, value := range baseline {
			if !isFiniteNumber(value) {
				return ErrBadSnapshot
			}
		}
		if len(baseline) > q.cfg.baselineWindow() {
			return ErrBadSnapshot
		}

		sheets := make([]ValueQuarantine, len(keyData.Sheets))
		for i, sheet := range keyData.Sheets {
			if sheet.ID == "" || sheet.Key != keyData.Key || !validQuarantineState(sheet.State) {
				return ErrBadSnapshot
			}
			if !isFiniteNumber(sheet.Value) {
				return ErrBadSnapshot
			}
			if _, duplicate := seenSheetIDs[sheet.ID]; duplicate {
				return ErrBadSnapshot
			}
			seenSheetIDs[sheet.ID] = struct{}{}
			sheets[i] = sheet
		}

		restored[keyData.Key] = &keyRecord{
			key:          keyData.Key,
			bounds:       bounds,
			boundsFirst:  keyData.BoundsFirst,
			hasCurrent:   keyData.HasCurrent,
			currentValue: keyData.CurrentValue,
			updatedAt:    keyData.UpdatedAt,
			baseline:     baseline,
			sheets:       sheets,
		}
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	q.keys = restored
	q.nextID = payload.NextID
	return nil
}

func validQuarantineState(state string) bool {
	switch state {
	case QuarantinePending, QuarantineApproved, QuarantineReleased, QuarantineRejected, QuarantineExpired:
		return true
	default:
		return false
	}
}
