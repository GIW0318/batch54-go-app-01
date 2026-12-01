package task

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-collab-07"
)

func boardBaseTime() time.Time {
	return time.Date(2026, 2, 23, 9, 30, 0, 0, time.UTC)
}

func newBoard() *impl.CollabBoardOrderer {
	b := impl.NewCollabBoardOrderer(impl.BoardConfig{
		WipLimits: map[string]int{
			impl.ColumnBacklog:    0,
			impl.ColumnInProgress: 3,
			impl.ColumnReview:     3,
			impl.ColumnDone:       0,
		},
		GapSize:           1024,
		MaxCardsPerColumn: 20,
		MaxCards:          100,
	})
	b.SetNow(boardBaseTime())
	return b
}

func createCard(t *testing.T, b *impl.CollabBoardOrderer, cardID, column string) impl.Card {
	t.Helper()
	card, err := b.CreateCard(impl.CardSpec{CardID: cardID, Title: cardID, Column: column})
	if err != nil {
		t.Fatalf("CreateCard(%q, %q) failed: %v", cardID, column, err)
	}
	return card
}

func moveCard(t *testing.T, b *impl.CollabBoardOrderer, cardID, fromColumn, toColumn, beforeCardID string) impl.Card {
	t.Helper()
	card, err := b.MoveCard(cardID, fromColumn, toColumn, beforeCardID)
	if err != nil {
		t.Fatalf("MoveCard(%q, %q -> %q) failed: %v", cardID, fromColumn, toColumn, err)
	}
	return card
}

func columnIDs(t *testing.T, b *impl.CollabBoardOrderer, column string) string {
	t.Helper()
	cards, err := b.ListCards(column)
	if err != nil {
		t.Fatalf("ListCards(%q) failed: %v", column, err)
	}
	ids := make([]string, 0, len(cards))
	for _, card := range cards {
		ids = append(ids, card.CardID)
	}
	return strings.Join(ids, ",")
}

func TestCreateCardValidation(t *testing.T) {
	b := newBoard()
	if _, err := b.CreateCard(impl.CardSpec{CardID: " ", Title: "x", Column: impl.ColumnBacklog}); !errors.Is(err, impl.ErrInvalidCardID) {
		t.Fatalf("blank card id error = %v, want ErrInvalidCardID", err)
	}
	if _, err := b.CreateCard(impl.CardSpec{CardID: "card-a", Title: "x", Column: "archive"}); !errors.Is(err, impl.ErrUnknownColumn) {
		t.Fatalf("unknown column error = %v, want ErrUnknownColumn", err)
	}
	createCard(t, b, "card-a", impl.ColumnBacklog)
	if _, err := b.CreateCard(impl.CardSpec{CardID: "card-a", Title: "dup", Column: impl.ColumnBacklog}); !errors.Is(err, impl.ErrCardExists) {
		t.Fatalf("duplicate card error = %v, want ErrCardExists", err)
	}

	limited := impl.NewCollabBoardOrderer(impl.BoardConfig{
		WipLimits:         map[string]int{impl.ColumnBacklog: 0},
		GapSize:           1024,
		MaxCardsPerColumn: 20,
		MaxCards:          1,
	})
	if _, err := limited.CreateCard(impl.CardSpec{CardID: "card-a", Column: impl.ColumnBacklog}); err != nil {
		t.Fatalf("first card on limited board failed: %v", err)
	}
	if _, err := limited.CreateCard(impl.CardSpec{CardID: "card-b", Column: impl.ColumnBacklog}); !errors.Is(err, impl.ErrCardLimit) {
		t.Fatalf("second card error = %v, want ErrCardLimit", err)
	}
}

func TestCreateCardAppendsTail(t *testing.T) {
	b := newBoard()
	first := createCard(t, b, "card-a", impl.ColumnBacklog)
	second := createCard(t, b, "card-b", impl.ColumnBacklog)
	if first.Position != 1024 {
		t.Fatalf("first position = %d, want 1024", first.Position)
	}
	if second.Position != 2048 {
		t.Fatalf("second position = %d, want 2048", second.Position)
	}
	if got := columnIDs(t, b, impl.ColumnBacklog); got != "card-a,card-b" {
		t.Fatalf("backlog order = %q, want card-a,card-b", got)
	}
}

