package task

import (
	"errors"
	"testing"

	impl "gsb/batch54-go-app-commerce-07"
)

func newInvoiceBook() *impl.CommerceInvoiceCredit {
	return impl.NewCommerceInvoiceCredit(impl.InvoiceConfig{
		InvoicePrefix: "INV",
		CreditPrefix:  "CN",
	})
}

func createDraft(t *testing.T, b *impl.CommerceInvoiceCredit, settlementID, title string, amount int64) impl.InvoiceDraft {
	t.Helper()
	draft, err := b.CreateDraft(settlementID, title, amount)
	if err != nil {
		t.Fatalf("CreateDraft(%q) failed: %v", settlementID, err)
	}
	return draft
}

func issueInvoice(t *testing.T, b *impl.CommerceInvoiceCredit, settlementID, title string, amount int64) impl.Invoice {
	t.Helper()
	createDraft(t, b, settlementID, title, amount)
	if _, err := b.ValidateDraft(settlementID); err != nil {
		t.Fatalf("ValidateDraft(%q) failed: %v", settlementID, err)
	}
	inv, err := b.IssueInvoice(settlementID)
	if err != nil {
		t.Fatalf("IssueInvoice(%q) failed: %v", settlementID, err)
	}
	return inv
}

func issueCredit(t *testing.T, b *impl.CommerceInvoiceCredit, invoiceNumber string, amount int64) impl.CreditNote {
	t.Helper()
	credit, err := b.CreateCredit(invoiceNumber, amount)
	if err != nil {
		t.Fatalf("CreateCredit(%q,%d) failed: %v", invoiceNumber, amount, err)
	}
	if _, err := b.ValidateCredit(credit.Number); err != nil {
		t.Fatalf("ValidateCredit(%q) failed: %v", credit.Number, err)
	}
	issued, err := b.IssueCredit(credit.Number)
	if err != nil {
		t.Fatalf("IssueCredit(%q) failed: %v", credit.Number, err)
	}
	return issued
}

func TestCreateDraftValidatesFields(t *testing.T) {
	b := newInvoiceBook()

	if _, err := b.CreateDraft("  ", "Acme", 1000); !errors.Is(err, impl.ErrInvalidSettlement) {
		t.Fatalf("blank settlement error = %v, want ErrInvalidSettlement", err)
	}
	if _, err := b.CreateDraft("st-1", "", 1000); !errors.Is(err, impl.ErrInvalidTitle) {
		t.Fatalf("blank title error = %v, want ErrInvalidTitle", err)
	}
	if _, err := b.CreateDraft("st-1", "Acme", 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero amount error = %v, want ErrInvalidAmount", err)
	}
	if _, err := b.CreateDraft("st-1", "Acme", -5); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("negative amount error = %v, want ErrInvalidAmount", err)
	}
	draft := createDraft(t, b, "st-1", "Acme", 10000)
	if draft.State != impl.DraftStateDraft {
		t.Fatalf("draft state = %q, want %q", draft.State, impl.DraftStateDraft)
	}
	if draft.AmountCents != 10000 || draft.Title != "Acme" {
		t.Fatalf("draft fields = %+v, want Acme/10000", draft)
	}
}

func TestCreateDraftRejectsDuplicate(t *testing.T) {
	b := newInvoiceBook()
	createDraft(t, b, "st-1", "Acme", 10000)

	if _, err := b.CreateDraft("st-1", "Other", 20000); !errors.Is(err, impl.ErrDraftExists) {
		t.Fatalf("duplicate draft error = %v, want ErrDraftExists", err)
	}
	if _, ok := b.InvoiceBySettlement("st-1"); ok {
		t.Fatal("duplicate draft unexpectedly produced an issued invoice")
	}
}

func TestUpdateDraftOnlyBeforeValidation(t *testing.T) {
	b := newInvoiceBook()
	createDraft(t, b, "st-1", "Acme", 10000)

	updated, err := b.UpdateDraft("st-1", "Acme Holdings", 12000)
	if err != nil {
		t.Fatalf("UpdateDraft failed: %v", err)
	}
	if updated.Title != "Acme Holdings" || updated.AmountCents != 12000 {
		t.Fatalf("updated draft = %+v, want Acme Holdings/12000", updated)
	}
	if _, err := b.ValidateDraft("st-1"); err != nil {
		t.Fatalf("ValidateDraft failed: %v", err)
	}
	if _, err := b.UpdateDraft("st-1", "Late Change", 9000); !errors.Is(err, impl.ErrDraftState) {
		t.Fatalf("UpdateDraft after validation error = %v, want ErrDraftState", err)
	}
	if _, err := b.UpdateDraft("st-missing", "X", 100); !errors.Is(err, impl.ErrDraftNotFound) {
		t.Fatalf("UpdateDraft unknown error = %v, want ErrDraftNotFound", err)
	}
}

