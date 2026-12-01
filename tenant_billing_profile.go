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
	errNotImplemented = errors.New("not implemented")

	ErrInvalidTenantID  = errors.New("invalid tenant id")
	ErrInvalidVersionID = errors.New("invalid billing profile version id")
	ErrInvalidTaxID     = errors.New("invalid tax id")
	ErrInvalidInvoiceID = errors.New("invalid invoice id")
	ErrVersionExists    = errors.New("billing profile version already exists")
	ErrVersionNotFound  = errors.New("billing profile version not found")
	ErrVersionState     = errors.New("billing profile version state conflict")
	ErrTaxIDTaken       = errors.New("tax id already held by another tenant")
	ErrNotVerified      = errors.New("billing profile version not verified")
	ErrTenantClosed     = errors.New("tenant already closed")
	ErrNoActiveProfile  = errors.New("tenant has no active billing profile")
	ErrInvoiceExists    = errors.New("invoice already issued")
	ErrBadSnapshot      = errors.New("malformed billing profile snapshot")
)

// Billing profile version states.
const (
	BillingStateDraft      = "draft"
	BillingStateSubmitted  = "submitted"
	BillingStateVerified   = "verified"
	BillingStateActive     = "active"
	BillingStateSuperseded = "superseded"
)

// Tax id hold states.
const (
	HoldStateHeld      = "held"
	HoldStateConfirmed = "confirmed"
	HoldStateRetained  = "retained"
	HoldStateReleased  = "released"
	HoldStateExpired   = "expired"
)

// snapshotFormat identifies the serialisation layout produced by Snapshot.
const snapshotFormat = "gsb/batch54-go-app-tenant-04/snapshot-v1"

// BillingConfig carries the retention period after a tenant closes.
type BillingConfig struct {
	RetentionPeriod time.Duration
}

// BillingData is the immutable invoice header of one profile version.
type BillingData struct {
	LegalName string
	TaxID     string
	Address   string
}

// BillingProfile is one immutable version of a tenant's invoice profile.
type BillingProfile struct {
	TenantID         string
	VersionID        string
	Version          int
	State            string
	Data             BillingData
	CreatedAt        time.Time
	ActivatedAt      time.Time
	SupersededAt     time.Time
	VerificationNote string
}

// TaxIDHold is the exclusive claim on one tax id.
type TaxIDHold struct {
	TaxID     string
	TenantID  string
	VersionID string
	State     string
	HeldAt    time.Time
	ReleaseAt time.Time
}

// InvoiceRecord keeps the billing snapshot taken when the invoice was issued.
type InvoiceRecord struct {
	InvoiceID string
	TenantID  string
	VersionID string
	Data      BillingData
	IssuedAt  time.Time
}

// TenantClosure records the retention window of a closed tenant.
type TenantClosure struct {
	TenantID    string
	ClosedAt    time.Time
	RetainUntil time.Time
}

// TenantBillingProfile stores immutable billing profile versions and exclusive
// tax id holds. All state transitions happen under one mutex so that the
// submit/verify/activate/retire/close sequences are atomic.
type TenantBillingProfile struct {
	cfg BillingConfig
	now time.Time
	mu  sync.Mutex

	versions map[string]*BillingProfile // tenantID + "\x00" + versionID -> version
	order    map[string][]string        // tenantID -> version IDs in creation order
	active   map[string]string          // tenantID -> current version ID
	holds    map[string]*TaxIDHold      // taxID -> exclusive hold (global unique key)
	invoices map[string]*InvoiceRecord  // tenantID + "\x00" + invoiceID -> invoice
	closures map[string]*TenantClosure  // tenantID -> closure record
}

// billingSnapshot is the serialisation envelope for Snapshot/Restore.
type billingSnapshot struct {
	Format   string              `json:"format"`
	Profiles []BillingProfile    `json:"profiles"`
	Holds    []TaxIDHold         `json:"holds"`
	Invoices []InvoiceRecord     `json:"invoices"`
	Closures []TenantClosure     `json:"closures"`
	Active   map[string]string   `json:"active"`
	Order    map[string][]string `json:"order"`
}