func TestCreateCardRespectsWip(t *testing.T) {
	b := newBoard()
	if _, err := b.SetWipLimit(impl.ColumnBacklog, 2); err != nil {
		t.Fatalf("SetWipLimit failed: %v", err)
	}
	createCard(t, b, "card-a", impl.ColumnBacklog)
	createCard(t, b, "card-b", impl.ColumnBacklog)
	if _, err := b.CreateCard(impl.CardSpec{CardID: "card-c", Column: impl.ColumnBacklog}); !errors.Is(err, impl.ErrWIPLimit) {
		t.Fatalf("card over wip limit error = %v, want ErrWIPLimit", err)
	}
	if got := columnIDs(t, b, impl.ColumnBacklog); got != "card-a,card-b" {
		t.Fatalf("backlog after rejected create = %q, want card-a,card-b", got)
	}
}

func TestMoveIntoFullColumnRejected(t *testing.T) {
	b := newBoard()
	if _, err := b.SetWipLimit(impl.ColumnInProgress, 1); err != nil {
		t.Fatalf("SetWipLimit failed: %v", err)
	}
	createCard(t, b, "card-a", impl.ColumnBacklog)
	createCard(t, b, "card-d", impl.ColumnBacklog)
	moveCard(t, b, "card-d", impl.ColumnBacklog, impl.ColumnInProgress, "")

	if _, err := b.MoveCard("card-a", impl.ColumnBacklog, impl.ColumnInProgress, ""); !errors.Is(err, impl.ErrWIPLimit) {
		t.Fatalf("move into full column error = %v, want ErrWIPLimit", err)
	}
	card, ok := b.CardState("card-a")
	if !ok || card.Column != impl.ColumnBacklog {
		t.Fatalf("card-a after rejected move = %+v, want backlog", card)
	}
}

func TestMoveUpdatesBothColumns(t *testing.T) {
	b := newBoard()
	createCard(t, b, "card-a", impl.ColumnBacklog)
	moveCard(t, b, "card-a", impl.ColumnBacklog, impl.ColumnInProgress, "")
	moveCard(t, b, "card-a", impl.ColumnInProgress, impl.ColumnReview, "")

	if got := columnIDs(t, b, impl.ColumnBacklog); got != "" {
		t.Fatalf("backlog after move = %q, want empty", got)
	}
	if got := columnIDs(t, b, impl.ColumnInProgress); got != "" {
		t.Fatalf("in progress after move = %q, want empty", got)
	}
	if got := columnIDs(t, b, impl.ColumnReview); got != "card-a" {
		t.Fatalf("review after move = %q, want card-a", got)
	}
	card, ok := b.CardState("card-a")
	if !ok || card.Column != impl.ColumnReview {
		t.Fatalf("card-a state = %+v, want review", card)
	}
}

func TestMoveFromWrongSourceRejected(t *testing.T) {
	b := newBoard()
	createCard(t, b, "card-a", impl.ColumnBacklog)
	if _, err := b.MoveCard("card-a", impl.ColumnInProgress, impl.ColumnReview, ""); !errors.Is(err, impl.ErrCardMoved) {
		t.Fatalf("wrong source column error = %v, want ErrCardMoved", err)
	}
	if got := columnIDs(t, b, impl.ColumnBacklog); got != "card-a" {
		t.Fatalf("backlog after rejected move = %q, want card-a", got)
	}
}

func TestMoveBeforePosition(t *testing.T) {
	b := newBoard()
	first := createCard(t, b, "card-a", impl.ColumnBacklog)
	second := createCard(t, b, "card-b", impl.ColumnBacklog)
	createCard(t, b, "card-c", impl.ColumnBacklog)

	moved := moveCard(t, b, "card-c", impl.ColumnBacklog, impl.ColumnBacklog, "card-a")
	if moved.Position >= first.Position {
		t.Fatalf("moved position = %d, want below %d", moved.Position, first.Position)
	}
	if moved.Position <= 0 || moved.Position >= second.Position {
		t.Fatalf("moved position = %d, want between 0 and %d", moved.Position, second.Position)
	}
	if got := columnIDs(t, b, impl.ColumnBacklog); got != "card-c,card-a,card-b" {
		t.Fatalf("backlog order = %q, want card-c,card-a,card-b", got)
	}
	if second.Position != 2048 {
		t.Fatalf("untouched position = %d, want 2048", second.Position)
	}
}

