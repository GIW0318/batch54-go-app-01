package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidRowID      = errors.New("invalid row id")
	ErrMissingBaseline   = errors.New("baseline snapshot missing")
	ErrMissingIncoming   = errors.New("incoming values missing")
	ErrRowExists         = errors.New("row already parsed")
	ErrRowLimit          = errors.New("row limit reached")
	ErrBaselineTooLarge  = errors.New("baseline field limit reached")
	ErrBatchTooLarge     = errors.New("import batch too large")
	ErrTargetRowNotFound = errors.New("target row not found")
	ErrRowNotFound       = errors.New("merge row not found")
	ErrNoConflicts       = errors.New("row has no conflict fields")
	ErrBadSnapshot       = errors.New("malformed merge snapshot")

	// ErrInvalidTargetValues rejects an empty target-side row. A target row must
	// be installed explicitly so a missing row is never mistaken for a new row.
	ErrInvalidTargetValues = errors.New("invalid target values")
)

const (
	hardMaxRows           = 100000
	hardMaxBaselineFields = 200
	snapshotVersion       = 1
)

// Row states reported by the importer.
const (
	RowStateParsed   = "parsed"
	RowStateApplied  = "applied"
	RowStatePartial  = "partial"
	RowStateConflict = "conflict"
	RowStateRejected = "rejected"
)

// Field-level merge decisions.
const (
	DecisionImported   = "imported"
	DecisionTargetKept = "target_kept"
	DecisionBothSame   = "both_same"
	DecisionUnchanged  = "unchanged"
	DecisionConflict   = "conflict"
	DecisionNewColumn  = "new_column"
)

// MergeConfig carries the batch and baseline budgets.
type MergeConfig struct {
	MaxRows           int
	MaxBaselineFields int
}

// FieldMergeRow is one import row with its export-time baseline.
type FieldMergeRow struct {
	RowID    string
	Baseline map[string]string
	Incoming map[string]string
}

// ParsedRow is a validated row kept for baseline queries.
type ParsedRow struct {
	RowID      string
	Baseline   map[string]string
	Incoming   map[string]string
	FieldCount int
}

// FieldDecision explains which side supplied one field's final value.
type FieldDecision struct {
	Field         string
	Decision      string
	BaselineValue string
	TargetValue   string
	IncomingValue string
	AppliedValue  string
}

// RowMergeResult is the per-row outcome of a field-level merge.
//
// A partial row means fields are judged independently within that row: a
// conflicting field keeps its target value and is not written, while another
// field on the same row may be imported successfully. Callers therefore must
// not read "partial" as "the whole row failed".
type RowMergeResult struct {
	RowID            string
	State            string
	MergedFields     []string
	ConflictFields   []string
	TargetKeptFields []string
	NewColumns       []string
	Decisions        []FieldDecision
	Reason           string
}

// BatchMergeResult summarises one MergeBatch call.
type BatchMergeResult struct {
	Results  []RowMergeResult
	Applied  int
	Partial  int
	Conflict int
	Rejected int
}

// MergeSummary accumulates the totals of every merge performed so far.
type MergeSummary struct {
	Rows             int
	Applied          int
	Partial          int
	Conflict         int
	Rejected         int
	FieldsMerged     int
	FieldsConflicted int
}

type mergeRowState struct {
	rowID     string
	parsed    bool
	baseline  map[string]string
	incoming  map[string]string
	hasTarget bool
	target    map[string]string
	hasResult bool
	result    RowMergeResult
}

// ImportExportFieldMerge owns target rows and field-level merge results.
type ImportExportFieldMerge struct {
	mu         sync.Mutex
	cfg        MergeConfig
	now        time.Time
	rows       map[string]*mergeRowState
	parsedRows int
	summary    MergeSummary
}

// NewImportExportFieldMerge builds an empty importer with the given budgets.
func NewImportExportFieldMerge(cfg MergeConfig) *ImportExportFieldMerge {
	return &ImportExportFieldMerge{
		cfg:  cfg,
		rows: make(map[string]*mergeRowState),
	}
}

// Config returns the budgets the importer was built with.
func (m *ImportExportFieldMerge) Config() MergeConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// SetNow moves the importer clock used for row timestamps.
func (m *ImportExportFieldMerge) SetNow(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = now
}

