package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch54-go-app-commerce-01"
)

func newMergeService(maxLines, maxQuantity, maxPending int) *impl.CommerceCartMerge {
	return impl.NewCommerceCartMerge(impl.CartConfig{
		MaxLinesPerCart:    maxLines,
		MaxQuantityPerLine: maxQuantity,
		MaxPendingLines:    maxPending,
	})
}

func mustCreateCart(t *testing.T, m *impl.CommerceCartMerge, cartID, owner string) impl.Cart {
	t.Helper()
	cart, err := m.CreateCart(cartID, owner)
	if err != nil {
		t.Fatalf("CreateCart(%q, %q) failed: %v", cartID, owner, err)
	}
	return cart
}

func priceOf(version string, amount int64) impl.PriceSnapshot {
	return impl.PriceSnapshot{Version: version, AmountCents: amount, Currency: "CNY"}
}

func mustPutLine(t *testing.T, m *impl.CommerceCartMerge, cartID, sku string, quantity int, price impl.PriceSnapshot) impl.Cart {
	t.Helper()
	cart, err := m.PutLine(cartID, sku, quantity, price)
	if err != nil {
		t.Fatalf("PutLine(%q, %q, %d) failed: %v", cartID, sku, quantity, err)
	}
	return cart
}

func mustCart(t *testing.T, m *impl.CommerceCartMerge, cartID string) impl.Cart {
	t.Helper()
	cart, ok := m.Cart(cartID)
	if !ok {
		t.Fatalf("cart %q not found", cartID)
	}
	return cart
}

func lineOf(t *testing.T, cart impl.Cart, sku, priceVersion string) impl.CartLine {
	t.Helper()
	for _, line := range cart.Lines {
		if line.SKU == sku && line.Price.Version == priceVersion {
			return line
		}
	}
	t.Fatalf("line %s/%s missing from cart %+v", sku, priceVersion, cart.Lines)
	return impl.CartLine{}
}

func pendingOf(t *testing.T, pending []impl.PendingLine, sku, priceVersion string) impl.PendingLine {
	t.Helper()
	for _, line := range pending {
		if line.SKU == sku && line.Price.Version == priceVersion {
			return line
		}
	}
	t.Fatalf("pending line %s/%s missing from %+v", sku, priceVersion, pending)
	return impl.PendingLine{}
}

func mustMerge(t *testing.T, m *impl.CommerceCartMerge, anonymousCartID, accountCartID string) impl.MergeResult {
	t.Helper()
	result, err := m.MergeAnonymous(anonymousCartID, accountCartID)
	if err != nil {
		t.Fatalf("MergeAnonymous(%q, %q) failed: %v", anonymousCartID, accountCartID, err)
	}
	return result
}

func TestCreateCartValidation(t *testing.T) {
	m := newMergeService(8, 10, 6)

	if _, err := m.CreateCart("cart-a", "guest"); !errors.Is(err, impl.ErrInvalidOwner) {
		t.Fatalf("invalid owner error = %v, want ErrInvalidOwner", err)
	}
	if _, err := m.CreateCart("  ", impl.CartOwnerAnonymous); !errors.Is(err, impl.ErrInvalidCartID) {
		t.Fatalf("blank cart id error = %v, want ErrInvalidCartID", err)
	}
	anonymous := mustCreateCart(t, m, "cart-a", impl.CartOwnerAnonymous)
	if anonymous.Owner != impl.CartOwnerAnonymous || anonymous.State != impl.CartStateAnonymous {
		t.Fatalf("anonymous cart = %+v, want anonymous state", anonymous)
	}
	if len(anonymous.Lines) != 0 {
		t.Fatalf("new anonymous cart lines = %v, want empty", anonymous.Lines)
	}
	if _, err := m.CreateCart("cart-a", impl.CartOwnerAccount); !errors.Is(err, impl.ErrCartExists) {
		t.Fatalf("duplicate cart error = %v, want ErrCartExists", err)
	}
	account := mustCreateCart(t, m, "cart-b", impl.CartOwnerAccount)
	if account.Owner != impl.CartOwnerAccount || account.State != impl.CartStateAccount {
		t.Fatalf("account cart = %+v, want account state", account)
	}
}