func TestGapExhaustionRebalances(t *testing.T) {
	b := impl.NewCollabBoardOrderer(impl.BoardConfig{
		WipLimits:         map[string]int{impl.ColumnBacklog: 0, impl.ColumnReview: 3},
		GapSize:           4,
		MaxCardsPerColumn: 20,
		MaxCards:          100,
	})
	b.SetNow(boardBaseTime())
	for _, id := range []string{"card-a", "card-b", "card-c", "card-d", "card-e"} {
		createCard(t, b, id, impl.ColumnBacklog)
	}
	moveCard(t, b, "card-c", impl.ColumnBacklog, impl.ColumnBacklog, "card-b")
	moveCard(t, b, "card-d", impl.ColumnBacklog, impl.ColumnBacklog, "card-b")
	moveCard(t, b, "card-e", impl.ColumnBacklog, impl.ColumnBacklog, "card-b")

	column, err := b.GetColumn(impl.ColumnBacklog)
	if err != nil {
		t.Fatalf("GetColumn failed: %v", err)
	}
	if column.RebalanceGeneration < 1 {
		t.Fatalf("rebalance generation = %d, want at least 1", column.RebalanceGeneration)
	}
	if got := columnIDs(t, b, impl.ColumnBacklog); got != "card-a,card-c,card-d,card-e,card-b" {
		t.Fatalf("backlog order after gap exhaustion = %q, want card-a,card-c,card-d,card-e,card-b", got)
	}
	seen := make(map[int64]bool, len(column.Cards))
	for _, card := range column.Cards {
		if seen[card.Position] {
			t.Fatalf("duplicate position %d in backlog", card.Position)
		}
		seen[card.Position] = true
	}
}

func TestRebalancePreservesOrderAndGeneration(t *testing.T) {
	b := newBoard()
	createCard(t, b, "card-a", impl.ColumnBacklog)
	createCard(t, b, "card-b", impl.ColumnBacklog)
	createCard(t, b, "card-c", impl.ColumnBacklog)

	column, err := b.Rebalance(impl.ColumnBacklog)
	if err != nil {
		t.Fatalf("Rebalance failed: %v", err)
	}
	if column.RebalanceGeneration != 1 {
		t.Fatalf("generation after first rebalance = %d, want 1", column.RebalanceGeneration)
	}
	if got := columnIDs(t, b, impl.ColumnBacklog); got != "card-a,card-b,card-c" {
		t.Fatalf("order after rebalance = %q, want card-a,card-b,card-c", got)
	}
	if len(column.Cards) != 3 || column.Cards[0].Position != 1024 || column.Cards[1].Position != 2048 || column.Cards[2].Position != 3072 {
		t.Fatalf("positions after rebalance = %+v, want 1024/2048/3072", column.Cards)
	}
	column, err = b.Rebalance(impl.ColumnBacklog)
	if err != nil {
		t.Fatalf("second Rebalance failed: %v", err)
	}
	if column.RebalanceGeneration != 2 {
		t.Fatalf("generation after second rebalance = %d, want 2", column.RebalanceGeneration)
	}
}

func TestReorderRequiresSameSet(t *testing.T) {
	b := newBoard()
	createCard(t, b, "card-a", impl.ColumnBacklog)
	createCard(t, b, "card-b", impl.ColumnBacklog)
	createCard(t, b, "card-c", impl.ColumnBacklog)

	if _, err := b.Reorder(impl.ColumnBacklog, []string{"card-a", "card-b"}); !errors.Is(err, impl.ErrReorderMismatch) {
		t.Fatalf("short reorder error = %v, want ErrReorderMismatch", err)
	}
	if _, err := b.Reorder(impl.ColumnBacklog, []string{"card-a", "card-b", "card-x"}); !errors.Is(err, impl.ErrReorderMismatch) {
		t.Fatalf("unknown card reorder error = %v, want ErrReorderMismatch", err)
	}
	column, err := b.Reorder(impl.ColumnBacklog, []string{"card-c", "card-b", "card-a"})
	if err != nil {
		t.Fatalf("valid Reorder failed: %v", err)
	}
	if column.RebalanceGeneration != 1 {
		t.Fatalf("generation after reorder = %d, want 1", column.RebalanceGeneration)
	}
	if got := columnIDs(t, b, impl.ColumnBacklog); got != "card-c,card-b,card-a" {
		t.Fatalf("order after reorder = %q, want card-c,card-b,card-a", got)
	}
}

func TestLowerWipLimitKeepsCards(t *testing.T) {
	b := newBoard()
	createCard(t, b, "card-a", impl.ColumnBacklog)
	createCard(t, b, "card-b", impl.ColumnBacklog)
	createCard(t, b, "card-d", impl.ColumnBacklog)
	moveCard(t, b, "card-a", impl.ColumnBacklog, impl.ColumnInProgress, "")
	moveCard(t, b, "card-b", impl.ColumnBacklog, impl.ColumnInProgress, "")

	column, err := b.SetWipLimit(impl.ColumnInProgress, 1)
	if err != nil {
		t.Fatalf("SetWipLimit failed: %v", err)
	}
	if !column.OverLimit {
		t.Fatal("column not marked over limit after lowering the limit")
	}
	if got := columnIDs(t, b, impl.ColumnInProgress); got != "card-a,card-b" {
		t.Fatalf("cards after lowering limit = %q, want card-a,card-b", got)
	}
	if _, err := b.MoveCard("card-d", impl.ColumnBacklog, impl.ColumnInProgress, ""); !errors.Is(err, impl.ErrWIPLimit) {
		t.Fatalf("move into over limit column error = %v, want ErrWIPLimit", err)
	}
}

