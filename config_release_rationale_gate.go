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
	ErrInvalidRelease        = errors.New("invalid release id")
	ErrReleaseExists         = errors.New("release already prepared")
	ErrReleaseNotFound       = errors.New("release not found")
	ErrEmptyCandidate        = errors.New("candidate config is empty")
	ErrInvalidConfigKey      = errors.New("invalid config key")
	ErrConfigKeyNotFound     = errors.New("config key not found")
	ErrDiffLimit             = errors.New("config diff key limit reached")
	ErrEntryLimit            = errors.New("rationale entry limit reached")
	ErrInvalidEntry          = errors.New("invalid rationale entry")
	ErrRationaleNotSubmitted = errors.New("rationale not submitted")
	ErrRationaleJudged       = errors.New("rationale already judged")
	ErrNoVerdict             = errors.New("no verdict for release")
	ErrBadSnapshot           = errors.New("malformed rationale snapshot")
)

// Change types used by diffs and rationale entries.
const (
	ChangeTypeAdded   = "added"
	ChangeTypeRemoved = "removed"
	ChangeTypeChanged = "changed"
)

// Release states.
const (
	ReleaseStateDraft     = "draft"
	ReleaseStateSubmitted = "submitted"
	ReleaseStateJudged    = "judged"
)

// Verdict codes.
const (
	VerdictCodePassed        = "passed"
	VerdictCodeMissingKeys   = "missing_keys"
	VerdictCodeExtraKeys     = "extra_keys"
	VerdictCodeValueMismatch = "value_mismatch"
	VerdictCodeDuplicate     = "duplicate_entry"
)

const (
	maxEntriesBudget  = 200
	maxDiffKeysBudget = 200
)

// GateConfig carries the release gate budgets.
type GateConfig struct {
	MaxEntries  int
	MaxDiffKeys int
}

// RationaleEntry is one declared impact of a release.
type RationaleEntry struct {
	Key        string
	ChangeType string
	Before     string
	After      string
	Impact     string
}

// ConfigDiff is one key-level difference between candidate and running config.
type ConfigDiff struct {
	Key        string
	ChangeType string
	Before     string
	After      string
}

// Release is a prepared configuration release.
type Release struct {
	ReleaseID string
	State     string
	Candidate map[string]string
	CreatedAt time.Time
}

// DiffReport is the live key-level diff summary of a release.
type DiffReport struct {
	ReleaseID  string
	Keys       []string
	Count      int
	Empty      bool
	ComputedAt time.Time
}

// Rationale is the submitted release note of one release.
type Rationale struct {
	ReleaseID   string
	State       string
	Entries     []RationaleEntry
	SubmittedAt time.Time
}

// GateVerdict is the single conclusion of one rationale judgement.
type GateVerdict struct {
	ReleaseID   string
	Passed      bool
	Code        string
	Missing     []string
	Extra       []string
	Mismatched  []string
	Duplicates  []string
	EvaluatedAt time.Time
}

type releaseRecord struct {
	release    Release
	rationale  Rationale
	verdict    GateVerdict
	hasVerdict bool
}

type snapshotRelease struct {
	Release    Release     `json:"release"`
	Rationale  Rationale   `json:"rationale"`
	Verdict    GateVerdict `json:"verdict"`
	HasVerdict bool        `json:"has_verdict"`
}

type gateSnapshot struct {
	Config   map[string]string `json:"config"`
	Releases []snapshotRelease `json:"releases"`
}

// ConfigReleaseRationaleGate owns the running config and release rationales.
type ConfigReleaseRationaleGate struct {
	mu       sync.RWMutex
	cfg      GateConfig
	now      time.Time
	config   map[string]string
	releases map[string]*releaseRecord
}

// NewConfigReleaseRationaleGate builds an empty gate with the given budgets.
func NewConfigReleaseRationaleGate(cfg GateConfig) *ConfigReleaseRationaleGate {
	return &ConfigReleaseRationaleGate{
		cfg:      cfg,
		config:   make(map[string]string),
		releases: make(map[string]*releaseRecord),
	}
}

// Config returns the budgets the gate was built with.
func (g *ConfigReleaseRationaleGate) Config() GateConfig {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.cfg
}