func TestValidateDraftStateRules(t *testing.T) {
	b := newInvoiceBook()

	if _, err := b.ValidateDraft("st-missing"); !errors.Is(err, impl.ErrDraftNotFound) {
		t.Fatalf("ValidateDraft unknown error = %v, want ErrDraftNotFound", err)
	}
	createDraft(t, b, "st-1", "Acme", 10000)
	validated, err := b.ValidateDraft("st-1")
	if err != nil {
		t.Fatalf("ValidateDraft failed: %v", err)
	}
	if validated.State != impl.DraftStateValidated {
		t.Fatalf("validated state = %q, want %q", validated.State, impl.DraftStateValidated)
	}
	if _, err := b.ValidateDraft("st-1"); !errors.Is(err, impl.ErrDraftState) {
		t.Fatalf("second ValidateDraft error = %v, want ErrDraftState", err)
	}
}

func TestIssueRequiresValidatedDraft(t *testing.T) {
	b := newInvoiceBook()
	createDraft(t, b, "st-1", "Acme", 10000)

	if _, err := b.IssueInvoice("st-1"); !errors.Is(err, impl.ErrDraftState) {
		t.Fatalf("IssueInvoice before validation error = %v, want ErrDraftState", err)
	}
	if _, err := b.IssueInvoice("st-missing"); !errors.Is(err, impl.ErrDraftNotFound) {
		t.Fatalf("IssueInvoice unknown error = %v, want ErrDraftNotFound", err)
	}
	if _, err := b.ValidateDraft("st-1"); err != nil {
		t.Fatalf("ValidateDraft failed: %v", err)
	}
	inv, err := b.IssueInvoice("st-1")
	if err != nil {
		t.Fatalf("IssueInvoice failed: %v", err)
	}
	if inv.State != impl.InvoiceStateIssued || inv.AmountCents != 10000 {
		t.Fatalf("issued invoice = %+v, want issued 10000", inv)
	}
}

func TestIssueAssignsMonotonicNumbers(t *testing.T) {
	b := newInvoiceBook()
	first := issueInvoice(t, b, "st-1", "Acme", 10000)
	second := issueInvoice(t, b, "st-2", "Beta", 5000)

	if first.Number != "INV-0001" {
		t.Fatalf("first invoice number = %q, want INV-0001", first.Number)
	}
	if second.Number != "INV-0002" {
		t.Fatalf("second invoice number = %q, want INV-0002", second.Number)
	}
	if first.Number == second.Number {
		t.Fatal("two issued invoices share one number")
	}
	if first.Title != "Acme" || first.AmountCents != 10000 {
		t.Fatalf("first invoice fields = %+v, want frozen Acme/10000", first)
	}
}

func TestIssuedInvoiceIsImmutable(t *testing.T) {
	b := newInvoiceBook()
	inv := issueInvoice(t, b, "st-1", "Acme", 10000)

	if _, err := b.AmendInvoice(inv.Number, "Rewritten", 99000); !errors.Is(err, impl.ErrInvoiceImmutable) {
		t.Fatalf("AmendInvoice error = %v, want ErrInvoiceImmutable", err)
	}
	after, ok := b.InvoiceByNumber(inv.Number)
	if !ok {
		t.Fatal("issued invoice disappeared after amendment attempt")
	}
	if after.Title != "Acme" || after.AmountCents != 10000 {
		t.Fatalf("invoice after amendment = %+v, want Acme/10000", after)
	}
	if _, err := b.AmendInvoice("INV-9999", "X", 1); !errors.Is(err, impl.ErrInvoiceNotFound) {
		t.Fatalf("AmendInvoice unknown error = %v, want ErrInvoiceNotFound", err)
	}
}

func TestInvoiceLookupByNumberAndSettlement(t *testing.T) {
	b := newInvoiceBook()
	inv := issueInvoice(t, b, "st-1", "Acme", 10000)

	byNumber, ok := b.InvoiceByNumber(inv.Number)
	if !ok || byNumber.SettlementID != "st-1" {
		t.Fatalf("InvoiceByNumber = %+v, ok=%v; want st-1", byNumber, ok)
	}
	bySettlement, ok := b.InvoiceBySettlement("st-1")
	if !ok || bySettlement.Number != inv.Number {
		t.Fatalf("InvoiceBySettlement = %+v, ok=%v; want %s", bySettlement, ok, inv.Number)
	}
	if _, ok := b.InvoiceByNumber("INV-4040"); ok {
		t.Fatal("InvoiceByNumber(unknown) returned ok")
	}
	if _, ok := b.InvoiceBySettlement("st-unknown"); ok {
		t.Fatal("InvoiceBySettlement(unknown) returned ok")
	}
}

