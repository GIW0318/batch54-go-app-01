package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidTask      = errors.New("invalid reindex task")
	ErrTaskExists       = errors.New("reindex task already exists")
	ErrTaskNotFound     = errors.New("reindex task not found")
	ErrTaskPublished    = errors.New("reindex task already publishable")
	ErrTaskState        = errors.New("reindex task is not converging")
	ErrConcurrencyLimit = errors.New("reindex concurrency limit reached")
	ErrInvalidChange    = errors.New("invalid document change")
	ErrCaptureBacklog   = errors.New("change capture queue is full")
	ErrDocNotFound      = errors.New("document not found")
	ErrDivergenceLimit  = errors.New("divergence set limit reached")
	ErrNoDivergence     = errors.New("document has no divergence")
	ErrSourceMoved      = errors.New("source document moved since divergence was computed")
	ErrConflictExists   = errors.New("document conflict already marked")
	ErrBadSnapshot      = errors.New("malformed reindex snapshot")
)

// Divergence kinds between the rebuilt index and the source of truth.
const (
	DivergenceMissing    = "missing"
	DivergenceVersionLag = "version_lag"
	DivergenceConflict   = "conflict"
)

// Divergence lifecycle states.
const (
	DivergenceOpen      = "open"
	DivergenceRewritten = "rewritten"
)

// Reindex task states.
const (
	ReindexBuilding   = "building"
	ReindexConverging = "converging"
	ReindexPublished  = "publishable"
)

// ReindexConfig carries the hard limits of one rebuild.
type ReindexConfig struct {
	MaxDivergence   int
	RequiredSamples int
	MaxConcurrency  int
	MaxCaptureQueue int
}

// DocChange is one captured source change or one indexed document version.
type DocChange struct {
	DocID   string
	Version int
	Deleted bool
}

// Divergence is one document level difference between source and index.
type Divergence struct {
	DocID         string
	Kind          string
	SourceVersion int
	IndexVersion  int
	Deleted       bool
	Reason        string
	State         string
}

// DivergenceReport is the count breakdown of one comparison.
type DivergenceReport struct {
	TaskID     string
	Missing    int
	VersionLag int
	Conflict   int
	Total      int
	Empty      bool
	ComputedAt time.Time
}

// ReindexTask is the persisted progress of one rebuild.
type ReindexTask struct {
	ID              string
	State           string
	EmptySamples    int
	DivergenceCount int
	Captured        int
	Rewritten       int
}

// StabilityResult is the outcome of one publication sampling step.
type StabilityResult struct {
	TaskID          string
	Empty           bool
	EmptySamples    int
	Required        int
	Publishable     bool
	DivergenceCount int
}

// SearchReindexDivergence owns rebuild tasks and their document divergence sets.
type SearchReindexDivergence struct {
	mu    sync.Mutex
	cfg   ReindexConfig
	now   time.Time
	tasks map[string]*reindexRecord
}

type reindexRecord struct {
	task        ReindexTask
	source      map[string]DocChange
	index       map[string]DocChange
	divergences map[string]Divergence
	conflicts   map[string]string
	queue       int
}

// NewSearchReindexDivergence builds an empty rebuild registry.
func NewSearchReindexDivergence(cfg ReindexConfig) *SearchReindexDivergence {
	return &SearchReindexDivergence{cfg: cfg, tasks: make(map[string]*reindexRecord)}
}

// Config returns the limits the registry was built with.
func (g *SearchReindexDivergence) Config() ReindexConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetNow moves the rebuild clock.
func (g *SearchReindexDivergence) SetNow(now time.Time) {
}

// StartTask starts a rebuild task in the building state.
func (g *SearchReindexDivergence) StartTask(taskID string) (ReindexTask, error) {
	return ReindexTask{}, errNotImplemented
}

// CaptureChange records one source change into the capture queue.
func (g *SearchReindexDivergence) CaptureChange(taskID string, change DocChange) (int, error) {
	return 0, errNotImplemented
}

// ReportIndexed records the version currently present in the rebuilt index.
func (g *SearchReindexDivergence) ReportIndexed(taskID string, docID string, version int, deleted bool) error {
	return errNotImplemented
}

// ComputeDivergence compares source and index document by document.
func (g *SearchReindexDivergence) ComputeDivergence(taskID string) (DivergenceReport, error) {
	return DivergenceReport{}, errNotImplemented
}

// ListDivergences lists the current document divergence set.
func (g *SearchReindexDivergence) ListDivergences(taskID string) []Divergence {
	return nil
}

// RewriteDocument writes one document from source into the rebuilt index.
func (g *SearchReindexDivergence) RewriteDocument(taskID, docID string) (Divergence, error) {
	return Divergence{}, errNotImplemented
}

// MarkConflict marks one document as needing an explicit source decision.
func (g *SearchReindexDivergence) MarkConflict(taskID, docID, reason string) (Divergence, error) {
	return Divergence{}, errNotImplemented
}

// SampleStability samples the divergence set for publication readiness.
func (g *SearchReindexDivergence) SampleStability(taskID string) (StabilityResult, error) {
	return StabilityResult{}, errNotImplemented
}

// TaskState returns a copy of the rebuild task.
func (g *SearchReindexDivergence) TaskState(taskID string) (ReindexTask, bool) {
	return ReindexTask{}, false
}

// PendingChanges reports how many captured changes are not yet compared.
func (g *SearchReindexDivergence) PendingChanges(taskID string) int {
	return 0
}

type reindexTaskSnapshot struct {
	Task        ReindexTask           `json:"task"`
	Source      map[string]DocChange  `json:"source"`
	Index       map[string]DocChange  `json:"index"`
	Divergences map[string]Divergence `json:"divergences"`
	Conflicts   map[string]string     `json:"conflicts"`
	Queue       int                   `json:"queue"`
}

type reindexSnapshot struct {
	Now   time.Time             `json:"now"`
	Tasks []reindexTaskSnapshot `json:"tasks"`
}

// Snapshot serialises every rebuild task for recovery.
func (g *SearchReindexDivergence) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the rebuild registry with a snapshot payload.
func (g *SearchReindexDivergence) Restore(data []byte) error {
	return errNotImplemented
}
