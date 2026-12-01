package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
)

var (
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

type ladderLevel struct {
	state       string
	items       []string
	resultCount int
}

type queryRecord struct {
	query         Query
	originalCount int
	state         string
	resultCount   int
	results       []Candidate
	levels        [4]ladderLevel
}

var ladderClasses = [4]string{
	RelaxClassPrice,
	RelaxClassBrand,
	RelaxClassSize,
	RelaxClassStock,
}

// SearchRelaxationLadder owns queries, candidates and their relaxation ladders.
type SearchRelaxationLadder struct {
	mu         sync.Mutex
	cfg        LadderConfig
	candidates []Candidate
	queries    map[string]*queryRecord
}

// NewSearchRelaxationLadder builds an empty ladder with the given limits.
func NewSearchRelaxationLadder(cfg LadderConfig) *SearchRelaxationLadder {
	return &SearchRelaxationLadder{cfg: cfg, queries: make(map[string]*queryRecord)}
}

// Config returns the limits the ladder was built with.
func (l *SearchRelaxationLadder) Config() LadderConfig {
	return l.cfg
}

// LoadCandidates replaces the candidate set used by every query.
func (l *SearchRelaxationLadder) LoadCandidates(items []Candidate) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(items) > l.maxCandidates() {
		return ErrCandidateLimit
	}

	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		if strings.TrimSpace(item.ID) == "" {
			return ErrInvalidCandidate
		}
		if _, exists := seen[item.ID]; exists {
			return ErrInvalidCandidate
		}
		seen[item.ID] = struct{}{}
	}

	replacement := make([]Candidate, len(items))
	copy(replacement, items)
	l.candidates = replacement
	return nil
}

// CandidateCount returns the number of loaded candidates.
func (l *SearchRelaxationLadder) CandidateCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.candidates)
}

// SubmitQuery stores a query and evaluates it against the original conditions.
func (l *SearchRelaxationLadder) SubmitQuery(q Query) (QueryState, error) {
	if err := l.validateQuery(q); err != nil {
		return QueryState{}, err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if existing, ok := l.queries[q.ID]; ok && queriesEqual(existing.query, q) {
		return l.queryStateLocked(existing), nil
	}

	record := l.newQueryRecord(q)
	l.queries[q.ID] = record
	return l.queryStateLocked(record), nil
}

// Query returns the stored condition set of one query.
func (l *SearchRelaxationLadder) Query(queryID string) (Query, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, ok := l.queries[queryID]
	if !ok {
		return Query{}, ErrQueryNotFound
	}
	return cloneQuery(record.query), nil
}

// IsZeroResult reports whether the original query matched nothing.
func (l *SearchRelaxationLadder) IsZeroResult(queryID string) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, ok := l.queries[queryID]
	if !ok {
		return false, ErrQueryNotFound
	}
	return record.state == QueryStateZero, nil
}

// Ladder returns the four relaxation levels in their fixed order.
func (l *SearchRelaxationLadder) Ladder(queryID string) ([]LadderStep, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, ok := l.queries[queryID]
	if !ok {
		return nil, ErrQueryNotFound
	}
	return ladderSteps(record), nil
}

// RelaxNext applies exactly one more level of relaxation.
func (l *SearchRelaxationLadder) RelaxNext(queryID string) (RelaxResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, ok := l.queries[queryID]
	if !ok {
		return RelaxResult{}, ErrQueryNotFound
	}
	switch record.state {
	case QueryStateRaw:
		return RelaxResult{}, ErrNotZeroResult
	case QueryStateRelaxed:
		return RelaxResult{}, ErrLadderStopped
	case QueryStateExhausted:
		return RelaxResult{}, ErrLadderExhausted
	}

	level := -1
	for index := range record.levels {
		if record.levels[index].state != LevelStateRelaxed {
			level = index
			break
		}
	}
	if level < 0 {
		record.state = QueryStateExhausted
		return RelaxResult{}, ErrLadderExhausted
	}

	items := conditionItems(record.query, level)
	record.levels[level] = ladderLevel{
		state: LevelStateRelaxed,
		items: cloneStrings(items),
	}
	l.evaluateLocked(record)

	if record.resultCount > 0 {
		record.state = QueryStateRelaxed
	} else if level == len(record.levels)-1 {
		record.state = QueryStateExhausted
	} else {
		record.state = QueryStateZero
	}
	record.levels[level].resultCount = record.resultCount

	return RelaxResult{
		QueryID:     queryID,
		Level:       level + 1,
		Class:       ladderClasses[level],
		Items:       cloneStrings(items),
		ResultCount: record.resultCount,
		Hit:         record.resultCount > 0,
		State:       record.state,
	}, nil
}

