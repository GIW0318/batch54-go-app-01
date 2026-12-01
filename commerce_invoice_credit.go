package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidSettlement      = errors.New("invalid settlement id")
	ErrInvalidTitle           = errors.New("invalid invoice title")
	ErrInvalidAmount          = errors.New("invalid invoice amount")
	ErrDraftExists            = errors.New("invoice draft already exists")
	ErrDraftNotFound          = errors.New("invoice draft not found")
	ErrDraftState             = errors.New("invoice draft state conflict")
	ErrInvoiceNotFound        = errors.New("invoice not found")
	ErrAlreadyIssued          = errors.New("settlement already has an issued invoice")
	ErrInvoiceImmutable       = errors.New("issued invoice is immutable")
	ErrInvoiceFullyCredited   = errors.New("invoice is fully credited")
	ErrCreditNotFound         = errors.New("credit note not found")
	ErrCreditState            = errors.New("credit note state conflict")
	ErrCreditExceedsRemaining = errors.New("credit exceeds remaining amount")
	ErrBadSnapshot            = errors.New("malformed invoice snapshot")
)

// Draft states.
const (
	DraftStateDraft     = "draft"
	DraftStateValidated = "validated"
	DraftStateVoided    = "voided"
)

// Issued invoice states.
const (
	InvoiceStateIssued            = "issued"
	InvoiceStatePartiallyCredited = "partially_credited"
	InvoiceStateFullyCredited     = "fully_credited"
)

// Credit note states.
const (
	CreditStateDraft     = "draft"
	CreditStateValidated = "validated"
	CreditStateIssued    = "issued"
)

// InvoiceConfig carries the number prefixes of both document kinds.
type InvoiceConfig struct {
	InvoicePrefix string
	CreditPrefix  string
}

// InvoiceDraft is a mutable invoice request before issuance.
type InvoiceDraft struct {
	SettlementID string
	Title        string
	AmountCents  int64
	State        string
	UpdatedAt    time.Time
}

// Invoice is an issued, immutable blue invoice.
type Invoice struct {
	Number        string
	SettlementID  string
	Title         string
	AmountCents   int64
	CreditedCents int64
	State         string
	IssuedAt      time.Time
}

// CreditNote is a red invoice that references an issued blue invoice.
type CreditNote struct {
	Number        string
	InvoiceNumber string
	AmountCents   int64
	State         string
	CreatedAt     time.Time
	IssuedAt      time.Time
}

// CreditChain is the full red-credit history of one blue invoice.
type CreditChain struct {
	Invoice        Invoice
	Credits        []CreditNote
	RemainingCents int64
}

// CommerceInvoiceCredit issues invoices and red credit notes as an append-only chain.
type CommerceInvoiceCredit struct {
	cfg InvoiceConfig
	now time.Time
}

// NewCommerceInvoiceCredit builds an empty invoice book with the given prefixes.
func NewCommerceInvoiceCredit(cfg InvoiceConfig) *CommerceInvoiceCredit {
	return &CommerceInvoiceCredit{cfg: cfg}
}

// Config returns the number prefixes the book was built with.
func (b *CommerceInvoiceCredit) Config() InvoiceConfig {
	return b.cfg
}

// SetNow moves the book clock used for issuance timestamps.
func (b *CommerceInvoiceCredit) SetNow(now time.Time) {
}

// CreateDraft records a new draft for one settlement.
func (b *CommerceInvoiceCredit) CreateDraft(settlementID, title string, amountCents int64) (InvoiceDraft, error) {
	return InvoiceDraft{}, errNotImplemented
}

// UpdateDraft edits a draft that has not been validated yet.
func (b *CommerceInvoiceCredit) UpdateDraft(settlementID, title string, amountCents int64) (InvoiceDraft, error) {
	return InvoiceDraft{}, errNotImplemented
}

// ValidateDraft checks title and amount and marks the draft ready for issuance.
func (b *CommerceInvoiceCredit) ValidateDraft(settlementID string) (InvoiceDraft, error) {
	return InvoiceDraft{}, errNotImplemented
}

// IssueInvoice freezes one validated draft into an immutable blue invoice.
func (b *CommerceInvoiceCredit) IssueInvoice(settlementID string) (Invoice, error) {
	return Invoice{}, errNotImplemented
}

// AmendInvoice reports that an issued invoice cannot be changed in place.
func (b *CommerceInvoiceCredit) AmendInvoice(number, title string, amountCents int64) (Invoice, error) {
	return Invoice{}, errNotImplemented
}

// InvoiceByNumber returns one issued invoice by its number.
func (b *CommerceInvoiceCredit) InvoiceByNumber(number string) (Invoice, bool) {
	return Invoice{}, false
}

// InvoiceBySettlement returns the issued invoice of one settlement.
func (b *CommerceInvoiceCredit) InvoiceBySettlement(settlementID string) (Invoice, bool) {
	return Invoice{}, false
}

// VoidDraft voids a draft that was never issued.
func (b *CommerceInvoiceCredit) VoidDraft(settlementID string) (InvoiceDraft, error) {
	return InvoiceDraft{}, errNotImplemented
}

// CreateCredit opens a red credit draft against one issued blue invoice.
func (b *CommerceInvoiceCredit) CreateCredit(invoiceNumber string, amountCents int64) (CreditNote, error) {
	return CreditNote{}, errNotImplemented
}

// ValidateCredit rechecks the remaining creditable amount before issuance.
func (b *CommerceInvoiceCredit) ValidateCredit(creditNumber string) (CreditNote, error) {
	return CreditNote{}, errNotImplemented
}

// IssueCredit applies a validated red credit and advances the chain state.
func (b *CommerceInvoiceCredit) IssueCredit(creditNumber string) (CreditNote, error) {
	return CreditNote{}, errNotImplemented
}

// CreditChain returns the blue invoice together with its issued red credits.
func (b *CommerceInvoiceCredit) CreditChain(invoiceNumber string) (CreditChain, error) {
	return CreditChain{}, errNotImplemented
}

// Snapshot serialises drafts, invoices, credits and the number watermark.
func (b *CommerceInvoiceCredit) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the book content with a snapshot payload.
func (b *CommerceInvoiceCredit) Restore(data []byte) error {
	return errNotImplemented
}
