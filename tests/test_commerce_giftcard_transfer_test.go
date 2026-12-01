package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-commerce-08"
)

func newGiftService() *impl.CommerceGiftcardTransfer {
	return impl.NewCommerceGiftcardTransfer(impl.GiftcardConfig{
		MaxCards:          20,
		MaxBalance:        100000,
		MaxTransferWindow: 24 * time.Hour,
	})
}

func commerceClock(hour, minute int) time.Time {
	return time.Date(2026, 4, 6, hour, minute, 0, 0, time.UTC)
}

func issueCard(t *testing.T, s *impl.CommerceGiftcardTransfer, id, holder string, amount int64) impl.GiftCard {
	t.Helper()
	card, err := s.IssueCard(impl.CardIssue{CardID: id, Holder: holder, Amount: amount})
	if err != nil {
		t.Fatalf("IssueCard(%q) failed: %v", id, err)
	}
	return card
}

func activateCard(t *testing.T, s *impl.CommerceGiftcardTransfer, id string) impl.GiftCard {
	t.Helper()
	card, err := s.ActivateCard(id)
	if err != nil {
		t.Fatalf("ActivateCard(%q) failed: %v", id, err)
	}
	return card
}

func activeCard(t *testing.T, s *impl.CommerceGiftcardTransfer, id, holder string, amount int64) impl.GiftCard {
	t.Helper()
	issueCard(t, s, id, holder, amount)
	return activateCard(t, s, id)
}

func mergeCards(t *testing.T, s *impl.CommerceGiftcardTransfer, mergeID, targetID string, sources []string) impl.MergeResult {
	t.Helper()
	result, err := s.MergeCards(mergeID, targetID, sources)
	if err != nil {
		t.Fatalf("MergeCards(%q) failed: %v", mergeID, err)
	}
	return result
}

func TestIssueAndActivateCard(t *testing.T) {
	s := newGiftService()
	s.SetNow(commerceClock(9, 0))

	card := issueCard(t, s, "card-a", "alice", 100)
	if card.State != impl.CardStateIssued || card.Balance != 100 || card.Holder != "alice" {
		t.Fatalf("issued card = %+v", card)
	}
	activated := activateCard(t, s, "card-a")
	if activated.State != impl.CardStateActive {
		t.Fatalf("activated state = %q, want active", activated.State)
	}
	if _, err := s.ActivateCard("card-a"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second activation error = %v, want ErrStateConflict", err)
	}
	if _, err := s.IssueCard(impl.CardIssue{CardID: "card-a", Holder: "bob", Amount: 10}); !errors.Is(err, impl.ErrCardExists) {
		t.Fatalf("duplicate card error = %v, want ErrCardExists", err)
	}
	if _, err := s.IssueCard(impl.CardIssue{CardID: "  ", Holder: "bob", Amount: 10}); !errors.Is(err, impl.ErrInvalidCard) {
		t.Fatalf("blank card error = %v, want ErrInvalidCard", err)
	}
	if _, err := s.IssueCard(impl.CardIssue{CardID: "card-b", Holder: " ", Amount: 10}); !errors.Is(err, impl.ErrInvalidCard) {
		t.Fatalf("blank holder error = %v, want ErrInvalidCard", err)
	}
	if _, err := s.IssueCard(impl.CardIssue{CardID: "card-c", Holder: "bob", Amount: -1}); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("negative amount error = %v, want ErrInvalidAmount", err)
	}
	balance, err := s.Balance("card-a")
	if err != nil {
		t.Fatalf("Balance failed: %v", err)
	}
	if balance != 100 {
		t.Fatalf("balance = %d, want 100", balance)
	}
}

func TestCardLimits(t *testing.T) {
	s := impl.NewCommerceGiftcardTransfer(impl.GiftcardConfig{MaxCards: 1, MaxBalance: 100, MaxTransferWindow: time.Hour})
	s.SetNow(commerceClock(9, 0))
	issueCard(t, s, "card-a", "alice", 100)
	if _, err := s.IssueCard(impl.CardIssue{CardID: "card-b", Holder: "bob", Amount: 10}); !errors.Is(err, impl.ErrCardLimit) {
		t.Fatalf("second card error = %v, want ErrCardLimit", err)
	}

	limited := impl.NewCommerceGiftcardTransfer(impl.GiftcardConfig{MaxCards: 5, MaxBalance: 100, MaxTransferWindow: time.Hour})
	limited.SetNow(commerceClock(9, 0))
	if _, err := limited.IssueCard(impl.CardIssue{CardID: "card-big", Holder: "alice", Amount: 150}); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("over balance limit error = %v, want ErrInvalidAmount", err)
	}
}

