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
	Degraded        bool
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
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// clockLocked returns the configured clock, falling back to wall time when unset.
// The caller must hold g.mu.
func (g *SearchReindexDivergence) clockLocked() time.Time {
	if !g.now.IsZero() {
		return g.now
	}
	return time.Now()
}

// activeTaskCountLocked counts rebuilds that still hold a concurrency slot.
// Published tasks release their slot. The caller must hold g.mu.
func activeTaskCountLocked(tasks map[string]*reindexRecord) int {
	active := 0
	for _, record := range tasks {
		if record.task.State != ReindexPublished {
			active++
		}
	}
	return active
}

// StartTask starts a rebuild task in the building state.
func (g *SearchReindexDivergence) StartTask(taskID string) (ReindexTask, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if strings.TrimSpace(taskID) == "" {
		return ReindexTask{}, ErrInvalidTask
	}
	if _, exists := g.tasks[taskID]; exists {
		return ReindexTask{}, ErrTaskExists
	}
	if activeTaskCountLocked(g.tasks) >= g.cfg.MaxConcurrency {
		return ReindexTask{}, ErrConcurrencyLimit
	}

	record := &reindexRecord{
		task: ReindexTask{
			ID:    taskID,
			State: ReindexBuilding,
		},
		source:      make(map[string]DocChange),
		index:       make(map[string]DocChange),
		divergences: make(map[string]Divergence),
		conflicts:   make(map[string]string),
	}
	g.tasks[taskID] = record
	return record.task, nil
}

// CaptureChange records one source change into the capture queue.
// It returns the current pending queue depth after the change is accepted.
func (g *SearchReindexDivergence) CaptureChange(taskID string, change DocChange) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.tasks[taskID]
	if !ok {
		return 0, ErrTaskNotFound
	}
	if record.task.State == ReindexPublished {
		return 0, ErrTaskPublished
	}
	if strings.TrimSpace(change.DocID) == "" || change.Version <= 0 {
		return 0, ErrInvalidChange
	}
	if record.queue >= g.cfg.MaxCaptureQueue {
		record.task.Degraded = true
		return 0, ErrCaptureBacklog
	}

	record.source[change.DocID] = change
	record.queue++
	record.task.Captured++
	// A freshly captured source change breaks any consecutive-empty streak.
	record.task.EmptySamples = 0
	return record.queue, nil
}

// ReportIndexed records the version currently present in the rebuilt index.
// Reporting is an index observation, not a source change: it never touches
// the capture queue or the empty-sample streak.
func (g *SearchReindexDivergence) ReportIndexed(taskID string, docID string, version int, deleted bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.tasks[taskID]
	if !ok {
		return ErrTaskNotFound
	}
	if record.task.State == ReindexPublished {
		return ErrTaskPublished
	}

	record.index[docID] = DocChange{DocID: docID, Version: version, Deleted: deleted}
	return nil
}

// ComputeDivergence compares source and index document by document.
func (g *SearchReindexDivergence) ComputeDivergence(taskID string) (DivergenceReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.tasks[taskID]
	if !ok {
		return DivergenceReport{TaskID: taskID}, ErrTaskNotFound
	}
	if record.task.State == ReindexPublished {
		return DivergenceReport{TaskID: taskID}, ErrTaskPublished
	}

	return g.computeLocked(record, taskID)
}

// computeLocked rebuilds the divergence set from both document views plus
// manual conflict markers. On limit overflow the existing set and task state
// are left untouched. The caller must hold g.mu.
func (g *SearchReindexDivergence) computeLocked(record *reindexRecord, taskID string) (DivergenceReport, error) {
	candidate := buildDivergences(record)

	var missing, versionLag, conflict int
	for _, divergence := range candidate {
		switch divergence.Kind {
		case DivergenceMissing:
			missing++
		case DivergenceVersionLag:
			versionLag++
		case DivergenceConflict:
			conflict++
		}
	}
	total := len(candidate)
	if total > g.cfg.MaxDivergence {
		return DivergenceReport{TaskID: taskID}, ErrDivergenceLimit
	}

	// Commit the comparison atomically inside the same critical section.
	record.divergences = candidate
	record.queue = 0
	record.task.State = ReindexConverging
	record.task.DivergenceCount = total

	return DivergenceReport{
		TaskID:     taskID,
		Missing:    missing,
		VersionLag: versionLag,
		Conflict:   conflict,
		Total:      total,
		Empty:      total == 0,
		ComputedAt: g.clockLocked(),
	}, nil
}