// ParseRow validates one import row and keeps its baseline.
func (m *ImportExportFieldMerge) ParseRow(row FieldMergeRow) (ParsedRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := validateRowInput(row, m.cfg); err != nil {
		return ParsedRow{}, err
	}

	state := m.rows[row.RowID]
	if state != nil && state.parsed {
		return ParsedRow{}, ErrRowExists
	}
	if m.parsedRows >= effectiveMaxRows(m.cfg) {
		return ParsedRow{}, ErrRowLimit
	}
	if state == nil {
		state = &mergeRowState{rowID: row.RowID}
		m.rows[row.RowID] = state
	}

	state.parsed = true
	state.baseline = cloneStringMap(row.Baseline)
	state.incoming = cloneStringMap(row.Incoming)
	m.parsedRows++

	return ParsedRow{
		RowID:      state.rowID,
		Baseline:   cloneStringMap(state.baseline),
		Incoming:   cloneStringMap(state.incoming),
		FieldCount: len(state.baseline),
	}, nil
}

// Baseline returns the kept export baseline of one row.
func (m *ImportExportFieldMerge) Baseline(rowID string) (map[string]string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	state := m.rows[rowID]
	if state == nil || !state.parsed || len(state.baseline) == 0 {
		return nil, false
	}
	return cloneStringMap(state.baseline), true
}

// SetTargetRow installs the current target-side values of one row.
func (m *ImportExportFieldMerge) SetTargetRow(rowID string, values map[string]string) (map[string]string, error) {
	if strings.TrimSpace(rowID) == "" {
		return nil, ErrInvalidRowID
	}
	if len(values) == 0 {
		return nil, ErrInvalidTargetValues
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	state := m.rows[rowID]
	if state == nil {
		state = &mergeRowState{rowID: rowID}
		m.rows[rowID] = state
	}
	state.hasTarget = true
	state.target = cloneStringMap(values)
	return cloneStringMap(state.target), nil
}

// TargetValues returns the current target-side values of one row.
func (m *ImportExportFieldMerge) TargetValues(rowID string) (map[string]string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	state := m.rows[rowID]
	if state == nil || !state.hasTarget {
		return nil, false
	}
	return cloneStringMap(state.target), true
}

// MergeRow merges one row field by field against its baseline.
func (m *ImportExportFieldMerge) MergeRow(row FieldMergeRow) (RowMergeResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	result, err := m.mergeRowLocked(row)
	if err != nil {
		result = rejectedResult(row.RowID, err)
	}
	m.recordSummaryLocked(result)
	return cloneRowMergeResult(result), err
}

// MergeBatch merges many rows, reporting each row independently.
func (m *ImportExportFieldMerge) MergeBatch(rows []FieldMergeRow) (BatchMergeResult, error) {
	m.mu.Lock()
	limit := effectiveMaxRows(m.cfg)
	m.mu.Unlock()

	if len(rows) > limit {
		return BatchMergeResult{}, ErrBatchTooLarge
	}

	batch := BatchMergeResult{
		Results: make([]RowMergeResult, 0, len(rows)),
	}
	for _, row := range rows {
		result, err := m.MergeRow(row)
		if err != nil {
			batch.Rejected++
		} else {
			switch result.State {
			case RowStateApplied:
				batch.Applied++
			case RowStatePartial:
				batch.Partial++
			case RowStateConflict:
				batch.Conflict++
			default:
				batch.Rejected++
			}
		}
		batch.Results = append(batch.Results, result)
	}
	return batch, nil
}

// Result returns the stored merge result of one row.
func (m *ImportExportFieldMerge) Result(rowID string) (RowMergeResult, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	state := m.rows[rowID]
	if state == nil || !state.hasResult {
		return RowMergeResult{}, false
	}
	return cloneRowMergeResult(state.result), true
}

// Conflicts returns the conflict-field decisions of one row.
func (m *ImportExportFieldMerge) Conflicts(rowID string) ([]FieldDecision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	state := m.rows[rowID]
	if state == nil {
		return nil, ErrRowNotFound
	}
	if !state.hasResult {
		return []FieldDecision{}, nil
	}

	conflicts := make([]FieldDecision, 0, len(state.result.ConflictFields))
	for _, decision := range state.result.Decisions {
		if decision.Decision == DecisionConflict {
			conflicts = append(conflicts, decision)
		}
	}
	return conflicts, nil
}

// RetryRow re-merges a stored row with a fresh baseline.
//
// The fresh baseline must come from a new export of that row from the target
// system after the conflict was detected; the original import baseline and the
// incoming values in this importer are not substitutes for that new export.
func (m *ImportExportFieldMerge) RetryRow(rowID string, freshBaseline map[string]string) (RowMergeResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	state := m.rows[rowID]
	if state == nil || (!state.parsed && !state.hasResult) {
		return RowMergeResult{}, ErrRowNotFound
	}
	if !state.hasResult || len(state.result.ConflictFields) == 0 {
		return RowMergeResult{}, ErrNoConflicts
	}
	if len(freshBaseline) == 0 {
		return RowMergeResult{}, ErrMissingBaseline
	}
	if len(freshBaseline) > effectiveMaxBaselineFields(m.cfg) {
		return RowMergeResult{}, ErrBaselineTooLarge
	}
	if !state.hasTarget {
		return RowMergeResult{}, ErrTargetRowNotFound
	}

	incoming := cloneStringMap(state.incoming)
	result, target, err := mergeFieldValues(rowID, freshBaseline, state.target, incoming)
	if err != nil {
		return RowMergeResult{}, err
	}

	if !state.parsed {
		m.parsedRows++
		state.parsed = true
	}
	state.baseline = cloneStringMap(freshBaseline)
	state.incoming = incoming
	state.target = target
	state.hasTarget = true
	state.result = cloneRowMergeResult(result)
	state.hasResult = true
	m.recordSummaryLocked(result)
	return cloneRowMergeResult(result), nil
}

// Summary returns the accumulated merge totals.
func (m *ImportExportFieldMerge) Summary() MergeSummary {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.summary
}

// Snapshot serialises the importer for recovery.
func (m *ImportExportFieldMerge) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	rowIDs := make([]string, 0, len(m.rows))
	for rowID := range m.rows {
		rowIDs = append(rowIDs, rowID)
	}
	sort.Strings(rowIDs)

	rows := make([]snapshotRow, 0, len(rowIDs))
	for _, rowID := range rowIDs {
		state := m.rows[rowID]
		row := snapshotRow{
			RowID:     state.rowID,
			Parsed:    state.parsed,
			Baseline:  cloneStringMap(state.baseline),
			Incoming:  cloneStringMap(state.incoming),
			HasTarget: state.hasTarget,
			Target:    cloneStringMap(state.target),
			HasResult: state.hasResult,
		}
		if state.hasResult {
			result := cloneRowMergeResult(state.result)
			row.Result = &result
		}
		rows = append(rows, row)
	}

	payload, err := json.Marshal(snapshotPayload{
		Now:     m.now,
		Rows:    rows,
		Summary: m.summary,
	})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	envelope := snapshotEnvelope{
		Version:  snapshotVersion,
		Payload:  payload,
		Checksum: hex.EncodeToString(sum[:]),
	}
	return json.Marshal(envelope)
}