func TestCreditCannotExceedRemaining(t *testing.T) {
	b := newInvoiceBook()
	inv := issueInvoice(t, b, "st-1", "Acme", 10000)
	issueCredit(t, b, inv.Number, 3000)

	if _, err := b.CreateCredit(inv.Number, 8000); !errors.Is(err, impl.ErrCreditExceedsRemaining) {
		t.Fatalf("over-credit error = %v, want ErrCreditExceedsRemaining", err)
	}
	if _, err := b.CreateCredit("INV-4040", 1000); !errors.Is(err, impl.ErrInvoiceNotFound) {
		t.Fatalf("credit on unknown invoice error = %v, want ErrInvoiceNotFound", err)
	}
	if _, err := b.CreateCredit(inv.Number, 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero credit error = %v, want ErrInvalidAmount", err)
	}
	chain, err := b.CreditChain(inv.Number)
	if err != nil {
		t.Fatalf("CreditChain failed: %v", err)
	}
	if len(chain.Credits) != 1 || chain.RemainingCents != 7000 {
		t.Fatalf("chain after rejected credit = %+v, want one credit and 7000 remaining", chain)
	}
}

func TestIssueCreditAccumulatesAndPartiallyCredits(t *testing.T) {
	b := newInvoiceBook()
	inv := issueInvoice(t, b, "st-1", "Acme", 10000)

	first := issueCredit(t, b, inv.Number, 3000)
	if first.State != impl.CreditStateIssued {
		t.Fatalf("first credit state = %q, want issued", first.State)
	}
	second := issueCredit(t, b, inv.Number, 2000)
	if first.Number != "CN-0001" || second.Number != "CN-0002" {
		t.Fatalf("credit numbers = %q,%q; want CN-0001,CN-0002", first.Number, second.Number)
	}
	after, ok := b.InvoiceByNumber(inv.Number)
	if !ok {
		t.Fatal("invoice disappeared after credits")
	}
	if after.CreditedCents != 5000 {
		t.Fatalf("credited cents = %d, want 5000", after.CreditedCents)
	}
	if after.State != impl.InvoiceStatePartiallyCredited {
		t.Fatalf("invoice state = %q, want %q", after.State, impl.InvoiceStatePartiallyCredited)
	}
	chain, err := b.CreditChain(inv.Number)
	if err != nil {
		t.Fatalf("CreditChain failed: %v", err)
	}
	if len(chain.Credits) != 2 || chain.Credits[0].Number != "CN-0001" || chain.Credits[1].Number != "CN-0002" {
		t.Fatalf("credit chain = %+v, want CN-0001 then CN-0002", chain.Credits)
	}
	if chain.RemainingCents != 5000 {
		t.Fatalf("remaining = %d, want 5000", chain.RemainingCents)
	}
}

func TestFullCreditClosesInvoice(t *testing.T) {
	b := newInvoiceBook()
	inv := issueInvoice(t, b, "st-1", "Acme", 10000)
	issueCredit(t, b, inv.Number, 3000)
	final := issueCredit(t, b, inv.Number, 7000)
	if final.AmountCents != 7000 {
		t.Fatalf("final credit amount = %d, want 7000", final.AmountCents)
	}

	after, ok := b.InvoiceByNumber(inv.Number)
	if !ok {
		t.Fatal("invoice disappeared after full credit")
	}
	if after.State != impl.InvoiceStateFullyCredited {
		t.Fatalf("invoice state = %q, want fully_credited", after.State)
	}
	if after.CreditedCents != 10000 {
		t.Fatalf("credited cents = %d, want 10000", after.CreditedCents)
	}
	if _, err := b.CreateCredit(inv.Number, 1); !errors.Is(err, impl.ErrInvoiceFullyCredited) {
		t.Fatalf("credit after full error = %v, want ErrInvoiceFullyCredited", err)
	}
	chain, err := b.CreditChain(inv.Number)
	if err != nil {
		t.Fatalf("CreditChain failed: %v", err)
	}
	if chain.RemainingCents != 0 || len(chain.Credits) != 2 {
		t.Fatalf("final chain = %+v, want remaining 0 with two credits", chain)
	}
}