// buildDivergences performs the per-document comparison over the union of the
// source and index document keys and applies manual conflict markers. The
// returned map is keyed by document key so a document can never appear twice.
func buildDivergences(record *reindexRecord) map[string]Divergence {
	candidate := make(map[string]Divergence)

	keys := make(map[string]struct{}, len(record.source)+len(record.index))
	for docID := range record.source {
		keys[docID] = struct{}{}
	}
	for docID := range record.index {
		keys[docID] = struct{}{}
	}
	sortedKeys := make([]string, 0, len(keys))
	for docID := range keys {
		sortedKeys = append(sortedKeys, docID)
	}
	sort.Strings(sortedKeys)

	for _, docID := range sortedKeys {
		source, sourceOK := record.source[docID]
		indexed, indexOK := record.index[docID]

		var divergence Divergence
		switch {
		case sourceOK && !indexOK:
			// Source knows the document but the rebuilt index has no record.
			divergence = Divergence{
				DocID:         docID,
				Kind:          DivergenceMissing,
				SourceVersion: source.Version,
				IndexVersion:  0,
				Deleted:       source.Deleted,
				State:         DivergenceOpen,
			}
		case sourceOK && indexOK && source.Deleted && !indexed.Deleted:
			// Source deletion has not propagated: the product is still live
			// in the rebuilt index. This is a missing propagation item.
			divergence = Divergence{
				DocID:         docID,
				Kind:          DivergenceMissing,
				SourceVersion: source.Version,
				IndexVersion:  indexed.Version,
				Deleted:       true,
				State:         DivergenceOpen,
			}
		case sourceOK && indexOK && source.Deleted != indexed.Deleted:
			// Opposite deletion markers (index deleted while source is live).
			divergence = Divergence{
				DocID:         docID,
				Kind:          DivergenceConflict,
				SourceVersion: source.Version,
				IndexVersion:  indexed.Version,
				Deleted:       source.Deleted,
				State:         DivergenceOpen,
			}
		case sourceOK && indexOK && indexed.Version > source.Version:
			// Index is ahead of the source of truth.
			divergence = Divergence{
				DocID:         docID,
				Kind:          DivergenceConflict,
				SourceVersion: source.Version,
				IndexVersion:  indexed.Version,
				Deleted:       source.Deleted,
				State:         DivergenceOpen,
			}
		case sourceOK && indexOK && indexed.Version < source.Version:
			// Index version is behind the source version.
			divergence = Divergence{
				DocID:         docID,
				Kind:          DivergenceVersionLag,
				SourceVersion: source.Version,
				IndexVersion:  indexed.Version,
				Deleted:       source.Deleted,
				State:         DivergenceOpen,
			}
		case !sourceOK && indexOK:
			// The index carries a document the source view has no record of.
			divergence = Divergence{
				DocID:         docID,
				Kind:          DivergenceConflict,
				SourceVersion: 0,
				IndexVersion:  indexed.Version,
				Deleted:       indexed.Deleted,
				State:         DivergenceOpen,
			}
		default:
			// Both sides agree on version and deletion marker.
			continue
		}
		candidate[docID] = divergence
	}

	// Manual conflict markers keep the document in the set even when the
	// numeric versions are equal, and refresh versions so a source rollback
	// is re-compared against the rolled-back version.
	for docID, reason := range record.conflicts {
		divergence, exists := candidate[docID]
		if !exists {
			divergence = Divergence{DocID: docID, Kind: DivergenceConflict, State: DivergenceOpen}
			if source, ok := record.source[docID]; ok {
				divergence.SourceVersion = source.Version
				divergence.Deleted = source.Deleted
			}
			if indexed, ok := record.index[docID]; ok {
				divergence.IndexVersion = indexed.Version
			}
		}
		divergence.Kind = DivergenceConflict
		divergence.Reason = reason
		divergence.State = DivergenceOpen
		candidate[docID] = divergence
	}

	return candidate
}

