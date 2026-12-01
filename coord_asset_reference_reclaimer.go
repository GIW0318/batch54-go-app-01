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
	errNotImplemented = errors.New("not implemented")

	ErrInvalidAssetID    = errors.New("invalid asset id")
	ErrInvalidContentID  = errors.New("invalid content id")
	ErrAssetExists       = errors.New("asset already registered")
	ErrAssetNotFound     = errors.New("asset not found")
	ErrAssetLimit        = errors.New("asset limit reached")
	ErrAssetReferenced   = errors.New("asset still referenced")
	ErrAssetTombstoned   = errors.New("asset tombstoned")
	ErrAssetReclaimed    = errors.New("asset already reclaimed")
	ErrReferenceNotFound = errors.New("reference not found")
	ErrReferenceLimit    = errors.New("reference limit reached")
	ErrStateConflict     = errors.New("asset state conflict")
	ErrGraceExpired      = errors.New("reclaim grace period expired")
	ErrBadSnapshot       = errors.New("malformed reclaimer snapshot")
)

// Asset lifecycle states.
const (
	AssetStateActive         = "active"
	AssetStatePendingReclaim = "pending_reclaim"
	AssetStateReclaimed      = "reclaimed"
)

// Tombstone lifecycle states.
const (
	TombstoneStateActive  = "active"
	TombstoneStateExpired = "expired"
)

const ledgerVersion = 1

// ReclaimConfig carries the hard limits of the reclaimer.
type ReclaimConfig struct {
	GracePeriod           time.Duration
	TombstoneTTL          time.Duration
	MaxAssets             int
	MaxReferencesPerAsset int
}

// AssetRecord is the current ledger entry of one content asset.
type AssetRecord struct {
	AssetID         string
	State           string
	References      []string
	ReclaimDeadline time.Time
	ReclaimedAt     time.Time
}

// ReclaimTombstone prevents old content from reviving a reclaimed asset.
type ReclaimTombstone struct {
	AssetID     string
	State       string
	ReclaimedAt time.Time
	ExpiresAt   time.Time
}

// RestoreReport explains which assets an old content version may reference again.
type RestoreReport struct {
	ContentID string
	Accepted  []string
	Rejected  []string
	Reasons   map[string]string
}

// assetEntry is the mutable ledger row of one asset. The reference set is the
// authoritative collection; sorted slices are produced on every boundary copy.
type assetEntry struct {
	assetID     string
	state       string
	references  map[string]struct{}
	deadline    time.Time
	reclaimedAt time.Time
	emptySince  time.Time
}

func (e *assetEntry) record() AssetRecord {
	return AssetRecord{
		AssetID:         e.assetID,
		State:           e.state,
		References:      sortedReferenceSet(e.references),
		ReclaimDeadline: e.deadline,
		ReclaimedAt:     e.reclaimedAt,
	}
}

func sortedReferenceSet(refs map[string]struct{}) []string {
	out := make([]string, 0, len(refs))
	for contentID := range refs {
		out = append(out, contentID)
	}
	sort.Strings(out)
	return out
}

func isBlankIdentifier(id string) bool {
	return strings.TrimSpace(id) == ""
}

// ledgerSnapshot is the atomic serialisation of the whole ledger.
type ledgerSnapshot struct {
	Version    int                `json:"version"`
	Assets     []assetSnapshot    `json:"assets"`
	Tombstones []ReclaimTombstone `json:"tombstones"`
}

type assetSnapshot struct {
	AssetID         string    `json:"asset_id"`
	State           string    `json:"state"`
	References      []string  `json:"references"`
	ReclaimDeadline time.Time `json:"reclaim_deadline"`
	ReclaimedAt     time.Time `json:"reclaimed_at"`
	EmptySince      time.Time `json:"empty_since,omitempty"`
}

// CoordAssetReferenceReclaimer owns assets, their reference sets and tombstones.
type CoordAssetReferenceReclaimer struct {
	mu         sync.Mutex
	cfg        ReclaimConfig
	now        time.Time
	assets     map[string]*assetEntry
	tombstones map[string]ReclaimTombstone
}

// NewCoordAssetReferenceReclaimer builds an empty reclaimer with the given limits.
func NewCoordAssetReferenceReclaimer(cfg ReclaimConfig) *CoordAssetReferenceReclaimer {
	return &CoordAssetReferenceReclaimer{
		cfg:        cfg,
		assets:     make(map[string]*assetEntry),
		tombstones: make(map[string]ReclaimTombstone),
	}
}

// Config returns the limits the reclaimer was built with.
func (r *CoordAssetReferenceReclaimer) Config() ReclaimConfig {
	return r.cfg
}

// SetNow moves the reclaimer clock used for grace and tombstone deadlines.
func (r *CoordAssetReferenceReclaimer) SetNow(now time.Time) {
	r.mu.Lock()
	r.now = now
	r.mu.Unlock()
}

