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
	ErrInvalidHold          = errors.New("invalid suspension hold")
	ErrInvalidTenant        = errors.New("invalid tenant")
	ErrTenantExists         = errors.New("tenant already exists")
	ErrHoldNotFound         = errors.New("suspension hold not found")
	ErrTenantNotFound       = errors.New("tenant not found")
	ErrTenantActive         = errors.New("tenant is already active")
	ErrHoldsRemain          = errors.New("tenant still has suspension holds")
	ErrRecoveryStale        = errors.New("recovery confirmation is stale")
	ErrRecoveryNotRequested = errors.New("recovery was not requested")
	ErrHoldLimit            = errors.New("tenant hold limit reached")
	ErrSourceLimit          = errors.New("tenant hold source limit reached")
	ErrWriteExists          = errors.New("background write already queued")
	ErrTenantSuspended      = errors.New("tenant is suspended")
	ErrTenantNotSuspended   = errors.New("tenant is not suspended")
	ErrBadSnapshot          = errors.New("malformed suspension snapshot")
)

// Tenant states.
const (
	TenantStateActive    = "active"
	TenantStateSuspended = "suspended"

	snapshotFormat = "gsb/batch54-go-app-tenant-02/tenant-suspension-holds"
	snapshotSchema = 1
)

// HoldConfig carries the hard limits of the suspension ledger.
type HoldConfig struct {
	MaxHoldsPerTenant         int
	MaxSourcesPerTenant       int
	ReadAllowedWhileSuspended bool
}

// HoldRecord is one suspension hold owned by an external source.
type HoldRecord struct {
	TenantID string
	Source   string
	HoldID   string
	Reason   string
	AddedAt  time.Time
}

// TenantSuspension is the aggregate suspension state of one tenant.
type TenantSuspension struct {
	TenantID         string
	State            string
	Holds            []HoldRecord
	Version          int
	SuspendedAt      time.Time
	ActivatedAt      time.Time
	LastSuspendedFor time.Duration
}

// RecoveryTicket records the hold version a recovery confirmation targets.
type RecoveryTicket struct {
	TenantID string
	Version  int
	IssuedAt time.Time
}

// Admission is the write or read verdict for one tenant request.
type Admission struct {
	Allowed   bool
	BlockedBy []HoldRecord
	Reason    string
}

// RecoveryError reports the holds that still block a recovery confirmation.
type RecoveryError struct {
	Remaining []HoldRecord
	Cause     error
}

// Error renders the rejected recovery message.
func (e *RecoveryError) Error() string {
	return fmt.Sprintf("recovery rejected: %v (%d remaining holds)", e.Cause, len(e.Remaining))
}

// Unwrap exposes the sentinel for errors.Is.
func (e *RecoveryError) Unwrap() error { return e.Cause }

// tenantLedger is the per-tenant aggregate guarded by TenantSuspensionHolds.mu.
type tenantLedger struct {
	rec    TenantSuspension
	queue  []string
	ticket *RecoveryTicket
}

// TenantSuspensionHolds tracks suspension holds and write admission.
type TenantSuspensionHolds struct {
	cfg      HoldConfig
	mu       sync.Mutex
	clock    time.Time
	hasClock bool
	tenants  map[string]*tenantLedger
}

// NewTenantSuspensionHolds builds an empty suspension ledger.
func NewTenantSuspensionHolds(cfg HoldConfig) *TenantSuspensionHolds {
	return &TenantSuspensionHolds{
		cfg:     cfg,
		tenants: make(map[string]*tenantLedger),
	}
}

// Config returns the limits the ledger was built with.
func (g *TenantSuspensionHolds) Config() HoldConfig {
	return g.cfg
}

// SetNow moves the ledger clock used for every recorded timestamp.
func (g *TenantSuspensionHolds) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.clock = now
	g.hasClock = true
}

// currentTime returns the injected clock or the wall clock when none was set.
// Callers must hold g.mu.
func (g *TenantSuspensionHolds) currentTime() time.Time {
	if g.hasClock {
		return g.clock
	}
	return time.Now()
}

