package task

import (
	"errors"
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

// SearchIndexRouter owns index registration, routing plans and result collection.
type SearchIndexRouter struct {
	cfg RouterConfig
}

// NewSearchIndexRouter builds an empty router with the given limits.
func NewSearchIndexRouter(cfg RouterConfig) *SearchIndexRouter {
	return &SearchIndexRouter{cfg: cfg}
}

// Config returns the limits the router was built with.
func (r *SearchIndexRouter) Config() RouterConfig {
	return r.cfg
}

// RegisterIndex adds one searchable index.
func (r *SearchIndexRouter) RegisterIndex(spec IndexSpec) error {
	return errNotImplemented
}

// Indexes returns every registered index sorted by name.
func (r *SearchIndexRouter) Indexes() []IndexSpec {
	return nil
}

// Coverage returns the indexes that can serve at least one of the requested fields.
func (r *SearchIndexRouter) Coverage(fields []string) []string {
	return nil
}

// PlanRoute computes a routing plan for one query.
func (r *SearchIndexRouter) PlanRoute(queryID string, fields []string) (RoutePlan, error) {
	return RoutePlan{}, errNotImplemented
}

// FreezePlan fixes the routing plan of one query.
func (r *SearchIndexRouter) FreezePlan(queryID string) (RoutePlan, error) {
	return RoutePlan{}, errNotImplemented
}

// Plan returns the current routing plan of one query.
func (r *SearchIndexRouter) Plan(queryID string) (RoutePlan, bool) {
	return RoutePlan{}, false
}

// ReportIndex records the outcome of one planned index.
func (r *SearchIndexRouter) ReportIndex(queryID, indexName string, outcome IndexOutcome) (IndexResult, error) {
	return IndexResult{}, errNotImplemented
}

// MarkTimeout records that one planned index timed out.
func (r *SearchIndexRouter) MarkTimeout(queryID, indexName string) (IndexResult, error) {
	return IndexResult{}, errNotImplemented
}

// Summarize merges all recorded index results into one query result.
func (r *SearchIndexRouter) Summarize(queryID string) (QueryResult, error) {
	return QueryResult{}, errNotImplemented
}

// Result returns the last summary of one query.
func (r *SearchIndexRouter) Result(queryID string) (QueryResult, bool) {
	return QueryResult{}, false
}

// Snapshot serialises plans and index results for recovery.
func (r *SearchIndexRouter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the router content with a snapshot payload.
func (r *SearchIndexRouter) Restore(data []byte) error {
	return errNotImplemented
}
