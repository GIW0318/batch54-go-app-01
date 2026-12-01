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
	ErrInvalidRecipient = errors.New("invalid digest recipient")
	ErrWindowOpen       = errors.New("digest window already collecting")
	ErrWindowNotFound   = errors.New("digest window not found")
	ErrInvalidItem      = errors.New("invalid digest item")
	ErrItemExists       = errors.New("digest item already added")
	ErrItemTooLong      = errors.New("digest item exceeds body limit")
	ErrEmptyWindow      = errors.New("digest window has no items")
	ErrStateConflict    = errors.New("digest window state conflict")
	ErrDeliveryFailed   = errors.New("digest delivery failed")
	ErrAlreadySent      = errors.New("digest already sent")
	ErrBadSnapshot      = errors.New("malformed digest snapshot")
)

// Digest window states.
const (
	DigestCollecting = "collecting"
	DigestSealed     = "sealed"
	DigestRendered   = "rendered"
	DigestSent       = "sent"
	DigestWithdrawn  = "withdrawn"
)

// Send receipt states.
const (
	ReceiptSent      = "sent"
	ReceiptFailed    = "failed"
	ReceiptWithdrawn = "withdrawn"
)

// DigestConfig carries the hard limits of one digest window.
type DigestConfig struct {
	MaxItems   int
	MaxBodyLen int
}

// DigestItem is one low priority notification collected into a digest.
type DigestItem struct {
	ID        string
	WindowID  string
	Recipient string
	Title     string
	Body      string
	AddedAt   time.Time
}

// SendReceipt records the outcome of one digest delivery attempt.
type SendReceipt struct {
	WindowID   string
	SnapshotID string
	Status     string
	Attempts   int
	ChannelRef string
	At         time.Time
}

// DigestWindow is the persisted state of one recipient digest.
type DigestWindow struct {
	ID         string
	Recipient  string
	State      string
	OpenedAt   time.Time
	SealedAt   time.Time
	Items      []DigestItem
	SnapshotID string
	Subject    string
	Body       string
	Receipt    SendReceipt
}

// DigestRender is the immutable rendering of one sealed snapshot.
type DigestRender struct {
	WindowID   string
	SnapshotID string
	Subject    string
	Body       string
	ItemIDs    []string
	RenderedAt time.Time
}

// NotifyDigestCycle owns per recipient digest windows and their snapshots.
type NotifyDigestCycle struct {
	mu      sync.Mutex
	cfg     DigestConfig
	now     time.Time
	windows map[string][]*digestRecord
	seq     map[string]int
	items   map[string]map[string]bool
}

type digestRecord struct {
	win    DigestWindow
	render DigestRender
}

// NewNotifyDigestCycle builds an empty digest registry.
func NewNotifyDigestCycle(cfg DigestConfig) *NotifyDigestCycle {
	return &NotifyDigestCycle{
		cfg:     cfg,
		windows: make(map[string][]*digestRecord),
		seq:     make(map[string]int),
		items:   make(map[string]map[string]bool),
	}
}

// Config returns the limits the registry was built with.
func (g *NotifyDigestCycle) Config() DigestConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetNow moves the digest clock.
func (g *NotifyDigestCycle) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

func (g *NotifyDigestCycle) clock() time.Time {
	if g.now.IsZero() {
		return time.Now()
	}
	return g.now
}

func validState(state string) bool {
	switch state {
	case DigestCollecting, DigestSealed, DigestRendered, DigestSent, DigestWithdrawn:
		return true
	}
	return false
}

func copyItems(items []DigestItem) []DigestItem {
	if items == nil {
		return nil
	}
	out := make([]DigestItem, len(items))
	copy(out, items)
	return out
}

func copyWindow(win DigestWindow) DigestWindow {
	win.Items = copyItems(win.Items)
	return win
}