// RevertLevel undoes the most recently relaxed level.
func (l *SearchRelaxationLadder) RevertLevel(queryID string) (QueryState, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, ok := l.queries[queryID]
	if !ok {
		return QueryState{}, ErrQueryNotFound
	}
	switch record.state {
	case QueryStateRaw:
		return QueryState{}, ErrNothingToRevert
	case QueryStateRelaxed:
		return QueryState{}, ErrLadderStopped
	case QueryStateExhausted:
		return QueryState{}, ErrLadderExhausted
	}

	level := -1
	for index := len(record.levels) - 1; index >= 0; index-- {
		if record.levels[index].state == LevelStateRelaxed {
			level = index
			break
		}
	}
	if level < 0 {
		return QueryState{}, ErrNothingToRevert
	}

	record.levels[level] = ladderLevel{state: LevelStateReverted}
	l.evaluateLocked(record)
	if record.resultCount == 0 {
		record.state = QueryStateZero
	} else {
		record.state = QueryStateRelaxed
	}
	return l.queryStateLocked(record), nil
}

// RelaxedItems lists the condition items currently dropped by the ladder.
func (l *SearchRelaxationLadder) RelaxedItems(queryID string) ([]RelaxedItem, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, ok := l.queries[queryID]
	if !ok {
		return nil, ErrQueryNotFound
	}
	return relaxedItems(record), nil
}

// Explain returns the per-level audit trail of one query.
func (l *SearchRelaxationLadder) Explain(queryID string) (Explanation, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, ok := l.queries[queryID]
	if !ok {
		return Explanation{}, ErrQueryNotFound
	}
	return Explanation{
		QueryID:       queryID,
		State:         record.state,
		OriginalCount: record.originalCount,
		FinalCount:    record.resultCount,
		Steps:         ladderSteps(record),
		RelaxedItems:  relaxedItems(record),
	}, nil
}

// Count returns the current result count of one query.
func (l *SearchRelaxationLadder) Count(queryID string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, ok := l.queries[queryID]
	if !ok {
		return 0, ErrQueryNotFound
	}
	return record.resultCount, nil
}

// Results returns at most the configured result limit of matching candidates.
func (l *SearchRelaxationLadder) Results(queryID string) ([]Candidate, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, ok := l.queries[queryID]
	if !ok {
		return nil, ErrQueryNotFound
	}

	limit := l.cfg.ResultLimit
	if limit < 0 {
		limit = 0
	}
	if limit > len(record.results) {
		limit = len(record.results)
	}
	results := make([]Candidate, limit)
	copy(results, record.results[:limit])
	return results, nil
}

// ResetLadder puts every level back to untried and re-evaluates the original conditions.
func (l *SearchRelaxationLadder) ResetLadder(queryID string) (QueryState, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	record, ok := l.queries[queryID]
	if !ok {
		return QueryState{}, ErrQueryNotFound
	}

	for index := range record.levels {
		record.levels[index] = ladderLevel{state: LevelStateUntried}
	}
	l.evaluateLocked(record)
	record.originalCount = record.resultCount
	if record.resultCount == 0 {
		record.state = QueryStateZero
	} else {
		record.state = QueryStateRaw
	}
	return l.queryStateLocked(record), nil
}

func (l *SearchRelaxationLadder) maxItemsPerClass() int {
	if l.cfg.MaxItemsPerClass <= 0 || l.cfg.MaxItemsPerClass > 3 {
		return 3
	}
	return l.cfg.MaxItemsPerClass
}

func (l *SearchRelaxationLadder) maxCandidates() int {
	if l.cfg.MaxCandidates <= 0 || l.cfg.MaxCandidates > 10000 {
		return 10000
	}
	return l.cfg.MaxCandidates
}

func (l *SearchRelaxationLadder) validateQuery(q Query) error {
	if strings.TrimSpace(q.ID) == "" {
		return ErrInvalidQuery
	}

	limit := l.maxItemsPerClass()
	if len(q.PriceBands) > limit || len(q.Brands) > limit || len(q.Sizes) > limit || len(q.StockLocations) > limit {
		return ErrTooManyItems
	}
	for _, band := range q.PriceBands {
		if band.Min < 0 || band.Max < 0 || band.Min > band.Max {
			return ErrInvalidQuery
		}
	}
	return nil
}

