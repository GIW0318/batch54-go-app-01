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

	ErrInvalidCardID   = errors.New("invalid card id")
	ErrCardExists      = errors.New("card already exists")
	ErrCardNotFound    = errors.New("card not found")
	ErrUnknownColumn   = errors.New("unknown board column")
	ErrWIPLimit        = errors.New("work in progress limit reached")
	ErrCardMoved       = errors.New("card is no longer in the expected column")
	ErrInvalidBefore   = errors.New("invalid insertion neighbour")
	ErrReopenPath      = errors.New("done cards must return through review")
	ErrInvalidWipLimit = errors.New("invalid work in progress limit")
	ErrReorderMismatch = errors.New("reorder list does not match column cards")
	ErrCardLimit       = errors.New("card limit reached")
	ErrBadSnapshot     = errors.New("malformed board snapshot")
)

// Board column names in lifecycle order.
const (
	ColumnBacklog    = "backlog"
	ColumnInProgress = "in_progress"
	ColumnReview     = "review"
	ColumnDone       = "done"
)

var boardColumnNames = []string{
	ColumnBacklog,
	ColumnInProgress,
	ColumnReview,
	ColumnDone,
}

// BoardConfig carries the hard limits and position spacing of the board.
type BoardConfig struct {
	WipLimits         map[string]int
	GapSize           int64
	MaxCardsPerColumn int
	MaxCards          int
}

// CardSpec is the creation payload of one board card.
type CardSpec struct {
	CardID string
	Title  string
	Column string
}

// Card is one board card with its sparse position inside a column.
type Card struct {
	CardID   string
	Title    string
	Column   string
	Position int64
}

// Column is the ordered card list and work in progress state of one column.
type Column struct {
	Name                string
	WipLimit            int
	OverLimit           bool
	Cards               []Card
	RebalanceGeneration int
}

type cardRecord struct {
	Card
}

type boardColumn struct {
	name          string
	wipLimit      int
	cards         []*cardRecord
	generation    int
	tailWatermark int64
}

// CollabBoardOrderer owns columns, sparse card positions and work in progress limits.
type CollabBoardOrderer struct {
	mu      sync.RWMutex
	cfg     BoardConfig
	now     time.Time
	columns map[string]*boardColumn
	cards   map[string]*cardRecord
}

// NewCollabBoardOrderer builds an empty board with the given limits.
func NewCollabBoardOrderer(cfg BoardConfig) *CollabBoardOrderer {
	cfg = cloneBoardConfig(cfg)
	if cfg.GapSize <= 0 {
		cfg.GapSize = 1024
	}
	if cfg.MaxCardsPerColumn < 0 {
		cfg.MaxCardsPerColumn = 0
	}
	if cfg.MaxCards < 0 {
		cfg.MaxCards = 0
	}

	b := &CollabBoardOrderer{
		cfg:     cfg,
		columns: make(map[string]*boardColumn, len(boardColumnNames)),
		cards:   make(map[string]*cardRecord),
	}
	for _, name := range boardColumnNames {
		limit := cfg.WipLimits[name]
		if limit < 0 {
			limit = 0
			if b.cfg.WipLimits != nil {
				b.cfg.WipLimits[name] = 0
			}
		}
		b.columns[name] = &boardColumn{name: name, wipLimit: limit}
	}
	return b
}

func cloneBoardConfig(cfg BoardConfig) BoardConfig {
	if cfg.WipLimits == nil {
		return cfg
	}
	limits := make(map[string]int, len(cfg.WipLimits))
	for name, limit := range cfg.WipLimits {
		limits[name] = limit
	}
	cfg.WipLimits = limits
	return cfg
}

func isKnownColumn(column string) bool {
	switch column {
	case ColumnBacklog, ColumnInProgress, ColumnReview, ColumnDone:
		return true
	default:
		return false
	}
}

// Config returns the limits the board was built with.
func (b *CollabBoardOrderer) Config() BoardConfig {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return cloneBoardConfig(b.cfg)
}

// SetNow moves the board clock.
func (b *CollabBoardOrderer) SetNow(now time.Time) {
	b.mu.Lock()
	b.now = now
	b.mu.Unlock()
}

