package task

import (
	"errors"
	"strings"
	"testing"
	"time"

	impl "gsb/batch54-go-app-notify-06"
)

var digestBaseTime = time.Date(2026, 8, 19, 18, 5, 0, 0, time.UTC)

func newDigestCycle() *impl.NotifyDigestCycle {
	return impl.NewNotifyDigestCycle(impl.DigestConfig{MaxItems: 3, MaxBodyLen: 40})
}

func openDigestWindow(t *testing.T, g *impl.NotifyDigestCycle, recipient string) impl.DigestWindow {
	t.Helper()
	win, err := g.OpenWindow(recipient)
	if err != nil {
		t.Fatalf("OpenWindow(%q) failed: %v", recipient, err)
	}
	return win
}

func addDigestItem(t *testing.T, g *impl.NotifyDigestCycle, recipient, itemID, title string) impl.DigestItem {
	t.Helper()
	item, err := g.AddItem(recipient, itemID, title, "detail of "+itemID)
	if err != nil {
		t.Fatalf("AddItem(%q, %q) failed: %v", recipient, itemID, err)
	}
	return item
}

func sealDigestWindow(t *testing.T, g *impl.NotifyDigestCycle, recipient, windowID string) impl.DigestWindow {
	t.Helper()
	win, err := g.Seal(recipient, windowID)
	if err != nil {
		t.Fatalf("Seal(%q, %q) failed: %v", recipient, windowID, err)
	}
	return win
}

func renderDigestWindow(t *testing.T, g *impl.NotifyDigestCycle, recipient, windowID string) impl.DigestRender {
	t.Helper()
	render, err := g.Render(recipient, windowID)
	if err != nil {
		t.Fatalf("Render(%q, %q) failed: %v", recipient, windowID, err)
	}
	return render
}

func TestOpenWindowInitialState(t *testing.T) {
	g := newDigestCycle()
	g.SetNow(digestBaseTime)

	if _, err := g.OpenWindow(""); !errors.Is(err, impl.ErrInvalidRecipient) {
		t.Fatalf("blank recipient error = %v, want ErrInvalidRecipient", err)
	}
	win := openDigestWindow(t, g, "user-1")
	if win.State != impl.DigestCollecting {
		t.Fatalf("new window state = %q, want collecting", win.State)
	}
	if win.ID == "" {
		t.Fatal("new window id is empty")
	}
	if !win.OpenedAt.Equal(digestBaseTime) {
		t.Fatalf("opened at = %v, want %v", win.OpenedAt, digestBaseTime)
	}
	current, ok := g.CurrentWindow("user-1")
	if !ok || current.ID != win.ID || current.State != impl.DigestCollecting {
		t.Fatalf("CurrentWindow = %+v, %v; want collecting %q", current, ok, win.ID)
	}
	if _, err := g.OpenWindow("user-1"); !errors.Is(err, impl.ErrWindowOpen) {
		t.Fatalf("second OpenWindow error = %v, want ErrWindowOpen", err)
	}
}

func TestAddItemCollectingWindow(t *testing.T) {
	g := newDigestCycle()
	g.SetNow(digestBaseTime)
	win := openDigestWindow(t, g, "user-1")

	first := addDigestItem(t, g, "user-1", "item-a", "Order shipped")
	second := addDigestItem(t, g, "user-1", "item-b", "Invoice ready")
	if first.WindowID != win.ID || second.WindowID != win.ID {
		t.Fatalf("item windows = %q, %q; want %q", first.WindowID, second.WindowID, win.ID)
	}
	if first.Body != "detail of item-a" {
		t.Fatalf("item body = %q, want detail of item-a", first.Body)
	}
	items, err := g.ListItems("user-1", win.ID)
	if err != nil {
		t.Fatalf("ListItems failed: %v", err)
	}
	if len(items) != 2 || items[0].ID != "item-a" || items[1].ID != "item-b" {
		t.Fatalf("items = %+v, want item-a then item-b", items)
	}
	if _, err := g.AddItem("user-1", "item-a", "Duplicate", "again"); !errors.Is(err, impl.ErrItemExists) {
		t.Fatalf("duplicate item error = %v, want ErrItemExists", err)
	}
	if _, err := g.ListItems("user-1", "missing"); !errors.Is(err, impl.ErrWindowNotFound) {
		t.Fatalf("unknown window list error = %v, want ErrWindowNotFound", err)
	}
}

