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
	errNotImplemented = errors.New("not implemented")

	ErrInvalidAssetID        = errors.New("invalid asset id")
	ErrInvalidDerivedID      = errors.New("invalid derived file id")
	ErrAssetNotFound         = errors.New("asset not found")
	ErrDerivedNotFound       = errors.New("derived file not found")
	ErrDerivedExists         = errors.New("derived file already registered")
	ErrDerivedLimit          = errors.New("derived file limit reached")
	ErrInvalidWindow         = errors.New("invalid rights window")
	ErrWindowTooLong         = errors.New("rights window span too long")
	ErrWindowOverlap         = errors.New("rights window overlaps an existing window")
	ErrWindowLimit           = errors.New("rights window limit reached")
	ErrNoWindow              = errors.New("asset has no rights window")
	ErrAssetTakenDown        = errors.New("asset is taken down")
	ErrAlreadyTakenDown      = errors.New("asset is already taken down")
	ErrInvalidTakedownReason = errors.New("invalid takedown reason")
	ErrReasonTooLong         = errors.New("takedown reason too long")
	ErrEmptyBatch            = errors.New("empty takedown batch")
	ErrBadSnapshot           = errors.New("malformed rights snapshot")
)

// Asset distribution states.
const (
	AssetScheduled = "scheduled"
	AssetLive      = "live"
	AssetExpired   = "expired"
	AssetTakenDown = "taken_down"
)

// Distribution reasons.
const (
	ReasonLive       = "live"
	ReasonNotStarted = "not_started"
	ReasonExpired    = "expired"
	ReasonTakenDown  = "taken_down"
)

// RightsConfig carries the hard limits of the rights ledger.
type RightsConfig struct {
	MaxWindowsPerAsset int
	MaxWindowSpan      time.Duration
	MaxReasonLength    int
	MaxDerivedPerAsset int
}

// RightsWindow is one committed window version of an asset.
type RightsWindow struct {
	AssetID   string
	Version   int
	Start     time.Time
	End       time.Time
	CreatedAt time.Time
}

// RightsEvent is one append-only entry of the asset history.
type RightsEvent struct {
	AssetID string
	Kind    string
	Version int
	At      time.Time
	Detail  string
}

// Asset is the current rights state of one media asset.
type Asset struct {
	AssetID        string
	State          string
	CurrentVersion int
	TakedownReason string
	TakenDownAt    time.Time
}

// DerivedFile is a file derived from a media asset.
type DerivedFile struct {
	DerivedID     string
	SourceAssetID string
	CreatedAt     time.Time
}

// Distribution answers whether a file may be served at one instant.
type Distribution struct {
	AssetID       string
	DerivedID     string
	Distributable bool
	State         string
	Reason        string
	WindowVersion int
}

// BatchTakedownResult reports one batch takedown attempt.
type BatchTakedownResult struct {
	TakenDown []string
	Failed    []string
	Applied   int
}

// FileRightsWindow owns asset rights windows, takedowns and derived files.
type FileRightsWindow struct {
	mu              sync.RWMutex
	cfg             RightsConfig
	now             time.Time
	assets          map[string]*Asset
	windows         map[string][]RightsWindow
	events          map[string][]RightsEvent
	derived         map[string]*DerivedFile
	derivedBySource map[string][]string
}

const (
	rightsSnapshotFormat  = "gsb/batch54-go-app-file-06/rights-window-snapshot"
	rightsSnapshotVersion = 1
)

// Append-only history kinds recorded for each committed change.
const (
	rightsKindCreated  = "window_created"
	rightsKindExtended = "window_extended"
	rightsKindTakedown = "asset_taken_down"
)

// rightsSnapshot is the on-disk/on-wire envelope produced by Snapshot.
type rightsSnapshot struct {
	Format  string                    `json:"format"`
	Version int                       `json:"version"`
	Now     time.Time                 `json:"now"`
	Assets  []Asset                   `json:"assets"`
	Windows map[string][]RightsWindow `json:"windows"`
	Events  map[string][]RightsEvent  `json:"events"`
	Derived []DerivedFile             `json:"derived"`
}

