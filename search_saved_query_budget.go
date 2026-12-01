package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidQuery       = errors.New("invalid saved query")
	ErrQueryExists        = errors.New("saved query already registered")
	ErrQueryNotFound      = errors.New("saved query not found")
	ErrQueryLimit         = errors.New("saved query limit reached")
	ErrInvalidNeed        = errors.New("invalid query need")
	ErrEvalNotFound       = errors.New("evaluation not found")
	ErrEvalInFlight       = errors.New("saved query already has an evaluation")
	ErrEvalLimit          = errors.New("evaluation limit reached")
	ErrBudgetAllocated    = errors.New("budget already allocated")
	ErrBudgetInsufficient = errors.New("budget insufficient")
	ErrEvalState          = errors.New("evaluation state conflict")
	ErrEvalNotExecuted    = errors.New("evaluation not executed")
	ErrEvalNotSettled     = errors.New("evaluation not settled")
	ErrEvalSettled        = errors.New("evaluation already settled")
	ErrEvalFailed         = errors.New("evaluation failed")
	ErrScanOverBudget     = errors.New("scan rows exceed budget")
	ErrLevelSkip          = errors.New("degradation level skipped")
	ErrLevelConflict      = errors.New("degradation level conflict")
	ErrLevelRegression    = errors.New("degradation level would go back")
	ErrBadSnapshot        = errors.New("malformed budget snapshot")
)

const (
	EvalQueued    = "queued"
	EvalAllocated = "allocated"
	EvalExecuted  = "executed"
	EvalSettled   = "settled"
	EvalFailed    = "failed"
)

const (
	LevelFull     = 0
	LevelNoFacets = 1
	LevelReduced  = 2
)

const (
	snapshotFormat  = "gsb/batch54-go-app-search-02/search_saved_query_budget"
	snapshotVersion = 1
	hardMaxResults  = 10000
)

type BudgetTier struct {
	ScanLimit  int64
	SortFields int
	FacetCount int
}

type BudgetConfig struct {
	Tiers      [3]BudgetTier
	MaxResults int
	MaxQueries int
}

type SavedQuery struct {
	QueryID    string
	ScanRows   int64
	SortFields int
	FacetCount int
}

type EvalBudget struct {
	Tier       int
	ScanLimit  int64
	SortFields int
	FacetCount int
}

type SearchRow struct {
	ID        string
	Score     int
	Freshness int
	Bucket    string
}

type Evaluation struct {
	EvalID    string
	QueryID   string
	State     string
	Tier      int
	Level     int
	Truncated bool
	RowCount  int
	Budget    EvalBudget
}

type Execution struct {
	EvalID    string
	Level     int
	Rows      []SearchRow
	Facets    map[string]int
	Truncated bool
}

type Comparison struct {
	Comparable bool
	Equal      bool
	Diff       int
	Reason     string
}

type evaluationRecord struct {
	evaluation Evaluation
	rows       []SearchRow
	facets     map[string]int
	hasResult  bool
}

type snapshotConfig struct {
	Tiers      []BudgetTier `json:"tiers"`
	MaxResults int          `json:"max_results"`
	MaxQueries int          `json:"max_queries"`
}

type snapshotEvaluation struct {
	Evaluation Evaluation     `json:"evaluation"`
	HasResult  bool           `json:"has_result"`
	Rows       []SearchRow    `json:"rows"`
	Facets     map[string]int `json:"facets"`
}

type budgetSnapshot struct {
	Format      string               `json:"format"`
	Version     int                  `json:"version"`
	Config      snapshotConfig       `json:"config"`
	NextEvalSeq int64                `json:"next_eval_seq"`
	Queries     []SavedQuery         `json:"queries"`
	Evaluations []snapshotEvaluation `json:"evaluations"`
}

type SearchSavedQueryBudget struct {
	mu            sync.Mutex
	cfg           BudgetConfig
	queries       map[string]SavedQuery
	evaluations   map[string]*evaluationRecord
	activeByQuery map[string]string
	nextEvalSeq   int64
}

func NewSearchSavedQueryBudget(cfg BudgetConfig) *SearchSavedQueryBudget {
	return &SearchSavedQueryBudget{
		cfg:           cfg,
		queries:       make(map[string]SavedQuery),
		evaluations:   make(map[string]*evaluationRecord),
		activeByQuery: make(map[string]string),
	}
}

func (b *SearchSavedQueryBudget) Config() BudgetConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