// openWindowLocked starts a new collecting window; caller holds the lock and
// has already verified that no collecting window exists for the recipient.
func (g *NotifyDigestCycle) openWindowLocked(recipient string, now time.Time) *digestRecord {
	g.seq[recipient]++
	rec := &digestRecord{win: DigestWindow{
		ID:        fmt.Sprintf("%s-w%d", recipient, g.seq[recipient]),
		Recipient: recipient,
		State:     DigestCollecting,
		OpenedAt:  now,
	}}
	g.windows[recipient] = append(g.windows[recipient], rec)
	return rec
}

func (g *NotifyDigestCycle) findWindowLocked(recipient, windowID string) *digestRecord {
	for _, rec := range g.windows[recipient] {
		if rec.win.ID == windowID {
			return rec
		}
	}
	return nil
}

func (g *NotifyDigestCycle) collectingLocked(recipient string) *digestRecord {
	list := g.windows[recipient]
	if len(list) == 0 {
		return nil
	}
	last := list[len(list)-1]
	if last.win.State == DigestCollecting {
		return last
	}
	return nil
}

// sealLocked freezes the window items and assigns the snapshot id in the same
// critical section; caller holds the lock.
func (g *NotifyDigestCycle) sealLocked(rec *digestRecord, now time.Time) {
	rec.win.Items = copyItems(rec.win.Items)
	rec.win.State = DigestSealed
	rec.win.SealedAt = now
	rec.win.SnapshotID = rec.win.ID + "-snapshot"
}

// bodyLen accounts the rendered body length of the collected titles.
func bodyLen(items []DigestItem) int {
	total := 0
	for i, item := range items {
		if i > 0 {
			total++
		}
		total += len(item.Title)
	}
	return total
}

// OpenWindow starts a new collecting window for a recipient.
func (g *NotifyDigestCycle) OpenWindow(recipient string) (DigestWindow, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	recipient = strings.TrimSpace(recipient)
	if recipient == "" {
		return DigestWindow{}, ErrInvalidRecipient
	}
	if g.collectingLocked(recipient) != nil {
		return DigestWindow{}, ErrWindowOpen
	}
	rec := g.openWindowLocked(recipient, g.clock())
	return copyWindow(rec.win), nil
}

// AddItem adds one notification to the current collecting window.
func (g *NotifyDigestCycle) AddItem(recipient, itemID, title, body string) (DigestItem, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	recipient = strings.TrimSpace(recipient)
	if recipient == "" {
		return DigestItem{}, ErrInvalidRecipient
	}
	itemID = strings.TrimSpace(itemID)
	title = strings.TrimSpace(title)
	if itemID == "" || title == "" {
		return DigestItem{}, ErrInvalidItem
	}
	if g.items[recipient][itemID] {
		return DigestItem{}, ErrItemExists
	}
	if g.cfg.MaxBodyLen > 0 && len(title) > g.cfg.MaxBodyLen {
		return DigestItem{}, ErrItemTooLong
	}

	now := g.clock()
	rec := g.collectingLocked(recipient)
	if rec != nil && !sameLocalDate(rec.win.OpenedAt, now) {
		if len(rec.win.Items) > 0 {
			g.sealLocked(rec, now)
		}
		rec = nil
	}
	if rec == nil {
		rec = g.openWindowLocked(recipient, now)
	}

	full := g.cfg.MaxItems > 0 && len(rec.win.Items) >= g.cfg.MaxItems
	overflow := g.cfg.MaxBodyLen > 0 && len(rec.win.Items) > 0 &&
		bodyLen(rec.win.Items)+1+len(title) > g.cfg.MaxBodyLen
	if full || overflow {
		g.sealLocked(rec, now)
		rec = g.openWindowLocked(recipient, now)
	}

	item := DigestItem{
		ID:        itemID,
		WindowID:  rec.win.ID,
		Recipient: recipient,
		Title:     title,
		Body:      body,
		AddedAt:   now,
	}
	rec.win.Items = append(rec.win.Items, item)
	if g.items[recipient] == nil {
		g.items[recipient] = make(map[string]bool)
	}
	g.items[recipient][itemID] = true
	return item, nil
}

