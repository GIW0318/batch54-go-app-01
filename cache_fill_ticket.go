package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidKey     = errors.New("invalid cache key")
	ErrInvalidHolder  = errors.New("invalid fill holder")
	ErrInvalidValue   = errors.New("invalid fill value")
	ErrKeyFilled      = errors.New("cache key already filled")
	ErrWaiterLimit    = errors.New("waiter limit reached for key")
	ErrTicketNotFound = errors.New("fill ticket not found")
	ErrTicketState    = errors.New("fill ticket state conflict")
	ErrTicketExpired  = errors.New("fill ticket expired")
	ErrTicketRevoked  = errors.New("fill ticket revoked")
	ErrWaiterNotFound = errors.New("fill waiter not found")
	ErrBadSnapshot    = errors.New("malformed fill ticket snapshot")
)

const (
	TicketStateIssued    = "issued"
	TicketStateSubmitted = "submitted"
	TicketStateRevoked   = "revoked"
	TicketStateExpired   = "expired"
)

const (
	KeyStateMiss    = "miss"
	KeyStateFilling = "filling"
	KeyStateFilled  = "filled"
)

const (
	WaitStateQueued  = "queued"
	WaitStateGranted = "granted"
	WaitStateFilled  = "filled"
	WaitStateTimeout = "timeout"
	WaitStateRevoked = "revoked"
)

const snapshotSchema = "cache-fill-ticket/v1"

type TicketConfig struct {
	TicketTTL        time.Duration
	WaitTimeout      time.Duration
	MaxWaitersPerKey int
}

type FillTicket struct {
	ID          string
	Key         string
	Holder      string
	State       string
	Value       string
	Version     int
	IssuedAt    time.Time
	ExpiresAt   time.Time
	SubmittedAt time.Time
	RevokedAt   time.Time
}

type TicketGrant struct {
	Granted  bool
	Ticket   FillTicket
	WaiterID string
	Position int
	Deadline time.Time
}

type WaitStatus struct {
	WaiterID string
	Key      string
	State    string
	Position int
	Ticket   FillTicket
}

type ticketRecord struct {
	FillTicket
	WaiterID string `json:"waiter_id,omitempty"`
}

type keyRecord struct {
	State          string   `json:"state"`
	Value          string   `json:"value,omitempty"`
	Version        int      `json:"version"`
	ActiveTicketID string   `json:"active_ticket_id,omitempty"`
	Waiters        []string `json:"waiters,omitempty"`
}

type waiterRecord struct {
	ID         string    `json:"id"`
	Key        string    `json:"key"`
	Holder     string    `json:"holder"`
	State      string    `json:"state"`
	Deadline   time.Time `json:"deadline"`
	EnqueuedAt time.Time `json:"enqueued_at"`
	TicketID   string    `json:"ticket_id,omitempty"`
}

type fillSnapshot struct {
	Schema  string                   `json:"schema"`
	Config  TicketConfig             `json:"config"`
	Now     time.Time                `json:"now"`
	NextID  int64                    `json:"next_id"`
	Tickets map[string]*ticketRecord `json:"tickets"`
	Keys    map[string]*keyRecord    `json:"keys"`
	Waiters map[string]*waiterRecord `json:"waiters"`
}

type CacheFillTicket struct {
	mu      sync.Mutex
	cfg     TicketConfig
	now     time.Time
	nextID  int64
	tickets map[string]*ticketRecord
	keys    map[string]*keyRecord
	waiters map[string]*waiterRecord
}

func NewCacheFillTicket(cfg TicketConfig) *CacheFillTicket {
	return &CacheFillTicket{
		cfg:     cfg,
		now:     time.Now(),
		tickets: make(map[string]*ticketRecord),
		keys:    make(map[string]*keyRecord),
		waiters: make(map[string]*waiterRecord),
	}
}

func (g *CacheFillTicket) Config() TicketConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

func (g *CacheFillTicket) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