// NewFileRightsWindow builds an empty rights ledger.
func NewFileRightsWindow(cfg RightsConfig) *FileRightsWindow {
	return &FileRightsWindow{
		cfg:             cfg,
		now:             time.Now().UTC(),
		assets:          make(map[string]*Asset),
		windows:         make(map[string][]RightsWindow),
		events:          make(map[string][]RightsEvent),
		derived:         make(map[string]*DerivedFile),
		derivedBySource: make(map[string][]string),
	}
}

// Config returns the ledger hard limits.
func (w *FileRightsWindow) Config() RightsConfig {
	return w.cfg
}

// SetNow moves the ledger clock used for event and takedown timestamps.
func (w *FileRightsWindow) SetNow(now time.Time) {
	w.mu.Lock()
	w.now = now
	w.mu.Unlock()
}

func isBlankIdentifier(id string) bool {
	return strings.TrimSpace(id) == ""
}

func validateTakedownReason(reason string, maxLength int) error {
	if strings.TrimSpace(reason) == "" {
		return ErrInvalidTakedownReason
	}
	if len(reason) > maxLength {
		return ErrReasonTooLong
	}
	return nil
}

// windowsOverlap reports whether two inclusive right-window intervals share
// at least one instant. Boundary instants are treated as covered, matching the
// boundary-sensitive precedence rule between windows and takedowns.
func windowsOverlap(start, end, otherStart, otherEnd time.Time) bool {
	return !start.After(otherEnd) && !end.Before(otherStart)
}

// decideDistribution evaluates one asset at one instant from committed state.
// The caller holds w.mu for the whole call, so the takedown marker and the
// window versions are read from one consistent critical section.
func decideDistribution(asset *Asset, windows []RightsWindow, assetID, derivedID string, at time.Time) Distribution {
	distribution := Distribution{AssetID: assetID, DerivedID: derivedID}

	hitVersion := 0
	for index := len(windows) - 1; index >= 0; index-- {
		window := windows[index]
		if !at.Before(window.Start) && !at.After(window.End) {
			hitVersion = window.Version
			break
		}
	}
	if hitVersion != 0 {
		distribution.WindowVersion = hitVersion
	}

	// A takedown marker always overrides every window conclusion and is final.
	if asset != nil && asset.State == AssetTakenDown {
		distribution.Distributable = false
		distribution.State = AssetTakenDown
		distribution.Reason = ReasonTakenDown
		return distribution
	}

	if hitVersion != 0 {
		distribution.Distributable = true
		distribution.State = AssetLive
		distribution.Reason = ReasonLive
		return distribution
	}

	earliestStart := time.Time{}
	for index, window := range windows {
		if index == 0 || window.Start.Before(earliestStart) {
			earliestStart = window.Start
		}
	}
	if len(windows) > 0 && at.Before(earliestStart) {
		distribution.State = AssetScheduled
		distribution.Reason = ReasonNotStarted
		return distribution
	}

	distribution.State = AssetExpired
	distribution.Reason = ReasonExpired
	return distribution
}

func (w *FileRightsWindow) appendEventLocked(event RightsEvent) {
	w.events[event.AssetID] = append(w.events[event.AssetID], event)
}