func TestPutLineValidation(t *testing.T) {
	m := newMergeService(8, 10, 6)
	mustCreateCart(t, m, "cart-anon", impl.CartOwnerAnonymous)

	if _, err := m.PutLine("cart-missing", "SKU-1", 1, priceOf("p1", 100)); !errors.Is(err, impl.ErrCartNotFound) {
		t.Fatalf("unknown cart error = %v, want ErrCartNotFound", err)
	}
	if _, err := m.PutLine("cart-anon", "  ", 1, priceOf("p1", 100)); !errors.Is(err, impl.ErrInvalidLine) {
		t.Fatalf("blank sku error = %v, want ErrInvalidLine", err)
	}
	if _, err := m.PutLine("cart-anon", "SKU-1", 0, priceOf("p1", 100)); !errors.Is(err, impl.ErrInvalidQuantity) {
		t.Fatalf("zero quantity error = %v, want ErrInvalidQuantity", err)
	}
	if _, err := m.PutLine("cart-anon", "SKU-1", 11, priceOf("p1", 100)); !errors.Is(err, impl.ErrInvalidQuantity) {
		t.Fatalf("over limit quantity error = %v, want ErrInvalidQuantity", err)
	}
	if _, err := m.PutLine("cart-anon", "SKU-1", 1, impl.PriceSnapshot{Version: "", AmountCents: 100, Currency: "CNY"}); !errors.Is(err, impl.ErrInvalidPrice) {
		t.Fatalf("blank price version error = %v, want ErrInvalidPrice", err)
	}
	if _, err := m.PutLine("cart-anon", "SKU-1", 1, impl.PriceSnapshot{Version: "p1", AmountCents: 0, Currency: "CNY"}); !errors.Is(err, impl.ErrInvalidPrice) {
		t.Fatalf("zero amount error = %v, want ErrInvalidPrice", err)
	}
	cart := mustPutLine(t, m, "cart-anon", "SKU-1", 2, priceOf("p1", 100))
	if len(cart.Lines) != 1 {
		t.Fatalf("line count after valid put = %d, want 1", len(cart.Lines))
	}
	line := lineOf(t, cart, "SKU-1", "p1")
	if line.Quantity != 2 || line.State != impl.LineStateActive || line.Price.AmountCents != 100 {
		t.Fatalf("stored line = %+v, want quantity 2 active price 100", line)
	}
}

func TestPutLinePriceSnapshotSeparation(t *testing.T) {
	m := newMergeService(8, 10, 6)
	mustCreateCart(t, m, "cart-anon", impl.CartOwnerAnonymous)

	mustPutLine(t, m, "cart-anon", "SKU-1", 2, priceOf("p1", 100))
	cart := mustPutLine(t, m, "cart-anon", "SKU-1", 3, priceOf("p2", 120))
	if len(cart.Lines) != 2 {
		t.Fatalf("line count = %d, want 2 for two price versions", len(cart.Lines))
	}
	first := lineOf(t, cart, "SKU-1", "p1")
	second := lineOf(t, cart, "SKU-1", "p2")
	if first.Quantity != 2 || first.Price.AmountCents != 100 {
		t.Fatalf("first price line = %+v, want quantity 2 amount 100", first)
	}
	if second.Quantity != 3 || second.Price.AmountCents != 120 {
		t.Fatalf("second price line = %+v, want quantity 3 amount 120", second)
	}
}

func TestPutLineOverwriteAndLineCap(t *testing.T) {
	m := newMergeService(2, 10, 6)
	mustCreateCart(t, m, "cart-anon", impl.CartOwnerAnonymous)

	mustPutLine(t, m, "cart-anon", "SKU-A", 1, priceOf("p1", 100))
	mustPutLine(t, m, "cart-anon", "SKU-B", 1, priceOf("p1", 100))
	if _, err := m.PutLine("cart-anon", "SKU-C", 1, priceOf("p1", 100)); !errors.Is(err, impl.ErrLineCap) {
		t.Fatalf("third line error = %v, want ErrLineCap", err)
	}
	cart := mustPutLine(t, m, "cart-anon", "SKU-A", 6, priceOf("p1", 100))
	if len(cart.Lines) != 2 {
		t.Fatalf("line count after overwrite = %d, want 2", len(cart.Lines))
	}
	line := lineOf(t, cart, "SKU-A", "p1")
	if line.Quantity != 6 {
		t.Fatalf("overwritten quantity = %d, want 6", line.Quantity)
	}
	if _, err := m.RemoveLine("cart-anon", "SKU-B", "p1"); err != nil {
		t.Fatalf("RemoveLine failed: %v", err)
	}
	if _, err := m.PutLine("cart-anon", "SKU-C", 1, priceOf("p1", 100)); err != nil {
		t.Fatalf("PutLine after removal failed: %v", err)
	}
}