// Restore replaces the importer content with a snapshot payload.
func (m *ImportExportFieldMerge) Restore(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Version != snapshotVersion || len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.Payload)
	if !strings.EqualFold(envelope.Checksum, hex.EncodeToString(sum[:])) {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return ErrBadSnapshot
	}
	if !validSnapshotPayload(payload, m.cfg) {
		return ErrBadSnapshot
	}

	rows := make(map[string]*mergeRowState, len(payload.Rows))
	parsedRows := 0
	for _, row := range payload.Rows {
		state := &mergeRowState{
			rowID:     row.RowID,
			parsed:    row.Parsed,
			baseline:  cloneStringMap(row.Baseline),
			incoming:  cloneStringMap(row.Incoming),
			hasTarget: row.HasTarget,
			target:    cloneStringMap(row.Target),
			hasResult: row.HasResult,
		}
		if row.Result != nil {
			state.result = cloneRowMergeResult(*row.Result)
		}
		if state.parsed {
			parsedRows++
		}
		rows[row.RowID] = state
	}

	m.now = payload.Now
	m.rows = rows
	m.parsedRows = parsedRows
	m.summary = payload.Summary
	return nil
}

func (m *ImportExportFieldMerge) mergeRowLocked(row FieldMergeRow) (RowMergeResult, error) {
	if err := validateRowInput(row, m.cfg); err != nil {
		return RowMergeResult{}, err
	}

	state := m.rows[row.RowID]
	if state == nil || !state.hasTarget {
		return RowMergeResult{}, ErrTargetRowNotFound
	}

	incoming := cloneStringMap(row.Incoming)
	result, target, err := mergeFieldValues(row.RowID, row.Baseline, state.target, incoming)
	if err != nil {
		return RowMergeResult{}, err
	}

	if !state.parsed {
		state.parsed = true
		m.parsedRows++
	}
	state.baseline = cloneStringMap(row.Baseline)
	state.incoming = incoming
	state.hasTarget = true
	state.target = target
	state.result = cloneRowMergeResult(result)
	state.hasResult = true
	return result, nil
}