// CreateCard adds a card at the tail of its column.
func (b *CollabBoardOrderer) CreateCard(spec CardSpec) (Card, error) {
	if strings.TrimSpace(spec.CardID) == "" {
		return Card{}, ErrInvalidCardID
	}
	if !isKnownColumn(spec.Column) {
		return Card{}, ErrUnknownColumn
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if _, exists := b.cards[spec.CardID]; exists {
		return Card{}, ErrCardExists
	}
	column := b.columns[spec.Column]
	if b.cfg.MaxCards > 0 && len(b.cards) >= b.cfg.MaxCards {
		return Card{}, ErrCardLimit
	}
	if b.cfg.MaxCardsPerColumn > 0 && len(column.cards) >= b.cfg.MaxCardsPerColumn {
		return Card{}, ErrCardLimit
	}
	if b.wipReachedLocked(column) {
		return Card{}, ErrWIPLimit
	}

	record := &cardRecord{Card: Card{
		CardID: spec.CardID,
		Title:  spec.Title,
		Column: spec.Column,
	}}
	record.Position = b.nextTailPositionLocked(column)
	if column.tailWatermark < record.Position {
		column.tailWatermark = record.Position
	}
	column.cards = append(column.cards, record)
	b.cards[record.CardID] = record
	return record.Card, nil
}

// MoveCard moves a card between columns using an expected source column.
func (b *CollabBoardOrderer) MoveCard(cardID, fromColumn, toColumn, beforeCardID string) (Card, error) {
	if !isKnownColumn(fromColumn) || !isKnownColumn(toColumn) {
		return Card{}, ErrUnknownColumn
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	record, ok := b.cards[cardID]
	if !ok {
		return Card{}, ErrCardNotFound
	}
	if record.Column != fromColumn || !containsRecord(b.columns[fromColumn].cards, record) {
		return Card{}, ErrCardMoved
	}
	if fromColumn == ColumnDone && toColumn != ColumnDone && toColumn != ColumnReview {
		return Card{}, ErrReopenPath
	}
	if beforeCardID != "" {
		before, exists := b.cards[beforeCardID]
		if !exists || before.Column != toColumn || before == record {
			return Card{}, ErrInvalidBefore
		}
	}

	source := b.columns[fromColumn]
	target := b.columns[toColumn]
	if source != target {
		if b.wipReachedLocked(target) {
			return Card{}, ErrWIPLimit
		}
		if b.cfg.MaxCardsPerColumn > 0 && len(target.cards) >= b.cfg.MaxCardsPerColumn {
			return Card{}, ErrCardLimit
		}
	}

	source.cards = removeRecord(source.cards, record)
	record.Column = toColumn
	record.Position = b.positionForInsertLocked(target, beforeCardID)
	if target.tailWatermark < record.Position {
		target.tailWatermark = record.Position
	}
	target.cards = insertRecord(target.cards, record)
	return record.Card, nil
}

// Reorder replaces the card order of a column with the exact given list.
func (b *CollabBoardOrderer) Reorder(column string, cardIDs []string) (Column, error) {
	if !isKnownColumn(column) {
		return Column{}, ErrUnknownColumn
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	col := b.columns[column]
	if len(cardIDs) != len(col.cards) {
		return Column{}, ErrReorderMismatch
	}
	seen := make(map[string]struct{}, len(cardIDs))
	ordered := make([]*cardRecord, len(cardIDs))
	for i, cardID := range cardIDs {
		record, ok := b.cards[cardID]
		if !ok || record.Column != column {
			return Column{}, ErrReorderMismatch
		}
		if _, duplicate := seen[cardID]; duplicate {
			return Column{}, ErrReorderMismatch
		}
		seen[cardID] = struct{}{}
		ordered[i] = record
	}

	col.cards = ordered
	b.assignPositionsLocked(col, b.cfg.GapSize)
	return b.columnViewLocked(col), nil
}

// SetWipLimit changes the work in progress limit of one column.
func (b *CollabBoardOrderer) SetWipLimit(column string, limit int) (Column, error) {
	if !isKnownColumn(column) {
		return Column{}, ErrUnknownColumn
	}
	if limit < 0 {
		return Column{}, ErrInvalidWipLimit
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	col := b.columns[column]
	col.wipLimit = limit
	if b.cfg.WipLimits == nil {
		b.cfg.WipLimits = make(map[string]int)
	}
	b.cfg.WipLimits[column] = limit
	return b.columnViewLocked(col), nil
}

// Rebalance respaces every card of a column while keeping its relative order.
func (b *CollabBoardOrderer) Rebalance(column string) (Column, error) {
	if !isKnownColumn(column) {
		return Column{}, ErrUnknownColumn
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	col := b.columns[column]
	b.respaceLocked(col, b.cfg.GapSize)
	return b.columnViewLocked(col), nil
}

// GetColumn returns one column with cards ordered by position.
func (b *CollabBoardOrderer) GetColumn(column string) (Column, error) {
	if !isKnownColumn(column) {
		return Column{}, ErrUnknownColumn
	}

	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.columnViewLocked(b.columns[column]), nil
}

// ListCards returns the cards of one column ordered by position.
func (b *CollabBoardOrderer) ListCards(column string) ([]Card, error) {
	if !isKnownColumn(column) {
		return nil, ErrUnknownColumn
	}

	b.mu.RLock()
	defer b.mu.RUnlock()
	view := b.columnViewLocked(b.columns[column])
	return view.Cards, nil
}

// CardState returns the current card record when it exists.
func (b *CollabBoardOrderer) CardState(cardID string) (Card, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	record, ok := b.cards[cardID]
	if !ok {
		return Card{}, false
	}
	return record.Card, true
}

type snapshotColumn struct {
	Name                string `json:"name"`
	WipLimit            int    `json:"wip_limit"`
	OverLimit           bool   `json:"over_limit"`
	RebalanceGeneration int    `json:"rebalance_generation"`
	TailWatermark       int64  `json:"tail_watermark"`
	Cards               []Card `json:"cards"`
}

type boardSnapshot struct {
	Version int              `json:"version"`
	Config  BoardConfig      `json:"config"`
	Columns []snapshotColumn `json:"columns"`
}

const snapshotVersion = 1

// Snapshot serialises columns, positions and limits for recovery.
func (b *CollabBoardOrderer) Snapshot() ([]byte, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	snapshot := boardSnapshot{
		Version: snapshotVersion,
		Config:  cloneBoardConfig(b.cfg),
		Columns: make([]snapshotColumn, 0, len(boardColumnNames)),
	}
	for _, name := range boardColumnNames {
		view := b.columnViewLocked(b.columns[name])
		snapshot.Columns = append(snapshot.Columns, snapshotColumn{
			Name:                view.Name,
			WipLimit:            view.WipLimit,
			OverLimit:           view.OverLimit,
			RebalanceGeneration: view.RebalanceGeneration,
			TailWatermark:       b.columns[name].tailWatermark,
			Cards:               view.Cards,
		})
	}
	return json.Marshal(snapshot)
}

// Restore replaces the board content with a snapshot payload.
func (b *CollabBoardOrderer) Restore(data []byte) error {
	var snapshot boardSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion || snapshot.Config.GapSize <= 0 ||
		snapshot.Config.MaxCards < 0 || snapshot.Config.MaxCardsPerColumn < 0 {
		return ErrBadSnapshot
	}

	columns := make(map[string]*boardColumn, len(boardColumnNames))
	cards := make(map[string]*cardRecord)
	for _, item := range snapshot.Columns {
		if !isKnownColumn(item.Name) || item.WipLimit < 0 || item.RebalanceGeneration < 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := columns[item.Name]; duplicate {
			return ErrBadSnapshot
		}

		col := &boardColumn{
			name:          item.Name,
			wipLimit:      item.WipLimit,
			generation:    item.RebalanceGeneration,
			tailWatermark: item.TailWatermark,
			cards:         make([]*cardRecord, 0, len(item.Cards)),
		}
		positions := make(map[int64]struct{}, len(item.Cards))
		for _, card := range item.Cards {
			if strings.TrimSpace(card.CardID) == "" || card.Column != item.Name {
				return ErrBadSnapshot
			}
			if _, duplicate := cards[card.CardID]; duplicate {
				return ErrBadSnapshot
			}
			if _, duplicate := positions[card.Position]; duplicate {
				return ErrBadSnapshot
			}
			positions[card.Position] = struct{}{}
			record := &cardRecord{Card: card}
			col.cards = append(col.cards, record)
			cards[card.CardID] = record
			if card.Position > col.tailWatermark {
				col.tailWatermark = card.Position
			}
		}
		sort.SliceStable(col.cards, func(i, j int) bool {
			if col.cards[i].Position != col.cards[j].Position {
				return col.cards[i].Position < col.cards[j].Position
			}
			return col.cards[i].CardID < col.cards[j].CardID
		})
		columns[item.Name] = col
	}
	if len(columns) != len(boardColumnNames) {
		return ErrBadSnapshot
	}

	cfg := cloneBoardConfig(snapshot.Config)
	if cfg.WipLimits == nil {
		cfg.WipLimits = make(map[string]int, len(boardColumnNames))
	}
	for _, name := range boardColumnNames {
		cfg.WipLimits[name] = columns[name].wipLimit
	}

	b.mu.Lock()
	b.cfg = cfg
	b.columns = columns
	b.cards = cards
	b.mu.Unlock()
	return nil
}

func (b *CollabBoardOrderer) wipReachedLocked(column *boardColumn) bool {
	if column.name == ColumnDone || column.wipLimit <= 0 {
		return false
	}
	return len(column.cards) >= column.wipLimit
}

func (b *CollabBoardOrderer) columnViewLocked(column *boardColumn) Column {
	cards := make([]Card, len(column.cards))
	for i, record := range column.cards {
		cards[i] = record.Card
	}
	sort.SliceStable(cards, func(i, j int) bool {
		if cards[i].Position != cards[j].Position {
			return cards[i].Position < cards[j].Position
		}
		return cards[i].CardID < cards[j].CardID
	})
	return Column{
		Name:                column.name,
		WipLimit:            column.wipLimit,
		OverLimit:           column.name != ColumnDone && column.wipLimit > 0 && len(cards) > column.wipLimit,
		Cards:               cards,
		RebalanceGeneration: column.generation,
	}
}

func (b *CollabBoardOrderer) nextTailPositionLocked(column *boardColumn) int64 {
	gap := b.cfg.GapSize
	if gap <= 0 {
		gap = 1024
	}
	last := column.tailWatermark
	if len(column.cards) > 0 {
		tail := column.cards[len(column.cards)-1].Position
		if tail > last {
			last = tail
		}
	}
	if last <= maxBoardPosition-gap {
		return last + gap
	}

	b.respaceLocked(column, 2)
	last = column.tailWatermark
	if len(column.cards) > 0 {
		tail := column.cards[len(column.cards)-1].Position
		if tail > last {
			last = tail
		}
	}
	if last <= maxBoardPosition-gap {
		return last + gap
	}
	return last
}

func (b *CollabBoardOrderer) positionForInsertLocked(column *boardColumn, beforeCardID string) int64 {
	position, needsRebalance := b.calculateInsertPositionLocked(column, beforeCardID)
	if !needsRebalance {
		return position
	}

	b.respaceLocked(column, b.cfg.GapSize)
	position, needsRebalance = b.calculateInsertPositionLocked(column, beforeCardID)
	if !needsRebalance {
		return position
	}

	b.respaceLocked(column, 2)
	position, _ = b.calculateInsertPositionLocked(column, beforeCardID)
	return position
}

func (b *CollabBoardOrderer) calculateInsertPositionLocked(column *boardColumn, beforeCardID string) (int64, bool) {
	gap := b.cfg.GapSize
	if gap <= 0 {
		gap = 1024
	}
	if beforeCardID == "" {
		if len(column.cards) == 0 {
			if column.tailWatermark > maxBoardPosition-gap {
				return 0, true
			}
			return column.tailWatermark + gap, false
		}
		last := column.tailWatermark
		tail := column.cards[len(column.cards)-1].Position
		if tail > last {
			last = tail
		}
		if last > maxBoardPosition-gap {
			return 0, true
		}
		return last + gap, false
	}

	index := -1
	for i, record := range column.cards {
		if record.CardID == beforeCardID {
			index = i
			break
		}
	}
	if index < 0 {
		return 0, true
	}
	if index == 0 {
		first := column.cards[0].Position
		if first <= 0 {
			return 0, true
		}
		position := first / 2
		if position >= first {
			return 0, true
		}
		return position, false
	}

	previous := column.cards[index-1].Position
	next := column.cards[index].Position
	if next-previous <= 1 {
		return 0, true
	}
	position := previous + (next-previous)/2
	if position <= previous || position >= next {
		return 0, true
	}
	return position, false
}

func (b *CollabBoardOrderer) respaceLocked(column *boardColumn, minimumGap int64) {
	sort.SliceStable(column.cards, func(i, j int) bool {
		if column.cards[i].Position != column.cards[j].Position {
			return column.cards[i].Position < column.cards[j].Position
		}
		return column.cards[i].CardID < column.cards[j].CardID
	})
	b.assignPositionsLocked(column, minimumGap)
}

func (b *CollabBoardOrderer) assignPositionsLocked(column *boardColumn, minimumGap int64) {
	spacing := b.cfg.GapSize
	if spacing <= 0 {
		spacing = 1024
	}
	if spacing < minimumGap {
		spacing = minimumGap
	}
	for i, record := range column.cards {
		record.Position = spacing * int64(i+1)
		if record.Position > column.tailWatermark {
			column.tailWatermark = record.Position
		}
	}
	column.generation++
}

func containsRecord(records []*cardRecord, target *cardRecord) bool {
	for _, record := range records {
		if record == target {
			return true
		}
	}
	return false
}

func removeRecord(records []*cardRecord, target *cardRecord) []*cardRecord {
	for i, record := range records {
		if record == target {
			copy(records[i:], records[i+1:])
			records[len(records)-1] = nil
			return records[:len(records)-1]
		}
	}
	return records
}

func insertRecord(records []*cardRecord, target *cardRecord) []*cardRecord {
	index := sort.Search(len(records), func(i int) bool {
		if records[i].Position != target.Position {
			return records[i].Position > target.Position
		}
		return records[i].CardID > target.CardID
	})
	records = append(records, nil)
	copy(records[index+1:], records[index:])
	records[index] = target
	return records
}

const maxBoardPosition int64 = int64(^uint64(0) >> 1)
