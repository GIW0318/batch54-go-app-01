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
	errNotImplemented = errors.New("not implemented")

	ErrInvalidIndex         = errors.New("invalid index spec")
	ErrInvalidFields        = errors.New("query fields are required")
	ErrInvalidCost          = errors.New("invalid index cost")
	ErrIndexExists          = errors.New("index already registered")
	ErrIndexLimit           = errors.New("index limit reached")
	ErrInvalidQueryID       = errors.New("invalid query id")
	ErrQueryExists          = errors.New("query plan already exists")
	ErrPlanNotFound         = errors.New("query plan not found")
	ErrPlanNotFrozen        = errors.New("query plan is not frozen")
	ErrUncoveredField       = errors.New("query field is not covered by any index")
	ErrIndexNotPlanned      = errors.New("index is not part of the frozen plan")
	ErrIndexAlreadyReported = errors.New("index result already reported")
	ErrQueryIncomplete      = errors.New("query is not complete")
	ErrBadSnapshot          = errors.New("malformed router snapshot")
)

// Plan states.
const (
	PlanStatePending = "pending"
	PlanStateFrozen  = "frozen"
	PlanStateRunning = "running"
)

// Per-index result states.
const (
	IndexResultWaiting = "waiting"
	IndexResultSuccess = "success"
	IndexResultTimeout = "timeout"
	IndexResultFailed  = "failed"
)

// Overall query states.
const (
	QueryStateQuerying = "querying"
	QueryStateComplete = "complete"
	QueryStatePartial  = "partial"
	QueryStateFailed   = "failed"
)

const snapshotVersion = 1

// RouterConfig carries the hard limits of the router.
type RouterConfig struct {
	MaxIndexes   int
	MaxTargets   int
	IndexTimeout time.Duration
	MaxResults   int
}

// IndexSpec describes one searchable index.
type IndexSpec struct {
	Name   string
	Fields []string
	Cost   int
}

// RoutePlan is the fixed set of indexes chosen for one query.
type RoutePlan struct {
	QueryID  string
	Fields   []string
	Indexes  []string
	State    string
	FrozenAt time.Duration
}

// SearchDoc is one result document with its sort score.
type SearchDoc struct {
	Key   string
	Score int
}

// IndexOutcome is what one index returned for the query.
type IndexOutcome struct {
	Docs    []SearchDoc
	Error   string
	Elapsed time.Duration
}

// IndexResult is the recorded state of one planned index.
type IndexResult struct {
	Index    string
	State    string
	DocCount int
	Error    string
	Elapsed  time.Duration
}

// IndexError carries one per-index error into the summary.
type IndexError struct {
	Index   string
	Message string
}

// QueryResult is the summary of one routed query.
type QueryResult struct {
	QueryID string
	State   string
	Docs    []SearchDoc
	Gaps    []string
	Errors  []IndexError
}

type indexRecord struct {
	result IndexResult
	docs   []SearchDoc
}

type queryState struct {
	plan    RoutePlan
	results map[string]*indexRecord
	summary *QueryResult
}

type routerSnapshot struct {
	Version int                  `json:"version"`
	Indexes []IndexSpec          `json:"indexes"`
	Queries []querySnapshotEntry `json:"queries"`
}

type querySnapshotEntry struct {
	QueryID string               `json:"query_id"`
	Plan    RoutePlan            `json:"plan"`
	Results []indexSnapshotEntry `json:"results"`
	Summary *QueryResult         `json:"summary,omitempty"`
}

type indexSnapshotEntry struct {
	Result IndexResult `json:"result"`
	Docs   []SearchDoc `json:"docs"`
}

// SearchIndexRouter owns index registration, routing plans and result collection.
type SearchIndexRouter struct {
	mu      sync.RWMutex
	cfg     RouterConfig
	indexes map[string]IndexSpec
	queries map[string]*queryState
}

// NewSearchIndexRouter builds an empty router with the given limits.
func NewSearchIndexRouter(cfg RouterConfig) *SearchIndexRouter {
	return &SearchIndexRouter{
		cfg:     cfg,
		indexes: make(map[string]IndexSpec),
		queries: make(map[string]*queryState),
	}
}

// Config returns the limits the router was built with.
func (r *SearchIndexRouter) Config() RouterConfig {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cfg
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	copied := make([]string, len(values))
	copy(copied, values)
	return copied
}