func (l *SearchRelaxationLadder) newQueryRecord(q Query) *queryRecord {
	record := &queryRecord{query: cloneQuery(q)}
	for index := range record.levels {
		record.levels[index].state = LevelStateUntried
	}
	l.evaluateLocked(record)
	record.originalCount = record.resultCount
	if record.originalCount == 0 {
		record.state = QueryStateZero
	} else {
		record.state = QueryStateRaw
	}
	return record
}

func (l *SearchRelaxationLadder) evaluateLocked(record *queryRecord) {
	active := [4]bool{}
	for index := range record.levels {
		active[index] = record.levels[index].state == LevelStateRelaxed
	}

	results := make([]Candidate, 0)
	for _, candidate := range l.candidates {
		if !active[0] && len(record.query.PriceBands) > 0 && !matchesPrice(record.query.PriceBands, candidate.Price) {
			continue
		}
		if !active[1] && len(record.query.Brands) > 0 && !matchesAny(record.query.Brands, candidate.Brand) {
			continue
		}
		if !active[2] && len(record.query.Sizes) > 0 && !matchesAny(record.query.Sizes, candidate.Size) {
			continue
		}
		if !active[3] && len(record.query.StockLocations) > 0 && !matchesAny(record.query.StockLocations, candidate.StockLocation) {
			continue
		}
		results = append(results, candidate)
	}
	record.results = results
	record.resultCount = len(results)
}

func (l *SearchRelaxationLadder) queryStateLocked(record *queryRecord) QueryState {
	relaxed := make([]string, 0, len(record.levels))
	for index, level := range record.levels {
		if level.state == LevelStateRelaxed {
			relaxed = append(relaxed, ladderClasses[index])
		}
	}
	return QueryState{
		QueryID:        record.query.ID,
		State:          record.state,
		OriginalCount:  record.originalCount,
		ResultCount:    record.resultCount,
		RelaxedClasses: relaxed,
	}
}

func matchesPrice(bands []PriceBand, price int64) bool {
	for _, band := range bands {
		if price >= band.Min && price <= band.Max {
			return true
		}
	}
	return false
}

func matchesAny(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func conditionItems(q Query, level int) []string {
	switch level {
	case 0:
		items := make([]string, len(q.PriceBands))
		for index, band := range q.PriceBands {
			items[index] = fmt.Sprintf("%d-%d", band.Min, band.Max)
		}
		return items
	case 1:
		return cloneStrings(q.Brands)
	case 2:
		return cloneStrings(q.Sizes)
	case 3:
		return cloneStrings(q.StockLocations)
	default:
		return nil
	}
}

func ladderSteps(record *queryRecord) []LadderStep {
	steps := make([]LadderStep, len(record.levels))
	for index, level := range record.levels {
		steps[index] = LadderStep{
			Level:       index + 1,
			Class:       ladderClasses[index],
			Items:       cloneStrings(level.items),
			State:       level.state,
			ResultCount: level.resultCount,
		}
	}
	return steps
}

func relaxedItems(record *queryRecord) []RelaxedItem {
	items := make([]RelaxedItem, 0)
	for index, level := range record.levels {
		if level.state != LevelStateRelaxed {
			continue
		}
		for _, value := range level.items {
			items = append(items, RelaxedItem{
				Level: index + 1,
				Class: ladderClasses[index],
				Value: value,
			})
		}
	}
	return items
}

func cloneQuery(q Query) Query {
	return Query{
		ID:             q.ID,
		PriceBands:     append([]PriceBand(nil), q.PriceBands...),
		Brands:         cloneStrings(q.Brands),
		Sizes:          cloneStrings(q.Sizes),
		StockLocations: cloneStrings(q.StockLocations),
	}
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string(nil), values...)
}

func queriesEqual(left, right Query) bool {
	if left.ID != right.ID || len(left.PriceBands) != len(right.PriceBands) ||
		len(left.Brands) != len(right.Brands) || len(left.Sizes) != len(right.Sizes) ||
		len(left.StockLocations) != len(right.StockLocations) {
		return false
	}
	for index := range left.PriceBands {
		if left.PriceBands[index] != right.PriceBands[index] {
			return false
		}
	}
	return stringsEqual(left.Brands, right.Brands) &&
		stringsEqual(left.Sizes, right.Sizes) &&
		stringsEqual(left.StockLocations, right.StockLocations)
}

func stringsEqual(left, right []string) bool {
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
