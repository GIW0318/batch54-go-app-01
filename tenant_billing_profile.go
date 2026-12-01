package task

import (
	"errors"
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
// tax id holds.
type TenantBillingProfile struct {
	cfg BillingConfig
	now time.Time
}

// NewTenantBillingProfile builds an empty billing profile store.
func NewTenantBillingProfile(cfg BillingConfig) *TenantBillingProfile {
	if cfg.RetentionPeriod <= 0 {
		cfg.RetentionPeriod = 30 * 24 * time.Hour
	}
	return &TenantBillingProfile{cfg: cfg}
}

// Config returns the retention configuration.
func (t *TenantBillingProfile) Config() BillingConfig {
	return t.cfg
}

// SetNow moves the store clock.
func (t *TenantBillingProfile) SetNow(now time.Time) {
	t.now = now
}

// CreateDraft creates the next immutable profile version in draft state.
func (t *TenantBillingProfile) CreateDraft(tenantID, versionID string, data BillingData) (BillingProfile, error) {
	return BillingProfile{}, errNotImplemented
}

// SubmitForVerification moves a draft to submitted and holds its tax id.
func (t *TenantBillingProfile) SubmitForVerification(tenantID, versionID string) (BillingProfile, error) {
	return BillingProfile{}, errNotImplemented
}

// RecordVerification records the verification verdict of a submitted version.
func (t *TenantBillingProfile) RecordVerification(tenantID, versionID string, approved bool, reason string) (BillingProfile, error) {
	return BillingProfile{}, errNotImplemented
}

// Activate promotes a verified version and supersedes the previous active one.
func (t *TenantBillingProfile) Activate(tenantID, versionID string) (BillingProfile, error) {
	return BillingProfile{}, errNotImplemented
}

// CurrentProfile returns the active profile version of a tenant.
func (t *TenantBillingProfile) CurrentProfile(tenantID string) (BillingProfile, bool) {
	return BillingProfile{}, false
}

// ProfileAt returns the version that was active at a given instant.
func (t *TenantBillingProfile) ProfileAt(tenantID string, at time.Time) (BillingProfile, bool) {
	return BillingProfile{}, false
}

// RetireProfile supersedes the active version and releases its tax id.
func (t *TenantBillingProfile) RetireProfile(tenantID string) (BillingProfile, error) {
	return BillingProfile{}, errNotImplemented
}

// CloseTenant closes a tenant and keeps its tax id during the retention period.
func (t *TenantBillingProfile) CloseTenant(tenantID string) (TenantClosure, error) {
	return TenantClosure{}, errNotImplemented
}

// TaxIDHolder returns the hold record of a tax id.
func (t *TenantBillingProfile) TaxIDHolder(taxID string) (TaxIDHold, bool) {
	return TaxIDHold{}, false
}

// ProfileHistory returns all versions of a tenant in creation order.
func (t *TenantBillingProfile) ProfileHistory(tenantID string) []BillingProfile {
	return nil
}

// IssueInvoice freezes the active profile data into an invoice record.
func (t *TenantBillingProfile) IssueInvoice(tenantID, invoiceID string) (InvoiceRecord, error) {
	return InvoiceRecord{}, errNotImplemented
}

// Invoice returns one issued invoice record.
func (t *TenantBillingProfile) Invoice(tenantID, invoiceID string) (InvoiceRecord, bool) {
	return InvoiceRecord{}, false
}

// ReleaseExpiredHolds releases retained tax ids whose retention window ended.
func (t *TenantBillingProfile) ReleaseExpiredHolds(now time.Time) int {
	return 0
}

// Snapshot serialises the store for recovery.
func (t *TenantBillingProfile) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the store content with a snapshot payload.
func (t *TenantBillingProfile) Restore(data []byte) error {
	return errNotImplemented
}