func mergeFieldValues(
	rowID string,
	baseline map[string]string,
	target map[string]string,
	incoming map[string]string,
) (RowMergeResult, map[string]string, error) {
	fields := make(map[string]struct{}, len(baseline)+len(incoming))
	for field := range baseline {
		fields[field] = struct{}{}
	}
	for field := range incoming {
		fields[field] = struct{}{}
	}
	sortedFields := make([]string, 0, len(fields))
	for field := range fields {
		sortedFields = append(sortedFields, field)
	}
	sort.Strings(sortedFields)

	result := RowMergeResult{
		RowID:            rowID,
		Decisions:        make([]FieldDecision, 0, len(sortedFields)),
		MergedFields:     make([]string, 0),
		ConflictFields:   make([]string, 0),
		TargetKeptFields: make([]string, 0),
		NewColumns:       make([]string, 0),
	}
	nextTarget := cloneStringMap(target)
	if nextTarget == nil {
		nextTarget = make(map[string]string)
	}

	for _, field := range sortedFields {
		baselineValue, inBaseline := baseline[field]
		if !inBaseline {
			incomingValue := incoming[field]
			decision := FieldDecision{
				Field:         field,
				Decision:      DecisionNewColumn,
				TargetValue:   target[field],
				IncomingValue: incomingValue,
				AppliedValue:  incomingValue,
			}
			nextTarget[field] = incomingValue
			result.NewColumns = append(result.NewColumns, field)
			result.MergedFields = append(result.MergedFields, field)
			result.Decisions = append(result.Decisions, decision)
			continue
		}

		targetValue := target[field]
		incomingValue := incoming[field]
		incomingChanged := incomingValue != baselineValue
		targetChanged := targetValue != baselineValue

		decision := FieldDecision{
			Field:         field,
			BaselineValue: baselineValue,
			TargetValue:   targetValue,
			IncomingValue: incomingValue,
		}
		switch {
		case !incomingChanged && !targetChanged:
			decision.Decision = DecisionUnchanged
			decision.AppliedValue = baselineValue
		case incomingChanged && !targetChanged:
			decision.Decision = DecisionImported
			decision.AppliedValue = incomingValue
			nextTarget[field] = incomingValue
			result.MergedFields = append(result.MergedFields, field)
		case !incomingChanged && targetChanged:
			decision.Decision = DecisionTargetKept
			decision.AppliedValue = targetValue
			result.TargetKeptFields = append(result.TargetKeptFields, field)
		case incomingValue == targetValue:
			decision.Decision = DecisionBothSame
			decision.AppliedValue = incomingValue
		default:
			decision.Decision = DecisionConflict
			decision.AppliedValue = targetValue
			result.ConflictFields = append(result.ConflictFields, field)
		}
		result.Decisions = append(result.Decisions, decision)
	}

	switch {
	case len(result.ConflictFields) > 0 && len(result.MergedFields) > 0:
		result.State = RowStatePartial
	case len(result.ConflictFields) > 0:
		result.State = RowStateConflict
	default:
		result.State = RowStateApplied
	}
	return result, nextTarget, nil
}

func validateRowInput(row FieldMergeRow, cfg MergeConfig) error {
	if strings.TrimSpace(row.RowID) == "" {
		return ErrInvalidRowID
	}
	if len(row.Baseline) == 0 {
		return ErrMissingBaseline
	}
	if len(row.Incoming) == 0 {
		return ErrMissingIncoming
	}
	if len(row.Baseline) > effectiveMaxBaselineFields(cfg) {
		return ErrBaselineTooLarge
	}
	return nil
}