// ListDivergences lists the current document divergence set sorted by document
// key. Every entry is a value copy so callers cannot mutate internal state.
func (g *SearchReindexDivergence) ListDivergences(taskID string) []Divergence {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.tasks[taskID]
	if !ok {
		return nil
	}

	docIDs := make([]string, 0, len(record.divergences))
	for docID := range record.divergences {
		docIDs = append(docIDs, docID)
	}
	sort.Strings(docIDs)

	result := make([]Divergence, 0, len(docIDs))
	for _, docID := range docIDs {
		result = append(result, record.divergences[docID])
	}
	return result
}

// RewriteDocument writes one diverging document from the source view into the
// rebuilt index, then removes the item from the divergence set.
func (g *SearchReindexDivergence) RewriteDocument(taskID, docID string) (Divergence, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.tasks[taskID]
	if !ok {
		return Divergence{}, ErrTaskNotFound
	}
	if record.task.State == ReindexPublished {
		return Divergence{}, ErrTaskPublished
	}

	divergence, exists := record.divergences[docID]
	if !exists {
		return Divergence{}, ErrNoDivergence
	}

	source, sourceOK := record.source[docID]
	if !sourceOK || source.Version != divergence.SourceVersion || source.Deleted != divergence.Deleted {
		// The source moved after the divergence was computed; keep the index
		// and the recorded divergence untouched.
		return Divergence{}, ErrSourceMoved
	}

	// Apply the source document exactly, including its deletion marker.
	record.index[docID] = DocChange{
		DocID:   docID,
		Version: source.Version,
		Deleted: source.Deleted,
	}

	divergence.IndexVersion = source.Version
	divergence.Deleted = source.Deleted
	divergence.State = DivergenceRewritten

	delete(record.divergences, docID)
	delete(record.conflicts, docID)
	record.task.Rewritten++
	record.task.DivergenceCount = len(record.divergences)

	return divergence, nil
}

// MarkConflict attaches an explicit conflict reason to a source document and
// keeps it in the divergence set until a rewrite resolves it.
func (g *SearchReindexDivergence) MarkConflict(taskID, docID, reason string) (Divergence, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.tasks[taskID]
	if !ok {
		return Divergence{}, ErrTaskNotFound
	}

	source, sourceOK := record.source[docID]
	if !sourceOK {
		return Divergence{}, ErrDocNotFound
	}
	if _, marked := record.conflicts[docID]; marked {
		return Divergence{}, ErrConflictExists
	}

	record.conflicts[docID] = reason

	divergence, exists := record.divergences[docID]
	if !exists {
		divergence = Divergence{DocID: docID, State: DivergenceOpen}
	}
	divergence.Kind = DivergenceConflict
	divergence.Reason = reason
	divergence.State = DivergenceOpen
	divergence.SourceVersion = source.Version
	divergence.Deleted = source.Deleted
	if indexed, ok := record.index[docID]; ok {
		divergence.IndexVersion = indexed.Version
	}

	record.divergences[docID] = divergence
	record.task.DivergenceCount = len(record.divergences)

	return divergence, nil
}

