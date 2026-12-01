package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidSource   = errors.New("invalid source")
	ErrEmptySource     = errors.New("empty source")
	ErrSourceNotFound  = errors.New("source not found")
	ErrInvalidMapping  = errors.New("invalid mapping")
	ErrMappingExists   = errors.New("mapping version already registered")
	ErrMappingNotFound = errors.New("mapping version not found")
	ErrPlanNotFound    = errors.New("plan not found")
	ErrPlanLimit       = errors.New("open plan limit reached")
	ErrTooManyRows     = errors.New("row limit reached")
	ErrPlanExpired     = errors.New("plan expired")
	ErrPlanInvalidated = errors.New("plan invalidated")
	ErrStateConflict   = errors.New("plan state conflict")
	ErrBadSnapshot     = errors.New("malformed import snapshot")
)

// Plan states.
const (
	PlanStateReady       = "ready"
	PlanStateCommitted   = "committed"
	PlanStateCanceled    = "canceled"
	PlanStateInvalidated = "invalidated"
	PlanStateExpired     = "expired"
)

// Row actions frozen into a plan.
const (
	RowActionInsert = "insert"
	RowActionUpdate = "update"
	RowActionReject = "reject"
)

// Reject reasons recorded for rejected rows.
const (
	RejectReasonFieldCount  = "field_count"
	RejectReasonEmptyID     = "empty_id"
	RejectReasonBadAmount   = "bad_amount"
	RejectReasonDuplicateID = "duplicate_id"
)

const snapshotVersion = 1

// ImportConfig carries the hard limits of the module.
type ImportConfig struct {
	MaxRows  int
	PlanTTL  time.Duration
	MaxPlans int
}

// SourceRef is one uploaded source file and its content fingerprint.
type SourceRef struct {
	SourceID    string
	Name        string
	Fingerprint string
	Bytes       int
	Revision    int
}

// MappingSpec is one registered column mapping version.
type MappingSpec struct {
	Version int
	Fields  []string
}

// RowDecision is the frozen conclusion for one source line.
type RowDecision struct {
	Line     int
	Action   string
	TargetID string
	Reason   string
}

// ImportPlan is the frozen preview result of one source and mapping pair.
type ImportPlan struct {
	PlanID         string
	SourceID       string
	Fingerprint    string
	MappingVersion int
	State          string
	CreatedAt      time.Time
	ExpiresAt      time.Time
	Rows           []RowDecision
	InsertCount    int
	UpdateCount    int
	RejectCount    int
}

// TargetRow is one row of the target table.
type TargetRow struct {
	ID     string
	Name   string
	Amount int
}

// RejectedRow is one rejected line kept in the plan ledger.
type RejectedRow struct {
	Line     int
	TargetID string
	Reason   string
}

// CommitResult is the outcome of one plan commit.
type CommitResult struct {
	PlanID   string
	Inserted int
	Updated  int
	Rejected int
	State    string
}

// sourceRecord keeps the registered reference together with its raw content.
type sourceRecord struct {
	ref     SourceRef
	content []byte
}