func effectiveMaxRows(cfg MergeConfig) int {
	if cfg.MaxRows <= 0 || cfg.MaxRows > hardMaxRows {
		return hardMaxRows
	}
	return cfg.MaxRows
}

func effectiveMaxBaselineFields(cfg MergeConfig) int {
	if cfg.MaxBaselineFields <= 0 || cfg.MaxBaselineFields > hardMaxBaselineFields {
		return hardMaxBaselineFields
	}
	return cfg.MaxBaselineFields
}

func (m *ImportExportFieldMerge) recordSummaryLocked(result RowMergeResult) {
	m.summary.Rows++
	switch result.State {
	case RowStateApplied:
		m.summary.Applied++
	case RowStatePartial:
		m.summary.Partial++
	case RowStateConflict:
		m.summary.Conflict++
	default:
		m.summary.Rejected++
	}
	m.summary.FieldsMerged += len(result.MergedFields)
	m.summary.FieldsConflicted += len(result.ConflictFields)
}

func rejectedResult(rowID string, err error) RowMergeResult {
	return RowMergeResult{
		RowID:            rowID,
		State:            RowStateRejected,
		MergedFields:     []string{},
		ConflictFields:   []string{},
		TargetKeptFields: []string{},
		NewColumns:       []string{},
		Decisions:        []FieldDecision{},
		Reason:           err.Error(),
	}
}

func cloneStringMap(source map[string]string) map[string]string {
	if source == nil {
		return nil
	}
	clone := make(map[string]string, len(source))
	for key, value := range source {
		clone[key] = value
	}
	return clone
}

func cloneStrings(source []string) []string {
	if source == nil {
		return nil
	}
	clone := make([]string, len(source))
	copy(clone, source)
	return clone
}

func cloneFieldDecisions(source []FieldDecision) []FieldDecision {
	if source == nil {
		return nil
	}
	clone := make([]FieldDecision, len(source))
	copy(clone, source)
	return clone
}

func cloneRowMergeResult(source RowMergeResult) RowMergeResult {
	return RowMergeResult{
		RowID:            source.RowID,
		State:            source.State,
		MergedFields:     cloneStrings(source.MergedFields),
		ConflictFields:   cloneStrings(source.ConflictFields),
		TargetKeptFields: cloneStrings(source.TargetKeptFields),
		NewColumns:       cloneStrings(source.NewColumns),
		Decisions:        cloneFieldDecisions(source.Decisions),
		Reason:           source.Reason,
	}
}

type snapshotEnvelope struct {
	Version  int             `json:"version"`
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

type snapshotPayload struct {
	Now     time.Time     `json:"now"`
	Rows    []snapshotRow `json:"rows"`
	Summary MergeSummary  `json:"summary"`
}

type snapshotRow struct {
	RowID     string            `json:"row_id"`
	Parsed    bool              `json:"parsed"`
	Baseline  map[string]string `json:"baseline,omitempty"`
	Incoming  map[string]string `json:"incoming,omitempty"`
	HasTarget bool              `json:"has_target,omitempty"`
	Target    map[string]string `json:"target,omitempty"`
	HasResult bool              `json:"has_result,omitempty"`
	Result    *RowMergeResult   `json:"result,omitempty"`
}

func validSnapshotPayload(payload snapshotPayload, cfg MergeConfig) bool {
	if payload.Rows == nil {
		return false
	}
	seen := make(map[string]struct{}, len(payload.Rows))
	maxBaseline := effectiveMaxBaselineFields(cfg)
	for _, row := range payload.Rows {
		if strings.TrimSpace(row.RowID) == "" {
			return false
		}
		if _, exists := seen[row.RowID]; exists {
			return false
		}
		seen[row.RowID] = struct{}{}
		if row.Parsed {
			if len(row.Baseline) == 0 || len(row.Incoming) == 0 {
				return false
			}
			if len(row.Baseline) > maxBaseline {
				return false
			}
		} else if len(row.Baseline) > 0 || len(row.Incoming) > 0 {
			return false
		}
		if row.HasTarget != (row.Target != nil) {
			return false
		}
		if row.HasTarget && len(row.Target) == 0 {
			return false
		}
		if row.HasResult != (row.Result != nil) {
			return false
		}
	}
	return true
}