func versionKey(tenantID, versionID string) string {
	return tenantID + "\x00" + versionID
}

func invoiceKey(tenantID, invoiceID string) string {
	return tenantID + "\x00" + invoiceID
}

func blankText(value string) bool {
	return strings.TrimSpace(value) == ""
}

// clockNow returns the controlled clock, falling back to the wall clock when
// the store has never been given a fixed instant.
func (t *TenantBillingProfile) clockNow() time.Time {
	if t.now.IsZero() {
		return time.Now().UTC()
	}
	return t.now
}

// isClosed reports whether the tenant has a closure record.
func (t *TenantBillingProfile) isClosed(tenantID string) bool {
	_, ok := t.closures[tenantID]
	return ok
}

// holdBlocksOtherTenant reports whether a hold still prevents another tenant
// from claiming the same tax id at instant now. Released and expired holds are
// free; a retained hold is only blocking inside its hard retention window.
func holdBlocksOtherTenant(hold *TaxIDHold, tenantID string, now time.Time) bool {
	if hold == nil || hold.TenantID == tenantID {
		return false
	}
	switch hold.State {
	case HoldStateHeld, HoldStateConfirmed:
		return true
	case HoldStateRetained:
		return now.Before(hold.ReleaseAt)
	default:
		return false
	}
}

// NewTenantBillingProfile builds an empty billing profile store.
func NewTenantBillingProfile(cfg BillingConfig) *TenantBillingProfile {
	if cfg.RetentionPeriod <= 0 {
		cfg.RetentionPeriod = 30 * 24 * time.Hour
	}
	return &TenantBillingProfile{
		cfg:      cfg,
		versions: make(map[string]*BillingProfile),
		order:    make(map[string][]string),
		active:   make(map[string]string),
		holds:    make(map[string]*TaxIDHold),
		invoices: make(map[string]*InvoiceRecord),
		closures: make(map[string]*TenantClosure),
	}
}

// Config returns the retention configuration.
func (t *TenantBillingProfile) Config() BillingConfig {
	return t.cfg
}

// SetNow moves the store clock.
func (t *TenantBillingProfile) SetNow(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.now = now
}

// CreateDraft creates the next immutable profile version in draft state.
func (t *TenantBillingProfile) CreateDraft(tenantID, versionID string, data BillingData) (BillingProfile, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if blankText(tenantID) {
		return BillingProfile{}, ErrInvalidTenantID
	}
	if blankText(versionID) {
		return BillingProfile{}, ErrInvalidVersionID
	}
	if blankText(data.TaxID) {
		return BillingProfile{}, ErrInvalidTaxID
	}
	if t.isClosed(tenantID) {
		return BillingProfile{}, ErrTenantClosed
	}

	key := versionKey(tenantID, versionID)
	if _, exists := t.versions[key]; exists {
		return BillingProfile{}, ErrVersionExists
	}

	profile := &BillingProfile{
		TenantID:  tenantID,
		VersionID: versionID,
		Version:   len(t.order[tenantID]) + 1,
		State:     BillingStateDraft,
		Data:      data,
		CreatedAt: t.clockNow(),
	}
	t.versions[key] = profile
	t.order[tenantID] = append(t.order[tenantID], versionID)
	return *profile, nil
}