// currentTime returns the injected clock, falling back to wall time when the
// clock has never been set. Callers must hold r.mu.
func (r *CoordAssetReferenceReclaimer) currentTime() time.Time {
	if r.now.IsZero() {
		return time.Now()
	}
	return r.now
}

// RegisterAsset adds a content asset in active state with an empty reference set.
func (r *CoordAssetReferenceReclaimer) RegisterAsset(assetID string) (AssetRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if isBlankIdentifier(assetID) {
		return AssetRecord{}, ErrInvalidAssetID
	}
	if _, exists := r.assets[assetID]; exists {
		return AssetRecord{}, ErrAssetExists
	}
	if r.cfg.MaxAssets > 0 && len(r.assets) >= r.cfg.MaxAssets {
		return AssetRecord{}, ErrAssetLimit
	}

	entry := &assetEntry{
		assetID:    assetID,
		state:      AssetStateActive,
		references: make(map[string]struct{}),
		emptySince: r.currentTime(),
	}
	r.assets[assetID] = entry
	return entry.record(), nil
}

// AddReference records that one content page uses the asset.
func (r *CoordAssetReferenceReclaimer) AddReference(assetID, contentID string) (AssetRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.assets[assetID]
	if !ok {
		return AssetRecord{}, ErrAssetNotFound
	}
	if isBlankIdentifier(contentID) {
		return AssetRecord{}, ErrInvalidContentID
	}

	now := r.currentTime()
	revivePending := false
	switch entry.state {
	case AssetStateReclaimed:
		tombstone, hasTombstone := r.tombstones[assetID]
		if hasTombstone && now.Before(tombstone.ExpiresAt) {
			return AssetRecord{}, ErrAssetTombstoned
		}
		return AssetRecord{}, ErrAssetReclaimed
	case AssetStatePendingReclaim:
		if !now.Before(entry.deadline) {
			return AssetRecord{}, ErrGraceExpired
		}
		// A reference arriving inside the grace window pulls the asset back.
		revivePending = true
	}

	if _, exists := entry.references[contentID]; !exists {
		if r.cfg.MaxReferencesPerAsset > 0 && len(entry.references) >= r.cfg.MaxReferencesPerAsset {
			return AssetRecord{}, ErrReferenceLimit
		}
	}

	if revivePending {
		entry.state = AssetStateActive
		entry.deadline = time.Time{}
		entry.reclaimedAt = time.Time{}
	}
	if _, exists := entry.references[contentID]; !exists {
		entry.references[contentID] = struct{}{}
		if len(entry.references) == 1 {
			entry.emptySince = time.Time{}
		}
	}
	return entry.record(), nil
}

// ReleaseReference removes one reference held by a content page.
func (r *CoordAssetReferenceReclaimer) ReleaseReference(assetID, contentID string) (AssetRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.assets[assetID]
	if !ok {
		return AssetRecord{}, ErrAssetNotFound
	}
	if _, exists := entry.references[contentID]; !exists {
		return AssetRecord{}, ErrReferenceNotFound
	}

	delete(entry.references, contentID)
	if len(entry.references) == 0 {
		// The grace clock for the next empty episode starts at this moment.
		entry.emptySince = r.currentTime()
	}
	return entry.record(), nil
}

// ReferenceSet returns the sorted content pages that still reference the asset.
func (r *CoordAssetReferenceReclaimer) ReferenceSet(assetID string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.assets[assetID]
	if !ok {
		return nil, ErrAssetNotFound
	}
	return sortedReferenceSet(entry.references), nil
}

// ScheduleReclaim starts the grace period of an unreferenced asset.
func (r *CoordAssetReferenceReclaimer) ScheduleReclaim(assetID string) (AssetRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.assets[assetID]
	if !ok {
		return AssetRecord{}, ErrAssetNotFound
	}
	switch entry.state {
	case AssetStatePendingReclaim:
		return AssetRecord{}, ErrStateConflict
	case AssetStateReclaimed:
		return AssetRecord{}, ErrAssetReclaimed
	}
	if len(entry.references) > 0 {
		return AssetRecord{}, ErrAssetReferenced
	}

	entry.state = AssetStatePendingReclaim
	entry.deadline = r.currentTime().Add(r.cfg.GracePeriod)
	return entry.record(), nil
}

// Revive cancels a pending reclaim while the grace period is still open.
func (r *CoordAssetReferenceReclaimer) Revive(assetID string) (AssetRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.assets[assetID]
	if !ok {
		return AssetRecord{}, ErrAssetNotFound
	}
	switch entry.state {
	case AssetStateActive:
		return AssetRecord{}, ErrStateConflict
	case AssetStateReclaimed:
		return AssetRecord{}, ErrAssetReclaimed
	case AssetStatePendingReclaim:
		if !r.currentTime().Before(entry.deadline) {
			return AssetRecord{}, ErrGraceExpired
		}
		entry.state = AssetStateActive
		entry.deadline = time.Time{}
		return entry.record(), nil
	default:
		return AssetRecord{}, ErrStateConflict
	}
}