// SampleStability re-compares the task and counts consecutive empty samples.
// Publication happens only when the recomputed set is empty and the required
// number of consecutive empty samples has been reached.
func (g *SearchReindexDivergence) SampleStability(taskID string) (StabilityResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.tasks[taskID]
	if !ok {
		return StabilityResult{TaskID: taskID, Required: g.cfg.RequiredSamples}, ErrTaskNotFound
	}
	if record.task.State == ReindexPublished {
		return StabilityResult{TaskID: taskID, Required: g.cfg.RequiredSamples}, ErrTaskPublished
	}
	if record.task.State != ReindexConverging {
		return StabilityResult{TaskID: taskID, Required: g.cfg.RequiredSamples}, ErrTaskState
	}

	report, err := g.computeLocked(record, taskID)
	if err != nil {
		return StabilityResult{TaskID: taskID, Required: g.cfg.RequiredSamples}, err
	}

	if report.Empty {
		record.task.EmptySamples++
		if record.task.EmptySamples >= g.cfg.RequiredSamples {
			record.task.State = ReindexPublished
		}
	} else {
		record.task.EmptySamples = 0
	}

	return StabilityResult{
		TaskID:          taskID,
		Empty:           report.Empty,
		EmptySamples:    record.task.EmptySamples,
		Required:        g.cfg.RequiredSamples,
		Publishable:     record.task.State == ReindexPublished,
		DivergenceCount: record.task.DivergenceCount,
	}, nil
}

// TaskState returns a copy of the rebuild task.
func (g *SearchReindexDivergence) TaskState(taskID string) (ReindexTask, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.tasks[taskID]
	if !ok {
		return ReindexTask{}, false
	}
	return record.task, true
}

// PendingChanges reports how many captured changes are not yet compared.
func (g *SearchReindexDivergence) PendingChanges(taskID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.tasks[taskID]
	if !ok {
		return 0
	}
	return record.queue
}

// Snapshot serialises every rebuild task for recovery. The lock is held for
// the whole marshal so callers never observe a half-updated document view.
func (g *SearchReindexDivergence) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := reindexSnapshot{
		Now:   g.now,
		Tasks: make([]reindexTaskSnapshot, 0, len(g.tasks)),
	}

	taskIDs := make([]string, 0, len(g.tasks))
	for taskID := range g.tasks {
		taskIDs = append(taskIDs, taskID)
	}
	sort.Strings(taskIDs)

	for _, taskID := range taskIDs {
		record := g.tasks[taskID]
		snapshot.Tasks = append(snapshot.Tasks, reindexTaskSnapshot{
			Task:        record.task,
			Source:      record.source,
			Index:       record.index,
			Divergences: record.divergences,
			Conflicts:   record.conflicts,
			Queue:       record.queue,
		})
	}

	return json.Marshal(snapshot)
}

// Restore replaces the rebuild registry with a snapshot payload. The payload
// is fully decoded and validated before the live registry is touched, so a
// corrupt snapshot leaves the current state intact.
func (g *SearchReindexDivergence) Restore(data []byte) error {
	var snapshot reindexSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}

	restoredTasks := make(map[string]*reindexRecord, len(snapshot.Tasks))
	for _, taskSnapshot := range snapshot.Tasks {
		taskID := taskSnapshot.Task.ID
		if strings.TrimSpace(taskID) == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := restoredTasks[taskID]; duplicate {
			return ErrBadSnapshot
		}

		record := &reindexRecord{
			task:        taskSnapshot.Task,
			source:      taskSnapshot.Source,
			index:       taskSnapshot.Index,
			divergences: taskSnapshot.Divergences,
			conflicts:   taskSnapshot.Conflicts,
			queue:       taskSnapshot.Queue,
		}
		if record.source == nil {
			record.source = make(map[string]DocChange)
		}
		if record.index == nil {
			record.index = make(map[string]DocChange)
		}
		if record.divergences == nil {
			record.divergences = make(map[string]Divergence)
		}
		if record.conflicts == nil {
			record.conflicts = make(map[string]string)
		}
		restoredTasks[taskID] = record
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.tasks = restoredTasks
	if !snapshot.Now.IsZero() {
		g.now = snapshot.Now
	}
	return nil
}
