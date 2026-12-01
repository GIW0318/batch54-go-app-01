package task

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"hash/crc32"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidColumns       = errors.New("invalid column set")
	ErrInvalidExportID      = errors.New("invalid export id")
	ErrInvalidShardCount    = errors.New("invalid shard count")
	ErrExportExists         = errors.New("export already started")
	ErrExportNotFound       = errors.New("export not found")
	ErrSchemaRequired       = errors.New("schema watermark is not registered yet")
	ErrShardOutOfRange      = errors.New("shard number out of range")
	ErrShardState           = errors.New("shard state conflict")
	ErrWatermarkDrift       = errors.New("shard start and seal watermarks differ")
	ErrWatermarkMismatch    = errors.New("shard watermark differs from the manifest watermark")
	ErrShardNotSealed       = errors.New("shard is not sealed")
	ErrArtifactNotAssembled = errors.New("artifact is not assembled")
	ErrArtifactPublished    = errors.New("artifact already published")
	ErrBadSnapshot          = errors.New("malformed shard snapshot")
)

// Shard states.
const (
	ShardStatePending  = "pending"
	ShardStateScanning = "scanning"
	ShardStateSealed   = "sealed"
	ShardStateVoided   = "voided"
)

// Export run states.
const (
	ExportStateOpen      = "open"
	ExportStatePublished = "published"
)

// Artifact states.
const (
	ArtifactStateAssembled = "assembled"
	ArtifactStatePublished = "published"
)

const (
	snapshotMagic  = "gsb-batch54-go-app-io-09/shard-watermark"
	snapshotFormat = 1
)

// ShardConfig carries the hard limits of the export pipeline.
type ShardConfig struct {
	MaxShardsPerExport          int
	MaxRetainedSchemaWatermarks int
}

// SchemaVersion is one registered column set with its watermark.
type SchemaVersion struct {
	Watermark    int
	Columns      []string
	Canonical    string
	Changed      bool
	RegisteredAt time.Time
}

// ExportRun is one export of a manifest watermark split into shards.
type ExportRun struct {
	ExportID          string
	ManifestWatermark int
	ShardCount        int
	State             string
	CreatedAt         time.Time
	PublishedAt       time.Time
}

// ShardRecord is the watermark trail of one shard.
type ShardRecord struct {
	ExportID       string
	Shard          int
	State          string
	Attempt        int
	StartWatermark int
	SealWatermark  int
	Columns        []string
	Reason         string
}

// Artifact is one assembled set of shards of a single watermark.
type Artifact struct {
	ExportID    string
	Watermark   int
	Shards      []int
	State       string
	AssembledAt time.Time
	PublishedAt time.Time
}

// ImportExportShardWatermark publishes exports of one schema watermark.
type ImportExportShardWatermark struct {
	mu        sync.Mutex
	cfg       ShardConfig
	now       time.Time
	watermark int
	versions  []*SchemaVersion
	canonical string
	exports   map[string]*ExportRun
	shards    map[string][]*ShardRecord
	artifacts map[string]*Artifact
}

// NewImportExportShardWatermark builds an empty export pipeline.
func NewImportExportShardWatermark(cfg ShardConfig) *ImportExportShardWatermark {
	return &ImportExportShardWatermark{
		cfg:       normalizeShardConfig(cfg),
		exports:   make(map[string]*ExportRun),
		shards:    make(map[string][]*ShardRecord),
		artifacts: make(map[string]*Artifact),
	}
}

func normalizeShardConfig(cfg ShardConfig) ShardConfig {
	if cfg.MaxShardsPerExport <= 0 {
		cfg.MaxShardsPerExport = 64
	}
	if cfg.MaxRetainedSchemaWatermarks <= 0 {
		cfg.MaxRetainedSchemaWatermarks = 10
	}
	return cfg
}

// Config returns the limits the pipeline was built with.
func (w *ImportExportShardWatermark) Config() ShardConfig {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg
}

// SetNow moves the pipeline clock.
func (w *ImportExportShardWatermark) SetNow(now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.now = now
}