func (b *SearchSavedQueryBudget) RegisterQuery(queryID string, scanRows int64, sortFields, facetCount int) (SavedQuery, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if strings.TrimSpace(queryID) == "" {
		return SavedQuery{}, ErrInvalidQuery
	}
	if scanRows <= 0 || sortFields < 0 || facetCount < 0 {
		return SavedQuery{}, ErrInvalidNeed
	}
	if _, exists := b.queries[queryID]; exists {
		return SavedQuery{}, ErrQueryExists
	}
	if len(b.queries) >= b.cfg.MaxQueries {
		return SavedQuery{}, ErrQueryLimit
	}

	query := SavedQuery{
		QueryID:    queryID,
		ScanRows:   scanRows,
		SortFields: sortFields,
		FacetCount: facetCount,
	}
	b.queries[queryID] = query
	return query, nil
}

func (b *SearchSavedQueryBudget) Query(queryID string) (SavedQuery, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	query, ok := b.queries[queryID]
	return query, ok
}

func (b *SearchSavedQueryBudget) BeginEvaluation(queryID string) (Evaluation, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if _, ok := b.queries[queryID]; !ok {
		return Evaluation{}, ErrQueryNotFound
	}
	if activeID, ok := b.activeByQuery[queryID]; ok {
		if active, exists := b.evaluations[activeID]; exists && !isTerminalState(active.evaluation.State) {
			return Evaluation{}, ErrEvalInFlight
		}
		delete(b.activeByQuery, queryID)
	}

	b.nextEvalSeq++
	evalID := fmt.Sprintf("eval-%06d", b.nextEvalSeq)
	evaluation := Evaluation{
		EvalID:  evalID,
		QueryID: queryID,
		State:   EvalQueued,
	}
	b.evaluations[evalID] = &evaluationRecord{evaluation: evaluation}
	b.activeByQuery[queryID] = evalID
	return evaluation, nil
}

func (b *SearchSavedQueryBudget) AllocateBudget(evalID string) (EvalBudget, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record, ok := b.evaluations[evalID]
	if !ok {
		return EvalBudget{}, ErrEvalNotFound
	}
	if record.evaluation.Budget.Tier != 0 {
		return EvalBudget{}, ErrBudgetAllocated
	}
	query, ok := b.queries[record.evaluation.QueryID]
	if !ok {
		return EvalBudget{}, ErrQueryNotFound
	}

	chosen := -1
	for index, tier := range b.cfg.Tiers {
		if query.ScanRows < tier.ScanLimit {
			chosen = index
			break
		}
	}
	if chosen == -1 {
		return EvalBudget{}, ErrBudgetInsufficient
	}

	tier := b.cfg.Tiers[chosen]
	budget := EvalBudget{
		Tier:       chosen + 1,
		ScanLimit:  tier.ScanLimit,
		SortFields: tier.SortFields,
		FacetCount: tier.FacetCount,
	}
	record.evaluation.Budget = budget
	record.evaluation.Tier = budget.Tier
	record.evaluation.State = EvalAllocated
	return budget, nil
}

func (b *SearchSavedQueryBudget) ExecuteQuery(evalID string, rows []SearchRow) (Execution, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record, ok := b.evaluations[evalID]
	if !ok {
		return Execution{}, ErrEvalNotFound
	}
	if record.evaluation.Budget.Tier == 0 {
		return Execution{}, ErrEvalState
	}
	if isTerminalState(record.evaluation.State) {
		return Execution{}, ErrEvalSettled
	}
	if int64(len(rows)) > record.evaluation.Budget.ScanLimit {
		return Execution{}, ErrScanOverBudget
	}

	query := b.queries[record.evaluation.QueryID]
	level := LevelFull
	if query.FacetCount > record.evaluation.Budget.FacetCount {
		level = LevelNoFacets
	}
	if query.SortFields > record.evaluation.Budget.SortFields {
		level = LevelReduced
	}
	if record.evaluation.Level > level {
		level = record.evaluation.Level
	}

	shapedRows, facets, truncated := shapeSearchRows(rows, level, resultLimit(b.cfg))
	record.rows = shapedRows
	record.facets = facets
	record.hasResult = true
	record.evaluation.Level = level
	record.evaluation.RowCount = len(shapedRows)
	record.evaluation.Truncated = truncated
	record.evaluation.State = EvalExecuted

	return Execution{
		EvalID:    evalID,
		Level:     level,
		Rows:      cloneSearchRows(shapedRows),
		Facets:    cloneFacets(facets),
		Truncated: truncated,
	}, nil
}