func (g *CacheFillTicket) RequestTicket(key, holder string) (TicketGrant, error) {
	if strings.TrimSpace(key) == "" {
		return TicketGrant{}, ErrInvalidKey
	}
	if strings.TrimSpace(holder) == "" {
		return TicketGrant{}, ErrInvalidHolder
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.now
	rec, exists := g.keys[key]
	if exists && rec.State == KeyStateFilled {
		return TicketGrant{}, ErrKeyFilled
	}
	if !exists {
		rec = &keyRecord{State: KeyStateMiss}
		g.keys[key] = rec
	}

	if rec.State == KeyStateMiss {
		if len(rec.Waiters) == 0 {
			ticket := g.issueLocked(rec, key, holder, "", now)
			return TicketGrant{Granted: true, Ticket: ticket}, nil
		}
		rec.ActiveTicketID = ""
		g.handOffLocked(rec, now)
	}

	g.pruneWaitersLocked(rec, now)
	if rec.ActiveTicketID == "" {
		if len(rec.Waiters) == 0 {
			ticket := g.issueLocked(rec, key, holder, "", now)
			return TicketGrant{Granted: true, Ticket: ticket}, nil
		}
		g.handOffLocked(rec, now)
	}

	if g.cfg.MaxWaitersPerKey < 0 || len(rec.Waiters) >= g.cfg.MaxWaitersPerKey {
		return TicketGrant{}, ErrWaiterLimit
	}

	deadline := now.Add(g.cfg.WaitTimeout)
	waiterID := g.allocateIDLocked("waiter")
	waiter := &waiterRecord{
		ID:         waiterID,
		Key:        key,
		Holder:     holder,
		State:      WaitStateQueued,
		Deadline:   deadline,
		EnqueuedAt: now,
	}
	g.waiters[waiterID] = waiter
	rec.Waiters = append(rec.Waiters, waiterID)

	return TicketGrant{
		WaiterID: waiterID,
		Position: len(rec.Waiters),
		Deadline: deadline,
	}, nil
}

func (g *CacheFillTicket) CheckWaiter(waiterID string) (WaitStatus, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	waiter, ok := g.waiters[waiterID]
	if !ok {
		return WaitStatus{}, ErrWaiterNotFound
	}

	rec := g.keys[waiter.Key]
	if rec != nil {
		g.pruneWaitersLocked(rec, g.now)
	}
	return g.waiterStatusLocked(waiter, rec), nil
}

func (g *CacheFillTicket) SubmitFill(ticketID, value string) (FillTicket, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ticket, ok := g.tickets[ticketID]
	if !ok {
		return FillTicket{}, ErrTicketNotFound
	}

	switch ticket.State {
	case TicketStateSubmitted:
		return ticket.FillTicket, ErrTicketState
	case TicketStateRevoked:
		return ticket.FillTicket, ErrTicketRevoked
	case TicketStateExpired:
		return ticket.FillTicket, ErrTicketExpired
	case TicketStateIssued:
	default:
		return ticket.FillTicket, ErrTicketState
	}

	if strings.TrimSpace(value) == "" {
		return ticket.FillTicket, ErrInvalidValue
	}

	now := g.now
	if !now.Before(ticket.ExpiresAt) {
		g.expireTicketLocked(ticket, now)
		return ticket.FillTicket, ErrTicketExpired
	}

	rec := g.keys[ticket.Key]
	if rec == nil {
		rec = &keyRecord{State: KeyStateMiss}
		g.keys[ticket.Key] = rec
	}
	g.pruneWaitersLocked(rec, now)

	version := rec.Version + 1
	ticket.State = TicketStateSubmitted
	ticket.Value = value
	ticket.Version = version
	ticket.SubmittedAt = now

	rec.State = KeyStateFilled
	rec.Value = value
	rec.Version = version
	rec.ActiveTicketID = ""

	if waiter := g.waiters[ticket.WaiterID]; waiter != nil {
		waiter.State = WaitStateFilled
		waiter.TicketID = ticket.ID
	}
	for _, waiterID := range rec.Waiters {
		waiter := g.waiters[waiterID]
		if waiter == nil {
			continue
		}
		waiter.State = WaitStateFilled
		waiter.TicketID = ticket.ID
	}
	rec.Waiters = nil

	return ticket.FillTicket, nil
}

func (g *CacheFillTicket) RevokeTicket(ticketID, reason string) (FillTicket, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ticket, ok := g.tickets[ticketID]
	if !ok {
		return FillTicket{}, ErrTicketNotFound
	}

	switch ticket.State {
	case TicketStateSubmitted, TicketStateRevoked, TicketStateExpired:
		return ticket.FillTicket, ErrTicketState
	case TicketStateIssued:
	default:
		return ticket.FillTicket, ErrTicketState
	}

	now := g.now
	ticket.State = TicketStateRevoked
	ticket.RevokedAt = now
	if waiter := g.waiters[ticket.WaiterID]; waiter != nil {
		waiter.State = WaitStateRevoked
		waiter.TicketID = ""
	}

	rec := g.keys[ticket.Key]
	if rec != nil && rec.ActiveTicketID == ticket.ID {
		rec.ActiveTicketID = ""
		g.handOffLocked(rec, now)
	}
	return ticket.FillTicket, nil
}

func (g *CacheFillTicket) DeleteKey(key string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.keys[key]
	if !ok {
		return 0, nil
	}

	now := g.now
	revoked := 0
	for _, ticket := range g.tickets {
		if ticket.Key != key || ticket.State != TicketStateIssued {
			continue
		}
		ticket.State = TicketStateRevoked
		ticket.RevokedAt = now
		revoked++
	}
	for _, waiter := range g.waiters {
		if waiter.Key != key {
			continue
		}
		if waiter.State == WaitStateQueued || waiter.State == WaitStateGranted {
			waiter.State = WaitStateRevoked
			waiter.TicketID = ""
		}
	}
	rec.ActiveTicketID = ""
	rec.Waiters = nil
	delete(g.keys, key)

	return revoked, nil
}

func (g *CacheFillTicket) PurgeExpired() (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.now
	candidates := make([]*ticketRecord, 0)
	for _, ticket := range g.tickets {
		if ticket.State == TicketStateIssued && !now.Before(ticket.ExpiresAt) {
			candidates = append(candidates, ticket)
		}
	}

	processed := 0
	for _, ticket := range candidates {
		if ticket.State != TicketStateIssued {
			continue
		}
		g.expireTicketLocked(ticket, now)
		processed++
	}
	return processed, nil
}

func (g *CacheFillTicket) TicketState(ticketID string) (FillTicket, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ticket, ok := g.tickets[ticketID]
	if !ok {
		return FillTicket{}, false
	}
	return ticket.FillTicket, true
}

func (g *CacheFillTicket) KeyState(key string) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.keys[key]
	if !ok {
		return "", false
	}
	return rec.State, true
}