// plannedEntry is the fully frozen per-line payload used when a plan commits.
type plannedEntry struct {
	Line   int    `json:"line"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	Amount int    `json:"amount"`
	Action string `json:"action"`
	Reason string `json:"reason"`
}

// planRecord is the internal plan aggregate: the exported frozen plan plus
// the full row payloads, the reject ledger and the cached first commit result.
type planRecord struct {
	plan    ImportPlan
	entries []plannedEntry
	result  *CommitResult
}

// snapshotFile is the serialised payload of the whole module.
type snapshotFile struct {
	Version  int           `json:"version"`
	Seq      int64         `json:"seq"`
	Config   ImportConfig  `json:"config"`
	Now      time.Time     `json:"now"`
	Sources  []sourceSnap  `json:"sources"`
	Mappings []MappingSpec `json:"mappings"`
	Plans    []planSnap    `json:"plans"`
	Target   []TargetRow   `json:"target"`
}

type sourceSnap struct {
	Ref     SourceRef `json:"ref"`
	Content []byte    `json:"content"`
}

type planSnap struct {
	Plan    ImportPlan     `json:"plan"`
	Entries []plannedEntry `json:"entries"`
	Result  *CommitResult  `json:"result,omitempty"`
}

// ImportExportPlanPreview owns sources, mappings, plans and the target table.
type ImportExportPlanPreview struct {
	cfg       ImportConfig
	now       time.Time
	mu        sync.Mutex
	seq       int64
	sources   map[string]*sourceRecord
	mappings  map[int]MappingSpec
	plans     map[string]*planRecord
	planOrder []string
	target    map[string]TargetRow
}

// NewImportExportPlanPreview builds an empty module with the given limits.
func NewImportExportPlanPreview(cfg ImportConfig) *ImportExportPlanPreview {
	return &ImportExportPlanPreview{
		cfg:      cfg,
		sources:  make(map[string]*sourceRecord),
		mappings: make(map[int]MappingSpec),
		plans:    make(map[string]*planRecord),
		target:   make(map[string]TargetRow),
	}
}

// Config returns the limits the module was built with.
func (p *ImportExportPlanPreview) Config() ImportConfig {
	return p.cfg
}

// SetNow moves the module clock used for plan validity.
func (p *ImportExportPlanPreview) SetNow(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.now = now
}

func (p *ImportExportPlanPreview) clockNow() time.Time {
	if p.now.IsZero() {
		return time.Now()
	}
	return p.now
}

func (p *ImportExportPlanPreview) initMapsLocked() {
	if p.sources == nil {
		p.sources = make(map[string]*sourceRecord)
	}
	if p.mappings == nil {
		p.mappings = make(map[int]MappingSpec)
	}
	if p.plans == nil {
		p.plans = make(map[string]*planRecord)
	}
	if p.target == nil {
		p.target = make(map[string]TargetRow)
	}
}

// newID returns a process-unique identifier. The caller must hold p.mu.
func (p *ImportExportPlanPreview) newID(prefix string) string {
	p.seq++
	return fmt.Sprintf("%s-%d", prefix, p.seq)
}

func sha256Fingerprint(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func cloneFields(fields []string) []string {
	if fields == nil {
		return nil
	}
	return append([]string(nil), fields...)
}

func cloneMapping(spec MappingSpec) MappingSpec {
	spec.Fields = cloneFields(spec.Fields)
	return spec
}

func clonePlan(plan ImportPlan) ImportPlan {
	plan.Rows = append([]RowDecision(nil), plan.Rows...)
	return plan
}

// currentMappingLocked returns the registered mapping with the highest version.
// The caller must hold p.mu.
func (p *ImportExportPlanPreview) currentMappingLocked() (MappingSpec, bool) {
	highest := 0
	found := false
	for version := range p.mappings {
		if !found || version > highest {
			highest = version
			found = true
		}
	}
	if !found {
		return MappingSpec{}, false
	}
	return cloneMapping(p.mappings[highest]), true
}

func validPlanState(state string) bool {
	switch state {
	case PlanStateReady, PlanStateCommitted, PlanStateCanceled, PlanStateInvalidated, PlanStateExpired:
		return true
	default:
		return false
	}
}

// parseSourceEntries turns raw source bytes into frozen per-line entries.
// Line numbers are physical 1-based lines; blank lines are skipped without
// shifting subsequent line numbers.
func parseSourceEntries(content []byte, target map[string]TargetRow, maxRows int) ([]plannedEntry, error) {
	lines := strings.Split(string(content), "\n")
	entries := make([]plannedEntry, 0, len(lines))
	seenIDs := make(map[string]struct{})
	nonEmptyLines := 0

	for index, rawLine := range lines {
		lineNumber := index + 1
		line := strings.TrimSuffix(rawLine, "\r")
		if line == "" {
			continue
		}
		nonEmptyLines++

		entry := plannedEntry{Line: lineNumber}
		columns := strings.Split(line, ",")
		if len(columns) != 3 {
			entry.Action = RowActionReject
			entry.Reason = RejectReasonFieldCount
			if len(columns) > 0 {
				entry.ID = strings.TrimSpace(columns[0])
			}
			entries = append(entries, entry)
			continue
		}

		id := strings.TrimSpace(columns[0])
		name := strings.TrimSpace(columns[1])
		amountText := strings.TrimSpace(columns[2])

		if id == "" {
			entry.Action = RowActionReject
			entry.Reason = RejectReasonEmptyID
			entries = append(entries, entry)
			continue
		}

		amount, err := strconv.Atoi(amountText)
		if err != nil || amount < 0 {
			entry.ID = id
			entry.Name = name
			entry.Action = RowActionReject
			entry.Reason = RejectReasonBadAmount
			entries = append(entries, entry)
			continue
		}

		if _, duplicated := seenIDs[id]; duplicated {
			entry.ID = id
			entry.Name = name
			entry.Amount = amount
			entry.Action = RowActionReject
			entry.Reason = RejectReasonDuplicateID
			entries = append(entries, entry)
			continue
		}
		seenIDs[id] = struct{}{}

		entry.ID = id
		entry.Name = name
		entry.Amount = amount
		if _, exists := target[id]; exists {
			entry.Action = RowActionUpdate
		} else {
			entry.Action = RowActionInsert
		}
		entries = append(entries, entry)
	}

	if maxRows > 0 && nonEmptyLines > maxRows {
		return nil, ErrTooManyRows
	}
	return entries, nil
}

// createPlanLocked parses the current source content against one registered
// mapping and freezes a new ready plan. Every limit check runs before any
// state is inserted, so a failed preview leaves the module unchanged.
// The caller must hold p.mu.
func (p *ImportExportPlanPreview) createPlanLocked(sourceID string, mappingVersion int, now time.Time) (ImportPlan, error) {
	p.initMapsLocked()

	source, ok := p.sources[sourceID]
	if !ok {
		return ImportPlan{}, ErrSourceNotFound
	}
	if _, ok := p.mappings[mappingVersion]; !ok {
		return ImportPlan{}, ErrMappingNotFound
	}

	entries, err := parseSourceEntries(source.content, p.target, p.cfg.MaxRows)
	if err != nil {
		return ImportPlan{}, err
	}

	readyPlans := 0
	for _, record := range p.plans {
		if record.plan.State == PlanStateReady {
			readyPlans++
		}
	}
	if p.cfg.MaxPlans > 0 && readyPlans >= p.cfg.MaxPlans {
		return ImportPlan{}, ErrPlanLimit
	}

	planID := p.newID("plan")
	decisions := make([]RowDecision, 0, len(entries))
	insertCount, updateCount, rejectCount := 0, 0, 0
	for _, entry := range entries {
		decisions = append(decisions, RowDecision{
			Line:     entry.Line,
			Action:   entry.Action,
			TargetID: entry.ID,
			Reason:   entry.Reason,
		})
		switch entry.Action {
		case RowActionInsert:
			insertCount++
		case RowActionUpdate:
			updateCount++
		case RowActionReject:
			rejectCount++
		}
	}

	plan := ImportPlan{
		PlanID:         planID,
		SourceID:       source.ref.SourceID,
		Fingerprint:    source.ref.Fingerprint,
		MappingVersion: mappingVersion,
		State:          PlanStateReady,
		CreatedAt:      now,
		ExpiresAt:      now.Add(p.cfg.PlanTTL),
		Rows:           decisions,
		InsertCount:    insertCount,
		UpdateCount:    updateCount,
		RejectCount:    rejectCount,
	}

	p.plans[planID] = &planRecord{plan: plan, entries: entries}
	p.planOrder = append(p.planOrder, planID)
	return clonePlan(plan), nil
}

// UploadSource registers one source file and fingerprints its content.
func (p *ImportExportPlanPreview) UploadSource(name string, content []byte) (SourceRef, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.initMapsLocked()

	if strings.TrimSpace(name) == "" {
		return SourceRef{}, ErrInvalidSource
	}
	if len(content) == 0 {
		return SourceRef{}, ErrEmptySource
	}

	storedContent := append([]byte(nil), content...)
	ref := SourceRef{
		SourceID:    p.newID("src"),
		Name:        name,
		Fingerprint: sha256Fingerprint(storedContent),
		Bytes:       len(storedContent),
		Revision:    1,
	}
	p.sources[ref.SourceID] = &sourceRecord{ref: ref, content: storedContent}
	return ref, nil
}

// ReplaceSource replaces one source content and bumps its revision.
func (p *ImportExportPlanPreview) ReplaceSource(sourceID string, content []byte) (SourceRef, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	source, ok := p.sources[sourceID]
	if !ok {
		return SourceRef{}, ErrSourceNotFound
	}
	if len(content) == 0 {
		return SourceRef{}, ErrEmptySource
	}

	storedContent := append([]byte(nil), content...)
	source.content = storedContent
	source.ref.Revision++
	source.ref.Bytes = len(storedContent)
	source.ref.Fingerprint = sha256Fingerprint(storedContent)
	return source.ref, nil
}

// RegisterMapping adds one column mapping version.
func (p *ImportExportPlanPreview) RegisterMapping(version int, fields []string) (MappingSpec, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.initMapsLocked()

	if version <= 0 || len(fields) < 3 {
		return MappingSpec{}, ErrInvalidMapping
	}
	if _, exists := p.mappings[version]; exists {
		return MappingSpec{}, ErrMappingExists
	}

	spec := MappingSpec{Version: version, Fields: cloneFields(fields)}
	p.mappings[version] = cloneMapping(spec)
	return cloneMapping(spec), nil
}

// CurrentMapping returns the highest registered mapping version.
func (p *ImportExportPlanPreview) CurrentMapping() (MappingSpec, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.currentMappingLocked()
}

// Preview freezes per-row conclusions into a ready plan.
func (p *ImportExportPlanPreview) Preview(sourceID string, mappingVersion int) (ImportPlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.createPlanLocked(sourceID, mappingVersion, p.clockNow())
}

// GetPlan returns one plan record.
func (p *ImportExportPlanPreview) GetPlan(planID string) (ImportPlan, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	record, ok := p.plans[planID]
	if !ok {
		return ImportPlan{}, false
	}
	return clonePlan(record.plan), true
}

// CommitPlan applies exactly the frozen plan rows after rechecking bindings.
// A committed plan always returns the cached first result, including when
// commits arrive concurrently.
func (p *ImportExportPlanPreview) CommitPlan(planID string) (CommitResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.plans[planID]
	if !ok {
		return CommitResult{}, ErrPlanNotFound
	}
	plan := &record.plan

	switch plan.State {
	case PlanStateCommitted:
		if record.result != nil {
			return *record.result, nil
		}
		result := commitResultFromPlan(plan)
		record.result = &result
		return result, nil
	case PlanStateCanceled:
		return CommitResult{}, ErrStateConflict
	case PlanStateExpired:
		return CommitResult{}, ErrPlanExpired
	case PlanStateInvalidated:
		return CommitResult{}, ErrPlanInvalidated
	case PlanStateReady:
	default:
		return CommitResult{}, ErrStateConflict
	}

	now := p.clockNow()
	if !now.Before(plan.ExpiresAt) {
		plan.State = PlanStateExpired
		return CommitResult{}, ErrPlanExpired
	}

	source, ok := p.sources[plan.SourceID]
	if !ok {
		plan.State = PlanStateInvalidated
		return CommitResult{}, ErrPlanInvalidated
	}
	if sha256Fingerprint(source.content) != plan.Fingerprint {
		plan.State = PlanStateInvalidated
		return CommitResult{}, ErrPlanInvalidated
	}

	currentMapping, hasCurrent := p.currentMappingLocked()
	if !hasCurrent || currentMapping.Version != plan.MappingVersion {
		plan.State = PlanStateInvalidated
		return CommitResult{}, ErrPlanInvalidated
	}

	// Build the next target table from the current one plus every frozen
	// insert/update row, then swap the map in once. Map assignment cannot
	// fail, so the commit is fully all-or-nothing.
	nextTarget := make(map[string]TargetRow, len(p.target)+len(record.entries))
	for id, row := range p.target {
		nextTarget[id] = row
	}
	for _, entry := range record.entries {
		if entry.Action != RowActionInsert && entry.Action != RowActionUpdate {
			continue
		}
		nextTarget[entry.ID] = TargetRow{
			ID:     entry.ID,
			Name:   entry.Name,
			Amount: entry.Amount,
		}
	}
	p.target = nextTarget

	result := commitResultFromPlan(plan)
	plan.State = PlanStateCommitted
	record.result = &result
	return result, nil
}

func commitResultFromPlan(plan *ImportPlan) CommitResult {
	return CommitResult{
		PlanID:   plan.PlanID,
		Inserted: plan.InsertCount,
		Updated:  plan.UpdateCount,
		Rejected: plan.RejectCount,
		State:    PlanStateCommitted,
	}
}

// CancelPlan voids a ready plan without touching the target table.
func (p *ImportExportPlanPreview) CancelPlan(planID string) (ImportPlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.plans[planID]
	if !ok {
		return ImportPlan{}, ErrPlanNotFound
	}
	if record.plan.State != PlanStateReady {
		return ImportPlan{}, ErrStateConflict
	}

	record.plan.State = PlanStateCanceled
	return clonePlan(record.plan), nil
}

// RebuildPlan creates a fresh plan from the current source content and the
// current highest mapping version. Only invalidated or expired plans can be
// rebuilt; the source plan keeps its original state.
func (p *ImportExportPlanPreview) RebuildPlan(planID string) (ImportPlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.plans[planID]
	if !ok {
		return ImportPlan{}, ErrPlanNotFound
	}
	switch record.plan.State {
	case PlanStateInvalidated, PlanStateExpired:
	default:
		return ImportPlan{}, ErrStateConflict
	}

	currentMapping, hasCurrent := p.currentMappingLocked()
	if !hasCurrent {
		return ImportPlan{}, ErrMappingNotFound
	}
	return p.createPlanLocked(record.plan.SourceID, currentMapping.Version, p.clockNow())
}

// RejectedRows returns the reject ledger of one plan by original line. The
// ledger is frozen with the plan and stays queryable after commit even when
// the source file is later replaced or its lines removed.
func (p *ImportExportPlanPreview) RejectedRows(planID string) ([]RejectedRow, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, ok := p.plans[planID]
	if !ok {
		return nil, ErrPlanNotFound
	}

	ledger := make([]RejectedRow, 0, len(record.entries))
	for _, entry := range record.entries {
		if entry.Action != RowActionReject {
			continue
		}
		ledger = append(ledger, RejectedRow{
			Line:     entry.Line,
			TargetID: entry.ID,
			Reason:   entry.Reason,
		})
	}
	return ledger, nil
}

// TargetRows returns the target table ordered by row identifier.
func (p *ImportExportPlanPreview) TargetRows() []TargetRow {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.targetRowsLocked()
}

func (p *ImportExportPlanPreview) targetRowsLocked() []TargetRow {
	ids := make([]string, 0, len(p.target))
	for id := range p.target {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	rows := make([]TargetRow, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, p.target[id])
	}
	return rows
}

// Snapshot serialises sources (content plus fingerprint), mappings, plan row
// conclusions, the reject ledger and the target table. Absolute plan expiry
// instants are preserved so remaining validity is judged after restore.
func (p *ImportExportPlanPreview) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	snapshot := snapshotFile{
		Version:  snapshotVersion,
		Seq:      p.seq,
		Config:   p.cfg,
		Now:      p.clockNow(),
		Sources:  make([]sourceSnap, 0, len(p.sources)),
		Mappings: make([]MappingSpec, 0, len(p.mappings)),
		Plans:    make([]planSnap, 0, len(p.planOrder)),
		Target:   p.targetRowsLocked(),
	}

	sourceIDs := make([]string, 0, len(p.sources))
	for id := range p.sources {
		sourceIDs = append(sourceIDs, id)
	}
	sort.Strings(sourceIDs)
	for _, id := range sourceIDs {
		record := p.sources[id]
		snapshot.Sources = append(snapshot.Sources, sourceSnap{
			Ref:     record.ref,
			Content: append([]byte(nil), record.content...),
		})
	}

	versions := make([]int, 0, len(p.mappings))
	for version := range p.mappings {
		versions = append(versions, version)
	}
	sort.Ints(versions)
	for _, version := range versions {
		snapshot.Mappings = append(snapshot.Mappings, cloneMapping(p.mappings[version]))
	}

	for _, planID := range p.planOrder {
		record := p.plans[planID]
		snapshot.Plans = append(snapshot.Plans, planSnap{
			Plan:    clonePlan(record.plan),
			Entries: append([]plannedEntry(nil), record.entries...),
			Result:  record.result,
		})
	}

	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode import snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the module content with a snapshot payload. The payload is
// decoded and fully validated into fresh state first; the live state is only
// swapped in after every check passes, so a corrupt payload returns
// ErrBadSnapshot without disturbing existing plans or the target table.
func (p *ImportExportPlanPreview) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if snapshot.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version %d", ErrBadSnapshot, snapshot.Version)
	}

	sources := make(map[string]*sourceRecord, len(snapshot.Sources))
	for _, item := range snapshot.Sources {
		ref := item.Ref
		content := append([]byte(nil), item.Content...)
		if ref.SourceID == "" || ref.Revision < 1 || ref.Bytes != len(content) ||
			ref.Fingerprint != sha256Fingerprint(content) {
			return fmt.Errorf("%w: source record failed integrity check", ErrBadSnapshot)
		}
		if _, exists := sources[ref.SourceID]; exists {
			return fmt.Errorf("%w: duplicate source %q", ErrBadSnapshot, ref.SourceID)
		}
		sources[ref.SourceID] = &sourceRecord{ref: ref, content: content}
	}

	mappings := make(map[int]MappingSpec, len(snapshot.Mappings))
	for _, spec := range snapshot.Mappings {
		if spec.Version <= 0 || len(spec.Fields) < 3 {
			return fmt.Errorf("%w: mapping version %d is invalid", ErrBadSnapshot, spec.Version)
		}
		if _, exists := mappings[spec.Version]; exists {
			return fmt.Errorf("%w: duplicate mapping version %d", ErrBadSnapshot, spec.Version)
		}
		mappings[spec.Version] = cloneMapping(spec)
	}

	plans := make(map[string]*planRecord, len(snapshot.Plans))
	planOrder := make([]string, 0, len(snapshot.Plans))
	for _, item := range snapshot.Plans {
		plan := item.Plan
		if plan.PlanID == "" || !validPlanState(plan.State) {
			return fmt.Errorf("%w: plan record is invalid", ErrBadSnapshot)
		}
		if _, ok := sources[plan.SourceID]; !ok {
			return fmt.Errorf("%w: plan %q references unknown source", ErrBadSnapshot, plan.PlanID)
		}
		if _, ok := mappings[plan.MappingVersion]; !ok {
			return fmt.Errorf("%w: plan %q references unknown mapping", ErrBadSnapshot, plan.PlanID)
		}
		if len(plan.Rows) != len(item.Entries) {
			return fmt.Errorf("%w: plan %q row decisions do not match entries", ErrBadSnapshot, plan.PlanID)
		}
		if _, exists := plans[plan.PlanID]; exists {
			return fmt.Errorf("%w: duplicate plan %q", ErrBadSnapshot, plan.PlanID)
		}

		record := &planRecord{
			plan:    clonePlan(plan),
			entries: append([]plannedEntry(nil), item.Entries...),
		}
		if plan.State == PlanStateCommitted {
			if item.Result != nil {
				result := *item.Result
				record.result = &result
			} else {
				result := CommitResult{
					PlanID:   plan.PlanID,
					Inserted: plan.InsertCount,
					Updated:  plan.UpdateCount,
					Rejected: plan.RejectCount,
					State:    PlanStateCommitted,
				}
				record.result = &result
			}
		}
		plans[plan.PlanID] = record
		planOrder = append(planOrder, plan.PlanID)
	}

	target := make(map[string]TargetRow, len(snapshot.Target))
	for _, row := range snapshot.Target {
		if row.ID == "" {
			return fmt.Errorf("%w: target row has empty identifier", ErrBadSnapshot)
		}
		if _, exists := target[row.ID]; exists {
			return fmt.Errorf("%w: duplicate target row %q", ErrBadSnapshot, row.ID)
		}
		target[row.ID] = row
	}

	p.sources = sources
	p.mappings = mappings
	p.plans = plans
	p.planOrder = planOrder
	p.target = target
	p.seq = snapshot.Seq
	return nil
}