// SetNow moves the gate clock used for timestamps.
func (g *ConfigReleaseRationaleGate) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// SetConfig writes one key of the running configuration.
func (g *ConfigReleaseRationaleGate) SetConfig(key, value string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(key) == "" {
		return ErrInvalidConfigKey
	}
	g.ensureConfigLocked()
	g.config[key] = value
	return nil
}

// DeleteConfig removes one key from the running configuration.
func (g *ConfigReleaseRationaleGate) DeleteConfig(key string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(key) == "" {
		return ErrInvalidConfigKey
	}
	g.ensureConfigLocked()
	if _, ok := g.config[key]; !ok {
		return ErrConfigKeyNotFound
	}
	delete(g.config, key)
	return nil
}

// CurrentConfig returns a copy of the running configuration.
func (g *ConfigReleaseRationaleGate) CurrentConfig() map[string]string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return cloneStringMap(g.config)
}

// PrepareRelease records a candidate configuration for one release.
func (g *ConfigReleaseRationaleGate) PrepareRelease(releaseID string, candidate map[string]string) (Release, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(releaseID) == "" {
		return Release{}, ErrInvalidRelease
	}
	if len(candidate) == 0 {
		return Release{}, ErrEmptyCandidate
	}
	g.ensureReleasesLocked()
	if _, ok := g.releases[releaseID]; ok {
		return Release{}, ErrReleaseExists
	}

	record := &releaseRecord{
		release: Release{
			ReleaseID: releaseID,
			State:     ReleaseStateDraft,
			Candidate: cloneStringMap(candidate),
			CreatedAt: g.now,
		},
		rationale: Rationale{
			ReleaseID: releaseID,
			State:     ReleaseStateDraft,
		},
	}
	g.releases[releaseID] = record
	return cloneRelease(record.release), nil
}

// ListDiffKeys returns the live key-level diff of one release.
func (g *ConfigReleaseRationaleGate) ListDiffKeys(releaseID string) ([]ConfigDiff, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	record, ok := g.releases[releaseID]
	if !ok {
		return nil, ErrReleaseNotFound
	}
	return g.liveDiffsLocked(record.release.Candidate)
}

// RebuildDiff recomputes the live diff summary of one release.
func (g *ConfigReleaseRationaleGate) RebuildDiff(releaseID string) (DiffReport, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	record, ok := g.releases[releaseID]
	if !ok {
		return DiffReport{}, ErrReleaseNotFound
	}
	diffs, err := g.liveDiffsLocked(record.release.Candidate)
	if err != nil {
		return DiffReport{}, err
	}
	keys := make([]string, len(diffs))
	for i := range diffs {
		keys[i] = diffs[i].Key
	}
	return DiffReport{
		ReleaseID:  releaseID,
		Keys:       keys,
		Count:      len(keys),
		Empty:      len(keys) == 0,
		ComputedAt: g.now,
	}, nil
}

// RegisterRationale stores the release note of one release.
func (g *ConfigReleaseRationaleGate) RegisterRationale(releaseID string, entries []RationaleEntry) (Rationale, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.releases[releaseID]
	if !ok {
		return Rationale{}, ErrReleaseNotFound
	}
	if record.rationale.State == ReleaseStateJudged || record.hasVerdict {
		return Rationale{}, ErrRationaleJudged
	}
	if len(entries) > g.entriesLimit() {
		return Rationale{}, ErrEntryLimit
	}
	for _, entry := range entries {
		if err := validateRationaleEntry(entry); err != nil {
			return Rationale{}, err
		}
	}

	record.rationale = Rationale{
		ReleaseID:   releaseID,
		State:       ReleaseStateSubmitted,
		Entries:     cloneRationaleEntries(entries),
		SubmittedAt: g.now,
	}
	record.release.State = ReleaseStateSubmitted
	record.verdict = GateVerdict{}
	record.hasVerdict = false
	return cloneRationale(record.rationale), nil
}

// Judge compares the registered rationale with the live diff.
func (g *ConfigReleaseRationaleGate) Judge(releaseID string) (GateVerdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.releases[releaseID]
	if !ok {
		return GateVerdict{}, ErrReleaseNotFound
	}
	if record.rationale.State == ReleaseStateJudged || record.hasVerdict {
		return GateVerdict{}, ErrRationaleJudged
	}
	if record.rationale.State != ReleaseStateSubmitted {
		return GateVerdict{}, ErrRationaleNotSubmitted
	}

	diffs, err := g.liveDiffsLocked(record.release.Candidate)
	if err != nil {
		return GateVerdict{}, err
	}
	verdict := buildVerdict(releaseID, diffs, record.rationale.Entries, g.now)
	g.storeVerdictLocked(record, verdict)
	return cloneVerdict(verdict), nil
}