func cloneDocs(values []SearchDoc) []SearchDoc {
	if values == nil {
		return nil
	}
	copied := make([]SearchDoc, len(values))
	copy(copied, values)
	return copied
}

func cloneIndexErrors(values []IndexError) []IndexError {
	if values == nil {
		return nil
	}
	copied := make([]IndexError, len(values))
	copy(copied, values)
	return copied
}

func cloneIndexSpec(spec IndexSpec) IndexSpec {
	spec.Fields = cloneStrings(spec.Fields)
	return spec
}

func cloneRoutePlan(plan RoutePlan) RoutePlan {
	plan.Fields = cloneStrings(plan.Fields)
	plan.Indexes = cloneStrings(plan.Indexes)
	return plan
}

func cloneQueryResult(result QueryResult) QueryResult {
	result.Docs = cloneDocs(result.Docs)
	result.Gaps = cloneStrings(result.Gaps)
	result.Errors = cloneIndexErrors(result.Errors)
	return result
}

func sortedIndexNames(indexes map[string]IndexSpec) []string {
	names := make([]string, 0, len(indexes))
	for name := range indexes {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func sortedMapKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func validateIndexSpec(spec IndexSpec) error {
	if strings.TrimSpace(spec.Name) == "" {
		return ErrInvalidIndex
	}
	if len(spec.Fields) == 0 {
		return ErrInvalidFields
	}
	if spec.Cost < 0 {
		return ErrInvalidCost
	}
	return nil
}

func selectPlanIndexes(cfg RouterConfig, indexes map[string]IndexSpec, fields []string) ([]string, error) {
	requested := make(map[string]struct{}, len(fields))
	for _, field := range fields {
		requested[field] = struct{}{}
	}

	candidates := make([]IndexSpec, 0, len(indexes))
	for _, spec := range indexes {
		candidates = append(candidates, cloneIndexSpec(spec))
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Cost != candidates[j].Cost {
			return candidates[i].Cost < candidates[j].Cost
		}
		return candidates[i].Name < candidates[j].Name
	})

	covered := make(map[string]struct{}, len(requested))
	selected := make([]string, 0)
	for _, spec := range candidates {
		addsCoverage := false
		for _, field := range spec.Fields {
			if _, wanted := requested[field]; !wanted {
				continue
			}
			if _, alreadyCovered := covered[field]; !alreadyCovered {
				addsCoverage = true
				break
			}
		}
		if !addsCoverage {
			continue
		}
		if len(selected)+1 > cfg.MaxTargets {
			return nil, ErrIndexLimit
		}

		selected = append(selected, spec.Name)
		for _, field := range spec.Fields {
			if _, wanted := requested[field]; wanted {
				covered[field] = struct{}{}
			}
		}
	}

	for field := range requested {
		if _, ok := covered[field]; !ok {
			return nil, ErrUncoveredField
		}
	}
	return selected, nil
}

func classifyIndexOutcome(timeout time.Duration, outcome IndexOutcome) string {
	if outcome.Elapsed > timeout {
		return IndexResultTimeout
	}
	if outcome.Error != "" {
		return IndexResultFailed
	}
	return IndexResultSuccess
}

func freezeTimestamp() time.Duration {
	return time.Duration(time.Now().UnixNano())
}

func buildQuerySummary(cfg RouterConfig, queryID string, plan RoutePlan, results map[string]*indexRecord) QueryResult {
	mergedDocs := make(map[string]SearchDoc)
	for _, indexName := range plan.Indexes {
		record := results[indexName]
		if record == nil || record.result.State != IndexResultSuccess {
			continue
		}
		for _, doc := range record.docs {
			current, exists := mergedDocs[doc.Key]
			if !exists || doc.Score > current.Score {
				mergedDocs[doc.Key] = doc
			}
		}
	}

	docs := make([]SearchDoc, 0, len(mergedDocs))
	for _, doc := range mergedDocs {
		docs = append(docs, doc)
	}
	sort.Slice(docs, func(i, j int) bool {
		if docs[i].Score != docs[j].Score {
			return docs[i].Score > docs[j].Score
		}
		return docs[i].Key < docs[j].Key
	})
	if cfg.MaxResults > 0 && len(docs) > cfg.MaxResults {
		capped := make([]SearchDoc, cfg.MaxResults)
		copy(capped, docs[:cfg.MaxResults])
		docs = capped
	}

	gaps := make([]string, 0)
	indexErrors := make([]IndexError, 0)
	successCount := 0
	for _, indexName := range plan.Indexes {
		record := results[indexName]
		if record == nil {
			continue
		}
		switch record.result.State {
		case IndexResultSuccess:
			successCount++
		case IndexResultTimeout, IndexResultFailed:
			gaps = append(gaps, indexName)
			message := record.result.Error
			if message == "" {
				message = record.result.State
			}
			indexErrors = append(indexErrors, IndexError{Index: indexName, Message: message})
		}
	}
	sort.Strings(gaps)
	sort.Slice(indexErrors, func(i, j int) bool {
		return indexErrors[i].Index < indexErrors[j].Index
	})

	state := QueryStatePartial
	switch {
	case successCount == len(plan.Indexes):
		state = QueryStateComplete
	case successCount == 0:
		state = QueryStateFailed
	}

	return QueryResult{
		QueryID: queryID,
		State:   state,
		Docs:    docs,
		Gaps:    gaps,
		Errors:  indexErrors,
	}
}

// RegisterIndex adds one searchable index.
func (r *SearchIndexRouter) RegisterIndex(spec IndexSpec) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := validateIndexSpec(spec); err != nil {
		return err
	}
	if _, exists := r.indexes[spec.Name]; exists {
		return ErrIndexExists
	}
	if len(r.indexes) >= r.cfg.MaxIndexes {
		return ErrIndexLimit
	}

	r.indexes[spec.Name] = cloneIndexSpec(spec)
	return nil
}