func (w *ImportExportShardWatermark) currentTime() time.Time {
	if !w.now.IsZero() {
		return w.now
	}
	return time.Now()
}

// canonicalColumnSet validates a column set and returns its deduped, sorted
// form together with a stable comparison key.
func canonicalColumnSet(columns []string) ([]string, string, error) {
	if len(columns) == 0 {
		return nil, "", ErrInvalidColumns
	}
	seen := make(map[string]struct{}, len(columns))
	canonical := make([]string, 0, len(columns))
	for _, column := range columns {
		if strings.TrimSpace(column) == "" {
			return nil, "", ErrInvalidColumns
		}
		if _, duplicated := seen[column]; duplicated {
			continue
		}
		seen[column] = struct{}{}
		canonical = append(canonical, column)
	}
	sort.Strings(canonical)
	key, err := json.Marshal(canonical)
	if err != nil {
		return nil, "", ErrInvalidColumns
	}
	return canonical, string(key), nil
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func cloneInts(values []int) []int {
	if values == nil {
		return nil
	}
	cloned := make([]int, len(values))
	copy(cloned, values)
	return cloned
}

func cloneShardRecord(record *ShardRecord) ShardRecord {
	if record == nil {
		return ShardRecord{}
	}
	cloned := *record
	cloned.Columns = cloneStrings(record.Columns)
	return cloned
}

func cloneArtifact(artifact *Artifact) Artifact {
	if artifact == nil {
		return Artifact{}
	}
	cloned := *artifact
	cloned.Shards = cloneInts(artifact.Shards)
	return cloned
}

// RegisterSchemaVersion bumps the structural watermark when the column set changes.
func (w *ImportExportShardWatermark) RegisterSchemaVersion(columns []string) (SchemaVersion, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	canonical, key, err := canonicalColumnSet(columns)
	if err != nil {
		return SchemaVersion{}, err
	}

	registeredAt := w.currentTime()
	changed := w.canonical != key
	record := SchemaVersion{
		Watermark:    w.watermark,
		Columns:      cloneStrings(canonical),
		Canonical:    key,
		Changed:      changed,
		RegisteredAt: registeredAt,
	}

	if !changed {
		return record, nil
	}

	w.watermark++
	record.Watermark = w.watermark
	version := &SchemaVersion{
		Watermark:    w.watermark,
		Columns:      cloneStrings(canonical),
		Canonical:    key,
		Changed:      true,
		RegisteredAt: registeredAt,
	}
	w.versions = append(w.versions, version)
	if limit := w.cfg.MaxRetainedSchemaWatermarks; limit > 0 && len(w.versions) > limit {
		w.versions = w.versions[len(w.versions)-limit:]
	}
	w.canonical = key
	return record, nil
}

// SchemaWatermark returns the current structural watermark.
func (w *ImportExportShardWatermark) SchemaWatermark() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.watermark
}

// SchemaVersions lists the retained schema versions, newest last.
func (w *ImportExportShardWatermark) SchemaVersions() []SchemaVersion {
	w.mu.Lock()
	defer w.mu.Unlock()
	versions := make([]SchemaVersion, 0, len(w.versions))
	for _, version := range w.versions {
		versions = append(versions, SchemaVersion{
			Watermark:    version.Watermark,
			Columns:      cloneStrings(version.Columns),
			Canonical:    version.Canonical,
			Changed:      version.Changed,
			RegisteredAt: version.RegisteredAt,
		})
	}
	return versions
}