func sameLocalDate(a, b time.Time) bool {
	loc := b.Location()
	ay, am, ad := a.In(loc).Date()
	by, bm, bd := b.In(loc).Date()
	return ay == by && am == bm && ad == bd
}

// Seal closes a collecting window and freezes its item snapshot.
func (g *NotifyDigestCycle) Seal(recipient, windowID string) (DigestWindow, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	rec := g.findWindowLocked(recipient, windowID)
	if rec == nil {
		return DigestWindow{}, ErrWindowNotFound
	}
	if rec.win.State != DigestCollecting {
		return DigestWindow{}, ErrStateConflict
	}
	if len(rec.win.Items) == 0 {
		return DigestWindow{}, ErrEmptyWindow
	}
	g.sealLocked(rec, g.clock())
	return copyWindow(rec.win), nil
}

// Render builds the digest body from one sealed snapshot.
func (g *NotifyDigestCycle) Render(recipient, windowID string) (DigestRender, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	rec := g.findWindowLocked(recipient, windowID)
	if rec == nil {
		return DigestRender{}, ErrWindowNotFound
	}
	if rec.win.State != DigestSealed {
		return DigestRender{}, ErrStateConflict
	}
	titles := make([]string, 0, len(rec.win.Items))
	ids := make([]string, 0, len(rec.win.Items))
	for _, item := range rec.win.Items {
		titles = append(titles, item.Title)
		ids = append(ids, item.ID)
	}
	render := DigestRender{
		WindowID:   rec.win.ID,
		SnapshotID: rec.win.SnapshotID,
		Subject:    fmt.Sprintf("Digest for %s: %d item(s)", recipient, len(rec.win.Items)),
		Body:       strings.Join(titles, "\n"),
		ItemIDs:    ids,
		RenderedAt: g.clock(),
	}
	rec.render = render
	rec.win.State = DigestRendered
	rec.win.Subject = render.Subject
	rec.win.Body = render.Body
	out := render
	out.ItemIDs = append([]string(nil), render.ItemIDs...)
	return out, nil
}

// Send attempts delivery of one rendered digest.
func (g *NotifyDigestCycle) Send(recipient, windowID string, delivered bool) (SendReceipt, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	rec := g.findWindowLocked(recipient, windowID)
	if rec == nil {
		return SendReceipt{}, ErrWindowNotFound
	}
	if rec.win.State == DigestSent {
		return SendReceipt{}, ErrAlreadySent
	}
	if rec.win.State != DigestRendered {
		return SendReceipt{}, ErrStateConflict
	}
	now := g.clock()
	attempts := rec.win.Receipt.Attempts + 1
	receipt := SendReceipt{
		WindowID:   rec.win.ID,
		SnapshotID: rec.render.SnapshotID,
		Attempts:   attempts,
		At:         now,
	}
	if !delivered {
		receipt.Status = ReceiptFailed
		rec.win.Receipt = receipt
		return receipt, ErrDeliveryFailed
	}
	receipt.Status = ReceiptSent
	receipt.ChannelRef = fmt.Sprintf("ch-%s-%d", rec.win.ID, attempts)
	rec.win.Receipt = receipt
	rec.win.State = DigestSent
	return receipt, nil
}

// Withdraw cancels a sealed or rendered digest that was never sent.
func (g *NotifyDigestCycle) Withdraw(recipient, windowID string) (DigestWindow, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	rec := g.findWindowLocked(recipient, windowID)
	if rec == nil {
		return DigestWindow{}, ErrWindowNotFound
	}
	if rec.win.State == DigestSent {
		return DigestWindow{}, ErrAlreadySent
	}
	if rec.win.State != DigestSealed && rec.win.State != DigestRendered {
		return DigestWindow{}, ErrStateConflict
	}
	rec.win.State = DigestWithdrawn
	rec.win.Receipt = SendReceipt{
		WindowID:   rec.win.ID,
		SnapshotID: rec.win.SnapshotID,
		Status:     ReceiptWithdrawn,
		Attempts:   rec.win.Receipt.Attempts,
		At:         g.clock(),
	}
	return copyWindow(rec.win), nil
}