func TestAddItemAfterSealGoesToNextWindow(t *testing.T) {
	g := newDigestCycle()
	g.SetNow(digestBaseTime)
	addDigestItem(t, g, "user-1", "item-a", "First")
	win, ok := g.CurrentWindow("user-1")
	if !ok {
		t.Fatal("CurrentWindow(user-1) not found")
	}
	sealed := sealDigestWindow(t, g, "user-1", win.ID)

	late := addDigestItem(t, g, "user-1", "item-b", "Second")
	if late.WindowID == sealed.ID {
		t.Fatalf("late item window = %q, want a new window", late.WindowID)
	}
	windows := g.Windows("user-1")
	if len(windows) != 2 {
		t.Fatalf("window count = %d, want 2", len(windows))
	}
	if windows[0].State != impl.DigestSealed || len(windows[0].Items) != 1 || windows[0].Items[0].ID != "item-a" {
		t.Fatalf("first window after late item = %+v, want sealed with item-a only", windows[0])
	}
	if windows[1].State != impl.DigestCollecting || len(windows[1].Items) != 1 || windows[1].Items[0].ID != "item-b" {
		t.Fatalf("second window = %+v, want collecting with item-b", windows[1])
	}
	items, err := g.ListItems("user-1", sealed.ID)
	if err != nil || len(items) != 1 {
		t.Fatalf("sealed items = %+v, %v; want one item", items, err)
	}
}

func TestSealValidation(t *testing.T) {
	g := newDigestCycle()
	g.SetNow(digestBaseTime)
	win := openDigestWindow(t, g, "user-1")

	if _, err := g.Seal("user-1", win.ID); !errors.Is(err, impl.ErrEmptyWindow) {
		t.Fatalf("empty seal error = %v, want ErrEmptyWindow", err)
	}
	if current, ok := g.CurrentWindow("user-1"); !ok || current.State != impl.DigestCollecting {
		t.Fatalf("window after empty seal = %+v, want collecting", current)
	}
	addDigestItem(t, g, "user-1", "item-a", "First")
	sealed := sealDigestWindow(t, g, "user-1", win.ID)
	if sealed.State != impl.DigestSealed {
		t.Fatalf("sealed state = %q, want sealed", sealed.State)
	}
	if !sealed.SealedAt.Equal(digestBaseTime) {
		t.Fatalf("sealed at = %v, want %v", sealed.SealedAt, digestBaseTime)
	}
	if sealed.SnapshotID == "" {
		t.Fatal("sealed snapshot id is empty")
	}
	if _, err := g.Seal("user-1", win.ID); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second seal error = %v, want ErrStateConflict", err)
	}
	if _, err := g.Seal("user-1", "missing"); !errors.Is(err, impl.ErrWindowNotFound) {
		t.Fatalf("unknown window seal error = %v, want ErrWindowNotFound", err)
	}
}