func (b *SearchSavedQueryBudget) RecordDegradation(evalID string, level int) (Evaluation, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record, ok := b.evaluations[evalID]
	if !ok {
		return Evaluation{}, ErrEvalNotFound
	}
	if isTerminalState(record.evaluation.State) {
		return Evaluation{}, ErrEvalSettled
	}

	current := record.evaluation.Level
	switch {
	case level < current:
		return Evaluation{}, ErrLevelRegression
	case level == current:
		return Evaluation{}, ErrLevelConflict
	case level != current+1 || level > LevelReduced:
		return Evaluation{}, ErrLevelSkip
	}

	record.evaluation.Level = level
	if record.hasResult {
		shapedRows, facets, truncated := shapeSearchRows(record.rows, level, resultLimit(b.cfg))
		record.rows = shapedRows
		record.facets = facets
		record.evaluation.RowCount = len(shapedRows)
		record.evaluation.Truncated = truncated
	}
	return record.evaluation, nil
}

func (b *SearchSavedQueryBudget) Settle(evalID string, timedOut bool) (Evaluation, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record, ok := b.evaluations[evalID]
	if !ok {
		return Evaluation{}, ErrEvalNotFound
	}
	if isTerminalState(record.evaluation.State) {
		return Evaluation{}, ErrEvalSettled
	}
	if !record.hasResult {
		return Evaluation{}, ErrEvalNotExecuted
	}

	if timedOut {
		record.evaluation.State = EvalFailed
	} else {
		record.evaluation.State = EvalSettled
	}
	delete(b.activeByQuery, record.evaluation.QueryID)
	return record.evaluation, nil
}

func (b *SearchSavedQueryBudget) Compare(leftEvalID, rightEvalID string) (Comparison, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	left, ok := b.evaluations[leftEvalID]
	if !ok {
		return Comparison{}, ErrEvalNotFound
	}
	right, ok := b.evaluations[rightEvalID]
	if !ok {
		return Comparison{}, ErrEvalNotFound
	}

	if left.evaluation.State == EvalFailed || right.evaluation.State == EvalFailed {
		return Comparison{}, ErrEvalFailed
	}
	if left.evaluation.State != EvalSettled || right.evaluation.State != EvalSettled {
		return Comparison{}, ErrEvalNotSettled
	}

	if left.evaluation.Level != right.evaluation.Level {
		return Comparison{
			Comparable: false,
			Equal:      false,
			Diff:       0,
			Reason: fmt.Sprintf(
				"cannot compare evaluations at degradation levels %d and %d",
				left.evaluation.Level,
				right.evaluation.Level,
			),
		}, nil
	}

	leftIDs := rowIDSet(left.rows)
	rightIDs := rowIDSet(right.rows)
	diff := 0
	for id := range leftIDs {
		if _, exists := rightIDs[id]; !exists {
			diff++
		}
	}
	for id := range rightIDs {
		if _, exists := leftIDs[id]; !exists {
			diff++
		}
	}

	return Comparison{
		Comparable: true,
		Equal:      diff == 0,
		Diff:       diff,
		Reason:     "",
	}, nil
}

func (b *SearchSavedQueryBudget) Level(evalID string) (int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record, ok := b.evaluations[evalID]
	if !ok {
		return 0, false
	}
	return record.evaluation.Level, true
}

func (b *SearchSavedQueryBudget) BudgetRemain(evalID string) (int64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record, ok := b.evaluations[evalID]
	if !ok {
		return 0, ErrEvalNotFound
	}
	if record.evaluation.Budget.Tier == 0 {
		return 0, ErrEvalState
	}
	query, ok := b.queries[record.evaluation.QueryID]
	if !ok {
		return 0, ErrQueryNotFound
	}
	return record.evaluation.Budget.ScanLimit - query.ScanRows, nil
}

func (b *SearchSavedQueryBudget) Results(evalID string) ([]SearchRow, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record, ok := b.evaluations[evalID]
	if !ok {
		return nil, ErrEvalNotFound
	}
	switch record.evaluation.State {
	case EvalFailed:
		return nil, ErrEvalFailed
	case EvalSettled:
		return cloneSearchRows(record.rows), nil
	default:
		return nil, ErrEvalNotSettled
	}
}

func (b *SearchSavedQueryBudget) EvalState(evalID string) (Evaluation, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	record, ok := b.evaluations[evalID]
	if !ok {
		return Evaluation{}, false
	}
	return record.evaluation, true
}