// ReclaimDue reclaims every pending asset whose grace period has ended.
func (r *CoordAssetReferenceReclaimer) ReclaimDue(now time.Time) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	dueIDs := make([]string, 0, len(r.assets))
	for assetID, entry := range r.assets {
		if entry.state == AssetStatePendingReclaim && !now.Before(entry.deadline) {
			dueIDs = append(dueIDs, assetID)
		}
	}
	sort.Strings(dueIDs)

	for _, assetID := range dueIDs {
		entry := r.assets[assetID]
		entry.state = AssetStateReclaimed
		entry.reclaimedAt = now
		r.tombstones[assetID] = ReclaimTombstone{
			AssetID:     assetID,
			State:       TombstoneStateActive,
			ReclaimedAt: now,
			ExpiresAt:   now.Add(r.cfg.TombstoneTTL),
		}
	}
	return len(dueIDs), nil
}

// RestoreContent re-attaches an old content version to a list of assets.
func (r *CoordAssetReferenceReclaimer) RestoreContent(contentID string, assetIDs []string) (RestoreReport, error) {
	if isBlankIdentifier(contentID) {
		return RestoreReport{}, ErrInvalidContentID
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	report := RestoreReport{
		ContentID: contentID,
		Accepted:  make([]string, 0, len(assetIDs)),
		Rejected:  make([]string, 0),
		Reasons:   make(map[string]string),
	}
	decided := make(map[string]string, len(assetIDs))
	now := r.currentTime()

	for _, assetID := range assetIDs {
		if decision, seen := decided[assetID]; seen {
			if decision == "accepted" {
				// Already recorded in Accepted; nothing else to do.
			}
			continue
		}

		entry, ok := r.assets[assetID]
		if !ok {
			decided[assetID] = "rejected"
			report.Rejected = append(report.Rejected, assetID)
			report.Reasons[assetID] = ErrAssetNotFound.Error()
			continue
		}

		switch entry.state {
		case AssetStateReclaimed:
			tombstone, hasTombstone := r.tombstones[assetID]
			if hasTombstone && now.Before(tombstone.ExpiresAt) {
				decided[assetID] = "rejected"
				report.Rejected = append(report.Rejected, assetID)
				report.Reasons[assetID] = fmt.Sprintf("%s: tombstone valid until %s",
					ErrAssetTombstoned.Error(), tombstone.ExpiresAt.Format(time.RFC3339Nano))
			} else {
				decided[assetID] = "rejected"
				report.Rejected = append(report.Rejected, assetID)
				report.Reasons[assetID] = ErrAssetReclaimed.Error()
			}
			continue

		case AssetStatePendingReclaim:
			if _, exists := entry.references[contentID]; !exists &&
				r.cfg.MaxReferencesPerAsset > 0 && len(entry.references) >= r.cfg.MaxReferencesPerAsset {
				decided[assetID] = "rejected"
				report.Rejected = append(report.Rejected, assetID)
				report.Reasons[assetID] = ErrReferenceLimit.Error()
				continue
			}
			entry.state = AssetStateActive
			entry.deadline = time.Time{}
			entry.reclaimedAt = time.Time{}
			entry.references[contentID] = struct{}{}
			entry.emptySince = time.Time{}
			decided[assetID] = "accepted"
			report.Accepted = append(report.Accepted, assetID)

		case AssetStateActive:
			if _, exists := entry.references[contentID]; !exists &&
				r.cfg.MaxReferencesPerAsset > 0 && len(entry.references) >= r.cfg.MaxReferencesPerAsset {
				decided[assetID] = "rejected"
				report.Rejected = append(report.Rejected, assetID)
				report.Reasons[assetID] = ErrReferenceLimit.Error()
				continue
			}
			entry.references[contentID] = struct{}{}
			if len(entry.references) == 1 {
				entry.emptySince = time.Time{}
			}
			decided[assetID] = "accepted"
			report.Accepted = append(report.Accepted, assetID)

		default:
			decided[assetID] = "rejected"
			report.Rejected = append(report.Rejected, assetID)
			report.Reasons[assetID] = ErrStateConflict.Error()
		}
	}

	sort.Strings(report.Accepted)
	return report, nil
}

// Tombstone returns the tombstone of an asset when one exists.
func (r *CoordAssetReferenceReclaimer) Tombstone(assetID string) (ReclaimTombstone, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	tombstone, ok := r.tombstones[assetID]
	if !ok {
		return ReclaimTombstone{}, false
	}
	return tombstone, true
}

// SweepTombstones removes tombstones whose retention has ended.
func (r *CoordAssetReferenceReclaimer) SweepTombstones(now time.Time) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	expiredIDs := make([]string, 0)
	for assetID, tombstone := range r.tombstones {
		if !now.Before(tombstone.ExpiresAt) {
			expiredIDs = append(expiredIDs, assetID)
		}
	}
	for _, assetID := range expiredIDs {
		delete(r.tombstones, assetID)
	}
	return len(expiredIDs), nil
}