// CreateWindow registers a committed window version of an asset.
func (w *FileRightsWindow) CreateWindow(assetID string, start, end time.Time) (RightsWindow, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if isBlankIdentifier(assetID) {
		return RightsWindow{}, ErrInvalidAssetID
	}
	if !end.After(start) {
		return RightsWindow{}, ErrInvalidWindow
	}
	if span := end.Sub(start); span > w.cfg.MaxWindowSpan {
		return RightsWindow{}, ErrWindowTooLong
	}
	if asset := w.assets[assetID]; asset != nil && asset.State == AssetTakenDown {
		return RightsWindow{}, ErrAssetTakenDown
	}

	committed := w.windows[assetID]
	if len(committed) >= w.cfg.MaxWindowsPerAsset {
		return RightsWindow{}, ErrWindowLimit
	}
	for _, existing := range committed {
		if windowsOverlap(start, end, existing.Start, existing.End) {
			return RightsWindow{}, ErrWindowOverlap
		}
	}

	window := RightsWindow{
		AssetID:   assetID,
		Version:   len(committed) + 1,
		Start:     start,
		End:       end,
		CreatedAt: w.now,
	}
	w.windows[assetID] = append(committed, window)

	asset := w.assets[assetID]
	if asset == nil {
		asset = &Asset{AssetID: assetID}
		w.assets[assetID] = asset
	}
	asset.CurrentVersion = window.Version
	asset.State = decideDistribution(asset, w.windows[assetID], assetID, "", w.now).State

	w.appendEventLocked(RightsEvent{
		AssetID: assetID,
		Kind:    rightsKindCreated,
		Version: window.Version,
		At:      w.now,
	})
	return window, nil
}

// ExtendWindow commits a longer end for the latest window of an asset.
func (w *FileRightsWindow) ExtendWindow(assetID string, newEnd time.Time) (RightsWindow, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if isBlankIdentifier(assetID) {
		return RightsWindow{}, ErrInvalidAssetID
	}
	asset := w.assets[assetID]
	if asset == nil {
		return RightsWindow{}, ErrAssetNotFound
	}
	if asset.State == AssetTakenDown {
		return RightsWindow{}, ErrAssetTakenDown
	}

	committed := w.windows[assetID]
	if len(committed) == 0 {
		return RightsWindow{}, ErrNoWindow
	}
	last := committed[len(committed)-1]
	if !newEnd.After(last.End) {
		return RightsWindow{}, ErrInvalidWindow
	}
	if span := newEnd.Sub(last.Start); span > w.cfg.MaxWindowSpan {
		return RightsWindow{}, ErrWindowTooLong
	}

	window := RightsWindow{
		AssetID:   assetID,
		Version:   len(committed) + 1,
		Start:     last.Start,
		End:       newEnd,
		CreatedAt: w.now,
	}
	w.windows[assetID] = append(committed, window)

	asset.CurrentVersion = window.Version
	asset.State = decideDistribution(asset, w.windows[assetID], assetID, "", w.now).State

	w.appendEventLocked(RightsEvent{
		AssetID: assetID,
		Kind:    rightsKindExtended,
		Version: window.Version,
		At:      w.now,
		Detail:  newEnd.Format(time.RFC3339Nano),
	})
	return window, nil
}

// Takedown marks one asset permanently taken down. The state transition is
// committed inside a single critical section.
func (w *FileRightsWindow) Takedown(assetID, reason string) (Asset, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if isBlankIdentifier(assetID) {
		return Asset{}, ErrInvalidAssetID
	}
	if err := validateTakedownReason(reason, w.cfg.MaxReasonLength); err != nil {
		return Asset{}, err
	}
	asset := w.assets[assetID]
	if asset == nil {
		return Asset{}, ErrAssetNotFound
	}
	if asset.State == AssetTakenDown {
		return Asset{}, ErrAlreadyTakenDown
	}

	asset.State = AssetTakenDown
	asset.TakedownReason = reason
	asset.TakenDownAt = w.now

	w.appendEventLocked(RightsEvent{
		AssetID: assetID,
		Kind:    rightsKindTakedown,
		Version: asset.CurrentVersion,
		At:      w.now,
		Detail:  reason,
	})
	return *asset, nil
}

// BatchTakedown submits takedowns one asset at a time. Each submission commits
// independently; the first failure stops the walk so later identifiers are
// not marked by this request. Item-level outcomes are reported in the result.
func (w *FileRightsWindow) BatchTakedown(assetIDs []string, reason string) (BatchTakedownResult, error) {
	if len(assetIDs) == 0 {
		return BatchTakedownResult{}, ErrEmptyBatch
	}
	if err := validateTakedownReason(reason, w.cfg.MaxReasonLength); err != nil {
		return BatchTakedownResult{}, err
	}

	result := BatchTakedownResult{
		TakenDown: make([]string, 0, len(assetIDs)),
		Failed:    make([]string, 0),
	}
	for _, assetID := range assetIDs {
		if _, err := w.Takedown(assetID, reason); err != nil {
			result.Failed = append(result.Failed, assetID)
			return result, nil
		}
		result.TakenDown = append(result.TakenDown, assetID)
		result.Applied++
	}
	return result, nil
}