// cloneSuspension returns a copy whose Holds slice does not alias the ledger.
func cloneSuspension(rec TenantSuspension) TenantSuspension {
	rec.Holds = append([]HoldRecord(nil), rec.Holds...)
	return rec
}

// sortedHolds returns a defensive copy of the holds ordered by source then id.
func sortedHolds(holds []HoldRecord) []HoldRecord {
	out := append([]HoldRecord(nil), holds...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Source != out[j].Source {
			return out[i].Source < out[j].Source
		}
		return out[i].HoldID < out[j].HoldID
	})
	return out
}

// CreateTenant registers one active tenant with an empty hold set.
func (g *TenantSuspensionHolds) CreateTenant(tenantID string) (TenantSuspension, error) {
	if strings.TrimSpace(tenantID) == "" {
		return TenantSuspension{}, ErrInvalidTenant
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.tenants[tenantID]; exists {
		return TenantSuspension{}, ErrTenantExists
	}

	now := g.currentTime()
	ledger := &tenantLedger{
		rec: TenantSuspension{
			TenantID:    tenantID,
			State:       TenantStateActive,
			Version:     0,
			Holds:       []HoldRecord{},
			ActivatedAt: now,
		},
		queue: []string{},
	}
	g.tenants[tenantID] = ledger
	return cloneSuspension(ledger.rec), nil
}

// AddHold adds one hold; a repeated source and hold id returns the first record
// unchanged and leaves the timestamp and version untouched.
func (g *TenantSuspensionHolds) AddHold(tenantID, source, holdID, reason string) (HoldRecord, error) {
	if strings.TrimSpace(source) == "" || strings.TrimSpace(holdID) == "" {
		return HoldRecord{}, ErrInvalidHold
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	ledger, ok := g.tenants[tenantID]
	if !ok {
		return HoldRecord{}, ErrTenantNotFound
	}

	for i := range ledger.rec.Holds {
		hold := &ledger.rec.Holds[i]
		if hold.Source == source && hold.HoldID == holdID {
			return *hold, nil
		}
	}

	if g.cfg.MaxHoldsPerTenant > 0 && len(ledger.rec.Holds) >= g.cfg.MaxHoldsPerTenant {
		return HoldRecord{}, ErrHoldLimit
	}

	if g.cfg.MaxSourcesPerTenant > 0 {
		sources := make(map[string]struct{})
		for _, hold := range ledger.rec.Holds {
			sources[hold.Source] = struct{}{}
		}
		if _, known := sources[source]; !known && len(sources) >= g.cfg.MaxSourcesPerTenant {
			return HoldRecord{}, ErrSourceLimit
		}
	}

	record := HoldRecord{
		TenantID: tenantID,
		Source:   source,
		HoldID:   holdID,
		Reason:   reason,
		AddedAt:  g.currentTime(),
	}
	ledger.rec.Holds = append(ledger.rec.Holds, record)
	ledger.rec.Version++

	if ledger.rec.State == TenantStateActive {
		ledger.rec.State = TenantStateSuspended
		ledger.rec.SuspendedAt = record.AddedAt
	}

	return record, nil
}

// ClearHold removes one hold identified by its source and hold id. Removing the
// last hold does not reactivate the tenant; recovery still needs confirmation.
func (g *TenantSuspensionHolds) ClearHold(tenantID, source, holdID string) (TenantSuspension, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ledger, ok := g.tenants[tenantID]
	if !ok {
		return TenantSuspension{}, ErrTenantNotFound
	}

	index := -1
	for i := range ledger.rec.Holds {
		if ledger.rec.Holds[i].Source == source && ledger.rec.Holds[i].HoldID == holdID {
			index = i
			break
		}
	}
	if index < 0 {
		return TenantSuspension{}, ErrHoldNotFound
	}

	ledger.rec.Holds = append(ledger.rec.Holds[:index], ledger.rec.Holds[index+1:]...)
	ledger.rec.Version++

	return cloneSuspension(ledger.rec), nil
}

// Holds lists the current holds of a tenant sorted by source and hold id.
func (g *TenantSuspensionHolds) Holds(tenantID string) []HoldRecord {
	g.mu.Lock()
	defer g.mu.Unlock()

	ledger, ok := g.tenants[tenantID]
	if !ok {
		return nil
	}
	return sortedHolds(ledger.rec.Holds)
}

// RequestRecovery opens a recovery confirmation for an empty hold set and
// returns the version the confirmation must carry.
func (g *TenantSuspensionHolds) RequestRecovery(tenantID string) (RecoveryTicket, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ledger, ok := g.tenants[tenantID]
	if !ok {
		return RecoveryTicket{}, ErrTenantNotFound
	}

	if ledger.rec.State == TenantStateActive {
		return RecoveryTicket{}, ErrTenantActive
	}
	if len(ledger.rec.Holds) > 0 {
		return RecoveryTicket{}, &RecoveryError{
			Remaining: sortedHolds(ledger.rec.Holds),
			Cause:     ErrHoldsRemain,
		}
	}

	ticket := RecoveryTicket{
		TenantID: tenantID,
		Version:  ledger.rec.Version,
		IssuedAt: g.currentTime(),
	}
	ledger.ticket = &ticket
	return ticket, nil
}

// ConfirmRecovery switches the tenant back to active when the carried version
// matches the requested ticket and the hold set is still empty.
func (g *TenantSuspensionHolds) ConfirmRecovery(tenantID string, version int) (TenantSuspension, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ledger, ok := g.tenants[tenantID]
	if !ok {
		return TenantSuspension{}, ErrTenantNotFound
	}
	if ledger.ticket == nil {
		return TenantSuspension{}, ErrRecoveryNotRequested
	}
	if version != ledger.ticket.Version || ledger.rec.Version != ledger.ticket.Version {
		return TenantSuspension{}, ErrRecoveryStale
	}
	if len(ledger.rec.Holds) > 0 {
		return TenantSuspension{}, &RecoveryError{
			Remaining: sortedHolds(ledger.rec.Holds),
			Cause:     ErrHoldsRemain,
		}
	}

	now := g.currentTime()
	ledger.rec.State = TenantStateActive
	ledger.rec.ActivatedAt = now
	if !ledger.rec.SuspendedAt.IsZero() {
		duration := now.Sub(ledger.rec.SuspendedAt)
		if duration < 0 {
			duration = 0
		}
		ledger.rec.LastSuspendedFor = duration
	}
	ledger.ticket = nil

	return cloneSuspension(ledger.rec), nil
}

// AdmitWrite decides one write request against the tenant lifecycle state and
// the full sorted hold set. A suspended tenant is denied even when the hold set
// is temporarily empty after the last clear but before recovery confirmation.
func (g *TenantSuspensionHolds) AdmitWrite(tenantID, actor string) (Admission, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ledger, ok := g.tenants[tenantID]
	if !ok {
		return Admission{}, ErrTenantNotFound
	}

	blocked := sortedHolds(ledger.rec.Holds)
	if ledger.rec.State == TenantStateActive {
		return Admission{
			Allowed:   true,
			BlockedBy: []HoldRecord{},
			Reason:    fmt.Sprintf("write admitted for actor %q", actor),
		}, nil
	}

	return Admission{
		Allowed:   false,
		BlockedBy: blocked,
		Reason:    fmt.Sprintf("write rejected for actor %q: tenant suspended by %d hold(s)", actor, len(blocked)),
	}, nil
}

// AdmitRead decides one read request using the configured read policy. Neither
// verdict mutates the hold set or the version.
func (g *TenantSuspensionHolds) AdmitRead(tenantID string) (Admission, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ledger, ok := g.tenants[tenantID]
	if !ok {
		return Admission{}, ErrTenantNotFound
	}

	if ledger.rec.State == TenantStateActive {
		return Admission{
			Allowed:   true,
			BlockedBy: []HoldRecord{},
			Reason:    "read admitted: tenant active",
		}, nil
	}

	blocked := sortedHolds(ledger.rec.Holds)
	if g.cfg.ReadAllowedWhileSuspended {
		return Admission{
			Allowed:   true,
			BlockedBy: []HoldRecord{},
			Reason:    "read admitted by policy while tenant suspended",
		}, nil
	}

	return Admission{
		Allowed:   false,
		BlockedBy: blocked,
		Reason:    "read rejected by strict policy while tenant suspended",
	}, nil
}

// QueueBackgroundWrite parks one write in FIFO order while the tenant is
// suspended and returns its 1-based queue position.
func (g *TenantSuspensionHolds) QueueBackgroundWrite(tenantID, writeID string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ledger, ok := g.tenants[tenantID]
	if !ok {
		return 0, ErrTenantNotFound
	}
	if ledger.rec.State != TenantStateSuspended {
		return 0, ErrTenantNotSuspended
	}
	for _, queued := range ledger.queue {
		if queued == writeID {
			return 0, ErrWriteExists
		}
	}

	ledger.queue = append(ledger.queue, writeID)
	return len(ledger.queue), nil
}

// ListBlockedWrites lists parked writes in enqueue order.
func (g *TenantSuspensionHolds) ListBlockedWrites(tenantID string) []string {
	g.mu.Lock()
	defer g.mu.Unlock()

	ledger, ok := g.tenants[tenantID]
	if !ok {
		return nil
	}
	return append([]string(nil), ledger.queue...)
}

// ReleasePendingWrites releases every parked write in enqueue order only after
// recovery confirmation; a release while suspended is rejected and keeps the
// queue intact. Repeated releases return an empty list.
func (g *TenantSuspensionHolds) ReleasePendingWrites(tenantID string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ledger, ok := g.tenants[tenantID]
	if !ok {
		return nil, ErrTenantNotFound
	}
	if ledger.rec.State == TenantStateSuspended {
		return nil, ErrTenantSuspended
	}

	released := append([]string(nil), ledger.queue...)
	ledger.queue = nil
	if released == nil {
		released = []string{}
	}
	return released, nil
}

// SuspensionDuration reports the live suspension segment while suspended and
// the frozen length of the most recent confirmed segment once active.
func (g *TenantSuspensionHolds) SuspensionDuration(tenantID string) (time.Duration, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ledger, ok := g.tenants[tenantID]
	if !ok {
		return 0, ErrTenantNotFound
	}

	if ledger.rec.State == TenantStateSuspended {
		duration := g.currentTime().Sub(ledger.rec.SuspendedAt)
		if duration < 0 {
			duration = 0
		}
		return duration, nil
	}
	return ledger.rec.LastSuspendedFor, nil
}

// TenantState returns a copy of one tenant suspension record.
func (g *TenantSuspensionHolds) TenantState(tenantID string) (TenantSuspension, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ledger, ok := g.tenants[tenantID]
	if !ok {
		return TenantSuspension{}, false
	}
	return cloneSuspension(ledger.rec), true
}

// snapshotPayload is the on-disk/on-wire envelope of a ledger snapshot.
type snapshotPayload struct {
	Format  string           `json:"format"`
	Schema  int              `json:"schema"`
	Tenants []snapshotTenant `json:"tenants"`
}

// snapshotTenant pairs the aggregate with its parked writes and open ticket.
type snapshotTenant struct {
	Suspension    TenantSuspension `json:"suspension"`
	PendingWrites []string         `json:"pending_writes"`
	Recovery      *RecoveryTicket  `json:"recovery,omitempty"`
}

// Snapshot serialises every tenant, hold, version and parked write as one
// consistent point-in-time payload.
func (g *TenantSuspensionHolds) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ids := make([]string, 0, len(g.tenants))
	for tenantID := range g.tenants {
		ids = append(ids, tenantID)
	}
	sort.Strings(ids)

	payload := snapshotPayload{
		Format:  snapshotFormat,
		Schema:  snapshotSchema,
		Tenants: make([]snapshotTenant, 0, len(ids)),
	}
	for _, tenantID := range ids {
		ledger := g.tenants[tenantID]
		var ticketCopy *RecoveryTicket
		if ledger.ticket != nil {
			ticket := *ledger.ticket
			ticketCopy = &ticket
		}
		payload.Tenants = append(payload.Tenants, snapshotTenant{
			Suspension:    cloneSuspension(ledger.rec),
			PendingWrites: append([]string(nil), ledger.queue...),
			Recovery:      ticketCopy,
		})
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore validates the whole payload before swapping it in, so a corrupt
// snapshot is rejected with ErrBadSnapshot and leaves the live ledger untouched.
func (g *TenantSuspensionHolds) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if payload.Format != snapshotFormat || payload.Schema != snapshotSchema {
		return fmt.Errorf("%w: unexpected snapshot header", ErrBadSnapshot)
	}

	restored := make(map[string]*tenantLedger, len(payload.Tenants))
	for _, entry := range payload.Tenants {
		rec := entry.Suspension
		if strings.TrimSpace(rec.TenantID) == "" {
			return fmt.Errorf("%w: tenant with empty id", ErrBadSnapshot)
		}
		if _, duplicated := restored[rec.TenantID]; duplicated {
			return fmt.Errorf("%w: duplicate tenant %q", ErrBadSnapshot, rec.TenantID)
		}
		if rec.State != TenantStateActive && rec.State != TenantStateSuspended {
			return fmt.Errorf("%w: unknown tenant state %q", ErrBadSnapshot, rec.State)
		}
		if rec.Version < 0 {
			return fmt.Errorf("%w: negative version", ErrBadSnapshot)
		}
		if rec.State == TenantStateActive && len(rec.Holds) > 0 {
			return fmt.Errorf("%w: active tenant %q with holds", ErrBadSnapshot, rec.TenantID)
		}

		seenHolds := make(map[string]struct{}, len(rec.Holds))
		for i := range rec.Holds {
			hold := rec.Holds[i]
			if strings.TrimSpace(hold.Source) == "" || strings.TrimSpace(hold.HoldID) == "" {
				return fmt.Errorf("%w: hold without source or id", ErrBadSnapshot)
			}
			identity := hold.Source + "\x00" + hold.HoldID
			if _, duplicated := seenHolds[identity]; duplicated {
				return fmt.Errorf("%w: duplicate hold %s/%s", ErrBadSnapshot, hold.Source, hold.HoldID)
			}
			seenHolds[identity] = struct{}{}
			rec.Holds[i].TenantID = rec.TenantID
		}
		rec.Holds = append([]HoldRecord(nil), rec.Holds...)

		queue := make([]string, 0, len(entry.PendingWrites))
		seenWrites := make(map[string]struct{}, len(entry.PendingWrites))
		for _, writeID := range entry.PendingWrites {
			if _, duplicated := seenWrites[writeID]; duplicated {
				return fmt.Errorf("%w: duplicate pending write %q", ErrBadSnapshot, writeID)
			}
			seenWrites[writeID] = struct{}{}
			queue = append(queue, writeID)
		}

		var ticket *RecoveryTicket
		if entry.Recovery != nil {
			ticketValue := *entry.Recovery
			if ticketValue.TenantID != rec.TenantID {
				return fmt.Errorf("%w: recovery ticket tenant mismatch", ErrBadSnapshot)
			}
			if rec.State != TenantStateSuspended || len(rec.Holds) != 0 || ticketValue.Version != rec.Version {
				return fmt.Errorf("%w: inconsistent recovery ticket", ErrBadSnapshot)
			}
			ticket = &ticketValue
		}

		restored[rec.TenantID] = &tenantLedger{
			rec:    rec,
			queue:  queue,
			ticket: ticket,
		}
	}

	g.mu.Lock()
	g.tenants = restored
	g.mu.Unlock()
	return nil
}