func TestConsumeCardRules(t *testing.T) {
	s := newGiftService()
	s.SetNow(commerceClock(9, 0))
	activeCard(t, s, "card-a", "alice", 100)
	issueCard(t, s, "card-b", "bob", 50)

	if _, err := s.ConsumeCard("card-a", "bob", 10); !errors.Is(err, impl.ErrHolderMismatch) {
		t.Fatalf("wrong holder error = %v, want ErrHolderMismatch", err)
	}
	if _, err := s.ConsumeCard("card-a", "alice", 150); !errors.Is(err, impl.ErrInsufficientBalance) {
		t.Fatalf("overspend error = %v, want ErrInsufficientBalance", err)
	}
	card, err := s.ConsumeCard("card-a", "alice", 40)
	if err != nil {
		t.Fatalf("ConsumeCard failed: %v", err)
	}
	if card.Balance != 60 {
		t.Fatalf("balance after consume = %d, want 60", card.Balance)
	}
	card, err = s.ConsumeCard("card-a", "alice", 60)
	if err != nil {
		t.Fatalf("ConsumeCard failed: %v", err)
	}
	if card.Balance != 0 {
		t.Fatalf("balance after full consume = %d, want 0", card.Balance)
	}
	if _, err := s.ConsumeCard("card-b", "bob", 10); !errors.Is(err, impl.ErrCardNotActive) {
		t.Fatalf("consume issued card error = %v, want ErrCardNotActive", err)
	}
	entries := s.Ledger("card-a")
	if len(entries) < 2 {
		t.Fatalf("card-a ledger = %+v, want at least two movements", entries)
	}
	for index := 1; index < len(entries); index++ {
		if entries[index].Seq <= entries[index-1].Seq {
			t.Fatalf("ledger sequence not increasing at index %d: %+v", index, entries)
		}
	}
	if entries[len(entries)-1].Balance != 0 {
		t.Fatalf("last ledger balance = %d, want 0", entries[len(entries)-1].Balance)
	}
}

func TestMergeMovesBalanceAndInvalidatesSources(t *testing.T) {
	s := newGiftService()
	s.SetNow(commerceClock(9, 0))
	activeCard(t, s, "card-target", "alice", 0)
	activeCard(t, s, "card-a", "bob", 60)
	activeCard(t, s, "card-b", "carol", 40)

	result := mergeCards(t, s, "merge-1", "card-target", []string{"card-a", "card-b"})
	if result.Target.Balance != 100 {
		t.Fatalf("target balance = %d, want 100", result.Target.Balance)
	}
	if result.Receipt.State != impl.MergeStateApplied || result.Receipt.Amount != 100 {
		t.Fatalf("merge receipt = %+v", result.Receipt)
	}
	cards := s.Cards()
	for _, id := range []string{"card-a", "card-b"} {
		found := false
		for _, card := range cards {
			if card.ID == id {
				found = true
				if card.State != impl.CardStateMerged || card.Balance != 0 {
					t.Fatalf("source %s after merge = %+v", id, card)
				}
			}
		}
		if !found {
			t.Fatalf("source card %s missing", id)
		}
	}
	if _, err := s.ConsumeCard("card-a", "bob", 10); !errors.Is(err, impl.ErrCardNotActive) {
		t.Fatalf("consume merged source error = %v, want ErrCardNotActive", err)
	}
	if got := len(s.Merges()); got != 1 {
		t.Fatalf("merge receipt count = %d, want 1", got)
	}
}

func TestMergeIdempotentByMergeID(t *testing.T) {
	s := newGiftService()
	s.SetNow(commerceClock(9, 0))
	activeCard(t, s, "card-target", "alice", 0)
	activeCard(t, s, "card-a", "bob", 60)
	activeCard(t, s, "card-b", "carol", 40)
	mergeCards(t, s, "merge-1", "card-target", []string{"card-a", "card-b"})
	ledgerBefore := len(s.Ledger("card-target"))

	again := mergeCards(t, s, "merge-1", "card-target", []string{"card-b", "card-a"})
	if again.Target.Balance != 100 {
		t.Fatalf("idempotent target balance = %d, want 100", again.Target.Balance)
	}
	if got := len(s.Ledger("card-target")); got != ledgerBefore {
		t.Fatalf("target ledger length = %d, want %d after idempotent merge", got, ledgerBefore)
	}
	if got := len(s.Merges()); got != 1 {
		t.Fatalf("merge receipt count = %d, want 1", got)
	}
}