func TestRenderUsesSealedSnapshot(t *testing.T) {
	g := newDigestCycle()
	g.SetNow(digestBaseTime)
	addDigestItem(t, g, "user-1", "item-a", "First")
	addDigestItem(t, g, "user-1", "item-b", "Second")
	current, ok := g.CurrentWindow("user-1")
	if !ok {
		t.Fatal("CurrentWindow(user-1) not found")
	}
	sealed := sealDigestWindow(t, g, "user-1", current.ID)

	render := renderDigestWindow(t, g, "user-1", current.ID)
	if render.SnapshotID != sealed.SnapshotID {
		t.Fatalf("render snapshot = %q, want sealed snapshot %q", render.SnapshotID, sealed.SnapshotID)
	}
	if len(render.ItemIDs) != 2 || render.ItemIDs[0] != "item-a" || render.ItemIDs[1] != "item-b" {
		t.Fatalf("render item ids = %v, want item-a then item-b", render.ItemIDs)
	}
	if !strings.Contains(render.Body, "First") || !strings.Contains(render.Body, "Second") {
		t.Fatalf("render body = %q, want both titles", render.Body)
	}
	if !render.RenderedAt.Equal(digestBaseTime) {
		t.Fatalf("rendered at = %v, want %v", render.RenderedAt, digestBaseTime)
	}
	current, ok = g.CurrentWindow("user-1")
	if !ok || current.State != impl.DigestRendered {
		t.Fatalf("window after render = %+v, want rendered", current)
	}
	if _, err := g.Render("user-1", current.ID); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second render error = %v, want ErrStateConflict", err)
	}
}

func TestRenderRequiresSealedWindow(t *testing.T) {
	g := newDigestCycle()
	g.SetNow(digestBaseTime)
	addDigestItem(t, g, "user-1", "item-a", "First")
	current, ok := g.CurrentWindow("user-1")
	if !ok {
		t.Fatal("CurrentWindow(user-1) not found")
	}
	if _, err := g.Render("user-1", current.ID); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("render collecting error = %v, want ErrStateConflict", err)
	}
	if _, err := g.Render("user-1", "missing"); !errors.Is(err, impl.ErrWindowNotFound) {
		t.Fatalf("render unknown window error = %v, want ErrWindowNotFound", err)
	}
}

func TestSendSuccessRetainsReceipt(t *testing.T) {
	g := newDigestCycle()
	g.SetNow(digestBaseTime)
	addDigestItem(t, g, "user-1", "item-a", "First")
	addDigestItem(t, g, "user-1", "item-b", "Second")
	current, ok := g.CurrentWindow("user-1")
	if !ok {
		t.Fatal("CurrentWindow(user-1) not found")
	}
	sealDigestWindow(t, g, "user-1", current.ID)
	render := renderDigestWindow(t, g, "user-1", current.ID)

	receipt, err := g.Send("user-1", current.ID, true)
	if err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	if receipt.Status != impl.ReceiptSent || receipt.Attempts != 1 || receipt.SnapshotID != render.SnapshotID {
		t.Fatalf("receipt = %+v, want sent attempt 1 on render snapshot", receipt)
	}
	if receipt.ChannelRef == "" || !receipt.At.Equal(digestBaseTime) {
		t.Fatalf("receipt ref/at = %q / %v, want non-empty and base time", receipt.ChannelRef, receipt.At)
	}
	win, ok := g.CurrentWindow("user-1")
	if !ok || win.State != impl.DigestSent || win.Receipt.Status != impl.ReceiptSent {
		t.Fatalf("window after send = %+v, want sent with receipt", win)
	}
	if _, err := g.Send("user-1", current.ID, true); !errors.Is(err, impl.ErrAlreadySent) {
		t.Fatalf("second send error = %v, want ErrAlreadySent", err)
	}
	items, err := g.ListItems("user-1", current.ID)
	if err != nil || len(items) != 2 {
		t.Fatalf("items after send = %+v, %v; want two items", items, err)
	}
}