func TestCartReadsReturnSnapshots(t *testing.T) {
	m := newMergeService(8, 10, 6)
	mustCreateCart(t, m, "cart-anon", impl.CartOwnerAnonymous)
	mustPutLine(t, m, "cart-anon", "SKU-1", 2, priceOf("p1", 100))

	cart := mustCart(t, m, "cart-anon")
	cart.Lines[0].Quantity = 99
	cart.Lines = append(cart.Lines, impl.CartLine{SKU: "SKU-EXTRA", Quantity: 1})

	again := mustCart(t, m, "cart-anon")
	if len(again.Lines) != 1 {
		t.Fatalf("line count after caller mutation = %d, want 1", len(again.Lines))
	}
	if again.Lines[0].Quantity != 2 {
		t.Fatalf("line quantity after caller mutation = %d, want 2", again.Lines[0].Quantity)
	}
	if again.Lines[0].Price.Version != "p1" || again.Lines[0].Price.AmountCents != 100 {
		t.Fatalf("price snapshot after caller mutation = %+v, want p1/100", again.Lines[0].Price)
	}
}

func TestMergeAddsSameKeyQuantities(t *testing.T) {
	m := newMergeService(8, 10, 6)
	mustCreateCart(t, m, "cart-anon", impl.CartOwnerAnonymous)
	mustCreateCart(t, m, "cart-account", impl.CartOwnerAccount)
	mustPutLine(t, m, "cart-anon", "SKU-1", 2, priceOf("p1", 500))
	mustPutLine(t, m, "cart-account", "SKU-1", 3, priceOf("p1", 500))

	result := mustMerge(t, m, "cart-anon", "cart-account")
	if result.Duplicate {
		t.Fatal("first merge marked duplicate")
	}
	if result.RowCount != 1 || len(result.Pending) != 0 {
		t.Fatalf("merge result rows = %d pending = %d, want 1/0", result.RowCount, len(result.Pending))
	}
	if result.TotalCents != 2500 {
		t.Fatalf("merge total cents = %d, want 2500", result.TotalCents)
	}
	line := lineOf(t, mustCart(t, m, "cart-account"), "SKU-1", "p1")
	if line.Quantity != 5 {
		t.Fatalf("merged quantity = %d, want 5", line.Quantity)
	}
	if state := mustCart(t, m, "cart-anon").State; state != impl.CartStateMerged {
		t.Fatalf("anonymous cart state = %q, want merged", state)
	}
}

func TestMergeKeepsPriceVersionsSeparate(t *testing.T) {
	m := newMergeService(8, 10, 6)
	mustCreateCart(t, m, "cart-anon", impl.CartOwnerAnonymous)
	mustCreateCart(t, m, "cart-account", impl.CartOwnerAccount)
	mustPutLine(t, m, "cart-anon", "SKU-1", 2, priceOf("p1", 400))
	mustPutLine(t, m, "cart-account", "SKU-1", 3, priceOf("p2", 450))

	result := mustMerge(t, m, "cart-anon", "cart-account")
	if result.RowCount != 2 || len(result.Pending) != 0 {
		t.Fatalf("merge result rows = %d pending = %d, want 2/0", result.RowCount, len(result.Pending))
	}
	if result.TotalCents != 2150 {
		t.Fatalf("merge total cents = %d, want 2150", result.TotalCents)
	}
	cart := mustCart(t, m, "cart-account")
	if got := lineOf(t, cart, "SKU-1", "p1").Quantity; got != 2 {
		t.Fatalf("p1 line quantity = %d, want 2", got)
	}
	if got := lineOf(t, cart, "SKU-1", "p2").Quantity; got != 3 {
		t.Fatalf("p2 line quantity = %d, want 3", got)
	}
}

