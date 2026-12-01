package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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
	if cfg.MaxShardsPerExport == 0 {
		cfg.MaxShardsPerExport = 64
	}
	if cfg.MaxRetainedSchemaWatermarks == 0 {
		cfg.MaxRetainedSchemaWatermarks = 10
	}
	return &ImportExportShardWatermark{
		cfg:       cfg,
		exports:   make(map[string]*ExportRun),
		shards:    make(map[string][]*ShardRecord),
		artifacts: make(map[string]*Artifact),
	}
}

// Config returns the limits the pipeline was built with.
func (w *ImportExportShardWatermark) Config() ShardConfig {
	return w.cfg
}

// SetNow moves the pipeline clock.
func (w *ImportExportShardWatermark) SetNow(now time.Time) {
}

// RegisterSchemaVersion bumps the structural watermark when the column set changes.
func (w *ImportExportShardWatermark) RegisterSchemaVersion(columns []string) (SchemaVersion, error) {
	return SchemaVersion{}, errNotImplemented
}

// SchemaWatermark returns the current structural watermark.
func (w *ImportExportShardWatermark) SchemaWatermark() int {
	return 0
}

// SchemaVersions lists the retained schema versions, newest last.
func (w *ImportExportShardWatermark) SchemaVersions() []SchemaVersion {
	return nil
}

// StartExport opens one export pinned to the current structural watermark.
func (w *ImportExportShardWatermark) StartExport(exportID string, shardCount int) (ExportRun, error) {
	return ExportRun{}, errNotImplemented
}

// RecordShardStart records the watermark a shard starts scanning at.
func (w *ImportExportShardWatermark) RecordShardStart(exportID string, shard int) (ShardRecord, error) {
	return ShardRecord{}, errNotImplemented
}

// SealShard records the watermark a shard is sealed at.
func (w *ImportExportShardWatermark) SealShard(exportID string, shard int, columns []string) (ShardRecord, error) {
	return ShardRecord{}, errNotImplemented
}

// VoidShard marks one shard as unusable.
func (w *ImportExportShardWatermark) VoidShard(exportID string, shard int, reason string) (ShardRecord, error) {
	return ShardRecord{}, errNotImplemented
}

// ReexportShard resets one shard so it can be exported again.
func (w *ImportExportShardWatermark) ReexportShard(exportID string, shard int) (ShardRecord, error) {
	return ShardRecord{}, errNotImplemented
}

// AssembleArtifact collects sealed shards into one artifact.
func (w *ImportExportShardWatermark) AssembleArtifact(exportID string, shards []int) (Artifact, error) {
	return Artifact{}, errNotImplemented
}

// PublishArtifact publishes an assembled artifact after re-checking every shard.
func (w *ImportExportShardWatermark) PublishArtifact(exportID string) (Artifact, error) {
	return Artifact{}, errNotImplemented
}

// ShardState returns one shard record.
func (w *ImportExportShardWatermark) ShardState(exportID string, shard int) (ShardRecord, bool) {
	return ShardRecord{}, false
}

// ExportState returns one export run record.
func (w *ImportExportShardWatermark) ExportState(exportID string) (ExportRun, bool) {
	return ExportRun{}, false
}

// GetArtifact returns the artifact of one export.
func (w *ImportExportShardWatermark) GetArtifact(exportID string) (Artifact, bool) {
	return Artifact{}, false
}

// Snapshot serialises the pipeline for recovery.
func (w *ImportExportShardWatermark) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the pipeline content with a snapshot payload.
func (w *ImportExportShardWatermark) Restore(data []byte) error {
	return errNotImplemented
}