func TestSendFailureRetriesSameSnapshot(t *testing.T) {
	g := newDigestCycle()
	g.SetNow(digestBaseTime)
	addDigestItem(t, g, "user-1", "item-a", "First")
	addDigestItem(t, g, "user-1", "item-b", "Second")
	current, ok := g.CurrentWindow("user-1")
	if !ok {
		t.Fatal("CurrentWindow(user-1) not found")
	}
	sealDigestWindow(t, g, "user-1", current.ID)
	render := renderDigestWindow(t, g, "user-1", current.ID)

	receipt, err := g.Send("user-1", current.ID, false)
	if !errors.Is(err, impl.ErrDeliveryFailed) {
		t.Fatalf("failed send error = %v, want ErrDeliveryFailed", err)
	}
	if receipt.Status != impl.ReceiptFailed || receipt.Attempts != 1 || receipt.SnapshotID != render.SnapshotID {
		t.Fatalf("failed receipt = %+v, want failed attempt 1", receipt)
	}
	if win, ok := g.CurrentWindow("user-1"); !ok || win.State != impl.DigestRendered {
		t.Fatalf("window after failed send = %+v, want rendered", win)
	}

	late := addDigestItem(t, g, "user-1", "item-c", "Late")
	if late.WindowID == current.ID {
		t.Fatalf("late item window = %q, want a new window", late.WindowID)
	}
	retry, err := g.Send("user-1", current.ID, true)
	if err != nil {
		t.Fatalf("retry Send failed: %v", err)
	}
	if retry.Status != impl.ReceiptSent || retry.Attempts != 2 || retry.SnapshotID != render.SnapshotID {
		t.Fatalf("retry receipt = %+v, want sent attempt 2 on same snapshot", retry)
	}
	windows := g.Windows("user-1")
	if len(windows) != 2 {
		t.Fatalf("window count = %d, want 2", len(windows))
	}
	if len(windows[0].Items) != 2 || len(windows[1].Items) != 1 || windows[1].Items[0].ID != "item-c" {
		t.Fatalf("windows after retry = %+v, want original two and late item separate", windows)
	}
}

func TestSendRequiresRenderedWindow(t *testing.T) {
	g := newDigestCycle()
	g.SetNow(digestBaseTime)
	win := openDigestWindow(t, g, "user-1")
	if _, err := g.Send("user-1", win.ID, true); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("send collecting error = %v, want ErrStateConflict", err)
	}
	addDigestItem(t, g, "user-1", "item-a", "First")
	sealDigestWindow(t, g, "user-1", win.ID)
	if _, err := g.Send("user-1", win.ID, true); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("send sealed error = %v, want ErrStateConflict", err)
	}
	if _, err := g.Send("user-1", "missing", true); !errors.Is(err, impl.ErrWindowNotFound) {
		t.Fatalf("send unknown window error = %v, want ErrWindowNotFound", err)
	}
}

func TestWithdrawSealedWindow(t *testing.T) {
	g := newDigestCycle()
	g.SetNow(digestBaseTime)
	addDigestItem(t, g, "user-1", "item-a", "First")
	current, ok := g.CurrentWindow("user-1")
	if !ok {
		t.Fatal("CurrentWindow(user-1) not found")
	}
	sealDigestWindow(t, g, "user-1", current.ID)

	withdrawn, err := g.Withdraw("user-1", current.ID)
	if err != nil {
		t.Fatalf("Withdraw failed: %v", err)
	}
	if withdrawn.State != impl.DigestWithdrawn {
		t.Fatalf("withdrawn state = %q, want withdrawn", withdrawn.State)
	}
	if _, err := g.Send("user-1", current.ID, true); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("send withdrawn error = %v, want ErrStateConflict", err)
	}
	if _, err := g.Withdraw("user-1", current.ID); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second withdraw error = %v, want ErrStateConflict", err)
	}
	late := addDigestItem(t, g, "user-1", "item-b", "Late")
	if late.WindowID == current.ID {
		t.Fatalf("item after withdraw window = %q, want a new window", late.WindowID)
	}
}