func TestCreditChainReportsRemaining(t *testing.T) {
	b := newInvoiceBook()
	inv := issueInvoice(t, b, "st-1", "Acme", 10000)
	issueCredit(t, b, inv.Number, 2500)

	chain, err := b.CreditChain(inv.Number)
	if err != nil {
		t.Fatalf("CreditChain failed: %v", err)
	}
	if chain.Invoice.Number != inv.Number {
		t.Fatalf("chain invoice number = %q, want %q", chain.Invoice.Number, inv.Number)
	}
	if len(chain.Credits) != 1 || chain.Credits[0].AmountCents != 2500 {
		t.Fatalf("chain credits = %+v, want one 2500 credit", chain.Credits)
	}
	if chain.RemainingCents != 7500 {
		t.Fatalf("remaining = %d, want 7500", chain.RemainingCents)
	}
	if _, err := b.CreditChain("INV-4040"); !errors.Is(err, impl.ErrInvoiceNotFound) {
		t.Fatalf("CreditChain unknown error = %v, want ErrInvoiceNotFound", err)
	}
}

func TestVoidOnlyDraft(t *testing.T) {
	b := newInvoiceBook()
	createDraft(t, b, "st-1", "Acme", 10000)
	voided, err := b.VoidDraft("st-1")
	if err != nil {
		t.Fatalf("VoidDraft failed: %v", err)
	}
	if voided.State != impl.DraftStateVoided {
		t.Fatalf("voided draft state = %q, want %q", voided.State, impl.DraftStateVoided)
	}
	if _, err := b.IssueInvoice("st-1"); !errors.Is(err, impl.ErrDraftState) {
		t.Fatalf("IssueInvoice on voided draft error = %v, want ErrDraftState", err)
	}
	replacement := createDraft(t, b, "st-1", "Acme Retry", 11000)
	if replacement.State != impl.DraftStateDraft {
		t.Fatalf("replacement draft state = %q, want draft", replacement.State)
	}
	issueInvoice(t, b, "st-2", "Beta", 5000)
	if _, err := b.VoidDraft("st-2"); !errors.Is(err, impl.ErrAlreadyIssued) {
		t.Fatalf("VoidDraft on issued settlement error = %v, want ErrAlreadyIssued", err)
	}
	if _, err := b.VoidDraft("st-missing"); !errors.Is(err, impl.ErrDraftNotFound) {
		t.Fatalf("VoidDraft unknown error = %v, want ErrDraftNotFound", err)
	}
}

func TestCreditStateRules(t *testing.T) {
	b := newInvoiceBook()
	inv := issueInvoice(t, b, "st-1", "Acme", 10000)

	credit, err := b.CreateCredit(inv.Number, 1000)
	if err != nil {
		t.Fatalf("CreateCredit failed: %v", err)
	}
	if credit.State != impl.CreditStateDraft {
		t.Fatalf("new credit state = %q, want draft", credit.State)
	}
	if _, err := b.IssueCredit(credit.Number); !errors.Is(err, impl.ErrCreditState) {
		t.Fatalf("issue before validate error = %v, want ErrCreditState", err)
	}
	if _, err := b.ValidateCredit(credit.Number); err != nil {
		t.Fatalf("ValidateCredit failed: %v", err)
	}
	if _, err := b.ValidateCredit(credit.Number); !errors.Is(err, impl.ErrCreditState) {
		t.Fatalf("second ValidateCredit error = %v, want ErrCreditState", err)
	}
	if _, err := b.IssueCredit(credit.Number); err != nil {
		t.Fatalf("IssueCredit failed: %v", err)
	}
	if _, err := b.IssueCredit(credit.Number); !errors.Is(err, impl.ErrCreditState) {
		t.Fatalf("second IssueCredit error = %v, want ErrCreditState", err)
	}
	if _, err := b.ValidateCredit("CN-4040"); !errors.Is(err, impl.ErrCreditNotFound) {
		t.Fatalf("ValidateCredit unknown error = %v, want ErrCreditNotFound", err)
	}
}

func TestSnapshotRestoreKeepsChainAndNumberWatermark(t *testing.T) {
	b := newInvoiceBook()
	inv := issueInvoice(t, b, "st-1", "Acme", 10000)
	issueCredit(t, b, inv.Number, 3000)

	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newInvoiceBook()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	chain, err := restored.CreditChain(inv.Number)
	if err != nil {
		t.Fatalf("restored CreditChain failed: %v", err)
	}
	if len(chain.Credits) != 1 || chain.RemainingCents != 7000 {
		t.Fatalf("restored chain = %+v, want one credit and 7000 remaining", chain)
	}
	next := issueInvoice(t, restored, "st-2", "Beta", 4000)
	if next.Number != "INV-0002" {
		t.Fatalf("invoice number after restore = %q, want INV-0002", next.Number)
	}
	if err := restored.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	kept, ok := restored.InvoiceByNumber(next.Number)
	if !ok || kept.State != impl.InvoiceStateIssued {
		t.Fatalf("invoice after malformed restore = %+v, ok=%v; want issued", kept, ok)
	}
}