func (b *SearchSavedQueryBudget) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	queries := make([]SavedQuery, 0, len(b.queries))
	for _, query := range b.queries {
		queries = append(queries, query)
	}
	sort.Slice(queries, func(i, j int) bool {
		return queries[i].QueryID < queries[j].QueryID
	})

	evaluations := make([]snapshotEvaluation, 0, len(b.evaluations))
	for _, record := range b.evaluations {
		evaluations = append(evaluations, snapshotEvaluation{
			Evaluation: record.evaluation,
			HasResult:  record.hasResult,
			Rows:       cloneSearchRows(record.rows),
			Facets:     cloneFacets(record.facets),
		})
	}
	sort.Slice(evaluations, func(i, j int) bool {
		return evaluations[i].Evaluation.EvalID < evaluations[j].Evaluation.EvalID
	})

	snapshot := budgetSnapshot{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		NextEvalSeq: b.nextEvalSeq,
		Config: snapshotConfig{
			Tiers:      append([]BudgetTier(nil), b.cfg.Tiers[:]...),
			MaxResults: b.cfg.MaxResults,
			MaxQueries: b.cfg.MaxQueries,
		},
		Queries:     queries,
		Evaluations: evaluations,
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("marshal budget snapshot: %w", err)
	}
	return data, nil
}

func (b *SearchSavedQueryBudget) Restore(data []byte) error {
	var snapshot budgetSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	cfg, queries, evaluations, activeByQuery, err := decodeSnapshot(snapshot)
	if err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = cfg
	b.queries = queries
	b.evaluations = evaluations
	b.activeByQuery = activeByQuery
	b.nextEvalSeq = snapshot.NextEvalSeq
	return nil
}

func decodeSnapshot(snapshot budgetSnapshot) (BudgetConfig, map[string]SavedQuery, map[string]*evaluationRecord, map[string]string, error) {
	badSnapshot := func(detail string) error {
		return fmt.Errorf("%w: %s", ErrBadSnapshot, detail)
	}

	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion {
		return BudgetConfig{}, nil, nil, nil, badSnapshot("unsupported snapshot format or version")
	}
	if len(snapshot.Config.Tiers) != 3 {
		return BudgetConfig{}, nil, nil, nil, badSnapshot("expected exactly three budget tiers")
	}
	for index, tier := range snapshot.Config.Tiers {
		if tier.ScanLimit <= 0 || tier.SortFields < 0 || tier.FacetCount < 0 {
			return BudgetConfig{}, nil, nil, nil, badSnapshot("invalid budget tier")
		}
		if index > 0 && tier.ScanLimit <= snapshot.Config.Tiers[index-1].ScanLimit {
			return BudgetConfig{}, nil, nil, nil, badSnapshot("budget scan limits must increase")
		}
	}
	if snapshot.Config.MaxResults < 0 || snapshot.Config.MaxQueries < 0 || snapshot.NextEvalSeq < 0 {
		return BudgetConfig{}, nil, nil, nil, badSnapshot("invalid snapshot configuration")
	}

	cfg := BudgetConfig{
		Tiers: [3]BudgetTier{
			snapshot.Config.Tiers[0],
			snapshot.Config.Tiers[1],
			snapshot.Config.Tiers[2],
		},
		MaxResults: snapshot.Config.MaxResults,
		MaxQueries: snapshot.Config.MaxQueries,
	}

	queries := make(map[string]SavedQuery, len(snapshot.Queries))
	for _, query := range snapshot.Queries {
		if strings.TrimSpace(query.QueryID) == "" || query.ScanRows <= 0 || query.SortFields < 0 || query.FacetCount < 0 {
			return BudgetConfig{}, nil, nil, nil, badSnapshot("invalid saved query")
		}
		if _, exists := queries[query.QueryID]; exists {
			return BudgetConfig{}, nil, nil, nil, badSnapshot("duplicate saved query")
		}
		queries[query.QueryID] = query
	}

	evaluations := make(map[string]*evaluationRecord, len(snapshot.Evaluations))
	activeByQuery := make(map[string]string)
	for _, item := range snapshot.Evaluations {
		evaluation := item.Evaluation
		if evaluation.EvalID == "" {
			return BudgetConfig{}, nil, nil, nil, badSnapshot("empty evaluation identifier")
		}
		if _, exists := evaluations[evaluation.EvalID]; exists {
			return BudgetConfig{}, nil, nil, nil, badSnapshot("duplicate evaluation")
		}
		if _, exists := queries[evaluation.QueryID]; !exists {
			return BudgetConfig{}, nil, nil, nil, badSnapshot("evaluation references missing query")
		}
		if !validEvaluationState(evaluation.State) || evaluation.Level < LevelFull || evaluation.Level > LevelReduced {
			return BudgetConfig{}, nil, nil, nil, badSnapshot("invalid evaluation state or level")
		}
		if evaluation.Tier < 0 || evaluation.Tier > 3 || evaluation.Budget.Tier != evaluation.Tier {
			return BudgetConfig{}, nil, nil, nil, badSnapshot("invalid evaluation tier")
		}
		if evaluation.Tier == 0 {
			if evaluation.Budget != (EvalBudget{}) {
				return BudgetConfig{}, nil, nil, nil, badSnapshot("unallocated evaluation has budget")
			}
		} else {
			tier := cfg.Tiers[evaluation.Tier-1]
			if evaluation.Budget.ScanLimit != tier.ScanLimit ||
				evaluation.Budget.SortFields != tier.SortFields ||
				evaluation.Budget.FacetCount != tier.FacetCount {
				return BudgetConfig{}, nil, nil, nil, badSnapshot("evaluation budget does not match tier")
			}
		}
		if evaluation.RowCount != len(item.Rows) {
			return BudgetConfig{}, nil, nil, nil, badSnapshot("evaluation row count mismatch")
		}

		switch evaluation.State {
		case EvalQueued:
			if evaluation.Tier != 0 || item.HasResult {
				return BudgetConfig{}, nil, nil, nil, badSnapshot("invalid queued evaluation")
			}
		case EvalAllocated:
			if evaluation.Tier == 0 || item.HasResult {
				return BudgetConfig{}, nil, nil, nil, badSnapshot("invalid allocated evaluation")
			}
		case EvalExecuted, EvalSettled, EvalFailed:
			if evaluation.Tier == 0 || !item.HasResult {
				return BudgetConfig{}, nil, nil, nil, badSnapshot("evaluation is missing persisted result")
			}
		}

		for _, count := range item.Facets {
			if count < 0 {
				return BudgetConfig{}, nil, nil, nil, badSnapshot("negative facet count")
			}
		}

		evaluations[evaluation.EvalID] = &evaluationRecord{
			evaluation: evaluation,
			rows:       cloneSearchRows(item.Rows),
			facets:     cloneFacets(item.Facets),
			hasResult:  item.HasResult,
		}
		if !isTerminalState(evaluation.State) {
			if activeID, exists := activeByQuery[evaluation.QueryID]; exists && activeID != evaluation.EvalID {
				return BudgetConfig{}, nil, nil, nil, badSnapshot("multiple active evaluations for one query")
			}
			activeByQuery[evaluation.QueryID] = evaluation.EvalID
		}
	}

	return cfg, queries, evaluations, activeByQuery, nil
}

