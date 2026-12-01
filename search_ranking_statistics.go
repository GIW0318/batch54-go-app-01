package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidDocumentID = errors.New("invalid document id")
	ErrStatisticLimit    = errors.New("statistic item limit reached")
	ErrDuplicateDocument = errors.New("duplicate document in batch")
	ErrNoStatistics      = errors.New("no statistics collected")
	ErrSnapshotLimit     = errors.New("snapshot limit reached")
	ErrSnapshotNotFound  = errors.New("ranking snapshot not found")
	ErrSnapshotState     = errors.New("ranking snapshot state conflict")
	ErrNoSnapshot        = errors.New("no ranking snapshot available")
	ErrInvalidQuery      = errors.New("invalid ranking query")
	ErrQueryExists       = errors.New("ranking query already executed")
	ErrInvalidSortField  = errors.New("invalid ranking sort field")
	ErrInvalidLimit      = errors.New("invalid ranking limit")
	ErrBadSnapshot       = errors.New("malformed ranking snapshot")
)

// Supported ranking sort fields.
const (
	SortBySales     = "sales"
	SortByStock     = "stock"
	SortByRating    = "rating"
	SortByFreshness = "freshness"
)

// Ranking snapshot states.
const (
	SnapshotStateActive   = "active"
	SnapshotStateExpired  = "expired"
	SnapshotStateFallback = "fallback"
)

// Ranking sources recorded on a query result.
const (
	RankingSourceStatistics = "statistics"
	RankingSourceFallback   = "fallback"
)

// SearchConfig carries the hard limits of the ranking module.
type SearchConfig struct {
	MaxStatItems  int
	MaxSnapshots  int
	SnapshotTTL   time.Duration
	MaxSortFields int
}

// StatisticItem is one document's collected ranking statistics.
type StatisticItem struct {
	DocumentID  string
	FallbackKey string
	Sales       int64
	Stock       int64
	Rating      int64
	Freshness   int64
	UpdatedAt   time.Time
}

// RankingSnapshot is one immutable view of the collected statistics.
type RankingSnapshot struct {
	ID             string
	Generation     int
	State          string
	BuiltAt        time.Time
	ExpiresAt      time.Time
	ItemCount      int
	FallbackReason string
}

// RankingQuery is one search request that must run on a fixed snapshot.
type RankingQuery struct {
	ID        string
	SortField string
	Limit     int
}

// RankingHit is one ranked document in a result.
type RankingHit struct {
	Rank       int
	DocumentID string
}

// QueryResult is the fixed result of one ranking query.
type QueryResult struct {
	QueryID    string
	SnapshotID string
	Source     string
	Optimal    bool
	FixedAt    time.Time
	Hits       []RankingHit
}

// SearchRankingStatistics owns statistics, snapshots and executed queries.
type SearchRankingStatistics struct {
	cfg SearchConfig
}

// NewSearchRankingStatistics builds an empty ranking module.
func NewSearchRankingStatistics(cfg SearchConfig) *SearchRankingStatistics {
	return &SearchRankingStatistics{cfg: cfg}
}

// Config returns the limits the module was built with.
func (s *SearchRankingStatistics) Config() SearchConfig {
	return s.cfg
}

// SetNow moves the module clock.
func (s *SearchRankingStatistics) SetNow(now time.Time) {
}

// RegisterStatistic adds or updates one document statistic.
func (s *SearchRankingStatistics) RegisterStatistic(item StatisticItem) (StatisticItem, error) {
	return StatisticItem{}, errNotImplemented
}

// RefreshStatistics replaces a batch of statistics and advances the generation.
func (s *SearchRankingStatistics) RefreshStatistics(items []StatisticItem) (int, error) {
	return 0, errNotImplemented
}

// BuildSnapshot freezes the current statistics into a new snapshot.
func (s *SearchRankingStatistics) BuildSnapshot() (RankingSnapshot, error) {
	return RankingSnapshot{}, errNotImplemented
}

// SnapshotInfo returns one snapshot record.
func (s *SearchRankingStatistics) SnapshotInfo(snapshotID string) (RankingSnapshot, bool) {
	return RankingSnapshot{}, false
}

// CurrentSnapshot returns the most recently built snapshot.
func (s *SearchRankingStatistics) CurrentSnapshot() (RankingSnapshot, bool) {
	return RankingSnapshot{}, false
}

// ExecuteQuery runs a query on the snapshot fixed at its start.
func (s *SearchRankingStatistics) ExecuteQuery(query RankingQuery) (QueryResult, error) {
	return QueryResult{}, errNotImplemented
}

// QuerySource returns the ranking source fixed for an executed query.
func (s *SearchRankingStatistics) QuerySource(queryID string) (string, bool) {
	return "", false
}

// MarkFallback forces one active snapshot to expire with a reason.
func (s *SearchRankingStatistics) MarkFallback(snapshotID, reason string) (RankingSnapshot, error) {
	return RankingSnapshot{}, errNotImplemented
}

// EvictSnapshots removes snapshots that are no longer active.
func (s *SearchRankingStatistics) EvictSnapshots() (int, error) {
	return 0, errNotImplemented
}

// StatisticCount returns the number of collected documents.
func (s *SearchRankingStatistics) StatisticCount() int {
	return 0
}

// Snapshot serialises statistics, snapshots and executed queries.
func (s *SearchRankingStatistics) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the module content with a snapshot payload.
func (s *SearchRankingStatistics) Restore(data []byte) error {
	return errNotImplemented
}