// Indexes returns every registered index sorted by name.
func (r *SearchIndexRouter) Indexes() []IndexSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()

	names := sortedIndexNames(r.indexes)
	indexes := make([]IndexSpec, 0, len(names))
	for _, name := range names {
		indexes = append(indexes, cloneIndexSpec(r.indexes[name]))
	}
	return indexes
}

// Coverage returns the indexes that can serve at least one of the requested fields.
func (r *SearchIndexRouter) Coverage(fields []string) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	requested := make(map[string]struct{}, len(fields))
	for _, field := range fields {
		requested[field] = struct{}{}
	}

	names := make([]string, 0)
	for name, spec := range r.indexes {
		for _, field := range spec.Fields {
			if _, ok := requested[field]; ok {
				names = append(names, name)
				break
			}
		}
	}
	sort.Strings(names)
	return names
}

// PlanRoute computes a routing plan for one query.
func (r *SearchIndexRouter) PlanRoute(queryID string, fields []string) (RoutePlan, error) {
	if strings.TrimSpace(queryID) == "" {
		return RoutePlan{}, ErrInvalidQueryID
	}
	if len(fields) == 0 {
		return RoutePlan{}, ErrInvalidFields
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if existing, ok := r.queries[queryID]; ok {
		if existing.plan.State == PlanStateFrozen {
			return cloneRoutePlan(existing.plan), nil
		}
		return RoutePlan{}, ErrQueryExists
	}

	selectedIndexes, err := selectPlanIndexes(r.cfg, r.indexes, fields)
	if err != nil {
		return RoutePlan{}, err
	}

	plan := RoutePlan{
		QueryID: queryID,
		Fields:  cloneStrings(fields),
		Indexes: selectedIndexes,
		State:   PlanStatePending,
	}
	r.queries[queryID] = &queryState{
		plan:    plan,
		results: make(map[string]*indexRecord),
	}
	return cloneRoutePlan(plan), nil
}

// FreezePlan fixes the routing plan of one query.
func (r *SearchIndexRouter) FreezePlan(queryID string) (RoutePlan, error) {
	if strings.TrimSpace(queryID) == "" {
		return RoutePlan{}, ErrInvalidQueryID
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	query, ok := r.queries[queryID]
	if !ok {
		return RoutePlan{}, ErrPlanNotFound
	}
	if query.plan.State != PlanStateFrozen {
		query.plan.State = PlanStateFrozen
		query.plan.FrozenAt = freezeTimestamp()
	}
	return cloneRoutePlan(query.plan), nil
}

// Plan returns the current routing plan of one query.
func (r *SearchIndexRouter) Plan(queryID string) (RoutePlan, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	query, ok := r.queries[queryID]
	if !ok {
		return RoutePlan{}, false
	}
	return cloneRoutePlan(query.plan), true
}

func (r *SearchIndexRouter) validateReportTarget(queryID, indexName string) (*queryState, error) {
	query, ok := r.queries[queryID]
	if !ok {
		return nil, ErrPlanNotFound
	}
	if query.plan.State != PlanStateFrozen {
		return nil, ErrPlanNotFrozen
	}

	planned := false
	for _, plannedIndex := range query.plan.Indexes {
		if plannedIndex == indexName {
			planned = true
			break
		}
	}
	if !planned {
		return nil, ErrIndexNotPlanned
	}
	if _, reported := query.results[indexName]; reported {
		return nil, ErrIndexAlreadyReported
	}
	return query, nil
}

// ReportIndex records the outcome of one planned index.
func (r *SearchIndexRouter) ReportIndex(queryID, indexName string, outcome IndexOutcome) (IndexResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	query, err := r.validateReportTarget(queryID, indexName)
	if err != nil {
		return IndexResult{}, err
	}

	state := classifyIndexOutcome(r.cfg.IndexTimeout, outcome)
	result := IndexResult{
		Index:    indexName,
		State:    state,
		DocCount: len(outcome.Docs),
		Error:    outcome.Error,
		Elapsed:  outcome.Elapsed,
	}
	query.results[indexName] = &indexRecord{
		result: result,
		docs:   cloneDocs(outcome.Docs),
	}
	return result, nil
}

// MarkTimeout records that one planned index timed out.
func (r *SearchIndexRouter) MarkTimeout(queryID, indexName string) (IndexResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	query, err := r.validateReportTarget(queryID, indexName)
	if err != nil {
		return IndexResult{}, err
	}

	result := IndexResult{
		Index:   indexName,
		State:   IndexResultTimeout,
		Error:   IndexResultTimeout,
		Elapsed: r.cfg.IndexTimeout,
	}
	query.results[indexName] = &indexRecord{result: result}
	return result, nil
}

// Summarize merges all recorded index results into one query result.
func (r *SearchIndexRouter) Summarize(queryID string) (QueryResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	query, ok := r.queries[queryID]
	if !ok {
		return QueryResult{}, ErrPlanNotFound
	}
	if query.plan.State != PlanStateFrozen {
		return QueryResult{}, ErrPlanNotFrozen
	}
	for _, indexName := range query.plan.Indexes {
		record, ok := query.results[indexName]
		if !ok || record.result.State == IndexResultWaiting {
			return QueryResult{}, ErrQueryIncomplete
		}
	}

	summary := buildQuerySummary(r.cfg, queryID, query.plan, query.results)
	query.summary = &summary
	return cloneQueryResult(summary), nil
}

// Result returns the last summary of one query.
func (r *SearchIndexRouter) Result(queryID string) (QueryResult, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	query, ok := r.queries[queryID]
	if !ok || query.summary == nil {
		return QueryResult{}, false
	}
	return cloneQueryResult(*query.summary), true
}

// Snapshot serialises plans and index results for recovery.
func (r *SearchIndexRouter) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := routerSnapshot{
		Version: snapshotVersion,
		Indexes: make([]IndexSpec, 0, len(r.indexes)),
		Queries: make([]querySnapshotEntry, 0, len(r.queries)),
	}

	for _, name := range sortedIndexNames(r.indexes) {
		snapshot.Indexes = append(snapshot.Indexes, cloneIndexSpec(r.indexes[name]))
	}

	for _, queryID := range sortedMapKeys(r.queries) {
		query := r.queries[queryID]
		entry := querySnapshotEntry{
			QueryID: queryID,
			Plan:    cloneRoutePlan(query.plan),
			Results: make([]indexSnapshotEntry, 0, len(query.results)),
		}
		if query.summary != nil {
			summary := cloneQueryResult(*query.summary)
			entry.Summary = &summary
		}
		for _, indexName := range sortedMapKeys(query.results) {
			record := query.results[indexName]
			entry.Results = append(entry.Results, indexSnapshotEntry{
				Result: record.result,
				Docs:   cloneDocs(record.docs),
			})
		}
		snapshot.Queries = append(snapshot.Queries, entry)
	}

	return json.Marshal(snapshot)
}

func decodeSnapshot(snapshot routerSnapshot) (map[string]IndexSpec, map[string]*queryState, error) {
	if snapshot.Version != snapshotVersion {
		return nil, nil, ErrBadSnapshot
	}

	indexes := make(map[string]IndexSpec, len(snapshot.Indexes))
	for _, spec := range snapshot.Indexes {
		if err := validateIndexSpec(spec); err != nil {
			return nil, nil, ErrBadSnapshot
		}
		if _, exists := indexes[spec.Name]; exists {
			return nil, nil, ErrBadSnapshot
		}
		indexes[spec.Name] = cloneIndexSpec(spec)
	}

	queries := make(map[string]*queryState, len(snapshot.Queries))
	for _, entry := range snapshot.Queries {
		if strings.TrimSpace(entry.QueryID) == "" || entry.Plan.QueryID != entry.QueryID {
			return nil, nil, ErrBadSnapshot
		}
		if strings.TrimSpace(entry.Plan.QueryID) == "" || len(entry.Plan.Fields) == 0 || len(entry.Plan.Indexes) == 0 {
			return nil, nil, ErrBadSnapshot
		}
		if entry.Plan.State != PlanStatePending && entry.Plan.State != PlanStateFrozen {
			return nil, nil, ErrBadSnapshot
		}

		plannedIndexes := make(map[string]struct{}, len(entry.Plan.Indexes))
		for _, indexName := range entry.Plan.Indexes {
			if strings.TrimSpace(indexName) == "" {
				return nil, nil, ErrBadSnapshot
			}
			if _, exists := indexes[indexName]; !exists {
				return nil, nil, ErrBadSnapshot
			}
			if _, duplicate := plannedIndexes[indexName]; duplicate {
				return nil, nil, ErrBadSnapshot
			}
			plannedIndexes[indexName] = struct{}{}
		}

		query := &queryState{
			plan:    cloneRoutePlan(entry.Plan),
			results: make(map[string]*indexRecord, len(entry.Results)),
		}
		reportedIndexes := make(map[string]struct{}, len(entry.Results))
		for _, entryResult := range entry.Results {
			result := entryResult.Result
			if strings.TrimSpace(result.Index) == "" {
				return nil, nil, ErrBadSnapshot
			}
			if _, planned := plannedIndexes[result.Index]; !planned {
				return nil, nil, ErrBadSnapshot
			}
			if _, duplicate := reportedIndexes[result.Index]; duplicate {
				return nil, nil, ErrBadSnapshot
			}
			if result.State != IndexResultWaiting && result.State != IndexResultSuccess &&
				result.State != IndexResultTimeout && result.State != IndexResultFailed {
				return nil, nil, ErrBadSnapshot
			}
			if result.DocCount < 0 || result.DocCount != len(entryResult.Docs) {
				return nil, nil, ErrBadSnapshot
			}
			reportedIndexes[result.Index] = struct{}{}
			query.results[result.Index] = &indexRecord{
				result: result,
				docs:   cloneDocs(entryResult.Docs),
			}
		}

		if entry.Summary != nil {
			summary := cloneQueryResult(*entry.Summary)
			if summary.QueryID != entry.QueryID || !validQueryState(summary.State) {
				return nil, nil, ErrBadSnapshot
			}
			for _, indexName := range entry.Plan.Indexes {
				if _, reported := query.results[indexName]; !reported {
					return nil, nil, ErrBadSnapshot
				}
			}
			query.summary = &summary
		}

		if _, exists := queries[entry.QueryID]; exists {
			return nil, nil, ErrBadSnapshot
		}
		queries[entry.QueryID] = query
	}

	return indexes, queries, nil
}

func validQueryState(state string) bool {
	switch state {
	case QueryStateQuerying, QueryStateComplete, QueryStatePartial, QueryStateFailed:
		return true
	default:
		return false
	}
}

// Restore replaces the router content with a snapshot payload.
func (r *SearchIndexRouter) Restore(data []byte) error {
	var snapshot routerSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}

	indexes, queries, err := decodeSnapshot(snapshot)
	if err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.indexes = indexes
	r.queries = queries
	return nil
}
