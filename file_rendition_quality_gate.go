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
	g.mu.Lock()
	defer g.mu.Unlock()

	if err := validateSpec(spec); err != nil {
		return err
	}
	if _, ok := g.specs[spec.Name]; ok {
		return ErrSpecExists
	}
	if g.cfg.MaxSpecs > 0 && len(g.specs) >= g.cfg.MaxSpecs {
		return ErrSpecLimit
	}
	g.specs[spec.Name] = spec
	return nil
}

// Specs returns registered specs ordered by descending rank.
func (g *FileRenditionQualityGate) Specs() []RenditionSpec {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.sortedSpecs()
}

// Spec returns one registered spec contract.
func (g *FileRenditionQualityGate) Spec(name string) (RenditionSpec, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	spec, ok := g.specs[name]
	return spec, ok
}

// SubmitRendition judges one produced rendition for an asset and spec round.
func (g *FileRenditionQualityGate) SubmitRendition(assetID, specName string, item RenditionItem) (Rendition, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	spec, ok := g.specs[specName]
	if !ok {
		return Rendition{}, ErrSpecNotFound
	}
	if item.Round <= 0 || strings.TrimSpace(item.Digest) == "" || strings.TrimSpace(item.ExpectedDigest) == "" {
		return Rendition{}, ErrInvalidRendition
	}
	if item.Bytes > spec.MaxBytes || (g.cfg.MaxProductBytes > 0 && item.Bytes > g.cfg.MaxProductBytes) {
		return Rendition{}, ErrProductTooLarge
	}

	asset := g.assets[assetID]
	retries := 0
	if existing, ok := asset[specName]; ok {
		if existing.State == RenditionStateRetrying {
			if item.Round != existing.Round+1 {
				return Rendition{}, ErrRenditionState
			}
			retries = existing.Retries
		} else {
			if item.Round == existing.Round {
				return Rendition{}, ErrRenditionExists
			}
			return Rendition{}, ErrRenditionState
		}
	} else if g.cfg.MaxSpecsPerAsset > 0 && len(asset) >= g.cfg.MaxSpecsPerAsset {
		return Rendition{}, ErrSpecLimit
	}

	state, reason := judgeRendition(spec, item)
	if asset == nil {
		asset = make(map[string]*Rendition)
		g.assets[assetID] = asset
	}
	record := &Rendition{
		AssetID:     assetID,
		SpecName:    specName,
		Round:       item.Round,
		State:       state,
		Digest:      item.Digest,
		Bytes:       item.Bytes,
		Reason:      reason,
		Retries:     retries,
		SubmittedAt: g.now,
	}
	asset[specName] = record
	return *record, nil
}

// RetryRendition moves a quarantined rendition into another production round.
func (g *FileRenditionQualityGate) RetryRendition(assetID, specName string) (Rendition, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.record(assetID, specName)
	if !ok {
		return Rendition{}, ErrRenditionMissing
	}
	if record.State != RenditionStateQuarantined && record.State != RenditionStateRetrying {
		return Rendition{}, ErrRenditionState
	}
	if record.Retries >= g.cfg.MaxRetries {
		record.State = RenditionStateRejected
		record.Reason = fmt.Sprintf("retry limit %d reached; rendition rejected", g.cfg.MaxRetries)
		return *record, ErrRetryLimit
	}
	record.Retries++
	record.State = RenditionStateRetrying
	return *record, nil
}