func (g *CacheFillTicket) CachedValue(key string) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.keys[key]
	if !ok || rec.State != KeyStateFilled {
		return "", false
	}
	return rec.Value, true
}

func (g *CacheFillTicket) Waiters(key string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec, ok := g.keys[key]
	if !ok {
		return nil
	}
	g.pruneWaitersLocked(rec, g.now)
	if len(rec.Waiters) == 0 {
		return []string{}
	}
	waiters := make([]string, len(rec.Waiters))
	copy(waiters, rec.Waiters)
	return waiters
}

func (g *CacheFillTicket) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	payload, err := json.Marshal(fillSnapshot{
		Schema:  snapshotSchema,
		Config:  g.cfg,
		Now:     g.now,
		NextID:  g.nextID,
		Tickets: g.tickets,
		Keys:    g.keys,
		Waiters: g.waiters,
	})
	if err != nil {
		return nil, err
	}
	return payload, nil
}

func (g *CacheFillTicket) Restore(data []byte) error {
	var snapshot fillSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if !g.validateSnapshotLocked(&snapshot) {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snapshot.Config
	g.now = snapshot.Now
	g.nextID = snapshot.NextID
	g.tickets = snapshot.Tickets
	g.keys = snapshot.Keys
	g.waiters = snapshot.Waiters
	return nil
}

func (g *CacheFillTicket) issueLocked(rec *keyRecord, key, holder, waiterID string, now time.Time) FillTicket {
	ticketID := g.allocateIDLocked("ticket")
	ticket := &ticketRecord{
		FillTicket: FillTicket{
			ID:        ticketID,
			Key:       key,
			Holder:    holder,
			State:     TicketStateIssued,
			IssuedAt:  now,
			ExpiresAt: now.Add(g.cfg.TicketTTL),
		},
		WaiterID: waiterID,
	}
	g.tickets[ticketID] = ticket
	rec.State = KeyStateFilling
	rec.Value = ""
	rec.ActiveTicketID = ticketID
	return ticket.FillTicket
}

func (g *CacheFillTicket) allocateIDLocked(prefix string) string {
	for {
		g.nextID++
		id := prefix + "-" + strconv.FormatInt(g.nextID, 10)
		if _, exists := g.tickets[id]; exists {
			continue
		}
		if _, exists := g.waiters[id]; exists {
			continue
		}
		return id
	}
}

func (g *CacheFillTicket) pruneWaitersLocked(rec *keyRecord, now time.Time) {
	if rec == nil || len(rec.Waiters) == 0 {
		return
	}
	remaining := make([]string, 0, len(rec.Waiters))
	for _, waiterID := range rec.Waiters {
		waiter := g.waiters[waiterID]
		if waiter == nil || waiter.State != WaitStateQueued {
			continue
		}
		if !now.Before(waiter.Deadline) {
			waiter.State = WaitStateTimeout
			waiter.TicketID = ""
			continue
		}
		remaining = append(remaining, waiterID)
	}
	rec.Waiters = remaining
}

func (g *CacheFillTicket) handOffLocked(rec *keyRecord, now time.Time) {
	g.pruneWaitersLocked(rec, now)
	if len(rec.Waiters) == 0 {
		rec.State = KeyStateMiss
		rec.Value = ""
		rec.ActiveTicketID = ""
		return
	}

	waiterID := rec.Waiters[0]
	rec.Waiters = rec.Waiters[1:]
	waiter := g.waiters[waiterID]
	if waiter == nil {
		rec.ActiveTicketID = ""
		g.handOffLocked(rec, now)
		return
	}
	g.issueLocked(rec, waiter.Key, waiter.Holder, waiter.ID, now)
	waiter.State = WaitStateGranted
	waiter.TicketID = rec.ActiveTicketID
}

func (g *CacheFillTicket) expireTicketLocked(ticket *ticketRecord, now time.Time) {
	ticket.State = TicketStateExpired
	if waiter := g.waiters[ticket.WaiterID]; waiter != nil {
		waiter.State = WaitStateTimeout
		waiter.TicketID = ""
	}
	rec := g.keys[ticket.Key]
	if rec != nil && rec.ActiveTicketID == ticket.ID {
		rec.ActiveTicketID = ""
		g.handOffLocked(rec, now)
	}
}

func (g *CacheFillTicket) waiterStatusLocked(waiter *waiterRecord, rec *keyRecord) WaitStatus {
	status := WaitStatus{
		WaiterID: waiter.ID,
		Key:      waiter.Key,
		State:    waiter.State,
	}
	if waiter.State == WaitStateQueued && rec != nil {
		for index, waiterID := range rec.Waiters {
			if waiterID == waiter.ID {
				status.Position = index + 1
				break
			}
		}
	}
	if waiter.TicketID != "" {
		if ticket := g.tickets[waiter.TicketID]; ticket != nil {
			status.Ticket = ticket.FillTicket
		}
	}
	return status
}

func (g *CacheFillTicket) validateSnapshotLocked(snapshot *fillSnapshot) bool {
	if snapshot.Schema != snapshotSchema || snapshot.Tickets == nil || snapshot.Keys == nil ||
		snapshot.Waiters == nil || snapshot.NextID < 0 {
		return false
	}
	for id, ticket := range snapshot.Tickets {
		if ticket == nil || id == "" || ticket.ID != id || ticket.Key == "" || ticket.Holder == "" {
			return false
		}
		if !ticket.ExpiresAt.Equal(ticket.IssuedAt.Add(snapshot.Config.TicketTTL)) {
			return false
		}
		switch ticket.State {
		case TicketStateIssued:
			if ticket.Value != "" || ticket.Version != 0 || !ticket.SubmittedAt.IsZero() || !ticket.RevokedAt.IsZero() {
				return false
			}
		case TicketStateSubmitted:
			if ticket.Value == "" || ticket.Version < 1 {
				return false
			}
		case TicketStateRevoked, TicketStateExpired:
		default:
			return false
		}
	}

	for key, rec := range snapshot.Keys {
		if key == "" || rec == nil {
			return false
		}
		switch rec.State {
		case KeyStateMiss:
			if rec.ActiveTicketID != "" || rec.Value != "" || len(rec.Waiters) != 0 {
				return false
			}
		case KeyStateFilling:
			ticket := snapshot.Tickets[rec.ActiveTicketID]
			if ticket == nil || ticket.State != TicketStateIssued || ticket.Key != key || rec.Value != "" {
				return false
			}
		case KeyStateFilled:
			if rec.ActiveTicketID != "" || rec.Value == "" || len(rec.Waiters) != 0 {
				return false
			}
		default:
			return false
		}
		if snapshot.Config.MaxWaitersPerKey >= 0 && len(rec.Waiters) > snapshot.Config.MaxWaitersPerKey {
			return false
		}
		if snapshot.Config.MaxWaitersPerKey < 0 && len(rec.Waiters) > 0 {
			return false
		}
		seen := make(map[string]bool, len(rec.Waiters))
		for _, waiterID := range rec.Waiters {
			waiter := snapshot.Waiters[waiterID]
			if waiter == nil || waiter.Key != key || waiter.State != WaitStateQueued || seen[waiterID] {
				return false
			}
			seen[waiterID] = true
		}
	}

	queued := make(map[string]string)
	for id, waiter := range snapshot.Waiters {
		if waiter == nil || id == "" || waiter.ID != id || waiter.Key == "" || waiter.Holder == "" {
			return false
		}
		if !waiter.Deadline.Equal(waiter.EnqueuedAt.Add(snapshot.Config.WaitTimeout)) {
			return false
		}
		switch waiter.State {
		case WaitStateQueued:
			if _, exists := queued[id]; exists {
				return false
			}
			queued[id] = waiter.Key
		case WaitStateGranted:
			ticket := snapshot.Tickets[waiter.TicketID]
			if ticket == nil || ticket.State != TicketStateIssued || ticket.Key != waiter.Key || ticket.WaiterID != id {
				return false
			}
		case WaitStateFilled:
			if waiter.TicketID != "" {
				ticket := snapshot.Tickets[waiter.TicketID]
				if ticket == nil || ticket.State != TicketStateSubmitted || ticket.Key != waiter.Key {
					return false
				}
			}
		case WaitStateTimeout, WaitStateRevoked:
			if waiter.TicketID != "" {
				return false
			}
		default:
			return false
		}
	}

	for waiterID, key := range queued {
		rec := snapshot.Keys[key]
		if rec == nil {
			return false
		}
		found := false
		for _, queuedID := range rec.Waiters {
			if queuedID == waiterID {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}

	for id, ticket := range snapshot.Tickets {
		if ticket.State != TicketStateIssued {
			continue
		}
		rec := snapshot.Keys[ticket.Key]
		if rec == nil || rec.State != KeyStateFilling || rec.ActiveTicketID != id {
			return false
		}
		if ticket.WaiterID != "" {
			waiter := snapshot.Waiters[ticket.WaiterID]
			if waiter == nil || waiter.State != WaitStateGranted || waiter.TicketID != id {
				return false
			}
		}
	}
	return true
}
