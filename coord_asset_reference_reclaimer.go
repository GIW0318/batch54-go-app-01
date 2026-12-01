package task

import (
	"errors"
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

// CoordAssetReferenceReclaimer owns assets, their reference sets and tombstones.
type CoordAssetReferenceReclaimer struct {
	cfg ReclaimConfig
	now time.Time
}

// NewCoordAssetReferenceReclaimer builds an empty reclaimer with the given limits.
func NewCoordAssetReferenceReclaimer(cfg ReclaimConfig) *CoordAssetReferenceReclaimer {
	return &CoordAssetReferenceReclaimer{cfg: cfg}
}

// Config returns the limits the reclaimer was built with.
func (r *CoordAssetReferenceReclaimer) Config() ReclaimConfig {
	return r.cfg
}

// SetNow moves the reclaimer clock used for grace and tombstone deadlines.
func (r *CoordAssetReferenceReclaimer) SetNow(now time.Time) {
	r.now = now
}

// RegisterAsset adds a content asset in active state with an empty reference set.
func (r *CoordAssetReferenceReclaimer) RegisterAsset(assetID string) (AssetRecord, error) {
	return AssetRecord{}, errNotImplemented
}

// AddReference records that one content page uses the asset.
func (r *CoordAssetReferenceReclaimer) AddReference(assetID, contentID string) (AssetRecord, error) {
	return AssetRecord{}, errNotImplemented
}

// ReleaseReference removes one reference held by a content page.
func (r *CoordAssetReferenceReclaimer) ReleaseReference(assetID, contentID string) (AssetRecord, error) {
	return AssetRecord{}, errNotImplemented
}

// ReferenceSet returns the sorted content pages that still reference the asset.
func (r *CoordAssetReferenceReclaimer) ReferenceSet(assetID string) ([]string, error) {
	return nil, errNotImplemented
}

// ScheduleReclaim starts the grace period of an unreferenced asset.
func (r *CoordAssetReferenceReclaimer) ScheduleReclaim(assetID string) (AssetRecord, error) {
	return AssetRecord{}, errNotImplemented
}

// Revive cancels a pending reclaim while the grace period is still open.
func (r *CoordAssetReferenceReclaimer) Revive(assetID string) (AssetRecord, error) {
	return AssetRecord{}, errNotImplemented
}

// ReclaimDue reclaims every pending asset whose grace period has ended.
func (r *CoordAssetReferenceReclaimer) ReclaimDue(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// RestoreContent re-attaches an old content version to a list of assets.
func (r *CoordAssetReferenceReclaimer) RestoreContent(contentID string, assetIDs []string) (RestoreReport, error) {
	return RestoreReport{}, errNotImplemented
}

// Tombstone returns the tombstone of an asset when one exists.
func (r *CoordAssetReferenceReclaimer) Tombstone(assetID string) (ReclaimTombstone, bool) {
	return ReclaimTombstone{}, false
}

// SweepTombstones removes tombstones whose retention has ended.
func (r *CoordAssetReferenceReclaimer) SweepTombstones(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// AssetState returns one asset record when it exists.
func (r *CoordAssetReferenceReclaimer) AssetState(assetID string) (AssetRecord, bool) {
	return AssetRecord{}, false
}

// ExportLedger serialises assets, references and tombstones for recovery.
func (r *CoordAssetReferenceReclaimer) ExportLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// RestoreLedger replaces the reclaimer content with a ledger payload.
func (r *CoordAssetReferenceReclaimer) RestoreLedger(data []byte) error {
	return errNotImplemented
}