func TestMergeIdempotent(t *testing.T) {
	m := newMergeService(8, 10, 6)
	mustCreateCart(t, m, "cart-anon", impl.CartOwnerAnonymous)
	mustCreateCart(t, m, "cart-account", impl.CartOwnerAccount)
	mustPutLine(t, m, "cart-anon", "SKU-1", 2, priceOf("p1", 500))
	mustPutLine(t, m, "cart-account", "SKU-1", 1, priceOf("p1", 500))

	first := mustMerge(t, m, "cart-anon", "cart-account")
	if first.Duplicate {
		t.Fatal("first merge marked duplicate")
	}
	second := mustMerge(t, m, "cart-anon", "cart-account")
	if !second.Duplicate {
		t.Fatalf("second merge = %+v, want duplicate", second)
	}
	if second.RowCount != first.RowCount || second.TotalCents != first.TotalCents {
		t.Fatalf("second merge = rows %d total %d, want rows %d total %d", second.RowCount, second.TotalCents, first.RowCount, first.TotalCents)
	}
	cart := mustCart(t, m, "cart-account")
	if len(cart.Lines) != 1 || cart.Lines[0].Quantity != 3 {
		t.Fatalf("account cart after second merge = %+v, want single line quantity 3", cart.Lines)
	}
	stored, ok := m.MergeResultFor("cart-anon", "cart-account")
	if !ok {
		t.Fatal("stored merge result not found")
	}
	if stored.RowCount != first.RowCount || stored.TotalCents != first.TotalCents {
		t.Fatalf("stored merge result = rows %d total %d, want rows %d total %d", stored.RowCount, stored.TotalCents, first.RowCount, first.TotalCents)
	}
}

func TestMergeInvalidLinesBecomePending(t *testing.T) {
	m := newMergeService(8, 10, 6)
	mustCreateCart(t, m, "cart-anon", impl.CartOwnerAnonymous)
	mustCreateCart(t, m, "cart-account", impl.CartOwnerAccount)
	mustPutLine(t, m, "cart-anon", "SKU-X", 2, priceOf("p1", 700))
	mustPutLine(t, m, "cart-account", "SKU-Y", 1, priceOf("p2", 300))
	if _, err := m.MarkLineInvalid("cart-anon", "SKU-X", "p1"); err != nil {
		t.Fatalf("MarkLineInvalid(SKU-X) failed: %v", err)
	}
	if _, err := m.MarkLineInvalid("cart-account", "SKU-Y", "p2"); err != nil {
		t.Fatalf("MarkLineInvalid(SKU-Y) failed: %v", err)
	}

	result := mustMerge(t, m, "cart-anon", "cart-account")
	if len(result.Pending) != 2 {
		t.Fatalf("pending lines = %+v, want 2 entries", result.Pending)
	}
	x := pendingOf(t, result.Pending, "SKU-X", "p1")
	if x.Quantity != 2 || x.Price.AmountCents != 700 || x.Reason != impl.PendingReasonInvalidLine || x.SourceCartID != "cart-anon" {
		t.Fatalf("pending SKU-X = %+v, want quantity 2 amount 700 invalid_line from cart-anon", x)
	}
	y := pendingOf(t, result.Pending, "SKU-Y", "p2")
	if y.Quantity != 1 || y.Price.AmountCents != 300 || y.Reason != impl.PendingReasonInvalidLine {
		t.Fatalf("pending SKU-Y = %+v, want quantity 1 amount 300 invalid_line", y)
	}
	account := mustCart(t, m, "cart-account")
	if len(account.Lines) != 0 {
		t.Fatalf("account lines = %+v, want empty", account.Lines)
	}
	if result.RowCount != 0 || result.TotalCents != 0 {
		t.Fatalf("merge result rows = %d total = %d, want 0/0", result.RowCount, result.TotalCents)
	}
}