// ListItems returns the frozen or collecting item detail of one window.
func (g *NotifyDigestCycle) ListItems(recipient, windowID string) ([]DigestItem, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	rec := g.findWindowLocked(recipient, windowID)
	if rec == nil {
		return nil, ErrWindowNotFound
	}
	return copyItems(rec.win.Items), nil
}

// Windows returns every digest window of one recipient in order.
func (g *NotifyDigestCycle) Windows(recipient string) []DigestWindow {
	g.mu.Lock()
	defer g.mu.Unlock()
	list := g.windows[recipient]
	out := make([]DigestWindow, 0, len(list))
	for _, rec := range list {
		out = append(out, copyWindow(rec.win))
	}
	return out
}

// CurrentWindow returns the latest digest window of one recipient.
func (g *NotifyDigestCycle) CurrentWindow(recipient string) (DigestWindow, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	list := g.windows[recipient]
	if len(list) == 0 {
		return DigestWindow{}, false
	}
	return copyWindow(list[len(list)-1].win), true
}

type notifyWindowSnapshot struct {
	Recipient string       `json:"recipient"`
	Window    DigestWindow `json:"window"`
	Render    DigestRender `json:"render"`
}

type notifySnapshot struct {
	Now     time.Time              `json:"now"`
	Seq     map[string]int         `json:"seq"`
	Windows []notifyWindowSnapshot `json:"windows"`
}

// Snapshot serialises every digest window for recovery.
func (g *NotifyDigestCycle) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	snap := notifySnapshot{
		Now: g.now,
		Seq: make(map[string]int, len(g.seq)),
	}
	for recipient, n := range g.seq {
		snap.Seq[recipient] = n
	}
	recipients := make([]string, 0, len(g.windows))
	for recipient := range g.windows {
		recipients = append(recipients, recipient)
	}
	sort.Strings(recipients)
	for _, recipient := range recipients {
		for _, rec := range g.windows[recipient] {
			snap.Windows = append(snap.Windows, notifyWindowSnapshot{
				Recipient: recipient,
				Window:    copyWindow(rec.win),
				Render:    rec.render,
			})
		}
	}
	return json.Marshal(snap)
}

// Restore replaces the digest registry with a snapshot payload.
func (g *NotifyDigestCycle) Restore(data []byte) error {
	var snap notifySnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}

	windows := make(map[string][]*digestRecord)
	items := make(map[string]map[string]bool)
	seq := make(map[string]int)
	for recipient, n := range snap.Seq {
		if n < 0 {
			return ErrBadSnapshot
		}
		seq[recipient] = n
	}
	for _, entry := range snap.Windows {
		recipient := entry.Recipient
		win := entry.Window
		if recipient == "" || win.ID == "" || !validState(win.State) {
			return ErrBadSnapshot
		}
		if win.Recipient != "" && win.Recipient != recipient {
			return ErrBadSnapshot
		}
		win.Recipient = recipient
		if win.State == DigestCollecting && collectingIn(windows[recipient]) {
			return ErrBadSnapshot
		}
		if items[recipient] == nil {
			items[recipient] = make(map[string]bool)
		}
		for _, item := range win.Items {
			if item.ID == "" || items[recipient][item.ID] {
				return ErrBadSnapshot
			}
			items[recipient][item.ID] = true
		}
		rec := &digestRecord{win: copyWindow(win), render: entry.Render}
		rec.render.ItemIDs = append([]string(nil), entry.Render.ItemIDs...)
		windows[recipient] = append(windows[recipient], rec)
	}
	for recipient, list := range windows {
		if len(list) > seq[recipient] {
			seq[recipient] = len(list)
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = snap.Now
	g.windows = windows
	g.items = items
	g.seq = seq
	return nil
}

func collectingIn(list []*digestRecord) bool {
	for _, rec := range list {
		if rec.win.State == DigestCollecting {
			return true
		}
	}
	return false
}