// Resolve returns the rendition a read request may use.
func (g *FileRenditionQualityGate) Resolve(assetID, requestedSpec string) (RenditionResolution, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	spec, ok := g.specs[requestedSpec]
	if !ok {
		return RenditionResolution{}, ErrSpecNotFound
	}
	asset := g.assets[assetID]
	base := RenditionResolution{AssetID: assetID, RequestedSpec: requestedSpec}

	if record, ok := asset[requestedSpec]; ok {
		switch record.State {
		case RenditionStateExact:
			return resolutionFrom(base, requestedSpec, record), nil
		case RenditionStateDegraded:
			resolution := resolutionFrom(base, requestedSpec, record)
			resolution.Degraded = true
			resolution.Reason = record.Reason
			return resolution, nil
		}
	}

	for _, lower := range g.lowerSpecs(spec.Rank) {
		if record, ok := asset[lower.Name]; ok && record.State == RenditionStateExact {
			resolution := resolutionFrom(base, lower.Name, record)
			resolution.Degraded = true
			resolution.Reason = fmt.Sprintf("requested spec %q unavailable; served exact lower spec %q", requestedSpec, lower.Name)
			return resolution, nil
		}
	}
	for _, lower := range g.lowerSpecs(spec.Rank) {
		if record, ok := asset[lower.Name]; ok && record.State == RenditionStateDegraded {
			resolution := resolutionFrom(base, lower.Name, record)
			resolution.Degraded = true
			resolution.Reason = fmt.Sprintf("requested spec %q unavailable; served degraded lower spec %q: %s", requestedSpec, lower.Name, record.Reason)
			return resolution, nil
		}
	}
	return RenditionResolution{}, ErrRenditionMissing
}

// Rendition returns one gate record.
func (g *FileRenditionQualityGate) Rendition(assetID, specName string) (Rendition, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	record, ok := g.record(assetID, specName)
	if !ok {
		return Rendition{}, false
	}
	return *record, true
}

// AssetMatrix lists every spec record of one asset by descending rank.
func (g *FileRenditionQualityGate) AssetMatrix(assetID string) []Rendition {
	g.mu.Lock()
	defer g.mu.Unlock()

	asset := g.assets[assetID]
	matrix := make([]Rendition, 0, len(asset))
	for _, record := range asset {
		matrix = append(matrix, *record)
	}
	sort.Slice(matrix, func(i, j int) bool {
		rankI := g.specs[matrix[i].SpecName].Rank
		rankJ := g.specs[matrix[j].SpecName].Rank
		if rankI != rankJ {
			return rankI > rankJ
		}
		return matrix[i].SpecName < matrix[j].SpecName
	})
	return matrix
}

// renditionSnapshot is the serialised form of the whole gate.
type renditionSnapshot struct {
	Specs  []RenditionSpec        `json:"specs"`
	Assets map[string][]Rendition `json:"assets"`
}

// Export serialises specs and renditions for recovery.
func (g *FileRenditionQualityGate) Export() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := renditionSnapshot{
		Specs:  g.sortedSpecs(),
		Assets: make(map[string][]Rendition, len(g.assets)),
	}
	for assetID, records := range g.assets {
		list := make([]Rendition, 0, len(records))
		for _, record := range records {
			list = append(list, *record)
		}
		snapshot.Assets[assetID] = list
	}
	return json.Marshal(snapshot)
}

// Restore replaces the gate content with a snapshot payload.
func (g *FileRenditionQualityGate) Restore(data []byte) error {
	var snapshot renditionSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}

	specs := make(map[string]RenditionSpec, len(snapshot.Specs))
	for _, spec := range snapshot.Specs {
		if err := validateSpec(spec); err != nil {
			return ErrBadSnapshot
		}
		if _, ok := specs[spec.Name]; ok {
			return ErrBadSnapshot
		}
		specs[spec.Name] = spec
	}

	assets := make(map[string]map[string]*Rendition, len(snapshot.Assets))
	for assetID, records := range snapshot.Assets {
		if strings.TrimSpace(assetID) == "" {
			return ErrBadSnapshot
		}
		asset := make(map[string]*Rendition, len(records))
		for _, record := range records {
			if record.AssetID != assetID || record.Round <= 0 || !validRenditionState(record.State) {
				return ErrBadSnapshot
			}
			if _, ok := specs[record.SpecName]; !ok {
				return ErrBadSnapshot
			}
			if _, ok := asset[record.SpecName]; ok {
				return ErrBadSnapshot
			}
			recordCopy := record
			asset[record.SpecName] = &recordCopy
		}
		assets[assetID] = asset
	}

	g.mu.Lock()
	g.specs = specs
	g.assets = assets
	g.mu.Unlock()
	return nil
}