func TestWithdrawRenderedBeforeSend(t *testing.T) {
	g := newDigestCycle()
	g.SetNow(digestBaseTime)
	addDigestItem(t, g, "user-1", "item-a", "First")
	addDigestItem(t, g, "user-1", "item-b", "Second")
	current, ok := g.CurrentWindow("user-1")
	if !ok {
		t.Fatal("CurrentWindow(user-1) not found")
	}
	sealDigestWindow(t, g, "user-1", current.ID)
	renderDigestWindow(t, g, "user-1", current.ID)

	withdrawn, err := g.Withdraw("user-1", current.ID)
	if err != nil {
		t.Fatalf("Withdraw rendered failed: %v", err)
	}
	if withdrawn.State != impl.DigestWithdrawn {
		t.Fatalf("withdrawn state = %q, want withdrawn", withdrawn.State)
	}
	if _, err := g.Send("user-1", current.ID, true); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("send withdrawn error = %v, want ErrStateConflict", err)
	}
	items, err := g.ListItems("user-1", current.ID)
	if err != nil || len(items) != 2 {
		t.Fatalf("items after withdraw = %+v, %v; want two items", items, err)
	}
	current, ok = g.CurrentWindow("user-1")
	if !ok || current.State != impl.DigestWithdrawn {
		t.Fatalf("current window after withdraw = %+v, want withdrawn", current)
	}
}

func TestWithdrawSentWindowRejected(t *testing.T) {
	g := newDigestCycle()
	g.SetNow(digestBaseTime)
	addDigestItem(t, g, "user-1", "item-a", "First")
	current, ok := g.CurrentWindow("user-1")
	if !ok {
		t.Fatal("CurrentWindow(user-1) not found")
	}
	sealDigestWindow(t, g, "user-1", current.ID)
	renderDigestWindow(t, g, "user-1", current.ID)
	if _, err := g.Send("user-1", current.ID, true); err != nil {
		t.Fatalf("Send failed: %v", err)
	}

	if _, err := g.Withdraw("user-1", current.ID); !errors.Is(err, impl.ErrAlreadySent) {
		t.Fatalf("withdraw sent error = %v, want ErrAlreadySent", err)
	}
	win, ok := g.CurrentWindow("user-1")
	if !ok || win.State != impl.DigestSent || win.Receipt.Status != impl.ReceiptSent {
		t.Fatalf("sent window after withdraw attempt = %+v, want sent", win)
	}
}

func TestItemLimitSplitsWindows(t *testing.T) {
	g := impl.NewNotifyDigestCycle(impl.DigestConfig{MaxItems: 2, MaxBodyLen: 40})
	g.SetNow(digestBaseTime)
	addDigestItem(t, g, "user-1", "item-a", "First")
	addDigestItem(t, g, "user-1", "item-b", "Second")
	third := addDigestItem(t, g, "user-1", "item-c", "Third")

	windows := g.Windows("user-1")
	if len(windows) != 2 {
		t.Fatalf("window count = %d, want 2", len(windows))
	}
	if windows[0].State != impl.DigestSealed || len(windows[0].Items) != 2 {
		t.Fatalf("first window = %+v, want sealed with two items", windows[0])
	}
	if windows[1].State != impl.DigestCollecting || len(windows[1].Items) != 1 || windows[1].Items[0].ID != "item-c" {
		t.Fatalf("second window = %+v, want collecting item-c", windows[1])
	}
	if third.WindowID != windows[1].ID {
		t.Fatalf("third item window = %q, want %q", third.WindowID, windows[1].ID)
	}
	render := renderDigestWindow(t, g, "user-1", windows[0].ID)
	if len(render.ItemIDs) != 2 || render.ItemIDs[1] != "item-b" {
		t.Fatalf("first window render = %+v, want item-a and item-b", render)
	}
	sealDigestWindow(t, g, "user-1", windows[1].ID)
	secondRender := renderDigestWindow(t, g, "user-1", windows[1].ID)
	if len(secondRender.ItemIDs) != 1 || secondRender.ItemIDs[0] != "item-c" {
		t.Fatalf("second window render = %+v, want item-c", secondRender)
	}
}