// StartExport opens one export pinned to the current structural watermark.
func (w *ImportExportShardWatermark) StartExport(exportID string, shardCount int) (ExportRun, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if strings.TrimSpace(exportID) == "" {
		return ExportRun{}, ErrInvalidExportID
	}
	if shardCount < 1 || shardCount > w.cfg.MaxShardsPerExport {
		return ExportRun{}, ErrInvalidShardCount
	}
	if _, exists := w.exports[exportID]; exists {
		return ExportRun{}, ErrExportExists
	}
	if w.watermark == 0 {
		return ExportRun{}, ErrSchemaRequired
	}

	run := &ExportRun{
		ExportID:          exportID,
		ManifestWatermark: w.watermark,
		ShardCount:        shardCount,
		State:             ExportStateOpen,
		CreatedAt:         w.currentTime(),
	}
	w.exports[exportID] = run

	records := make([]*ShardRecord, shardCount)
	for shard := 0; shard < shardCount; shard++ {
		records[shard] = &ShardRecord{
			ExportID: exportID,
			Shard:    shard,
			State:    ShardStatePending,
		}
	}
	w.shards[exportID] = records

	return *run, nil
}

// RecordShardStart records the watermark a shard starts scanning at.
func (w *ImportExportShardWatermark) RecordShardStart(exportID string, shard int) (ShardRecord, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	run, ok := w.exports[exportID]
	if !ok {
		return ShardRecord{}, ErrExportNotFound
	}
	records := w.shards[exportID]
	if shard < 0 || shard >= len(records) {
		return ShardRecord{}, ErrShardOutOfRange
	}
	if run.State != ExportStateOpen {
		return ShardRecord{}, ErrShardState
	}
	record := records[shard]
	if record.State != ShardStatePending {
		return cloneShardRecord(record), ErrShardState
	}

	record.State = ShardStateScanning
	record.StartWatermark = w.watermark
	record.Attempt++
	return cloneShardRecord(record), nil
}

// SealShard records the watermark a shard is sealed at.
func (w *ImportExportShardWatermark) SealShard(exportID string, shard int, columns []string) (ShardRecord, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if _, ok := w.exports[exportID]; !ok {
		return ShardRecord{}, ErrExportNotFound
	}
	records := w.shards[exportID]
	if shard < 0 || shard >= len(records) {
		return ShardRecord{}, ErrShardOutOfRange
	}
	record := records[shard]
	if record.State != ShardStateScanning {
		return cloneShardRecord(record), ErrShardState
	}

	record.Columns = cloneStrings(columns)
	currentWatermark := w.watermark
	record.SealWatermark = currentWatermark

	if currentWatermark != record.StartWatermark {
		record.State = ShardStateVoided
		return cloneShardRecord(record), ErrWatermarkDrift
	}

	record.State = ShardStateSealed
	return cloneShardRecord(record), nil
}

// VoidShard marks one shard as unusable.
func (w *ImportExportShardWatermark) VoidShard(exportID string, shard int, reason string) (ShardRecord, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if _, ok := w.exports[exportID]; !ok {
		return ShardRecord{}, ErrExportNotFound
	}
	records := w.shards[exportID]
	if shard < 0 || shard >= len(records) {
		return ShardRecord{}, ErrShardOutOfRange
	}
	record := records[shard]
	if record.State != ShardStateScanning && record.State != ShardStateSealed {
		return cloneShardRecord(record), ErrShardState
	}

	record.State = ShardStateVoided
	record.Reason = reason
	return cloneShardRecord(record), nil
}

// ReexportShard resets one shard so it can be exported again.
func (w *ImportExportShardWatermark) ReexportShard(exportID string, shard int) (ShardRecord, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if _, ok := w.exports[exportID]; !ok {
		return ShardRecord{}, ErrExportNotFound
	}
	records := w.shards[exportID]
	if shard < 0 || shard >= len(records) {
		return ShardRecord{}, ErrShardOutOfRange
	}
	record := records[shard]
	if record.State != ShardStateVoided && record.State != ShardStateSealed {
		return cloneShardRecord(record), ErrShardState
	}

	record.State = ShardStatePending
	record.StartWatermark = 0
	record.SealWatermark = 0
	record.Columns = nil
	record.Reason = ""
	return cloneShardRecord(record), nil
}

