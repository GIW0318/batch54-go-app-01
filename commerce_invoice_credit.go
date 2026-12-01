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

const (
	defaultInvoicePrefix = "INV"
	defaultCreditPrefix  = "CN"
	snapshotFormat       = "commerce-invoice-credit/v1"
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
	mu  sync.Mutex
	cfg InvoiceConfig
	now time.Time

	drafts              map[string]*InvoiceDraft // keyed by settlement id
	invoices            map[string]*Invoice      // keyed by invoice number
	invoiceBySettlement map[string]string        // settlement id -> invoice number
	credits             map[string]*CreditNote   // keyed by credit number

	invoiceSeq    int
	creditSeq     int
	voidedNumbers []string
}

// NewCommerceInvoiceCredit builds an empty invoice book with the given prefixes.
func NewCommerceInvoiceCredit(cfg InvoiceConfig) *CommerceInvoiceCredit {
	if strings.TrimSpace(cfg.InvoicePrefix) == "" {
		cfg.InvoicePrefix = defaultInvoicePrefix
	}
	if strings.TrimSpace(cfg.CreditPrefix) == "" {
		cfg.CreditPrefix = defaultCreditPrefix
	}
	return &CommerceInvoiceCredit{
		cfg:                 cfg,
		drafts:              make(map[string]*InvoiceDraft),
		invoices:            make(map[string]*Invoice),
		invoiceBySettlement: make(map[string]string),
		credits:             make(map[string]*CreditNote),
	}
}

