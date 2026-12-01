package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidQuery     = errors.New("invalid query")
	ErrQueryNotFound    = errors.New("query not found")
	ErrTooManyItems     = errors.New("too many condition items")
	ErrCandidateLimit   = errors.New("candidate limit reached")
	ErrInvalidCandidate = errors.New("invalid candidate")
	ErrNotZeroResult    = errors.New("query already has results")
	ErrLadderStopped    = errors.New("relaxation ladder is stopped")
	ErrLadderExhausted  = errors.New("relaxation ladder exhausted")
	ErrNothingToRevert  = errors.New("no relaxed level to revert")
)

// Relaxation classes in their fixed order.
const (
	RelaxClassPrice = "price"
	RelaxClassBrand = "brand"
	RelaxClassSize  = "size"
	RelaxClassStock = "stock_location"
)

// Query states.
const (
	QueryStateRaw       = "raw"
	QueryStateZero      = "zero"
	QueryStateRelaxed   = "relaxed"
	QueryStateExhausted = "exhausted"
)

// Ladder level states.
const (
	LevelStateUntried  = "untried"
	LevelStateRelaxed  = "relaxed"
	LevelStateReverted = "reverted"
)

// LadderConfig carries the hard limits of one ladder instance.
type LadderConfig struct {
	MaxItemsPerClass int
	MaxCandidates    int
	ResultLimit      int
}

// PriceBand is one inclusive price interval of a query.
type PriceBand struct {
	Min int64
	Max int64
}

// Query is the caller-supplied condition set.
type Query struct {
	ID             string
	PriceBands     []PriceBand
	Brands         []string
	Sizes          []string
	StockLocations []string
}

// Candidate is one searchable item in the loaded candidate set.
type Candidate struct {
	ID            string
	Price         int64
	Brand         string
	Size          string
	StockLocation string
}

// LadderStep is the current state of one relaxation level.
type LadderStep struct {
	Level       int
	Class       string
	Items       []string
	State       string
	ResultCount int
}

// QueryState is the externally visible state of one query.
type QueryState struct {
	QueryID        string
	State          string
	OriginalCount  int
	ResultCount    int
	RelaxedClasses []string
}

// RelaxResult is the outcome of relaxing one more level.
type RelaxResult struct {
	QueryID     string
	Level       int
	Class       string
	Items       []string
	ResultCount int
	Hit         bool
	State       string
}

// RelaxedItem is one condition item dropped by the ladder.
type RelaxedItem struct {
	Level int
	Class string
	Value string
}

// Explanation is the audit trail of one ladder run.
type Explanation struct {
	QueryID       string
	State         string
	OriginalCount int
	FinalCount    int
	Steps         []LadderStep
	RelaxedItems  []RelaxedItem
}

// SearchRelaxationLadder owns queries, candidates and their relaxation ladders.
type SearchRelaxationLadder struct {
	mu      sync.Mutex
	cfg     LadderConfig
	queries map[string]Query
}

// NewSearchRelaxationLadder builds an empty ladder with the given limits.
func NewSearchRelaxationLadder(cfg LadderConfig) *SearchRelaxationLadder {
	return &SearchRelaxationLadder{cfg: cfg, queries: make(map[string]Query)}
}

// Config returns the limits the ladder was built with.
func (l *SearchRelaxationLadder) Config() LadderConfig {
	return l.cfg
}

// LoadCandidates replaces the candidate set used by every query.
func (l *SearchRelaxationLadder) LoadCandidates(items []Candidate) error {
	return errNotImplemented
}

// CandidateCount returns the number of loaded candidates.
func (l *SearchRelaxationLadder) CandidateCount() int {
	return 0
}

// SubmitQuery stores a query and evaluates it against the original conditions.
func (l *SearchRelaxationLadder) SubmitQuery(q Query) (QueryState, error) {
	return QueryState{}, errNotImplemented
}

// Query returns the stored condition set of one query.
func (l *SearchRelaxationLadder) Query(queryID string) (Query, error) {
	return Query{}, errNotImplemented
}

// IsZeroResult reports whether the original query matched nothing.
func (l *SearchRelaxationLadder) IsZeroResult(queryID string) (bool, error) {
	return false, errNotImplemented
}

// Ladder returns the four relaxation levels in their fixed order.
func (l *SearchRelaxationLadder) Ladder(queryID string) ([]LadderStep, error) {
	return nil, errNotImplemented
}

// RelaxNext applies exactly one more level of relaxation.
func (l *SearchRelaxationLadder) RelaxNext(queryID string) (RelaxResult, error) {
	return RelaxResult{}, errNotImplemented
}

// RevertLevel undoes the most recently relaxed level.
func (l *SearchRelaxationLadder) RevertLevel(queryID string) (QueryState, error) {
	return QueryState{}, errNotImplemented
}

// RelaxedItems lists the condition items currently dropped by the ladder.
func (l *SearchRelaxationLadder) RelaxedItems(queryID string) ([]RelaxedItem, error) {
	return nil, errNotImplemented
}

// Explain returns the per-level audit trail of one query.
func (l *SearchRelaxationLadder) Explain(queryID string) (Explanation, error) {
	return Explanation{}, errNotImplemented
}

// Count returns the current result count of one query.
func (l *SearchRelaxationLadder) Count(queryID string) (int, error) {
	return 0, errNotImplemented
}

// Results returns at most the configured result limit of matching candidates.
func (l *SearchRelaxationLadder) Results(queryID string) ([]Candidate, error) {
	return nil, errNotImplemented
}

// ResetLadder puts every level back to untried and re-evaluates the original conditions.
func (l *SearchRelaxationLadder) ResetLadder(queryID string) (QueryState, error) {
	return QueryState{}, errNotImplemented
}