// Distributable reports whether an asset may be served at one instant.
func (w *FileRightsWindow) Distributable(assetID string, at time.Time) (Distribution, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	asset, ok := w.assets[assetID]
	if !ok {
		return Distribution{}, ErrAssetNotFound
	}
	return decideDistribution(asset, w.windows[assetID], assetID, "", at), nil
}

// RegisterDerived records a file derived from a media asset. The derived file
// never copies windows; availability is always read through its source.
func (w *FileRightsWindow) RegisterDerived(derivedID, sourceAssetID string) (DerivedFile, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if isBlankIdentifier(derivedID) {
		return DerivedFile{}, ErrInvalidDerivedID
	}
	source := w.assets[sourceAssetID]
	if source == nil {
		return DerivedFile{}, ErrAssetNotFound
	}
	if _, exists := w.derived[derivedID]; exists {
		return DerivedFile{}, ErrDerivedExists
	}
	if len(w.derivedBySource[sourceAssetID]) >= w.cfg.MaxDerivedPerAsset {
		return DerivedFile{}, ErrDerivedLimit
	}

	derived := DerivedFile{
		DerivedID:     derivedID,
		SourceAssetID: sourceAssetID,
		CreatedAt:     w.now,
	}
	w.derived[derivedID] = &derived
	w.derivedBySource[sourceAssetID] = append(w.derivedBySource[sourceAssetID], derivedID)
	return derived, nil
}

// DerivedDistributable reports derived file availability through its source at
// the same query instant, carrying the source identifier and hit version.
func (w *FileRightsWindow) DerivedDistributable(derivedID string, at time.Time) (Distribution, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	derived, ok := w.derived[derivedID]
	if !ok {
		return Distribution{}, ErrDerivedNotFound
	}
	source := w.assets[derived.SourceAssetID]
	if source == nil {
		return Distribution{}, ErrAssetNotFound
	}
	return decideDistribution(source, w.windows[derived.SourceAssetID], derived.SourceAssetID, derivedID, at), nil
}

// Versions returns copies of the committed window versions in submission order.
func (w *FileRightsWindow) Versions(assetID string) []RightsWindow {
	w.mu.RLock()
	defer w.mu.RUnlock()

	committed := w.windows[assetID]
	if len(committed) == 0 {
		return nil
	}
	versions := make([]RightsWindow, len(committed))
	copy(versions, committed)
	return versions
}

// History returns copies of the append-only event history in submission order.
func (w *FileRightsWindow) History(assetID string) []RightsEvent {
	w.mu.RLock()
	defer w.mu.RUnlock()

	events := w.events[assetID]
	if len(events) == 0 {
		return nil
	}
	history := make([]RightsEvent, len(events))
	copy(history, events)
	return history
}

// AssetState returns a copy of the current rights state of an asset.
func (w *FileRightsWindow) AssetState(assetID string) (Asset, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	asset, ok := w.assets[assetID]
	if !ok {
		return Asset{}, false
	}
	state := *asset
	if state.State != AssetTakenDown {
		state.State = decideDistribution(asset, w.windows[assetID], assetID, "", w.now).State
	}
	return state, true
}