// Config returns the number prefixes the book was built with.
func (b *CommerceInvoiceCredit) Config() InvoiceConfig {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// SetNow moves the book clock used for issuance timestamps.
func (b *CommerceInvoiceCredit) SetNow(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now = now
}

func (b *CommerceInvoiceCredit) clock() time.Time {
	if !b.now.IsZero() {
		return b.now
	}
	return time.Now()
}

func (b *CommerceInvoiceCredit) nextInvoiceNumber() string {
	b.invoiceSeq++
	return fmt.Sprintf("%s-%04d", b.cfg.InvoicePrefix, b.invoiceSeq)
}

func (b *CommerceInvoiceCredit) nextCreditNumber() string {
	b.creditSeq++
	return fmt.Sprintf("%s-%04d", b.cfg.CreditPrefix, b.creditSeq)
}

func remaining(inv *Invoice) int64 {
	return inv.AmountCents - inv.CreditedCents
}

// CreateDraft records a new draft for one settlement.
func (b *CommerceInvoiceCredit) CreateDraft(settlementID, title string, amountCents int64) (InvoiceDraft, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if strings.TrimSpace(settlementID) == "" {
		return InvoiceDraft{}, ErrInvalidSettlement
	}
	if strings.TrimSpace(title) == "" {
		return InvoiceDraft{}, ErrInvalidTitle
	}
	if amountCents <= 0 {
		return InvoiceDraft{}, ErrInvalidAmount
	}
	if _, issued := b.invoiceBySettlement[settlementID]; issued {
		return InvoiceDraft{}, ErrAlreadyIssued
	}
	if existing, ok := b.drafts[settlementID]; ok && existing.State != DraftStateVoided {
		return InvoiceDraft{}, ErrDraftExists
	}

	draft := &InvoiceDraft{
		SettlementID: settlementID,
		Title:        title,
		AmountCents:  amountCents,
		State:        DraftStateDraft,
		UpdatedAt:    b.clock(),
	}
	b.drafts[settlementID] = draft
	return *draft, nil
}

// UpdateDraft edits a draft that has not been validated yet.
func (b *CommerceInvoiceCredit) UpdateDraft(settlementID, title string, amountCents int64) (InvoiceDraft, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	draft, ok := b.drafts[settlementID]
	if !ok {
		return InvoiceDraft{}, ErrDraftNotFound
	}
	if draft.State != DraftStateDraft {
		return InvoiceDraft{}, ErrDraftState
	}
	if strings.TrimSpace(title) == "" {
		return InvoiceDraft{}, ErrInvalidTitle
	}
	if amountCents <= 0 {
		return InvoiceDraft{}, ErrInvalidAmount
	}
	draft.Title = title
	draft.AmountCents = amountCents
	draft.UpdatedAt = b.clock()
	return *draft, nil
}

// ValidateDraft checks title and amount and marks the draft ready for issuance.
func (b *CommerceInvoiceCredit) ValidateDraft(settlementID string) (InvoiceDraft, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	draft, ok := b.drafts[settlementID]
	if !ok {
		return InvoiceDraft{}, ErrDraftNotFound
	}
	if draft.State != DraftStateDraft {
		return InvoiceDraft{}, ErrDraftState
	}
	if strings.TrimSpace(draft.Title) == "" {
		return InvoiceDraft{}, ErrInvalidTitle
	}
	if draft.AmountCents <= 0 {
		return InvoiceDraft{}, ErrInvalidAmount
	}
	draft.State = DraftStateValidated
	draft.UpdatedAt = b.clock()
	return *draft, nil
}

// IssueInvoice freezes one validated draft into an immutable blue invoice.
func (b *CommerceInvoiceCredit) IssueInvoice(settlementID string) (Invoice, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	draft, ok := b.drafts[settlementID]
	if !ok {
		return Invoice{}, ErrDraftNotFound
	}
	if draft.State != DraftStateValidated {
		return Invoice{}, ErrDraftState
	}
	if _, issued := b.invoiceBySettlement[settlementID]; issued {
		return Invoice{}, ErrAlreadyIssued
	}

	number := b.nextInvoiceNumber()
	invoice := &Invoice{
		Number:       number,
		SettlementID: settlementID,
		Title:        draft.Title,
		AmountCents:  draft.AmountCents,
		State:        InvoiceStateIssued,
		IssuedAt:     b.clock(),
	}
	b.invoices[number] = invoice
	b.invoiceBySettlement[settlementID] = number
	delete(b.drafts, settlementID)
	return *invoice, nil
}

// AmendInvoice reports that an issued invoice cannot be changed in place.
func (b *CommerceInvoiceCredit) AmendInvoice(number, title string, amountCents int64) (Invoice, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if _, ok := b.invoices[number]; !ok {
		return Invoice{}, ErrInvoiceNotFound
	}
	return Invoice{}, ErrInvoiceImmutable
}

// InvoiceByNumber returns one issued invoice by its number.
func (b *CommerceInvoiceCredit) InvoiceByNumber(number string) (Invoice, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	invoice, ok := b.invoices[number]
	if !ok {
		return Invoice{}, false
	}
	return *invoice, true
}

// InvoiceBySettlement returns the issued invoice of one settlement.
func (b *CommerceInvoiceCredit) InvoiceBySettlement(settlementID string) (Invoice, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	number, ok := b.invoiceBySettlement[settlementID]
	if !ok {
		return Invoice{}, false
	}
	invoice, ok := b.invoices[number]
	if !ok {
		return Invoice{}, false
	}
	return *invoice, true
}

// VoidDraft voids a draft that was never issued.
func (b *CommerceInvoiceCredit) VoidDraft(settlementID string) (InvoiceDraft, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if _, issued := b.invoiceBySettlement[settlementID]; issued {
		return InvoiceDraft{}, ErrAlreadyIssued
	}
	draft, ok := b.drafts[settlementID]
	if !ok {
		return InvoiceDraft{}, ErrDraftNotFound
	}
	if draft.State == DraftStateVoided {
		return InvoiceDraft{}, ErrDraftState
	}
	draft.State = DraftStateVoided
	draft.UpdatedAt = b.clock()
	return *draft, nil
}

// CreateCredit opens a red credit draft against one issued blue invoice.
func (b *CommerceInvoiceCredit) CreateCredit(invoiceNumber string, amountCents int64) (CreditNote, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	invoice, ok := b.invoices[invoiceNumber]
	if !ok {
		return CreditNote{}, ErrInvoiceNotFound
	}
	if amountCents <= 0 {
		return CreditNote{}, ErrInvalidAmount
	}
	if remaining(invoice) == 0 {
		return CreditNote{}, ErrInvoiceFullyCredited
	}
	if amountCents > remaining(invoice) {
		return CreditNote{}, ErrCreditExceedsRemaining
	}

	credit := &CreditNote{
		Number:        b.nextCreditNumber(),
		InvoiceNumber: invoiceNumber,
		AmountCents:   amountCents,
		State:         CreditStateDraft,
		CreatedAt:     b.clock(),
	}
	b.credits[credit.Number] = credit
	return *credit, nil
}

// ValidateCredit rechecks the remaining creditable amount before issuance.
func (b *CommerceInvoiceCredit) ValidateCredit(creditNumber string) (CreditNote, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	credit, ok := b.credits[creditNumber]
	if !ok {
		return CreditNote{}, ErrCreditNotFound
	}
	if credit.State != CreditStateDraft {
		return CreditNote{}, ErrCreditState
	}
	invoice, ok := b.invoices[credit.InvoiceNumber]
	if !ok {
		return CreditNote{}, ErrInvoiceNotFound
	}
	if credit.AmountCents > remaining(invoice) {
		return CreditNote{}, ErrCreditExceedsRemaining
	}
	credit.State = CreditStateValidated
	return *credit, nil
}

// IssueCredit applies a validated red credit and advances the chain state.
func (b *CommerceInvoiceCredit) IssueCredit(creditNumber string) (CreditNote, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	credit, ok := b.credits[creditNumber]
	if !ok {
		return CreditNote{}, ErrCreditNotFound
	}
	if credit.State != CreditStateValidated {
		return CreditNote{}, ErrCreditState
	}
	invoice, ok := b.invoices[credit.InvoiceNumber]
	if !ok {
		return CreditNote{}, ErrInvoiceNotFound
	}
	if credit.AmountCents > remaining(invoice) {
		return CreditNote{}, ErrCreditExceedsRemaining
	}

	credit.State = CreditStateIssued
	credit.IssuedAt = b.clock()
	invoice.CreditedCents += credit.AmountCents
	switch {
	case invoice.CreditedCents == invoice.AmountCents:
		invoice.State = InvoiceStateFullyCredited
	case invoice.CreditedCents > 0:
		invoice.State = InvoiceStatePartiallyCredited
	}
	return *credit, nil
}

// CreditChain returns the blue invoice together with its issued red credits.
func (b *CommerceInvoiceCredit) CreditChain(invoiceNumber string) (CreditChain, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	invoice, ok := b.invoices[invoiceNumber]
	if !ok {
		return CreditChain{}, ErrInvoiceNotFound
	}
	chain := CreditChain{
		Invoice:        *invoice,
		RemainingCents: remaining(invoice),
	}
	for _, credit := range b.credits {
		if credit.InvoiceNumber == invoiceNumber && credit.State == CreditStateIssued {
			chain.Credits = append(chain.Credits, *credit)
		}
	}
	sort.Slice(chain.Credits, func(i, j int) bool {
		return chain.Credits[i].Number < chain.Credits[j].Number
	})
	return chain, nil
}

type snapshotPayload struct {
	Format        string         `json:"format"`
	Config        InvoiceConfig  `json:"config"`
	Drafts        []InvoiceDraft `json:"drafts"`
	Invoices      []Invoice      `json:"invoices"`
	Credits       []CreditNote   `json:"credits"`
	InvoiceSeq    int            `json:"invoice_seq"`
	CreditSeq     int            `json:"credit_seq"`
	VoidedNumbers []string       `json:"voided_numbers"`
}

// Snapshot serialises drafts, invoices, credits and the number watermark.
func (b *CommerceInvoiceCredit) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	payload := snapshotPayload{
		Format:        snapshotFormat,
		Config:        b.cfg,
		InvoiceSeq:    b.invoiceSeq,
		CreditSeq:     b.creditSeq,
		VoidedNumbers: append([]string(nil), b.voidedNumbers...),
	}
	for _, draft := range b.drafts {
		payload.Drafts = append(payload.Drafts, *draft)
	}
	for _, invoice := range b.invoices {
		payload.Invoices = append(payload.Invoices, *invoice)
	}
	for _, credit := range b.credits {
		payload.Credits = append(payload.Credits, *credit)
	}
	return json.Marshal(payload)
}