// SubmitForVerification moves a draft to submitted and holds its tax id.
func (t *TenantBillingProfile) SubmitForVerification(tenantID, versionID string) (BillingProfile, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.isClosed(tenantID) {
		return BillingProfile{}, ErrTenantClosed
	}
	profile, ok := t.versions[versionKey(tenantID, versionID)]
	if !ok {
		return BillingProfile{}, ErrVersionNotFound
	}
	if profile.State != BillingStateDraft {
		return BillingProfile{}, ErrVersionState
	}

	now := t.clockNow()
	taxID := profile.Data.TaxID
	if hold := t.holds[taxID]; hold != nil {
		if hold.State == HoldStateRetained && !now.Before(hold.ReleaseAt) {
			// The hard retention window has elapsed; the sweep normally marks
			// this expired, but allow the claim path to settle it lazily.
			hold.State = HoldStateExpired
		}
		if holdBlocksOtherTenant(hold, tenantID, now) {
			return BillingProfile{}, ErrTaxIDTaken
		}
	}

	// Atomically move the version to submitted and establish the global hold.
	profile.State = BillingStateSubmitted
	hold, exists := t.holds[taxID]
	if !exists || hold.State == HoldStateReleased || hold.State == HoldStateExpired {
		t.holds[taxID] = &TaxIDHold{
			TaxID:     taxID,
			TenantID:  tenantID,
			VersionID: versionID,
			State:     HoldStateHeld,
			HeldAt:    now,
		}
	} else {
		// The tax id is already claimed by the same tenant (for example a new
		// version reusing the same tax number): attach the placeholder to this
		// submission and keep the claim exclusive to the tenant.
		hold.TaxID = taxID
		hold.TenantID = tenantID
		hold.VersionID = versionID
		hold.State = HoldStateHeld
		hold.HeldAt = now
		hold.ReleaseAt = time.Time{}
	}
	return *profile, nil
}

// RecordVerification records the verification verdict of a submitted version.
func (t *TenantBillingProfile) RecordVerification(tenantID, versionID string, approved bool, reason string) (BillingProfile, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.isClosed(tenantID) {
		return BillingProfile{}, ErrTenantClosed
	}
	profile, ok := t.versions[versionKey(tenantID, versionID)]
	if !ok {
		return BillingProfile{}, ErrVersionNotFound
	}
	if profile.State != BillingStateSubmitted {
		return BillingProfile{}, ErrVersionState
	}

	now := t.clockNow()
	profile.VerificationNote = reason
	hold := t.holds[profile.Data.TaxID]

	if approved {
		profile.State = BillingStateVerified
		if hold != nil {
			hold.TenantID = tenantID
			hold.VersionID = versionID
			hold.State = HoldStateConfirmed
		}
	} else {
		profile.State = BillingStateDraft
		if hold != nil {
			hold.State = HoldStateReleased
			hold.ReleaseAt = now
		}
	}
	return *profile, nil
}

// Activate promotes a verified version and supersedes the previous active one.
func (t *TenantBillingProfile) Activate(tenantID, versionID string) (BillingProfile, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.isClosed(tenantID) {
		return BillingProfile{}, ErrTenantClosed
	}
	profile, ok := t.versions[versionKey(tenantID, versionID)]
	if !ok {
		return BillingProfile{}, ErrVersionNotFound
	}
	if profile.State != BillingStateVerified {
		return BillingProfile{}, ErrNotVerified
	}

	now := t.clockNow()
	previousID := t.active[tenantID]
	var previous *BillingProfile
	if previousID != "" && previousID != versionID {
		previous = t.versions[versionKey(tenantID, previousID)]
	}

	// The activation is the single replacement entry for the current version.
	profile.State = BillingStateActive
	profile.ActivatedAt = now
	t.active[tenantID] = versionID

	if previous != nil {
		previous.State = BillingStateSuperseded
		previous.SupersededAt = now

		oldTaxID := previous.Data.TaxID
		newTaxID := profile.Data.TaxID
		if oldTaxID == newTaxID {
			// Same tax number: the global placeholder is transferred to the
			// new version instead of being released and re-created.
			if hold := t.holds[oldTaxID]; hold != nil {
				hold.TenantID = tenantID
				hold.VersionID = versionID
				hold.State = HoldStateConfirmed
				hold.ReleaseAt = time.Time{}
			}
		} else {
			if hold := t.holds[oldTaxID]; hold != nil &&
				hold.State != HoldStateReleased && hold.State != HoldStateExpired {
				hold.State = HoldStateReleased
				hold.ReleaseAt = now
			}
			if hold := t.holds[newTaxID]; hold != nil {
				hold.TenantID = tenantID
				hold.VersionID = versionID
				hold.State = HoldStateConfirmed
			}
		}
	} else if hold := t.holds[profile.Data.TaxID]; hold != nil {
		hold.TenantID = tenantID
		hold.VersionID = versionID
		hold.State = HoldStateConfirmed
	}

	return *profile, nil
}