// AssembleArtifact collects sealed shards into one artifact.
func (w *ImportExportShardWatermark) AssembleArtifact(exportID string, shards []int) (Artifact, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	run, ok := w.exports[exportID]
	if !ok {
		return Artifact{}, ErrExportNotFound
	}
	records := w.shards[exportID]

	ordered := cloneInts(shards)
	sort.Ints(ordered)

	selected := make([]*ShardRecord, 0, len(ordered))
	for _, shard := range ordered {
		if shard < 0 || shard >= len(records) {
			return Artifact{}, ErrShardOutOfRange
		}
		record := records[shard]
		if record.State != ShardStateSealed {
			return Artifact{}, ErrShardNotSealed
		}
		selected = append(selected, record)
	}
	for _, record := range selected {
		if record.SealWatermark != run.ManifestWatermark {
			return Artifact{}, ErrWatermarkMismatch
		}
	}

	artifact := &Artifact{
		ExportID:    exportID,
		Watermark:   run.ManifestWatermark,
		Shards:      ordered,
		State:       ArtifactStateAssembled,
		AssembledAt: w.currentTime(),
	}
	w.artifacts[exportID] = artifact
	return cloneArtifact(artifact), nil
}

// PublishArtifact publishes an assembled artifact after re-checking every shard.
func (w *ImportExportShardWatermark) PublishArtifact(exportID string) (Artifact, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	run, ok := w.exports[exportID]
	if !ok {
		return Artifact{}, ErrExportNotFound
	}
	artifact, ok := w.artifacts[exportID]
	if !ok {
		return Artifact{}, ErrArtifactNotAssembled
	}
	if run.State == ExportStatePublished || artifact.State == ArtifactStatePublished {
		return cloneArtifact(artifact), ErrArtifactPublished
	}

	records := w.shards[exportID]
	for _, shard := range artifact.Shards {
		if shard < 0 || shard >= len(records) {
			return Artifact{}, ErrWatermarkMismatch
		}
		record := records[shard]
		if record.State != ShardStateSealed || record.SealWatermark != run.ManifestWatermark {
			return Artifact{}, ErrWatermarkMismatch
		}
	}

	publishedAt := w.currentTime()
	artifact.State = ArtifactStatePublished
	artifact.PublishedAt = publishedAt
	run.State = ExportStatePublished
	run.PublishedAt = publishedAt
	return cloneArtifact(artifact), nil
}

// ShardState returns one shard record.
func (w *ImportExportShardWatermark) ShardState(exportID string, shard int) (ShardRecord, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	records, ok := w.shards[exportID]
	if !ok || shard < 0 || shard >= len(records) || records[shard] == nil {
		return ShardRecord{}, false
	}
	return cloneShardRecord(records[shard]), true
}

// ExportState returns one export run record.
func (w *ImportExportShardWatermark) ExportState(exportID string) (ExportRun, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	run, ok := w.exports[exportID]
	if !ok {
		return ExportRun{}, false
	}
	return *run, true
}

// GetArtifact returns the artifact of one export.
func (w *ImportExportShardWatermark) GetArtifact(exportID string) (Artifact, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	artifact, ok := w.artifacts[exportID]
	if !ok {
		return Artifact{}, false
	}
	return cloneArtifact(artifact), true
}

type snapshotDTO struct {
	Watermark int                       `json:"watermark"`
	Canonical string                    `json:"canonical"`
	Now       time.Time                 `json:"now"`
	Config    ShardConfig               `json:"config"`
	Versions  []SchemaVersion           `json:"versions"`
	Exports   map[string]*ExportRun     `json:"exports"`
	Shards    map[string][]*ShardRecord `json:"shards"`
	Artifacts map[string]*Artifact      `json:"artifacts"`
}

type snapshotEnvelope struct {
	Magic   string `json:"magic"`
	Format  int    `json:"format"`
	CRC     uint32 `json:"crc32"`
	Payload string `json:"payload"`
}