func shapeSearchRows(rows []SearchRow, level, maxResults int) ([]SearchRow, map[string]int, bool) {
	shaped := cloneSearchRows(rows)
	sort.SliceStable(shaped, func(i, j int) bool {
		left := shaped[i]
		right := shaped[j]

		if level >= LevelReduced {
			if left.Score != right.Score {
				return left.Score > right.Score
			}
			return left.ID < right.ID
		}

		if left.Score != right.Score {
			return left.Score > right.Score
		}
		if left.Freshness != right.Freshness {
			return left.Freshness > right.Freshness
		}
		return left.ID < right.ID
	})

	truncated := false
	if maxResults > 0 && len(shaped) > maxResults {
		shaped = shaped[:maxResults]
		truncated = true
	}

	facets := make(map[string]int)
	if level == LevelFull {
		for _, row := range shaped {
			facets[row.Bucket]++
		}
	}
	return shaped, facets, truncated
}

func resultLimit(cfg BudgetConfig) int {
	limit := cfg.MaxResults
	if limit <= 0 {
		limit = hardMaxResults
	}
	if limit > hardMaxResults {
		limit = hardMaxResults
	}
	return limit
}

func rowIDSet(rows []SearchRow) map[string]struct{} {
	ids := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		ids[row.ID] = struct{}{}
	}
	return ids
}

func cloneSearchRows(rows []SearchRow) []SearchRow {
	if rows == nil {
		return nil
	}
	cloned := make([]SearchRow, len(rows))
	copy(cloned, rows)
	return cloned
}

func cloneFacets(facets map[string]int) map[string]int {
	if facets == nil {
		return nil
	}
	cloned := make(map[string]int, len(facets))
	for bucket, count := range facets {
		cloned[bucket] = count
	}
	return cloned
}

func isTerminalState(state string) bool {
	return state == EvalSettled || state == EvalFailed
}

func validEvaluationState(state string) bool {
	switch state {
	case EvalQueued, EvalAllocated, EvalExecuted, EvalSettled, EvalFailed:
		return true
	default:
		return false
	}
}