// CurrentProfile returns the active profile version of a tenant.
func (t *TenantBillingProfile) CurrentProfile(tenantID string) (BillingProfile, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	versionID := t.active[tenantID]
	if versionID == "" {
		return BillingProfile{}, false
	}
	profile, ok := t.versions[versionKey(tenantID, versionID)]
	if !ok {
		return BillingProfile{}, false
	}
	return *profile, true
}

// ProfileAt returns the version that had been activated by the given instant.
// Only activated versions participate; the latest activation at or before at
// wins, so a version is never visible before its activation moment.
func (t *TenantBillingProfile) ProfileAt(tenantID string, at time.Time) (BillingProfile, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	var best *BillingProfile
	for _, versionID := range t.order[tenantID] {
		profile, ok := t.versions[versionKey(tenantID, versionID)]
		if !ok || profile.ActivatedAt.IsZero() || profile.ActivatedAt.After(at) {
			continue
		}
		if best == nil || profile.ActivatedAt.After(best.ActivatedAt) ||
			(profile.ActivatedAt.Equal(best.ActivatedAt) && profile.Version > best.Version) {
			best = profile
		}
	}
	if best == nil {
		return BillingProfile{}, false
	}
	return *best, true
}

// RetireProfile supersedes the active version and releases its tax id.
func (t *TenantBillingProfile) RetireProfile(tenantID string) (BillingProfile, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.isClosed(tenantID) {
		return BillingProfile{}, ErrTenantClosed
	}
	versionID := t.active[tenantID]
	if versionID == "" {
		return BillingProfile{}, ErrNoActiveProfile
	}
	profile, ok := t.versions[versionKey(tenantID, versionID)]
	if !ok {
		return BillingProfile{}, ErrNoActiveProfile
	}

	now := t.clockNow()
	profile.State = BillingStateSuperseded
	profile.SupersededAt = now
	delete(t.active, tenantID)

	if hold := t.holds[profile.Data.TaxID]; hold != nil && hold.TenantID == tenantID {
		hold.State = HoldStateReleased
		hold.ReleaseAt = now
	}
	return *profile, nil
}

// CloseTenant closes a tenant and keeps its tax ids during the retention period.
func (t *TenantBillingProfile) CloseTenant(tenantID string) (TenantClosure, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if blankText(tenantID) {
		return TenantClosure{}, ErrInvalidTenantID
	}
	if t.isClosed(tenantID) {
		return TenantClosure{}, ErrTenantClosed
	}

	now := t.clockNow()
	closure := &TenantClosure{
		TenantID:    tenantID,
		ClosedAt:    now,
		RetainUntil: now.Add(t.cfg.RetentionPeriod),
	}
	t.closures[tenantID] = closure

	// Every live claim of the closing tenant enters the hard retention window.
	for _, hold := range t.holds {
		if hold.TenantID != tenantID {
			continue
		}
		if hold.State == HoldStateHeld || hold.State == HoldStateConfirmed {
			hold.State = HoldStateRetained
			hold.ReleaseAt = closure.RetainUntil
		}
	}
	return *closure, nil
}

// TaxIDHolder returns the hold record of a tax id.
func (t *TenantBillingProfile) TaxIDHolder(taxID string) (TaxIDHold, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	hold, ok := t.holds[taxID]
	if !ok {
		return TaxIDHold{}, false
	}
	return *hold, true
}

// ProfileHistory returns all versions of a tenant in creation order.
func (t *TenantBillingProfile) ProfileHistory(tenantID string) []BillingProfile {
	t.mu.Lock()
	defer t.mu.Unlock()

	versionIDs := t.order[tenantID]
	history := make([]BillingProfile, 0, len(versionIDs))
	for _, versionID := range versionIDs {
		if profile, ok := t.versions[versionKey(tenantID, versionID)]; ok {
			history = append(history, *profile)
		}
	}
	return history
}