func (dto *snapshotDTO) validate() error {
	if dto.Watermark < 0 {
		return ErrBadSnapshot
	}
	for exportID, run := range dto.Exports {
		if run == nil || run.ExportID != exportID {
			return ErrBadSnapshot
		}
		if run.State != ExportStateOpen && run.State != ExportStatePublished {
			return ErrBadSnapshot
		}
		if run.ShardCount < 1 {
			return ErrBadSnapshot
		}
		records, ok := dto.Shards[exportID]
		if !ok || len(records) != run.ShardCount {
			return ErrBadSnapshot
		}
		for shard, record := range records {
			if record == nil || record.Shard != shard || record.ExportID != exportID {
				return ErrBadSnapshot
			}
			switch record.State {
			case ShardStatePending, ShardStateScanning, ShardStateSealed, ShardStateVoided:
			default:
				return ErrBadSnapshot
			}
			if record.Attempt < 0 || record.StartWatermark < 0 || record.SealWatermark < 0 {
				return ErrBadSnapshot
			}
		}
	}
	for exportID, artifact := range dto.Artifacts {
		if artifact == nil || artifact.ExportID != exportID {
			return ErrBadSnapshot
		}
		if _, ok := dto.Exports[exportID]; !ok {
			return ErrBadSnapshot
		}
		if artifact.State != ArtifactStateAssembled && artifact.State != ArtifactStatePublished {
			return ErrBadSnapshot
		}
		if artifact.Watermark < 0 {
			return ErrBadSnapshot
		}
	}
	for _, version := range dto.Versions {
		if version.Watermark <= 0 || len(version.Columns) == 0 {
			return ErrBadSnapshot
		}
	}
	return nil
}

// Snapshot serialises the pipeline for recovery.
func (w *ImportExportShardWatermark) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	dto := snapshotDTO{
		Watermark: w.watermark,
		Canonical: w.canonical,
		Now:       w.now,
		Config:    w.cfg,
		Versions:  make([]SchemaVersion, 0, len(w.versions)),
		Exports:   w.exports,
		Shards:    w.shards,
		Artifacts: w.artifacts,
	}
	for _, version := range w.versions {
		dto.Versions = append(dto.Versions, SchemaVersion{
			Watermark:    version.Watermark,
			Columns:      cloneStrings(version.Columns),
			Canonical:    version.Canonical,
			Changed:      version.Changed,
			RegisteredAt: version.RegisteredAt,
		})
	}

	payload, err := json.Marshal(&dto)
	if err != nil {
		return nil, err
	}
	envelope := snapshotEnvelope{
		Magic:   snapshotMagic,
		Format:  snapshotFormat,
		CRC:     crc32.ChecksumIEEE(payload),
		Payload: base64.StdEncoding.EncodeToString(payload),
	}
	return json.Marshal(&envelope)
}

// Restore replaces the pipeline content with a snapshot payload.
func (w *ImportExportShardWatermark) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Format != snapshotFormat {
		return ErrBadSnapshot
	}
	payload, err := base64.StdEncoding.DecodeString(envelope.Payload)
	if err != nil {
		return ErrBadSnapshot
	}
	if crc32.ChecksumIEEE(payload) != envelope.CRC {
		return ErrBadSnapshot
	}

	var dto snapshotDTO
	if err := json.Unmarshal(payload, &dto); err != nil {
		return ErrBadSnapshot
	}
	if err := dto.validate(); err != nil {
		return ErrBadSnapshot
	}

	dto.Config = normalizeShardConfig(dto.Config)
	if dto.Exports == nil {
		dto.Exports = make(map[string]*ExportRun)
	}
	if dto.Shards == nil {
		dto.Shards = make(map[string][]*ShardRecord)
	}
	if dto.Artifacts == nil {
		dto.Artifacts = make(map[string]*Artifact)
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.cfg = dto.Config
	w.now = dto.Now
	w.watermark = dto.Watermark
	w.canonical = dto.Canonical
	versions := make([]*SchemaVersion, len(dto.Versions))
	for index := range dto.Versions {
		version := dto.Versions[index]
		versions[index] = &version
	}
	w.versions = versions
	w.exports = dto.Exports
	w.shards = dto.Shards
	w.artifacts = dto.Artifacts
	return nil
}