func TestConfirmPendingMovesIntoActive(t *testing.T) {
	m := newMergeService(8, 10, 6)
	mustCreateCart(t, m, "cart-anon", impl.CartOwnerAnonymous)
	mustCreateCart(t, m, "cart-account", impl.CartOwnerAccount)
	mustPutLine(t, m, "cart-anon", "SKU-X", 3, priceOf("p1", 700))
	if _, err := m.MarkLineInvalid("cart-anon", "SKU-X", "p1"); err != nil {
		t.Fatalf("MarkLineInvalid failed: %v", err)
	}
	mustMerge(t, m, "cart-anon", "cart-account")

	cart, err := m.ConfirmPending("cart-account", "SKU-X", "p1", 2)
	if err != nil {
		t.Fatalf("ConfirmPending failed: %v", err)
	}
	line := lineOf(t, cart, "SKU-X", "p1")
	if line.Quantity != 2 || line.State != impl.LineStateActive {
		t.Fatalf("confirmed line = %+v, want quantity 2 active", line)
	}
	pending, err := m.PendingLines("cart-account")
	if err != nil {
		t.Fatalf("PendingLines failed: %v", err)
	}
	if len(pending) != 1 || pending[0].Quantity != 1 {
		t.Fatalf("pending after partial confirm = %+v, want one entry quantity 1", pending)
	}
	cart, err = m.ConfirmPending("cart-account", "SKU-X", "p1", 1)
	if err != nil {
		t.Fatalf("second ConfirmPending failed: %v", err)
	}
	if got := lineOf(t, cart, "SKU-X", "p1").Quantity; got != 3 {
		t.Fatalf("confirmed quantity = %d, want 3", got)
	}
	pending, err = m.PendingLines("cart-account")
	if err != nil {
		t.Fatalf("PendingLines after full confirm failed: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("pending after full confirm = %+v, want empty", pending)
	}
}

func TestMergeRowCapSendsToPending(t *testing.T) {
	m := newMergeService(1, 10, 6)
	mustCreateCart(t, m, "cart-anon", impl.CartOwnerAnonymous)
	mustCreateCart(t, m, "cart-account", impl.CartOwnerAccount)
	mustPutLine(t, m, "cart-account", "SKU-A", 1, priceOf("p1", 100))
	mustPutLine(t, m, "cart-anon", "SKU-B", 2, priceOf("p1", 250))

	result := mustMerge(t, m, "cart-anon", "cart-account")
	if result.RowCount != 1 {
		t.Fatalf("merge row count = %d, want 1", result.RowCount)
	}
	if len(result.Pending) != 1 {
		t.Fatalf("pending lines = %+v, want 1 entry", result.Pending)
	}
	pending := pendingOf(t, result.Pending, "SKU-B", "p1")
	if pending.Quantity != 2 || pending.Reason != impl.PendingReasonRowCap || pending.Price.AmountCents != 250 {
		t.Fatalf("row cap pending = %+v, want quantity 2 amount 250 row_cap", pending)
	}
	account := mustCart(t, m, "cart-account")
	if len(account.Lines) != 1 || account.Lines[0].SKU != "SKU-A" {
		t.Fatalf("account lines = %+v, want only SKU-A", account.Lines)
	}
	stats, err := m.Stats("cart-account")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.RowCount != 1 || stats.PendingCount != 1 {
		t.Fatalf("stats = %+v, want row 1 pending 1", stats)
	}
}

func TestMergePendingLimitAtomic(t *testing.T) {
	m := newMergeService(8, 10, 1)
	mustCreateCart(t, m, "cart-anon", impl.CartOwnerAnonymous)
	mustCreateCart(t, m, "cart-account", impl.CartOwnerAccount)
	mustPutLine(t, m, "cart-anon", "SKU-X", 1, priceOf("p1", 100))
	mustPutLine(t, m, "cart-anon", "SKU-Y", 1, priceOf("p1", 100))
	if _, err := m.MarkLineInvalid("cart-anon", "SKU-X", "p1"); err != nil {
		t.Fatalf("MarkLineInvalid(SKU-X) failed: %v", err)
	}
	if _, err := m.MarkLineInvalid("cart-anon", "SKU-Y", "p1"); err != nil {
		t.Fatalf("MarkLineInvalid(SKU-Y) failed: %v", err)
	}

	if _, err := m.MergeAnonymous("cart-anon", "cart-account"); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("over pending limit error = %v, want ErrPendingLimit", err)
	}
	anonymous := mustCart(t, m, "cart-anon")
	if anonymous.State != impl.CartStateAnonymous {
		t.Fatalf("anonymous cart state after rejected merge = %q, want anonymous", anonymous.State)
	}
	if len(anonymous.Lines) != 2 {
		t.Fatalf("anonymous cart lines after rejected merge = %d, want 2", len(anonymous.Lines))
	}
	account := mustCart(t, m, "cart-account")
	if len(account.Lines) != 0 {
		t.Fatalf("account lines after rejected merge = %+v, want empty", account.Lines)
	}
	if _, ok := m.MergeResultFor("cart-anon", "cart-account"); ok {
		t.Fatal("rejected merge stored a result")
	}
}