// IssueInvoice freezes the active profile data into an invoice record.
func (t *TenantBillingProfile) IssueInvoice(tenantID, invoiceID string) (InvoiceRecord, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if blankText(invoiceID) {
		return InvoiceRecord{}, ErrInvalidInvoiceID
	}
	invoiceKeyID := invoiceKey(tenantID, invoiceID)
	if _, exists := t.invoices[invoiceKeyID]; exists {
		return InvoiceRecord{}, ErrInvoiceExists
	}

	versionID := t.active[tenantID]
	if versionID == "" {
		return InvoiceRecord{}, ErrNoActiveProfile
	}
	profile, ok := t.versions[versionKey(tenantID, versionID)]
	if !ok {
		return InvoiceRecord{}, ErrNoActiveProfile
	}

	record := &InvoiceRecord{
		InvoiceID: invoiceID,
		TenantID:  tenantID,
		VersionID: profile.VersionID,
		Data:      profile.Data, // value copy: the invoice keeps the issuing snapshot
		IssuedAt:  t.clockNow(),
	}
	t.invoices[invoiceKeyID] = record
	return *record, nil
}

// Invoice returns one issued invoice record.
func (t *TenantBillingProfile) Invoice(tenantID, invoiceID string) (InvoiceRecord, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	record, ok := t.invoices[invoiceKey(tenantID, invoiceID)]
	if !ok {
		return InvoiceRecord{}, false
	}
	return *record, true
}

// ReleaseExpiredHolds moves retained tax ids whose retention window ended to
// the expired state and returns how many holds were settled.
func (t *TenantBillingProfile) ReleaseExpiredHolds(now time.Time) int {
	t.mu.Lock()
	defer t.mu.Unlock()

	expired := 0
	for _, hold := range t.holds {
		if hold.State != HoldStateRetained {
			continue
		}
		if hold.ReleaseAt.IsZero() || now.Before(hold.ReleaseAt) {
			continue
		}
		hold.State = HoldStateExpired
		expired++
	}
	return expired
}

