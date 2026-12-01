package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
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
	DocumentID  string    `json:"document_id"`
	FallbackKey string    `json:"fallback_key"`
	Sales       int64     `json:"sales"`
	Stock       int64     `json:"stock"`
	Rating      int64     `json:"rating"`
	Freshness   int64     `json:"freshness"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// RankingSnapshot is one immutable view of the collected statistics.
type RankingSnapshot struct {
	ID             string    `json:"id"`
	Generation     int       `json:"generation"`
	State          string    `json:"state"`
	BuiltAt        time.Time `json:"built_at"`
	ExpiresAt      time.Time `json:"expires_at"`
	ItemCount      int       `json:"item_count"`
	FallbackReason string    `json:"fallback_reason"`
}

// RankingQuery is one search request that must run on a fixed snapshot.
type RankingQuery struct {
	ID        string `json:"id"`
	SortField string `json:"sort_field"`
	Limit     int    `json:"limit"`
}

// RankingHit is one ranked document in a result.
type RankingHit struct {
	Rank       int    `json:"rank"`
	DocumentID string `json:"document_id"`
}

// QueryResult is the fixed result of one ranking query.
type QueryResult struct {
	QueryID    string       `json:"query_id"`
	SnapshotID string       `json:"snapshot_id"`
	Source     string       `json:"source"`
	Optimal    bool         `json:"optimal"`
	FixedAt    time.Time    `json:"fixed_at"`
	Hits       []RankingHit `json:"hits"`
}

// snapshotData couples the public snapshot record with its frozen items.
type snapshotData struct {
	Info  RankingSnapshot `json:"info"`
	Items []StatisticItem `json:"items"`
}

// rankingPayload is the serialised form of the whole module.
type rankingPayload struct {
	Items       []StatisticItem `json:"items"`
	Generation  int             `json:"generation"`
	SnapSeq     int             `json:"snap_seq"`
	SnapshotIDs []string        `json:"snapshot_ids"`
	Snapshots   []snapshotData  `json:"snapshots"`
	Queries     []QueryResult   `json:"queries"`
}

// SearchRankingStatistics owns statistics, snapshots and executed queries.
type SearchRankingStatistics struct {
	mu          sync.Mutex
	cfg         SearchConfig
	now         time.Time
	stats       map[string]StatisticItem
	generation  int
	snapSeq     int
	snapshots   map[string]*snapshotData
	snapshotIDs []string
	queries     map[string]QueryResult
}

// NewSearchRankingStatistics builds an empty ranking module.
func NewSearchRankingStatistics(cfg SearchConfig) *SearchRankingStatistics {
	return &SearchRankingStatistics{
		cfg:        cfg,
		now:        time.Now(),
		stats:      make(map[string]StatisticItem),
		generation: 1,
		snapshots:  make(map[string]*snapshotData),
		queries:    make(map[string]QueryResult),
	}
}

// Config returns the limits the module was built with.
func (s *SearchRankingStatistics) Config() SearchConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// SetNow moves the module clock.
func (s *SearchRankingStatistics) SetNow(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

// RegisterStatistic adds or updates one document statistic.
func (s *SearchRankingStatistics) RegisterStatistic(item StatisticItem) (StatisticItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(item.DocumentID) == "" {
		return StatisticItem{}, ErrInvalidDocumentID
	}
	if _, exists := s.stats[item.DocumentID]; !exists {
		if s.cfg.MaxStatItems > 0 && len(s.stats) >= s.cfg.MaxStatItems {
			return StatisticItem{}, ErrStatisticLimit
		}
	}
	item.UpdatedAt = s.now
	s.stats[item.DocumentID] = item
	return item, nil
}

// RefreshStatistics replaces a batch of statistics and advances the generation.
func (s *SearchRankingStatistics) RefreshStatistics(items []StatisticItem) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		if strings.TrimSpace(item.DocumentID) == "" {
			return 0, ErrInvalidDocumentID
		}
		if _, dup := seen[item.DocumentID]; dup {
			return 0, ErrDuplicateDocument
		}
		seen[item.DocumentID] = struct{}{}
	}
	merged := len(s.stats)
	for _, item := range items {
		if _, exists := s.stats[item.DocumentID]; !exists {
			merged++
		}
	}
	if s.cfg.MaxStatItems > 0 && merged > s.cfg.MaxStatItems {
		return 0, ErrStatisticLimit
	}
	for _, item := range items {
		item.UpdatedAt = s.now
		s.stats[item.DocumentID] = item
	}
	s.generation++
	return len(items), nil
}

// BuildSnapshot freezes the current statistics into a new snapshot.
func (s *SearchRankingStatistics) BuildSnapshot() (RankingSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.stats) == 0 {
		return RankingSnapshot{}, ErrNoStatistics
	}
	s.snapSeq++
	items := make([]StatisticItem, 0, len(s.stats))
	for _, item := range s.stats {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].DocumentID < items[j].DocumentID })
	info := RankingSnapshot{
		ID:         fmt.Sprintf("snap-%d", s.snapSeq),
		Generation: s.generation,
		State:      SnapshotStateActive,
		BuiltAt:    s.now,
		ExpiresAt:  s.now.Add(s.cfg.SnapshotTTL),
		ItemCount:  len(items),
	}
	s.snapshots[info.ID] = &snapshotData{Info: info, Items: items}
	s.snapshotIDs = append(s.snapshotIDs, info.ID)
	for s.cfg.MaxSnapshots > 0 && len(s.snapshotIDs) > s.cfg.MaxSnapshots {
		oldest := s.snapshotIDs[0]
		s.snapshotIDs = s.snapshotIDs[1:]
		delete(s.snapshots, oldest)
	}
	return info, nil
}

// SnapshotInfo returns one snapshot record.
func (s *SearchRankingStatistics) SnapshotInfo(snapshotID string) (RankingSnapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.snapshots[snapshotID]
	if !ok {
		return RankingSnapshot{}, false
	}
	return data.Info, true
}

// CurrentSnapshot returns the most recently built snapshot.
func (s *SearchRankingStatistics) CurrentSnapshot() (RankingSnapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.snapshotIDs) == 0 {
		return RankingSnapshot{}, false
	}
	return s.snapshots[s.snapshotIDs[len(s.snapshotIDs)-1]].Info, true
}

// sortFieldValue extracts the ranking weight for one supported sort field.
func sortFieldValue(item StatisticItem, field string) int64 {
	switch field {
	case SortBySales:
		return item.Sales
	case SortByStock:
		return item.Stock
	case SortByRating:
		return item.Rating
	case SortByFreshness:
		return item.Freshness
	}
	return 0
}

// validSortField reports whether the field is one of the four supported ones.
func validSortField(field string) bool {
	switch field {
	case SortBySales, SortByStock, SortByRating, SortByFreshness:
		return true
	}
	return false
}

// ExecuteQuery runs a query on the snapshot fixed at its start.
func (s *SearchRankingStatistics) ExecuteQuery(query RankingQuery) (QueryResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(query.ID) == "" {
		return QueryResult{}, ErrInvalidQuery
	}
	if _, exists := s.queries[query.ID]; exists {
		return QueryResult{}, ErrQueryExists
	}
	if !validSortField(query.SortField) {
		return QueryResult{}, ErrInvalidSortField
	}
	if query.Limit <= 0 {
		return QueryResult{}, ErrInvalidLimit
	}
	if len(s.snapshotIDs) == 0 {
		return QueryResult{}, ErrNoSnapshot
	}
	snap := s.snapshots[s.snapshotIDs[len(s.snapshotIDs)-1]]

	result := QueryResult{
		QueryID:    query.ID,
		SnapshotID: snap.Info.ID,
		FixedAt:    s.now,
	}
	items := make([]StatisticItem, len(snap.Items))
	copy(items, snap.Items)

	if snap.Info.State != SnapshotStateActive || !s.now.Before(snap.Info.ExpiresAt) {
		if snap.Info.State == SnapshotStateActive {
			snap.Info.State = SnapshotStateExpired
		}
		result.Source = RankingSourceFallback
		result.Optimal = false
		sort.Slice(items, func(i, j int) bool {
			if items[i].FallbackKey != items[j].FallbackKey {
				return items[i].FallbackKey < items[j].FallbackKey
			}
			return items[i].DocumentID < items[j].DocumentID
		})
	} else {
		result.Source = RankingSourceStatistics
		result.Optimal = true
		sort.Slice(items, func(i, j int) bool {
			vi, vj := sortFieldValue(items[i], query.SortField), sortFieldValue(items[j], query.SortField)
			if vi != vj {
				return vi > vj
			}
			return items[i].DocumentID < items[j].DocumentID
		})
	}

	if query.Limit < len(items) {
		items = items[:query.Limit]
	}
	result.Hits = make([]RankingHit, len(items))
	for i, item := range items {
		result.Hits[i] = RankingHit{Rank: i + 1, DocumentID: item.DocumentID}
	}
	s.queries[query.ID] = result
	return result, nil
}

// QuerySource returns the ranking source fixed for an executed query.
func (s *SearchRankingStatistics) QuerySource(queryID string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result, ok := s.queries[queryID]
	if !ok {
		return "", false
	}
	return result.Source, true
}

// MarkFallback forces one active snapshot to expire with a reason.
func (s *SearchRankingStatistics) MarkFallback(snapshotID, reason string) (RankingSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.snapshots[snapshotID]
	if !ok {
		return RankingSnapshot{}, ErrSnapshotNotFound
	}
	if data.Info.State != SnapshotStateActive {
		return RankingSnapshot{}, ErrSnapshotState
	}
	data.Info.State = SnapshotStateExpired
	data.Info.FallbackReason = reason
	return data.Info, nil
}

// EvictSnapshots removes snapshots that are no longer active.
func (s *SearchRankingStatistics) EvictSnapshots() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.snapshotIDs[:0]
	evicted := 0
	for _, id := range s.snapshotIDs {
		if s.snapshots[id].Info.State == SnapshotStateActive {
			kept = append(kept, id)
			continue
		}
		delete(s.snapshots, id)
		evicted++
	}
	s.snapshotIDs = kept
	return evicted, nil
}

// StatisticCount returns the number of collected documents.
func (s *SearchRankingStatistics) StatisticCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.stats)
}

// Snapshot serialises statistics, snapshots and executed queries.
func (s *SearchRankingStatistics) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	payload := rankingPayload{
		Items:       make([]StatisticItem, 0, len(s.stats)),
		Generation:  s.generation,
		SnapSeq:     s.snapSeq,
		SnapshotIDs: append([]string(nil), s.snapshotIDs...),
		Snapshots:   make([]snapshotData, 0, len(s.snapshots)),
		Queries:     make([]QueryResult, 0, len(s.queries)),
	}
	for _, item := range s.stats {
		payload.Items = append(payload.Items, item)
	}
	sort.Slice(payload.Items, func(i, j int) bool { return payload.Items[i].DocumentID < payload.Items[j].DocumentID })
	for _, id := range s.snapshotIDs {
		payload.Snapshots = append(payload.Snapshots, *s.snapshots[id])
	}
	for _, result := range s.queries {
		payload.Queries = append(payload.Queries, result)
	}
	sort.Slice(payload.Queries, func(i, j int) bool { return payload.Queries[i].QueryID < payload.Queries[j].QueryID })
	return json.Marshal(payload)
}

// Restore replaces the module content with a snapshot payload.
func (s *SearchRankingStatistics) Restore(data []byte) error {
	var payload rankingPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	stats := make(map[string]StatisticItem, len(payload.Items))
	for _, item := range payload.Items {
		if strings.TrimSpace(item.DocumentID) == "" {
			return ErrBadSnapshot
		}
		if _, dup := stats[item.DocumentID]; dup {
			return ErrBadSnapshot
		}
		stats[item.DocumentID] = item
	}
	snapshots := make(map[string]*snapshotData, len(payload.Snapshots))
	for _, record := range payload.Snapshots {
		if record.Info.ID == "" {
			return ErrBadSnapshot
		}
		if _, dup := snapshots[record.Info.ID]; dup {
			return ErrBadSnapshot
		}
		copied := record
		snapshots[record.Info.ID] = &copied
	}
	for _, id := range payload.SnapshotIDs {
		if _, ok := snapshots[id]; !ok {
			return ErrBadSnapshot
		}
	}
	queries := make(map[string]QueryResult, len(payload.Queries))
	for _, result := range payload.Queries {
		if strings.TrimSpace(result.QueryID) == "" {
			return ErrBadSnapshot
		}
		if _, dup := queries[result.QueryID]; dup {
			return ErrBadSnapshot
		}
		queries[result.QueryID] = result
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats = stats
	s.generation = payload.Generation
	s.snapSeq = payload.SnapSeq
	s.snapshots = snapshots
	s.snapshotIDs = append([]string(nil), payload.SnapshotIDs...)
	s.queries = queries
	return nil
}