// AssetState returns one asset record when it exists.
func (r *CoordAssetReferenceReclaimer) AssetState(assetID string) (AssetRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.assets[assetID]
	if !ok {
		return AssetRecord{}, false
	}
	return entry.record(), true
}

// ExportLedger serialises assets, references and tombstones for recovery.
func (r *CoordAssetReferenceReclaimer) ExportLedger() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := ledgerSnapshot{Version: ledgerVersion}

	assetIDs := make([]string, 0, len(r.assets))
	for assetID := range r.assets {
		assetIDs = append(assetIDs, assetID)
	}
	sort.Strings(assetIDs)
	for _, assetID := range assetIDs {
		entry := r.assets[assetID]
		snapshot.Assets = append(snapshot.Assets, assetSnapshot{
			AssetID:         entry.assetID,
			State:           entry.state,
			References:      sortedReferenceSet(entry.references),
			ReclaimDeadline: entry.deadline,
			ReclaimedAt:     entry.reclaimedAt,
			EmptySince:      entry.emptySince,
		})
	}

	tombstoneIDs := make([]string, 0, len(r.tombstones))
	for assetID := range r.tombstones {
		tombstoneIDs = append(tombstoneIDs, assetID)
	}
	sort.Strings(tombstoneIDs)
	for _, assetID := range tombstoneIDs {
		snapshot.Tombstones = append(snapshot.Tombstones, r.tombstones[assetID])
	}

	return json.Marshal(snapshot)
}

// RestoreLedger replaces the reclaimer content with a ledger payload. The
// payload is fully decoded and validated before the live ledger is touched, so
// a corrupt snapshot returns ErrBadSnapshot and leaves the current ledger intact.
func (r *CoordAssetReferenceReclaimer) RestoreLedger(data []byte) error {
	var snapshot ledgerSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if snapshot.Version != ledgerVersion {
		return fmt.Errorf("%w: unsupported ledger version %d", ErrBadSnapshot, snapshot.Version)
	}

	assets := make(map[string]*assetEntry, len(snapshot.Assets))
	for _, row := range snapshot.Assets {
		if isBlankIdentifier(row.AssetID) {
			return fmt.Errorf("%w: empty asset id", ErrBadSnapshot)
		}
		if _, duplicate := assets[row.AssetID]; duplicate {
			return fmt.Errorf("%w: duplicate asset %q", ErrBadSnapshot, row.AssetID)
		}
		switch row.State {
		case AssetStateActive, AssetStatePendingReclaim, AssetStateReclaimed:
		default:
			return fmt.Errorf("%w: unknown asset state %q", ErrBadSnapshot, row.State)
		}

		references := make(map[string]struct{}, len(row.References))
		for _, contentID := range row.References {
			if isBlankIdentifier(contentID) {
				return fmt.Errorf("%w: empty content id for asset %q", ErrBadSnapshot, row.AssetID)
			}
			references[contentID] = struct{}{}
		}

		assets[row.AssetID] = &assetEntry{
			assetID:     row.AssetID,
			state:       row.State,
			references:  references,
			deadline:    row.ReclaimDeadline,
			reclaimedAt: row.ReclaimedAt,
			emptySince:  row.EmptySince,
		}
	}

	tombstones := make(map[string]ReclaimTombstone, len(snapshot.Tombstones))
	for _, tombstone := range snapshot.Tombstones {
		if isBlankIdentifier(tombstone.AssetID) {
			return fmt.Errorf("%w: empty tombstone asset id", ErrBadSnapshot)
		}
		if _, duplicate := tombstones[tombstone.AssetID]; duplicate {
			return fmt.Errorf("%w: duplicate tombstone %q", ErrBadSnapshot, tombstone.AssetID)
		}
		switch tombstone.State {
		case "", TombstoneStateActive, TombstoneStateExpired:
		default:
			return fmt.Errorf("%w: unknown tombstone state %q", ErrBadSnapshot, tombstone.State)
		}
		if tombstone.State == "" {
			tombstone.State = TombstoneStateActive
		}
		tombstones[tombstone.AssetID] = tombstone
	}

	r.mu.Lock()
	r.assets = assets
	r.tombstones = tombstones
	r.mu.Unlock()
	return nil
}