// Snapshot serialises the store for recovery.
func (t *TenantBillingProfile) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	snapshot := billingSnapshot{
		Format:   snapshotFormat,
		Profiles: make([]BillingProfile, 0, len(t.versions)),
		Holds:    make([]TaxIDHold, 0, len(t.holds)),
		Invoices: make([]InvoiceRecord, 0, len(t.invoices)),
		Closures: make([]TenantClosure, 0, len(t.closures)),
		Active:   make(map[string]string, len(t.active)),
		Order:    make(map[string][]string, len(t.order)),
	}
	for _, profile := range t.versions {
		snapshot.Profiles = append(snapshot.Profiles, *profile)
	}
	for _, hold := range t.holds {
		snapshot.Holds = append(snapshot.Holds, *hold)
	}
	for _, record := range t.invoices {
		snapshot.Invoices = append(snapshot.Invoices, *record)
	}
	for _, closure := range t.closures {
		snapshot.Closures = append(snapshot.Closures, *closure)
	}
	for tenantID, versionID := range t.active {
		snapshot.Active[tenantID] = versionID
	}
	for tenantID, versionIDs := range t.order {
		copied := make([]string, len(versionIDs))
		copy(copied, versionIDs)
		snapshot.Order[tenantID] = copied
	}

	sort.Slice(snapshot.Profiles, func(i, j int) bool {
		if snapshot.Profiles[i].TenantID != snapshot.Profiles[j].TenantID {
			return snapshot.Profiles[i].TenantID < snapshot.Profiles[j].TenantID
		}
		return snapshot.Profiles[i].Version < snapshot.Profiles[j].Version
	})
	sort.Slice(snapshot.Holds, func(i, j int) bool {
		return snapshot.Holds[i].TaxID < snapshot.Holds[j].TaxID
	})
	sort.Slice(snapshot.Invoices, func(i, j int) bool {
		if snapshot.Invoices[i].TenantID != snapshot.Invoices[j].TenantID {
			return snapshot.Invoices[i].TenantID < snapshot.Invoices[j].TenantID
		}
		return snapshot.Invoices[i].InvoiceID < snapshot.Invoices[j].InvoiceID
	})
	sort.Slice(snapshot.Closures, func(i, j int) bool {
		return snapshot.Closures[i].TenantID < snapshot.Closures[j].TenantID
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the store content with a snapshot payload. The payload is
// fully decoded and validated into fresh state first; any failure leaves the
// current store untouched.
func (t *TenantBillingProfile) Restore(data []byte) error {
	var snapshot billingSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if snapshot.Format != snapshotFormat {
		return fmt.Errorf("%w: unknown snapshot format", ErrBadSnapshot)
	}

	versions := make(map[string]*BillingProfile, len(snapshot.Profiles))
	for index := range snapshot.Profiles {
		profile := snapshot.Profiles[index]
		if blankText(profile.TenantID) || blankText(profile.VersionID) {
			return fmt.Errorf("%w: profile missing identity", ErrBadSnapshot)
		}
		key := versionKey(profile.TenantID, profile.VersionID)
		if _, exists := versions[key]; exists {
			return fmt.Errorf("%w: duplicate profile %s", ErrBadSnapshot, key)
		}
		copied := profile
		versions[key] = &copied
	}

	holds := make(map[string]*TaxIDHold, len(snapshot.Holds))
	for index := range snapshot.Holds {
		hold := snapshot.Holds[index]
		if blankText(hold.TaxID) || blankText(hold.TenantID) || blankText(hold.VersionID) {
			return fmt.Errorf("%w: hold missing identity", ErrBadSnapshot)
		}
		if _, exists := holds[hold.TaxID]; exists {
			return fmt.Errorf("%w: duplicate hold %s", ErrBadSnapshot, hold.TaxID)
		}
		copied := hold
		holds[hold.TaxID] = &copied
	}

	invoices := make(map[string]*InvoiceRecord, len(snapshot.Invoices))
	for index := range snapshot.Invoices {
		record := snapshot.Invoices[index]
		if blankText(record.InvoiceID) || blankText(record.TenantID) {
			return fmt.Errorf("%w: invoice missing identity", ErrBadSnapshot)
		}
		key := invoiceKey(record.TenantID, record.InvoiceID)
		if _, exists := invoices[key]; exists {
			return fmt.Errorf("%w: duplicate invoice %s", ErrBadSnapshot, key)
		}
		copied := record
		invoices[key] = &copied
	}

	closures := make(map[string]*TenantClosure, len(snapshot.Closures))
	for index := range snapshot.Closures {
		closure := snapshot.Closures[index]
		if blankText(closure.TenantID) {
			return fmt.Errorf("%w: closure missing tenant", ErrBadSnapshot)
		}
		if _, exists := closures[closure.TenantID]; exists {
			return fmt.Errorf("%w: duplicate closure %s", ErrBadSnapshot, closure.TenantID)
		}
		copied := closure
		closures[closure.TenantID] = &copied
	}

	order := make(map[string][]string, len(snapshot.Order))
	for tenantID, versionIDs := range snapshot.Order {
		if blankText(tenantID) {
			return fmt.Errorf("%w: order missing tenant", ErrBadSnapshot)
		}
		copied := make([]string, len(versionIDs))
		copy(copied, versionIDs)
		for _, versionID := range copied {
			if _, ok := versions[versionKey(tenantID, versionID)]; !ok {
				return fmt.Errorf("%w: order references missing version", ErrBadSnapshot)
			}
		}
		order[tenantID] = copied
	}
	for _, profile := range snapshot.Profiles {
		listed := false
		for _, versionID := range order[profile.TenantID] {
			if versionID == profile.VersionID {
				listed = true
				break
			}
		}
		if !listed {
			order[profile.TenantID] = append(order[profile.TenantID], profile.VersionID)
		}
	}

	active := make(map[string]string, len(snapshot.Active))
	for tenantID, versionID := range snapshot.Active {
		if _, ok := versions[versionKey(tenantID, versionID)]; !ok {
			return fmt.Errorf("%w: active references missing version", ErrBadSnapshot)
		}
		active[tenantID] = versionID
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.versions = versions
	t.order = order
	t.active = active
	t.holds = holds
	t.invoices = invoices
	t.closures = closures
	return nil
}