func TestRemoveLineAndStats(t *testing.T) {
	m := newMergeService(8, 10, 6)
	mustCreateCart(t, m, "cart-account", impl.CartOwnerAccount)
	mustPutLine(t, m, "cart-account", "SKU-A", 2, priceOf("p1", 100))
	mustPutLine(t, m, "cart-account", "SKU-B", 1, priceOf("p1", 250))

	stats, err := m.Stats("cart-account")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.RowCount != 2 || stats.TotalQuantity != 3 || stats.TotalCents != 450 || stats.PendingCount != 0 {
		t.Fatalf("stats = %+v, want rows 2 quantity 3 cents 450 pending 0", stats)
	}
	if _, err := m.RemoveLine("cart-account", "SKU-B", "p1"); err != nil {
		t.Fatalf("RemoveLine failed: %v", err)
	}
	if _, err := m.RemoveLine("cart-account", "SKU-B", "p1"); !errors.Is(err, impl.ErrLineNotFound) {
		t.Fatalf("second RemoveLine error = %v, want ErrLineNotFound", err)
	}
	stats, err = m.Stats("cart-account")
	if err != nil {
		t.Fatalf("Stats after removal failed: %v", err)
	}
	if stats.RowCount != 1 || stats.TotalQuantity != 2 || stats.TotalCents != 200 {
		t.Fatalf("stats after removal = %+v, want rows 1 quantity 2 cents 200", stats)
	}
}

func TestConcurrentMergeYieldsSingleResult(t *testing.T) {
	m := newMergeService(8, 10, 6)
	mustCreateCart(t, m, "cart-anon", impl.CartOwnerAnonymous)
	mustCreateCart(t, m, "cart-account", impl.CartOwnerAccount)
	mustPutLine(t, m, "cart-anon", "SKU-1", 2, priceOf("p1", 100))
	mustPutLine(t, m, "cart-account", "SKU-1", 1, priceOf("p1", 100))

	type outcome struct {
		result impl.MergeResult
		err    error
	}
	results := make([]outcome, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			result, err := m.MergeAnonymous("cart-anon", "cart-account")
			results[index] = outcome{result: result, err: err}
		}(i)
	}
	wg.Wait()

	firstCount := 0
	duplicateCount := 0
	for _, item := range results {
		if item.err != nil {
			t.Fatalf("concurrent merge failed: %v", item.err)
		}
		if item.result.Duplicate {
			duplicateCount++
		} else {
			firstCount++
		}
	}
	if firstCount != 1 || duplicateCount != 1 {
		t.Fatalf("concurrent outcomes = first %d duplicate %d, want 1/1", firstCount, duplicateCount)
	}
	line := lineOf(t, mustCart(t, m, "cart-account"), "SKU-1", "p1")
	if line.Quantity != 3 {
		t.Fatalf("quantity after concurrent merge = %d, want 3", line.Quantity)
	}
}

func TestSnapshotRestoreAndMalformed(t *testing.T) {
	m := newMergeService(8, 10, 6)
	mustCreateCart(t, m, "cart-anon", impl.CartOwnerAnonymous)
	mustCreateCart(t, m, "cart-account", impl.CartOwnerAccount)
	mustPutLine(t, m, "cart-anon", "SKU-X", 2, priceOf("p1", 700))
	mustPutLine(t, m, "cart-account", "SKU-A", 1, priceOf("p2", 150))
	if _, err := m.MarkLineInvalid("cart-anon", "SKU-X", "p1"); err != nil {
		t.Fatalf("MarkLineInvalid failed: %v", err)
	}
	merged := mustMerge(t, m, "cart-anon", "cart-account")

	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMergeService(8, 10, 6)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	account := mustCart(t, restored, "cart-account")
	if len(account.Lines) != 1 || account.Lines[0].SKU != "SKU-A" {
		t.Fatalf("restored account lines = %+v, want only SKU-A", account.Lines)
	}
	pending, err := restored.PendingLines("cart-account")
	if err != nil {
		t.Fatalf("restored PendingLines failed: %v", err)
	}
	if len(pending) != 1 || pending[0].SKU != "SKU-X" || pending[0].Quantity != 2 {
		t.Fatalf("restored pending = %+v, want SKU-X quantity 2", pending)
	}
	again := mustMerge(t, restored, "cart-anon", "cart-account")
	if !again.Duplicate || again.TotalCents != merged.TotalCents {
		t.Fatalf("merge after restore = %+v, want duplicate total %d", again, merged.TotalCents)
	}
	if err := restored.Restore([]byte(`{"carts":[{"cart_id":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if line := lineOf(t, mustCart(t, restored, "cart-account"), "SKU-A", "p2"); line.Quantity != 1 {
		t.Fatalf("account line after malformed restore = %+v, want quantity 1", line)
	}
}