// record fetches one gate record; the caller must hold the lock.
func (g *FileRenditionQualityGate) record(assetID, specName string) (*Rendition, bool) {
	record, ok := g.assets[assetID][specName]
	return record, ok
}

// sortedSpecs lists specs by descending rank; the caller must hold the lock.
func (g *FileRenditionQualityGate) sortedSpecs() []RenditionSpec {
	specs := make([]RenditionSpec, 0, len(g.specs))
	for _, spec := range g.specs {
		specs = append(specs, spec)
	}
	sort.Slice(specs, func(i, j int) bool {
		if specs[i].Rank != specs[j].Rank {
			return specs[i].Rank > specs[j].Rank
		}
		return specs[i].Name < specs[j].Name
	})
	return specs
}

// lowerSpecs lists specs ranked strictly below rank, highest first;
// the caller must hold the lock.
func (g *FileRenditionQualityGate) lowerSpecs(rank int) []RenditionSpec {
	var lower []RenditionSpec
	for _, spec := range g.sortedSpecs() {
		if spec.Rank < rank {
			lower = append(lower, spec)
		}
	}
	return lower
}

// validateSpec enforces the registration contract of one spec.
func validateSpec(spec RenditionSpec) error {
	if strings.TrimSpace(spec.Name) == "" {
		return ErrInvalidSpec
	}
	if spec.Rank <= 0 {
		return ErrInvalidSpec
	}
	if spec.MinWidth <= 0 && spec.MinHeight <= 0 && spec.MinBitrate <= 0 {
		return ErrInvalidSpec
	}
	if spec.MaxBytes <= 0 {
		return ErrInvalidSpec
	}
	if strings.TrimSpace(spec.ChecksumAlgo) == "" {
		return ErrInvalidSpec
	}
	return nil
}

// judgeRendition decides the state and reason of one submitted product.
func judgeRendition(spec RenditionSpec, item RenditionItem) (string, string) {
	if item.Digest != item.ExpectedDigest {
		return RenditionStateQuarantined, fmt.Sprintf(
			"checksum mismatch: digest %q does not match expected %q", item.Digest, item.ExpectedDigest)
	}
	var shortfalls []string
	if item.Width < spec.MinWidth {
		shortfalls = append(shortfalls, fmt.Sprintf("width %d below target %d", item.Width, spec.MinWidth))
	}
	if item.Height < spec.MinHeight {
		shortfalls = append(shortfalls, fmt.Sprintf("height %d below target %d", item.Height, spec.MinHeight))
	}
	if item.BitrateKbps < spec.MinBitrate {
		shortfalls = append(shortfalls, fmt.Sprintf("bitrate %d kbps below target %d", item.BitrateKbps, spec.MinBitrate))
	}
	if len(shortfalls) > 0 {
		return RenditionStateDegraded, "below spec target: " + strings.Join(shortfalls, ", ")
	}
	return RenditionStateExact, ""
}

// resolutionFrom builds a resolution from one chosen record.
func resolutionFrom(base RenditionResolution, actualSpec string, record *Rendition) RenditionResolution {
	base.ActualSpec = actualSpec
	base.Digest = record.Digest
	base.Bytes = record.Bytes
	base.Round = record.Round
	return base
}

// validRenditionState reports whether state is a known rendition state.
func validRenditionState(state string) bool {
	switch state {
	case RenditionStateExact, RenditionStateDegraded, RenditionStateQuarantined,
		RenditionStateRetrying, RenditionStateRejected:
		return true
	}
	return false
}