// Snapshot serialises assets, window versions, derived relations and history.
func (w *FileRightsWindow) Snapshot() ([]byte, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	snapshot := rightsSnapshot{
		Format:  rightsSnapshotFormat,
		Version: rightsSnapshotVersion,
		Now:     w.now,
		Assets:  make([]Asset, 0, len(w.assets)),
		Windows: make(map[string][]RightsWindow, len(w.windows)),
		Events:  make(map[string][]RightsEvent, len(w.events)),
		Derived: make([]DerivedFile, 0, len(w.derived)),
	}

	assetIDs := make([]string, 0, len(w.assets))
	for assetID := range w.assets {
		assetIDs = append(assetIDs, assetID)
	}
	sort.Strings(assetIDs)
	for _, assetID := range assetIDs {
		snapshot.Assets = append(snapshot.Assets, *w.assets[assetID])
	}

	for assetID, committed := range w.windows {
		versions := make([]RightsWindow, len(committed))
		copy(versions, committed)
		snapshot.Windows[assetID] = versions
	}
	for assetID, events := range w.events {
		history := make([]RightsEvent, len(events))
		copy(history, events)
		snapshot.Events[assetID] = history
	}

	derivedIDs := make([]string, 0, len(w.derived))
	for derivedID := range w.derived {
		derivedIDs = append(derivedIDs, derivedID)
	}
	sort.Strings(derivedIDs)
	for _, derivedID := range derivedIDs {
		snapshot.Derived = append(snapshot.Derived, *w.derived[derivedID])
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore validates the payload and replaces the ledger content only after the
// whole snapshot has been decoded and checked, so a corrupt payload leaves the
// existing assets, windows and derived relations untouched.
func (w *FileRightsWindow) Restore(data []byte) error {
	var snapshot rightsSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Format != rightsSnapshotFormat || snapshot.Version != rightsSnapshotVersion {
		return ErrBadSnapshot
	}

	assets := make(map[string]*Asset, len(snapshot.Assets))
	for index := range snapshot.Assets {
		asset := snapshot.Assets[index]
		if isBlankIdentifier(asset.AssetID) {
			return ErrBadSnapshot
		}
		copied := asset
		assets[asset.AssetID] = &copied
	}

	windows := make(map[string][]RightsWindow, len(snapshot.Windows))
	for assetID, records := range snapshot.Windows {
		if isBlankIdentifier(assetID) {
			return ErrBadSnapshot
		}
		seenVersions := make(map[int]struct{}, len(records))
		previousVersion := 0
		for _, record := range records {
			if record.AssetID != assetID || record.Version <= previousVersion {
				return ErrBadSnapshot
			}
			if _, duplicate := seenVersions[record.Version]; duplicate {
				return ErrBadSnapshot
			}
			if !record.End.After(record.Start) {
				return ErrBadSnapshot
			}
			seenVersions[record.Version] = struct{}{}
			previousVersion = record.Version
		}
		copied := make([]RightsWindow, len(records))
		copy(copied, records)
		windows[assetID] = copied
		if _, ok := assets[assetID]; !ok {
			assets[assetID] = &Asset{AssetID: assetID}
		}
	}

	events := make(map[string][]RightsEvent, len(snapshot.Events))
	for assetID, records := range snapshot.Events {
		if isBlankIdentifier(assetID) {
			return ErrBadSnapshot
		}
		copied := make([]RightsEvent, len(records))
		copy(copied, records)
		events[assetID] = copied
		if _, ok := assets[assetID]; !ok {
			assets[assetID] = &Asset{AssetID: assetID}
		}
	}

	derived := make(map[string]*DerivedFile, len(snapshot.Derived))
	derivedBySource := make(map[string][]string)
	for index := range snapshot.Derived {
		record := snapshot.Derived[index]
		if isBlankIdentifier(record.DerivedID) || isBlankIdentifier(record.SourceAssetID) {
			return ErrBadSnapshot
		}
		if _, exists := derived[record.DerivedID]; exists {
			return ErrBadSnapshot
		}
		copied := record
		derived[record.DerivedID] = &copied
		derivedBySource[record.SourceAssetID] = append(derivedBySource[record.SourceAssetID], record.DerivedID)
		if _, ok := assets[record.SourceAssetID]; !ok {
			assets[record.SourceAssetID] = &Asset{AssetID: record.SourceAssetID}
		}
	}

	w.mu.Lock()
	w.assets = assets
	w.windows = windows
	w.events = events
	w.derived = derived
	w.derivedBySource = derivedBySource
	if !snapshot.Now.IsZero() {
		w.now = snapshot.Now
	}
	w.mu.Unlock()
	return nil
}
