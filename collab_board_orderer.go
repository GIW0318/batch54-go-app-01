package task

import (
	"errors"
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

// CollabBoardOrderer owns columns, sparse card positions and work in progress limits.
type CollabBoardOrderer struct {
	cfg BoardConfig
	now time.Time
}

// NewCollabBoardOrderer builds an empty board with the given limits.
func NewCollabBoardOrderer(cfg BoardConfig) *CollabBoardOrderer {
	return &CollabBoardOrderer{cfg: cfg}
}

// Config returns the limits the board was built with.
func (b *CollabBoardOrderer) Config() BoardConfig {
	return b.cfg
}

// SetNow moves the board clock.
func (b *CollabBoardOrderer) SetNow(now time.Time) {
	b.now = now
}

// CreateCard adds a card at the tail of its column.
func (b *CollabBoardOrderer) CreateCard(spec CardSpec) (Card, error) {
	return Card{}, errNotImplemented
}

// MoveCard moves a card between columns using an expected source column.
func (b *CollabBoardOrderer) MoveCard(cardID, fromColumn, toColumn, beforeCardID string) (Card, error) {
	return Card{}, errNotImplemented
}

// Reorder replaces the card order of a column with the exact given list.
func (b *CollabBoardOrderer) Reorder(column string, cardIDs []string) (Column, error) {
	return Column{}, errNotImplemented
}

// SetWipLimit changes the work in progress limit of one column.
func (b *CollabBoardOrderer) SetWipLimit(column string, limit int) (Column, error) {
	return Column{}, errNotImplemented
}

// Rebalance respaces every card of a column while keeping its relative order.
func (b *CollabBoardOrderer) Rebalance(column string) (Column, error) {
	return Column{}, errNotImplemented
}

// GetColumn returns one column with cards ordered by position.
func (b *CollabBoardOrderer) GetColumn(column string) (Column, error) {
	return Column{}, errNotImplemented
}

// ListCards returns the cards of one column ordered by position.
func (b *CollabBoardOrderer) ListCards(column string) ([]Card, error) {
	return nil, errNotImplemented
}

// CardState returns the current card record when it exists.
func (b *CollabBoardOrderer) CardState(cardID string) (Card, bool) {
	return Card{}, false
}

// Snapshot serialises columns, positions and limits for recovery.
func (b *CollabBoardOrderer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the board content with a snapshot payload.
func (b *CollabBoardOrderer) Restore(data []byte) error {
	return errNotImplemented
}