func TestDoneColumnIgnoresWip(t *testing.T) {
	b := newBoard()
	if _, err := b.SetWipLimit(impl.ColumnDone, 1); err != nil {
		t.Fatalf("SetWipLimit(done) failed: %v", err)
	}
	createCard(t, b, "card-a", impl.ColumnBacklog)
	createCard(t, b, "card-b", impl.ColumnBacklog)
	moveCard(t, b, "card-a", impl.ColumnBacklog, impl.ColumnDone, "")
	moveCard(t, b, "card-b", impl.ColumnBacklog, impl.ColumnDone, "")

	column, err := b.GetColumn(impl.ColumnDone)
	if err != nil {
		t.Fatalf("GetColumn(done) failed: %v", err)
	}
	if len(column.Cards) != 2 {
		t.Fatalf("done card count = %d, want 2", len(column.Cards))
	}
	if column.OverLimit {
		t.Fatal("done column marked over limit although it is exempt")
	}
}

func TestReopenMustReturnToReview(t *testing.T) {
	b := newBoard()
	createCard(t, b, "card-a", impl.ColumnBacklog)
	moveCard(t, b, "card-a", impl.ColumnBacklog, impl.ColumnDone, "")

	if _, err := b.MoveCard("card-a", impl.ColumnDone, impl.ColumnInProgress, ""); !errors.Is(err, impl.ErrReopenPath) {
		t.Fatalf("direct reopen error = %v, want ErrReopenPath", err)
	}
	moveCard(t, b, "card-a", impl.ColumnDone, impl.ColumnReview, "")
	if got := columnIDs(t, b, impl.ColumnReview); got != "card-a" {
		t.Fatalf("review after reopen = %q, want card-a", got)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	b := newBoard()
	createCard(t, b, "card-a", impl.ColumnBacklog)
	createCard(t, b, "card-b", impl.ColumnBacklog)
	moveCard(t, b, "card-b", impl.ColumnBacklog, impl.ColumnInProgress, "")
	if _, err := b.Rebalance(impl.ColumnBacklog); err != nil {
		t.Fatalf("Rebalance failed: %v", err)
	}
	payload, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newBoard()
	if err := restored.Restore(payload); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := columnIDs(t, restored, impl.ColumnBacklog); got != "card-a" {
		t.Fatalf("restored backlog = %q, want card-a", got)
	}
	if got := columnIDs(t, restored, impl.ColumnInProgress); got != "card-b" {
		t.Fatalf("restored in progress = %q, want card-b", got)
	}
	column, err := restored.GetColumn(impl.ColumnBacklog)
	if err != nil {
		t.Fatalf("restored GetColumn failed: %v", err)
	}
	if column.RebalanceGeneration != 1 {
		t.Fatalf("restored generation = %d, want 1", column.RebalanceGeneration)
	}
	if err := restored.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if got := columnIDs(t, restored, impl.ColumnBacklog); got != "card-a" {
		t.Fatalf("backlog after malformed snapshot = %q, want card-a", got)
	}
}

func TestConcurrentMoveOnlyOneWins(t *testing.T) {
	b := newBoard()
	createCard(t, b, "card-a", impl.ColumnBacklog)

	var wg sync.WaitGroup
	results := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err := b.MoveCard("card-a", impl.ColumnBacklog, impl.ColumnInProgress, "")
		results <- err
	}()
	go func() {
		defer wg.Done()
		_, err := b.MoveCard("card-a", impl.ColumnBacklog, impl.ColumnReview, "")
		results <- err
	}()
	wg.Wait()
	close(results)

	successes := 0
	var failure error
	for err := range results {
		if err == nil {
			successes++
		} else {
			failure = err
		}
	}
	if successes != 1 {
		t.Fatalf("successful concurrent moves = %d, want 1", successes)
	}
	if !errors.Is(failure, impl.ErrCardMoved) {
		t.Fatalf("losing move error = %v, want ErrCardMoved", failure)
	}
	placed := columnIDs(t, b, impl.ColumnInProgress) + columnIDs(t, b, impl.ColumnReview)
	if placed != "card-a" {
		t.Fatalf("placed cards = %q, want exactly one card-a", placed)
	}
}