func TestBodyLimitSplitsAndRejectsLongItem(t *testing.T) {
	g := impl.NewNotifyDigestCycle(impl.DigestConfig{MaxItems: 10, MaxBodyLen: 12})
	g.SetNow(digestBaseTime)
	addDigestItem(t, g, "user-1", "item-a", "aaaa")
	addDigestItem(t, g, "user-1", "item-b", "bbbb")
	addDigestItem(t, g, "user-1", "item-c", "cccc")

	windows := g.Windows("user-1")
	if len(windows) != 2 {
		t.Fatalf("window count = %d, want 2", len(windows))
	}
	if len(windows[0].Items) != 2 {
		t.Fatalf("first window items = %d, want 2", len(windows[0].Items))
	}
	if len(windows[1].Items) != 1 || windows[1].Items[0].ID != "item-c" {
		t.Fatalf("second window = %+v, want item-c only", windows[1])
	}
	if _, err := g.AddItem("user-1", "item-long", "abcdefghijklm", "detail"); !errors.Is(err, impl.ErrItemTooLong) {
		t.Fatalf("long item error = %v, want ErrItemTooLong", err)
	}
	windows = g.Windows("user-1")
	if len(windows[1].Items) != 1 {
		t.Fatalf("second window after rejected item = %+v, want unchanged", windows[1])
	}
}

func TestSnapshotRestoreDigestWindows(t *testing.T) {
	g := newDigestCycle()
	g.SetNow(digestBaseTime)

	addDigestItem(t, g, "user-1", "item-a", "First")
	addDigestItem(t, g, "user-1", "item-b", "Second")
	current, ok := g.CurrentWindow("user-1")
	if !ok {
		t.Fatal("CurrentWindow(user-1) not found")
	}
	sealDigestWindow(t, g, "user-1", current.ID)
	renderDigestWindow(t, g, "user-1", current.ID)
	if _, err := g.Send("user-1", current.ID, true); err != nil {
		t.Fatalf("Send(user-1) failed: %v", err)
	}

	addDigestItem(t, g, "user-2", "item-c", "Third")
	second, ok := g.CurrentWindow("user-2")
	if !ok {
		t.Fatal("CurrentWindow(user-2) not found")
	}
	sealDigestWindow(t, g, "user-2", second.ID)
	renderDigestWindow(t, g, "user-2", second.ID)
	if _, err := g.Send("user-2", second.ID, false); !errors.Is(err, impl.ErrDeliveryFailed) {
		t.Fatalf("failed Send(user-2) error = %v, want ErrDeliveryFailed", err)
	}
	addDigestItem(t, g, "user-2", "item-d", "Fourth")

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newDigestCycle()
	restored.SetNow(digestBaseTime.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	user1 := restored.Windows("user-1")
	if len(user1) != 1 || user1[0].State != impl.DigestSent || user1[0].Receipt.Attempts != 1 {
		t.Fatalf("restored user-1 windows = %+v, want one sent attempt 1", user1)
	}
	items, err := restored.ListItems("user-1", user1[0].ID)
	if err != nil || len(items) != 2 {
		t.Fatalf("restored user-1 items = %+v, %v; want two", items, err)
	}
	user2 := restored.Windows("user-2")
	if len(user2) != 2 {
		t.Fatalf("restored user-2 window count = %d, want 2", len(user2))
	}
	if user2[0].State != impl.DigestRendered || user2[0].Receipt.Status != impl.ReceiptFailed || user2[0].Receipt.Attempts != 1 {
		t.Fatalf("restored user-2 first window = %+v, want rendered failed receipt", user2[0])
	}
	if user2[1].State != impl.DigestCollecting || len(user2[1].Items) != 1 || user2[1].Items[0].ID != "item-d" {
		t.Fatalf("restored user-2 second window = %+v, want collecting item-d", user2[1])
	}

	if err := restored.Restore([]byte(`{"windows":[{"window":{"id":"w1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if got := len(restored.Windows("user-1")); got != 1 {
		t.Fatalf("user-1 windows after malformed restore = %d, want 1", got)
	}
}
