package task

import (
	"errors"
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
	cfg RightsConfig
}

// NewFileRightsWindow builds an empty rights ledger.
func NewFileRightsWindow(cfg RightsConfig) *FileRightsWindow {
	return &FileRightsWindow{cfg: cfg}
}

// Config returns the ledger hard limits.
func (w *FileRightsWindow) Config() RightsConfig {
	return w.cfg
}

// SetNow moves the ledger clock used for takedown timestamps.
func (w *FileRightsWindow) SetNow(now time.Time) {
}

// CreateWindow registers the first distributable window of an asset.
func (w *FileRightsWindow) CreateWindow(assetID string, start, end time.Time) (RightsWindow, error) {
	return RightsWindow{}, errNotImplemented
}

// ExtendWindow commits a longer end for the latest window of an asset.
func (w *FileRightsWindow) ExtendWindow(assetID string, newEnd time.Time) (RightsWindow, error) {
	return RightsWindow{}, errNotImplemented
}

// Takedown takes one asset down before its windows end.
func (w *FileRightsWindow) Takedown(assetID, reason string) (Asset, error) {
	return Asset{}, errNotImplemented
}

// BatchTakedown takes several assets down with one reason.
func (w *FileRightsWindow) BatchTakedown(assetIDs []string, reason string) (BatchTakedownResult, error) {
	return BatchTakedownResult{}, errNotImplemented
}

// Distributable reports whether an asset may be served at one instant.
func (w *FileRightsWindow) Distributable(assetID string, at time.Time) (Distribution, error) {
	return Distribution{}, errNotImplemented
}

// RegisterDerived records a file derived from a media asset.
func (w *FileRightsWindow) RegisterDerived(derivedID, sourceAssetID string) (DerivedFile, error) {
	return DerivedFile{}, errNotImplemented
}

// DerivedDistributable reports derived file availability through its source.
func (w *FileRightsWindow) DerivedDistributable(derivedID string, at time.Time) (Distribution, error) {
	return Distribution{}, errNotImplemented
}

// Versions returns the committed window versions of an asset.
func (w *FileRightsWindow) Versions(assetID string) []RightsWindow {
	return nil
}

// History returns the append-only event history of an asset.
func (w *FileRightsWindow) History(assetID string) []RightsEvent {
	return nil
}

// AssetState returns the current rights state of an asset.
func (w *FileRightsWindow) AssetState(assetID string) (Asset, bool) {
	return Asset{}, false
}

// Snapshot serialises assets, windows, derived files and history.
func (w *FileRightsWindow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the ledger content with a snapshot payload.
func (w *FileRightsWindow) Restore(data []byte) error {
	return errNotImplemented
}
