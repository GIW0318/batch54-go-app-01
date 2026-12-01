package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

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

// Evaluation states.
const (
	EvalQueued    = "queued"
	EvalAllocated = "allocated"
	EvalExecuted  = "executed"
	EvalSettled   = "settled"
	EvalFailed    = "failed"
)

// Degradation levels persisted with every result.
const (
	LevelFull     = 0
	LevelNoFacets = 1
	LevelReduced  = 2
)

// BudgetTier is one scan, sort and facet budget tier.
type BudgetTier struct {
	ScanLimit  int64
	SortFields int
	FacetCount int
}

// BudgetConfig carries the tier table and the hard result ceiling.
type BudgetConfig struct {
	Tiers      [3]BudgetTier
	MaxResults int
	MaxQueries int
}

// SavedQuery is one registered saved search with its declared needs.
type SavedQuery struct {
	QueryID    string
	ScanRows   int64
	SortFields int
	FacetCount int
}

// EvalBudget is the budget granted to one evaluation.
type EvalBudget struct {
	Tier       int
	ScanLimit  int64
	SortFields int
	FacetCount int
}

// SearchRow is one scanned row handed to an evaluation.
type SearchRow struct {
	ID        string
	Score     int
	Freshness int
	Bucket    string
}

// Evaluation is the persisted state of one saved query evaluation.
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

// Execution is the shaped result of one evaluation.
type Execution struct {
	EvalID    string
	Level     int
	Rows      []SearchRow
	Facets    map[string]int
	Truncated bool
}

// Comparison is the outcome of comparing two evaluations.
type Comparison struct {
	Comparable bool
	Equal      bool
	Diff       int
	Reason     string
}

// SearchSavedQueryBudget owns saved queries, budgets and result levels.
type SearchSavedQueryBudget struct {
	cfg BudgetConfig
}

// NewSearchSavedQueryBudget builds an empty budget registry.
func NewSearchSavedQueryBudget(cfg BudgetConfig) *SearchSavedQueryBudget {
	return &SearchSavedQueryBudget{cfg: cfg}
}

// Config returns the tier table the registry was built with.
func (b *SearchSavedQueryBudget) Config() BudgetConfig {
	return b.cfg
}

// RegisterQuery adds one saved search with its declared needs.
func (b *SearchSavedQueryBudget) RegisterQuery(queryID string, scanRows int64, sortFields, facetCount int) (SavedQuery, error) {
	return SavedQuery{}, errNotImplemented
}

// Query returns one saved search by identifier.
func (b *SearchSavedQueryBudget) Query(queryID string) (SavedQuery, bool) {
	return SavedQuery{}, false
}

// BeginEvaluation opens a new queued evaluation for a saved search.
func (b *SearchSavedQueryBudget) BeginEvaluation(queryID string) (Evaluation, error) {
	return Evaluation{}, errNotImplemented
}

// AllocateBudget grants the cheapest tier that covers the declared scan need.
func (b *SearchSavedQueryBudget) AllocateBudget(evalID string) (EvalBudget, error) {
	return EvalBudget{}, errNotImplemented
}

// ExecuteQuery shapes the scanned rows under the granted budget.
func (b *SearchSavedQueryBudget) ExecuteQuery(evalID string, rows []SearchRow) (Execution, error) {
	return Execution{}, errNotImplemented
}

// RecordDegradation moves one evaluation down exactly one level.
func (b *SearchSavedQueryBudget) RecordDegradation(evalID string, level int) (Evaluation, error) {
	return Evaluation{}, errNotImplemented
}

// Settle closes an evaluation as settled or failed.
func (b *SearchSavedQueryBudget) Settle(evalID string, timedOut bool) (Evaluation, error) {
	return Evaluation{}, errNotImplemented
}

// Compare reports whether two settled results may be compared.
func (b *SearchSavedQueryBudget) Compare(leftEvalID, rightEvalID string) (Comparison, error) {
	return Comparison{}, errNotImplemented
}

// Level returns the persisted degradation level of one evaluation.
func (b *SearchSavedQueryBudget) Level(evalID string) (int, bool) {
	return 0, false
}

// BudgetRemain returns the unspent scan budget of one evaluation.
func (b *SearchSavedQueryBudget) BudgetRemain(evalID string) (int64, error) {
	return 0, errNotImplemented
}

// Results returns the shaped rows of one evaluation.
func (b *SearchSavedQueryBudget) Results(evalID string) ([]SearchRow, error) {
	return nil, errNotImplemented
}

// EvalState returns the persisted evaluation record.
func (b *SearchSavedQueryBudget) EvalState(evalID string) (Evaluation, bool) {
	return Evaluation{}, false
}

// Snapshot serialises saved queries, evaluations and levels.
func (b *SearchSavedQueryBudget) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore reloads a snapshot produced by Snapshot.
func (b *SearchSavedQueryBudget) Restore(data []byte) error {
	return errNotImplemented
}