func TestMergeConflictSameIDDifferentInput(t *testing.T) {
	s := newGiftService()
	s.SetNow(commerceClock(9, 0))
	activeCard(t, s, "card-target", "alice", 0)
	activeCard(t, s, "card-a", "bob", 20)
	activeCard(t, s, "card-b", "carol", 30)
	mergeCards(t, s, "merge-1", "card-target", []string{"card-a"})

	if _, err := s.MergeCards("merge-1", "card-target", []string{"card-b"}); !errors.Is(err, impl.ErrMergeConflict) {
		t.Fatalf("conflicting merge id error = %v, want ErrMergeConflict", err)
	}
	balance, err := s.Balance("card-target")
	if err != nil {
		t.Fatalf("Balance failed: %v", err)
	}
	if balance != 20 {
		t.Fatalf("target balance = %d, want 20", balance)
	}
	bBalance, err := s.Balance("card-b")
	if err != nil {
		t.Fatalf("Balance(card-b) failed: %v", err)
	}
	if bBalance != 30 {
		t.Fatalf("card-b balance = %d, want 30", bBalance)
	}
}

func TestMergeAtomicOnInvalidSource(t *testing.T) {
	s := newGiftService()
	s.SetNow(commerceClock(9, 0))
	activeCard(t, s, "card-target", "alice", 10)
	activeCard(t, s, "card-a", "bob", 20)
	issueCard(t, s, "card-b", "carol", 30)

	if _, err := s.MergeCards("merge-1", "card-target", []string{"card-a", "card-b"}); !errors.Is(err, impl.ErrInvalidSource) {
		t.Fatalf("inactive source error = %v, want ErrInvalidSource", err)
	}
	if _, err := s.MergeCards("merge-2", "card-target", []string{"card-a", "card-missing"}); !errors.Is(err, impl.ErrInvalidSource) {
		t.Fatalf("unknown source error = %v, want ErrInvalidSource", err)
	}
	balance, err := s.Balance("card-target")
	if err != nil {
		t.Fatalf("Balance failed: %v", err)
	}
	if balance != 10 {
		t.Fatalf("target balance = %d, want 10", balance)
	}
	aBalance, err := s.Balance("card-a")
	if err != nil {
		t.Fatalf("Balance(card-a) failed: %v", err)
	}
	if aBalance != 20 {
		t.Fatalf("card-a balance = %d, want 20", aBalance)
	}
}

func TestMergeRollbackWhenTargetCreditFails(t *testing.T) {
	s := impl.NewCommerceGiftcardTransfer(impl.GiftcardConfig{MaxCards: 10, MaxBalance: 100, MaxTransferWindow: time.Hour})
	s.SetNow(commerceClock(9, 0))
	activeCard(t, s, "card-target", "alice", 90)
	activeCard(t, s, "card-a", "bob", 20)
	activeCard(t, s, "card-b", "carol", 30)

	result, err := s.MergeCards("merge-1", "card-target", []string{"card-a", "card-b"})
	if !errors.Is(err, impl.ErrMergeFailed) {
		t.Fatalf("credit failure error = %v, want ErrMergeFailed", err)
	}
	if result.Receipt.State != impl.MergeStateFailed || result.Receipt.Reason == "" {
		t.Fatalf("failed merge receipt = %+v", result.Receipt)
	}
	target, err := s.Balance("card-target")
	if err != nil {
		t.Fatalf("Balance(card-target) failed: %v", err)
	}
	if target != 90 {
		t.Fatalf("target balance after rollback = %d, want 90", target)
	}
	cards := s.Cards()
	for _, want := range []struct {
		id      string
		balance int64
	}{{"card-a", 20}, {"card-b", 30}} {
		for _, card := range cards {
			if card.ID == want.id {
				if card.State != impl.CardStateActive || card.Balance != want.balance {
					t.Fatalf("source %s after rollback = %+v", want.id, card)
				}
			}
		}
	}
	if got := len(s.Merges()); got != 1 || s.Merges()[0].State != impl.MergeStateFailed {
		t.Fatalf("merge receipts = %+v, want one failed receipt", s.Merges())
	}
	if _, err := s.MergeCards("merge-1", "card-target", []string{"card-a", "card-b"}); !errors.Is(err, impl.ErrMergeFailed) {
		t.Fatalf("retry failed merge error = %v, want ErrMergeFailed", err)
	}
	if _, err := s.ConsumeCard("card-target", "alice", 40); err != nil {
		t.Fatalf("ConsumeCard failed: %v", err)
	}
	recovered := mergeCards(t, s, "merge-2", "card-target", []string{"card-a", "card-b"})
	if recovered.Target.Balance != 100 {
		t.Fatalf("target balance after recovered merge = %d, want 100", recovered.Target.Balance)
	}
}