// RetryVerdict rejudges a release against the current live diff.
func (g *ConfigReleaseRationaleGate) RetryVerdict(releaseID string) (GateVerdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.releases[releaseID]
	if !ok {
		return GateVerdict{}, ErrReleaseNotFound
	}
	if !record.hasVerdict {
		return GateVerdict{}, ErrNoVerdict
	}

	diffs, err := g.liveDiffsLocked(record.release.Candidate)
	if err != nil {
		return GateVerdict{}, err
	}
	verdict := buildVerdict(releaseID, diffs, record.rationale.Entries, g.now)
	g.storeVerdictLocked(record, verdict)
	return cloneVerdict(verdict), nil
}

// Verdict returns the stored verdict of one release.
func (g *ConfigReleaseRationaleGate) Verdict(releaseID string) (GateVerdict, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	record, ok := g.releases[releaseID]
	if !ok || !record.hasVerdict {
		return GateVerdict{}, false
	}
	return cloneVerdict(record.verdict), true
}

// WithdrawRationale returns a release to draft and clears its verdict.
func (g *ConfigReleaseRationaleGate) WithdrawRationale(releaseID string) (Rationale, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.releases[releaseID]
	if !ok {
		return Rationale{}, ErrReleaseNotFound
	}
	if record.rationale.State != ReleaseStateSubmitted && record.rationale.State != ReleaseStateJudged {
		return Rationale{}, ErrRationaleNotSubmitted
	}

	record.rationale = Rationale{
		ReleaseID: releaseID,
		State:     ReleaseStateDraft,
	}
	record.release.State = ReleaseStateDraft
	record.verdict = GateVerdict{}
	record.hasVerdict = false
	return cloneRationale(record.rationale), nil
}