// Restore replaces the book content with a snapshot payload.
func (b *CommerceInvoiceCredit) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Format != snapshotFormat {
		return ErrBadSnapshot
	}

	drafts := make(map[string]*InvoiceDraft, len(payload.Drafts))
	invoices := make(map[string]*Invoice, len(payload.Invoices))
	invoiceBySettlement := make(map[string]string, len(payload.Invoices))
	credits := make(map[string]*CreditNote, len(payload.Credits))

	for i := range payload.Drafts {
		draft := payload.Drafts[i]
		if strings.TrimSpace(draft.SettlementID) == "" {
			return ErrBadSnapshot
		}
		drafts[draft.SettlementID] = &draft
	}
	for i := range payload.Invoices {
		invoice := payload.Invoices[i]
		if invoice.Number == "" || invoice.AmountCents <= 0 ||
			invoice.CreditedCents < 0 || invoice.CreditedCents > invoice.AmountCents {
			return ErrBadSnapshot
		}
		if _, dup := invoices[invoice.Number]; dup {
			return ErrBadSnapshot
		}
		if _, dup := invoiceBySettlement[invoice.SettlementID]; dup {
			return ErrBadSnapshot
		}
		invoices[invoice.Number] = &invoice
		invoiceBySettlement[invoice.SettlementID] = invoice.Number
	}
	for i := range payload.Credits {
		credit := payload.Credits[i]
		if credit.Number == "" || credit.AmountCents <= 0 {
			return ErrBadSnapshot
		}
		if _, ok := invoices[credit.InvoiceNumber]; !ok {
			return ErrBadSnapshot
		}
		if _, dup := credits[credit.Number]; dup {
			return ErrBadSnapshot
		}
		credits[credit.Number] = &credit
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = payload.Config
	if strings.TrimSpace(b.cfg.InvoicePrefix) == "" {
		b.cfg.InvoicePrefix = defaultInvoicePrefix
	}
	if strings.TrimSpace(b.cfg.CreditPrefix) == "" {
		b.cfg.CreditPrefix = defaultCreditPrefix
	}
	b.drafts = drafts
	b.invoices = invoices
	b.invoiceBySettlement = invoiceBySettlement
	b.credits = credits
	b.invoiceSeq = payload.InvoiceSeq
	b.creditSeq = payload.CreditSeq
	b.voidedNumbers = append([]string(nil), payload.VoidedNumbers...)
	return nil
}