func TestSplitConservesTotal(t *testing.T) {
	s := newGiftService()
	s.SetNow(commerceClock(9, 0))
	activeCard(t, s, "card-parent", "alice", 100)

	result, err := s.SplitCard("card-parent", "card-child", 30)
	if err != nil {
		t.Fatalf("SplitCard failed: %v", err)
	}
	if result.Parent.Balance != 70 || result.Child.Balance != 30 {
		t.Fatalf("split balances = %d/%d, want 70/30", result.Parent.Balance, result.Child.Balance)
	}
	if result.Child.State != impl.CardStateActive {
		t.Fatalf("child card = %+v", result.Child)
	}
	if result.Parent.Balance+result.Child.Balance != 100 {
		t.Fatalf("split total = %d, want 100", result.Parent.Balance+result.Child.Balance)
	}
	if _, err := s.ConsumeCard("card-child", "alice", 30); err != nil {
		t.Fatalf("ConsumeCard(child) failed: %v", err)
	}
	parentBalance, err := s.Balance("card-parent")
	if err != nil {
		t.Fatalf("Balance(parent) failed: %v", err)
	}
	if parentBalance != 70 {
		t.Fatalf("parent balance = %d, want 70", parentBalance)
	}
}

func TestSplitValidation(t *testing.T) {
	s := newGiftService()
	s.SetNow(commerceClock(9, 0))
	activeCard(t, s, "card-parent", "alice", 100)
	issueCard(t, s, "card-taken", "bob", 5)

	if _, err := s.SplitCard("card-parent", "card-kid", 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("zero split error = %v, want ErrInvalidAmount", err)
	}
	if _, err := s.SplitCard("card-parent", "card-kid", 100); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("whole balance split error = %v, want ErrInvalidAmount", err)
	}
	if _, err := s.SplitCard("card-missing", "card-kid", 10); !errors.Is(err, impl.ErrCardNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrCardNotFound", err)
	}
	if _, err := s.SplitCard("card-parent", "card-taken", 10); !errors.Is(err, impl.ErrCardExists) {
		t.Fatalf("duplicate child error = %v, want ErrCardExists", err)
	}
	balance, err := s.Balance("card-parent")
	if err != nil {
		t.Fatalf("Balance(parent) failed: %v", err)
	}
	if balance != 100 {
		t.Fatalf("parent balance = %d, want 100", balance)
	}
}

func TestCreateTransferLocksCard(t *testing.T) {
	s := newGiftService()
	s.SetNow(commerceClock(9, 0))
	activeCard(t, s, "card-a", "alice", 100)

	credential, err := s.CreateTransfer("card-a", "carol", commerceClock(10, 0))
	if err != nil {
		t.Fatalf("CreateTransfer failed: %v", err)
	}
	if credential.State != impl.TransferStateOpen || credential.CardID != "card-a" {
		t.Fatalf("credential = %+v", credential)
	}
	if credential.FromHolder != "alice" || credential.ToHolder != "carol" {
		t.Fatalf("credential holders = %q/%q", credential.FromHolder, credential.ToHolder)
	}
	if _, err := s.ConsumeCard("card-a", "alice", 10); !errors.Is(err, impl.ErrCardLocked) {
		t.Fatalf("consume locked card error = %v, want ErrCardLocked", err)
	}
	if _, err := s.CreateTransfer("card-a", "dave", commerceClock(10, 0)); !errors.Is(err, impl.ErrTransferExists) {
		t.Fatalf("second transfer error = %v, want ErrTransferExists", err)
	}
	balance, err := s.Balance("card-a")
	if err != nil {
		t.Fatalf("Balance failed: %v", err)
	}
	if balance != 100 {
		t.Fatalf("balance = %d, want 100", balance)
	}
}