// Snapshot serialises the gate for recovery.
func (g *ConfigReleaseRationaleGate) Snapshot() ([]byte, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	ids := make([]string, 0, len(g.releases))
	for id := range g.releases {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	snapshot := gateSnapshot{
		Config:   cloneStringMap(g.config),
		Releases: make([]snapshotRelease, 0, len(ids)),
	}
	for _, id := range ids {
		record := g.releases[id]
		snapshot.Releases = append(snapshot.Releases, snapshotRelease{
			Release:    cloneRelease(record.release),
			Rationale:  cloneRationale(record.rationale),
			Verdict:    cloneVerdict(record.verdict),
			HasVerdict: record.hasVerdict,
		})
	}
	return json.Marshal(snapshot)
}

// Restore replaces the gate content with a snapshot payload.
func (g *ConfigReleaseRationaleGate) Restore(data []byte) error {
	var payload struct {
		Config   *map[string]string `json:"config"`
		Releases *[]snapshotRelease `json:"releases"`
	}
	if err := json.Unmarshal(data, &payload); err != nil || payload.Config == nil || payload.Releases == nil {
		return ErrBadSnapshot
	}

	config := cloneStringMap(*payload.Config)
	for key := range config {
		if strings.TrimSpace(key) == "" {
			return ErrBadSnapshot
		}
	}
	releases := make(map[string]*releaseRecord, len(*payload.Releases))
	for _, snapshotRecord := range *payload.Releases {
		record, ok := restoreRecord(snapshotRecord)
		if !ok {
			return ErrBadSnapshot
		}
		if _, duplicate := releases[record.release.ReleaseID]; duplicate {
			return ErrBadSnapshot
		}
		releases[record.release.ReleaseID] = record
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.config = config
	g.releases = releases
	return nil
}

func (g *ConfigReleaseRationaleGate) ensureConfigLocked() {
	if g.config == nil {
		g.config = make(map[string]string)
	}
}

func (g *ConfigReleaseRationaleGate) ensureReleasesLocked() {
	if g.releases == nil {
		g.releases = make(map[string]*releaseRecord)
	}
}

func (g *ConfigReleaseRationaleGate) entriesLimit() int {
	limit := g.cfg.MaxEntries
	if limit < 0 {
		limit = 0
	}
	if limit > maxEntriesBudget {
		limit = maxEntriesBudget
	}
	return limit
}

func (g *ConfigReleaseRationaleGate) diffLimit() int {
	limit := g.cfg.MaxDiffKeys
	if limit < 0 {
		limit = 0
	}
	if limit > maxDiffKeysBudget {
		limit = maxDiffKeysBudget
	}
	return limit
}

func (g *ConfigReleaseRationaleGate) liveDiffsLocked(candidate map[string]string) ([]ConfigDiff, error) {
	keys := make(map[string]struct{}, len(g.config)+len(candidate))
	for key := range g.config {
		keys[key] = struct{}{}
	}
	for key := range candidate {
		keys[key] = struct{}{}
	}
	sortedKeys := make([]string, 0, len(keys))
	for key := range keys {
		sortedKeys = append(sortedKeys, key)
	}
	sort.Strings(sortedKeys)

	diffs := make([]ConfigDiff, 0, len(sortedKeys))
	for _, key := range sortedKeys {
		currentValue, inCurrent := g.config[key]
		candidateValue, inCandidate := candidate[key]
		switch {
		case inCurrent && !inCandidate:
			diffs = append(diffs, ConfigDiff{
				Key:        key,
				ChangeType: ChangeTypeRemoved,
				Before:     currentValue,
				After:      "",
			})
		case !inCurrent && inCandidate:
			diffs = append(diffs, ConfigDiff{
				Key:        key,
				ChangeType: ChangeTypeAdded,
				Before:     "",
				After:      candidateValue,
			})
		case currentValue != candidateValue:
			diffs = append(diffs, ConfigDiff{
				Key:        key,
				ChangeType: ChangeTypeChanged,
				Before:     currentValue,
				After:      candidateValue,
			})
		}
	}
	if len(diffs) > g.diffLimit() {
		return nil, ErrDiffLimit
	}
	return diffs, nil
}

func (g *ConfigReleaseRationaleGate) storeVerdictLocked(record *releaseRecord, verdict GateVerdict) {
	record.verdict = cloneVerdict(verdict)
	record.hasVerdict = true
	record.rationale.State = ReleaseStateJudged
	record.release.State = ReleaseStateJudged
}

func validateRationaleEntry(entry RationaleEntry) error {
	if strings.TrimSpace(entry.Key) == "" {
		return ErrInvalidEntry
	}
	switch entry.ChangeType {
	case ChangeTypeAdded, ChangeTypeRemoved, ChangeTypeChanged:
	default:
		return ErrInvalidEntry
	}
	if strings.TrimSpace(entry.Impact) == "" {
		return ErrInvalidEntry
	}
	return nil
}

func buildVerdict(releaseID string, diffs []ConfigDiff, entries []RationaleEntry, evaluatedAt time.Time) GateVerdict {
	diffByKey := make(map[string]ConfigDiff, len(diffs))
	for _, diff := range diffs {
		diffByKey[diff.Key] = diff
	}

	entryByKey := make(map[string]RationaleEntry, len(entries))
	duplicates := make(map[string]struct{})
	for _, entry := range entries {
		if _, ok := entryByKey[entry.Key]; ok {
			duplicates[entry.Key] = struct{}{}
			continue
		}
		entryByKey[entry.Key] = entry
	}

	missing := make([]string, 0)
	for key := range diffByKey {
		if _, ok := entryByKey[key]; !ok {
			missing = append(missing, key)
		}
	}
	extra := make([]string, 0)
	for key := range entryByKey {
		if _, ok := diffByKey[key]; !ok {
			extra = append(extra, key)
		}
	}
	mismatched := make([]string, 0)
	for key, diff := range diffByKey {
		entry, ok := entryByKey[key]
		if !ok {
			continue
		}
		if _, duplicate := duplicates[key]; duplicate {
			continue
		}
		if entry.ChangeType != diff.ChangeType || entry.Before != diff.Before || entry.After != diff.After {
			mismatched = append(mismatched, key)
		}
	}

	duplicateKeys := make([]string, 0, len(duplicates))
	for key := range duplicates {
		duplicateKeys = append(duplicateKeys, key)
	}
	sort.Strings(missing)
	sort.Strings(extra)
	sort.Strings(mismatched)
	sort.Strings(duplicateKeys)

	verdict := GateVerdict{
		ReleaseID:   releaseID,
		Missing:     missing,
		Extra:       extra,
		Mismatched:  mismatched,
		Duplicates:  duplicateKeys,
		EvaluatedAt: evaluatedAt,
	}
	switch {
	case len(duplicateKeys) > 0:
		verdict.Code = VerdictCodeDuplicate
	case len(missing) > 0:
		verdict.Code = VerdictCodeMissingKeys
	case len(extra) > 0:
		verdict.Code = VerdictCodeExtraKeys
	case len(mismatched) > 0:
		verdict.Code = VerdictCodeValueMismatch
	default:
		verdict.Passed = true
		verdict.Code = VerdictCodePassed
	}
	return verdict
}

func restoreRecord(snapshotRecord snapshotRelease) (*releaseRecord, bool) {
	release := snapshotRecord.Release
	if strings.TrimSpace(release.ReleaseID) == "" || len(release.Candidate) == 0 || !validReleaseState(release.State) {
		return nil, false
	}
	rationale := snapshotRecord.Rationale
	if rationale.ReleaseID != release.ReleaseID || !validReleaseState(rationale.State) || len(rationale.Entries) > maxEntriesBudget {
		return nil, false
	}
	for _, entry := range rationale.Entries {
		if validateRationaleEntry(entry) != nil {
			return nil, false
		}
	}

	record := &releaseRecord{
		release: Release{
			ReleaseID: release.ReleaseID,
			State:     release.State,
			Candidate: cloneStringMap(release.Candidate),
			CreatedAt: release.CreatedAt,
		},
		rationale: Rationale{
			ReleaseID:   rationale.ReleaseID,
			State:       rationale.State,
			Entries:     cloneRationaleEntries(rationale.Entries),
			SubmittedAt: rationale.SubmittedAt,
		},
		verdict:    cloneVerdict(snapshotRecord.Verdict),
		hasVerdict: snapshotRecord.HasVerdict,
	}

	if record.hasVerdict {
		if !validVerdict(record.verdict) || record.verdict.ReleaseID != release.ReleaseID ||
			record.release.State != ReleaseStateJudged || record.rationale.State != ReleaseStateJudged {
			return nil, false
		}
	} else {
		if record.rationale.State == ReleaseStateJudged || record.release.State == ReleaseStateJudged {
			return nil, false
		}
		if record.rationale.State == ReleaseStateSubmitted && record.release.State != ReleaseStateSubmitted {
			return nil, false
		}
	}
	return record, true
}

func validReleaseState(state string) bool {
	switch state {
	case ReleaseStateDraft, ReleaseStateSubmitted, ReleaseStateJudged:
		return true
	default:
		return false
	}
}

func validVerdict(verdict GateVerdict) bool {
	if verdict.ReleaseID == "" {
		return false
	}
	switch verdict.Code {
	case VerdictCodePassed:
		return verdict.Passed
	case VerdictCodeMissingKeys, VerdictCodeExtraKeys, VerdictCodeValueMismatch, VerdictCodeDuplicate:
		return !verdict.Passed
	default:
		return false
	}
}

func cloneStringMap(src map[string]string) map[string]string {
	dst := make(map[string]string, len(src))
	for key, value := range src {
		dst[key] = value
	}
	return dst
}

func cloneRationaleEntries(entries []RationaleEntry) []RationaleEntry {
	dst := make([]RationaleEntry, len(entries))
	copy(dst, entries)
	return dst
}

func cloneRelease(release Release) Release {
	release.Candidate = cloneStringMap(release.Candidate)
	return release
}

func cloneRationale(rationale Rationale) Rationale {
	rationale.Entries = cloneRationaleEntries(rationale.Entries)
	return rationale
}

func cloneVerdict(verdict GateVerdict) GateVerdict {
	verdict.Missing = cloneStrings(verdict.Missing)
	verdict.Extra = cloneStrings(verdict.Extra)
	verdict.Mismatched = cloneStrings(verdict.Mismatched)
	verdict.Duplicates = cloneStrings(verdict.Duplicates)
	return verdict
}

func cloneStrings(src []string) []string {
	dst := make([]string, len(src))
	copy(dst, src)
	return dst
}
