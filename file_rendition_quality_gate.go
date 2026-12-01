package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidSpec      = errors.New("invalid rendition spec")
	ErrSpecExists       = errors.New("rendition spec already registered")
	ErrSpecNotFound     = errors.New("rendition spec not found")
	ErrSpecLimit        = errors.New("rendition spec limit reached")
	ErrInvalidRendition = errors.New("invalid rendition product")
	ErrRenditionExists  = errors.New("rendition already accepted for this round")
	ErrRenditionState   = errors.New("rendition state conflict")
	ErrProductTooLarge  = errors.New("rendition product exceeds size cap")
	ErrRenditionMissing = errors.New("no usable rendition for the requested spec")
	ErrRetryLimit       = errors.New("rendition retry limit reached")
	ErrBadSnapshot      = errors.New("malformed rendition snapshot")
)

// Rendition states.
const (
	RenditionStateExact       = "exact"
	RenditionStateDegraded    = "degraded"
	RenditionStateQuarantined = "quarantined"
	RenditionStateRetrying    = "retrying"
	RenditionStateRejected    = "rejected"
)

// RenditionConfig carries the hard caps of the quality gate.
type RenditionConfig struct {
	MaxSpecsPerAsset int
	MaxSpecs         int
	MaxRetries       int
	MaxProductBytes  int64
}

// RenditionSpec is the quality contract of one derived spec.
type RenditionSpec struct {
	Name         string
	Rank         int
	MinWidth     int
	MinHeight    int
	MinBitrate   int
	MaxBytes     int64
	ChecksumAlgo string
}

// RenditionItem is one produced rendition submitted for judgement.
type RenditionItem struct {
	Round          int
	Digest         string
	ExpectedDigest string
	Bytes          int64
	Width          int
	Height         int
	BitrateKbps    int
}

// Rendition is the gate record of one asset and spec.
type Rendition struct {
	AssetID     string
	SpecName    string
	Round       int
	State       string
	Digest      string
	Bytes       int64
	Reason      string
	Retries     int
	SubmittedAt time.Time
}

// RenditionResolution is what a read request receives.
type RenditionResolution struct {
	AssetID       string
	RequestedSpec string
	ActualSpec    string
	Degraded      bool
	Reason        string
	Digest        string
	Bytes         int64
	Round         int
}

// FileRenditionQualityGate owns specs, renditions and quarantine state.
type FileRenditionQualityGate struct {
	mu     sync.Mutex
	cfg    RenditionConfig
	now    time.Time
	specs  map[string]RenditionSpec
	assets map[string]map[string]*Rendition
}

// NewFileRenditionQualityGate creates an empty gate with the given caps.
func NewFileRenditionQualityGate(cfg RenditionConfig) *FileRenditionQualityGate {
	return &FileRenditionQualityGate{
		cfg:    cfg,
		specs:  make(map[string]RenditionSpec),
		assets: make(map[string]map[string]*Rendition),
	}
}

// Config returns the caps the gate was built with.
func (g *FileRenditionQualityGate) Config() RenditionConfig {
	return g.cfg
}

// SetNow moves the gate clock used for submission times.
func (g *FileRenditionQualityGate) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// RegisterSpec registers one rendition quality contract.
func (g *FileRenditionQualityGate) RegisterSpec(spec RenditionSpec) error {
	return errNotImplemented
}

// Specs returns registered specs ordered by descending rank.
func (g *FileRenditionQualityGate) Specs() []RenditionSpec {
	return nil
}

// Spec returns one registered spec contract.
func (g *FileRenditionQualityGate) Spec(name string) (RenditionSpec, bool) {
	return RenditionSpec{}, false
}

// SubmitRendition judges one produced rendition for an asset and spec round.
func (g *FileRenditionQualityGate) SubmitRendition(assetID, specName string, item RenditionItem) (Rendition, error) {
	return Rendition{}, errNotImplemented
}

// RetryRendition moves a quarantined rendition into another production round.
func (g *FileRenditionQualityGate) RetryRendition(assetID, specName string) (Rendition, error) {
	return Rendition{}, errNotImplemented
}

// Resolve returns the rendition a read request may use.
func (g *FileRenditionQualityGate) Resolve(assetID, requestedSpec string) (RenditionResolution, error) {
	return RenditionResolution{}, errNotImplemented
}

// Rendition returns one gate record.
func (g *FileRenditionQualityGate) Rendition(assetID, specName string) (Rendition, bool) {
	return Rendition{}, false
}

// AssetMatrix lists every spec record of one asset by descending rank.
func (g *FileRenditionQualityGate) AssetMatrix(assetID string) []Rendition {
	return nil
}

// Export serialises specs and renditions for recovery.
func (g *FileRenditionQualityGate) Export() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the gate content with a snapshot payload.
func (g *FileRenditionQualityGate) Restore(data []byte) error {
	return errNotImplemented
}