func TestRedeemTransferMovesBalance(t *testing.T) {
	s := newGiftService()
	s.SetNow(commerceClock(9, 0))
	activeCard(t, s, "card-a", "alice", 100)
	credential, err := s.CreateTransfer("card-a", "carol", commerceClock(10, 0))
	if err != nil {
		t.Fatalf("CreateTransfer failed: %v", err)
	}

	result, err := s.RedeemTransfer(credential.ID)
	if err != nil {
		t.Fatalf("RedeemTransfer failed: %v", err)
	}
	if result.Credential.State != impl.TransferStateRedeemed {
		t.Fatalf("credential state = %q, want redeemed", result.Credential.State)
	}
	if result.Credential.RedeemedCardID != result.Card.ID {
		t.Fatalf("redeemed card id = %q, want %q", result.Credential.RedeemedCardID, result.Card.ID)
	}
	if result.Card.Holder != "carol" || result.Card.Balance != 100 || result.Card.State != impl.CardStateActive {
		t.Fatalf("recipient card = %+v", result.Card)
	}
	sourceBalance, err := s.Balance("card-a")
	if err != nil {
		t.Fatalf("Balance(source) failed: %v", err)
	}
	if sourceBalance != 0 {
		t.Fatalf("source balance = %d, want 0", sourceBalance)
	}
	var source impl.GiftCard
	found := false
	for _, card := range s.Cards() {
		if card.ID == "card-a" {
			source = card
			found = true
		}
	}
	if !found {
		t.Fatal("source card card-a missing after redemption")
	}
	if source.State != impl.CardStateTransferred {
		t.Fatalf("source card = %+v, want transferred", source)
	}
	if result.Card.Balance+sourceBalance != 100 {
		t.Fatalf("transfer total = %d, want 100", result.Card.Balance+sourceBalance)
	}
}

func TestRedeemTransferOnceOnly(t *testing.T) {
	s := newGiftService()
	s.SetNow(commerceClock(9, 0))
	activeCard(t, s, "card-a", "alice", 100)
	credential, err := s.CreateTransfer("card-a", "carol", commerceClock(10, 0))
	if err != nil {
		t.Fatalf("CreateTransfer failed: %v", err)
	}
	if _, err := s.RedeemTransfer(credential.ID); err != nil {
		t.Fatalf("first RedeemTransfer failed: %v", err)
	}
	if _, err := s.RedeemTransfer(credential.ID); !errors.Is(err, impl.ErrTransferClosed) {
		t.Fatalf("second RedeemTransfer error = %v, want ErrTransferClosed", err)
	}
	if got := len(s.Cards()); got != 2 {
		t.Fatalf("card count = %d, want 2", got)
	}
}

func TestCancelTransferUnlocksCard(t *testing.T) {
	s := newGiftService()
	s.SetNow(commerceClock(9, 0))
	activeCard(t, s, "card-a", "alice", 100)
	credential, err := s.CreateTransfer("card-a", "carol", commerceClock(10, 0))
	if err != nil {
		t.Fatalf("CreateTransfer failed: %v", err)
	}

	cancelled, err := s.CancelTransfer(credential.ID)
	if err != nil {
		t.Fatalf("CancelTransfer failed: %v", err)
	}
	if cancelled.State != impl.TransferStateCancelled {
		t.Fatalf("credential state = %q, want cancelled", cancelled.State)
	}
	card, err := s.ConsumeCard("card-a", "alice", 40)
	if err != nil {
		t.Fatalf("ConsumeCard after cancel failed: %v", err)
	}
	if card.Balance != 60 {
		t.Fatalf("balance after cancel and consume = %d, want 60", card.Balance)
	}
	if _, err := s.RedeemTransfer(credential.ID); !errors.Is(err, impl.ErrTransferClosed) {
		t.Fatalf("redeem cancelled credential error = %v, want ErrTransferClosed", err)
	}
}

func TestExportRestoreAndMalformedState(t *testing.T) {
	s := newGiftService()
	s.SetNow(commerceClock(9, 0))
	activeCard(t, s, "card-target", "alice", 0)
	activeCard(t, s, "card-a", "bob", 60)
	activeCard(t, s, "card-b", "carol", 40)
	mergeCards(t, s, "merge-1", "card-target", []string{"card-a", "card-b"})

	payload, err := s.ExportState()
	if err != nil {
		t.Fatalf("ExportState failed: %v", err)
	}
	restored := newGiftService()
	if err := restored.RestoreState(payload); err != nil {
		t.Fatalf("RestoreState failed: %v", err)
	}
	if got := len(restored.Cards()); got != 3 {
		t.Fatalf("restored card count = %d, want 3", got)
	}
	balance, err := restored.Balance("card-target")
	if err != nil {
		t.Fatalf("restored Balance failed: %v", err)
	}
	if balance != 100 {
		t.Fatalf("restored target balance = %d, want 100", balance)
	}
	receipts := restored.Merges()
	if len(receipts) != 1 || receipts[0].State != impl.MergeStateApplied {
		t.Fatalf("restored merge receipts = %+v", receipts)
	}

	if err := restored.RestoreState([]byte(`{"cards":`)); !errors.Is(err, impl.ErrBadStatePayload) {
		t.Fatalf("malformed restore error = %v, want ErrBadStatePayload", err)
	}
	if got := len(restored.Cards()); got != 3 {
		t.Fatalf("card count after malformed restore = %d, want 3", got)
	}
}
