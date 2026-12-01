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
	ErrInvalidCard         = errors.New("invalid card")
	ErrCardExists          = errors.New("card already exists")
	ErrCardNotFound        = errors.New("card not found")
	ErrCardNotActive       = errors.New("card is not active")
	ErrCardExpired         = errors.New("card expired")
	ErrCardLocked          = errors.New("card is locked by an open transfer")
	ErrCardLimit           = errors.New("card limit reached")
	ErrInvalidAmount       = errors.New("invalid amount")
	ErrInsufficientBalance = errors.New("insufficient balance")
	ErrInvalidSource       = errors.New("invalid merge source")
	ErrMergeConflict       = errors.New("merge id reused with different inputs")
	ErrMergeFailed         = errors.New("merge credit failed")
	ErrTransferExists      = errors.New("card already has an open transfer")
	ErrTransferNotFound    = errors.New("transfer credential not found")
	ErrTransferClosed      = errors.New("transfer credential is closed")
	ErrTransferExpired     = errors.New("transfer credential expired")
	ErrHolderMismatch      = errors.New("card holder mismatch")
	ErrStateConflict       = errors.New("state conflict")
	ErrBadStatePayload     = errors.New("malformed gift card state")
)

// Card lifecycle states.
const (
	CardStateIssued      = "issued"
	CardStateActive      = "active"
	CardStateMerged      = "merged"
	CardStateTransferred = "transferred"
	CardStateExpired     = "expired"
)

// Transfer credential states.
const (
	TransferStateOpen      = "open"
	TransferStateRedeemed  = "redeemed"
	TransferStateExpired   = "expired"
	TransferStateCancelled = "cancelled"
)

// Merge receipt states.
const (
	MergeStateApplied = "applied"
	MergeStateFailed  = "failed"
)

// GiftcardConfig carries the hard limits of one transfer service.
type GiftcardConfig struct {
	MaxCards          int
	MaxBalance        int64
	MaxTransferWindow time.Duration
}

// CardIssue is the issuance payload of one gift card.
type CardIssue struct {
	CardID    string
	Holder    string
	Amount    int64
	ExpiresAt time.Time
}

// GiftCard is the stored state of one gift card.
type GiftCard struct {
	ID         string
	Holder     string
	State      string
	Balance    int64
	ExpiresAt  time.Time
	TransferID string
	MergeID    string
	ParentID   string
}

// SplitResult is the outcome of splitting one card.
type SplitResult struct {
	Parent GiftCard
	Child  GiftCard
}

// TransferCredential is a one-shot ownership transfer credential.
type TransferCredential struct {
	ID             string
	CardID         string
	FromHolder     string
	ToHolder       string
	State          string
	ExpiresAt      time.Time
	RedeemedCardID string
}

// TransferResult is the outcome of redeeming a transfer credential.
type TransferResult struct {
	Credential TransferCredential
	Card       GiftCard
}

// MergeRecord is the receipt of one merge attempt.
type MergeRecord struct {
	MergeID   string
	TargetID  string
	SourceIDs []string
	Amount    int64
	State     string
	Reason    string
}

// MergeResult pairs the merge receipt with the target card.
type MergeResult struct {
	Receipt MergeRecord
	Target  GiftCard
}

// LedgerEntry is one balance movement on a card.
type LedgerEntry struct {
	Seq     int
	CardID  string
	Kind    string
	Amount  int64
	Balance int64
	Ref     string
}

// stateVersion is the on-disk payload schema version.
const stateVersion = 1

// persistedState is the serialised form of every durable aggregate.
type persistedState struct {
	Version     int                      `json:"version"`
	Now         time.Time                `json:"now"`
	LedgerSeq   int                      `json:"ledger_seq"`
	TransferSeq int                      `json:"transfer_seq"`
	CardSeq     int                      `json:"card_seq"`
	Cards       []GiftCard               `json:"cards"`
	Ledgers     map[string][]LedgerEntry `json:"ledgers"`
	Transfers   []TransferCredential     `json:"transfers"`
	Merges      []MergeRecord            `json:"merges"`
}

// CommerceGiftcardTransfer owns gift cards, split children and transfer credentials.
type CommerceGiftcardTransfer struct {
	mu          sync.Mutex
	cfg         GiftcardConfig
	now         time.Time
	cards       map[string]*GiftCard
	ledgers     map[string][]LedgerEntry
	transfers   map[string]*TransferCredential
	merges      map[string]*MergeRecord
	ledgerSeq   int
	transferSeq int
	cardSeq     int
}

// NewCommerceGiftcardTransfer builds an empty service with the given limits.
func NewCommerceGiftcardTransfer(cfg GiftcardConfig) *CommerceGiftcardTransfer {
	return &CommerceGiftcardTransfer{
		cfg:       cfg,
		cards:     make(map[string]*GiftCard),
		ledgers:   make(map[string][]LedgerEntry),
		transfers: make(map[string]*TransferCredential),
		merges:    make(map[string]*MergeRecord),
	}
}

// Config returns the limits the service was built with.
func (s *CommerceGiftcardTransfer) Config() GiftcardConfig {
	return s.cfg
}

// SetNow sets the service clock used by expiry checks.
func (s *CommerceGiftcardTransfer) SetNow(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

// currentTimeLocked returns the clock time; callers must hold s.mu.
func (s *CommerceGiftcardTransfer) currentTimeLocked() time.Time {
	if s.now.IsZero() {
		return time.Now()
	}
	return s.now
}

// cardIsExpired reports whether the card has reached its expiry at now.
func cardIsExpired(card *GiftCard, now time.Time) bool {
	return !card.ExpiresAt.IsZero() && !now.Before(card.ExpiresAt)
}

// isLockedLocked reports whether the card is held by an open transfer credential.
func (s *CommerceGiftcardTransfer) isLockedLocked(card *GiftCard) bool {
	if card.TransferID == "" {
		return false
	}
	cred, ok := s.transfers[card.TransferID]
	if !ok {
		return true
	}
	return cred.State == TransferStateOpen
}

// appendLedgerLocked appends one balance movement with a service-wide increasing sequence.
func (s *CommerceGiftcardTransfer) appendLedgerLocked(cardID, kind string, delta, balance int64, ref string) {
	s.ledgerSeq++
	s.ledgers[cardID] = append(s.ledgers[cardID], LedgerEntry{
		Seq:     s.ledgerSeq,
		CardID:  cardID,
		Kind:    kind,
		Amount:  delta,
		Balance: balance,
		Ref:     ref,
	})
}

// sortedIDs returns a sorted copy of ids.
func sortedIDs(ids []string) []string {
	out := append([]string(nil), ids...)
	sort.Strings(out)
	return out
}

// sameIDSet reports whether two identifier lists contain the same set of ids.
func sameIDSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	sa := sortedIDs(a)
	sb := sortedIDs(b)
	for i := range sa {
		if sa[i] != sb[i] {
			return false
		}
	}
	return true
}

// IssueCard creates an issued gift card.
func (s *CommerceGiftcardTransfer) IssueCard(issue CardIssue) (GiftCard, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(issue.CardID) == "" {
		return GiftCard{}, ErrInvalidCard
	}
	if strings.TrimSpace(issue.Holder) == "" {
		return GiftCard{}, ErrInvalidCard
	}
	if issue.Amount < 0 || issue.Amount > s.cfg.MaxBalance {
		return GiftCard{}, ErrInvalidAmount
	}
	if _, exists := s.cards[issue.CardID]; exists {
		return GiftCard{}, ErrCardExists
	}
	if len(s.cards) >= s.cfg.MaxCards {
		return GiftCard{}, ErrCardLimit
	}

	card := &GiftCard{
		ID:        issue.CardID,
		Holder:    issue.Holder,
		State:     CardStateIssued,
		Balance:   issue.Amount,
		ExpiresAt: issue.ExpiresAt,
	}
	s.cards[card.ID] = card
	s.appendLedgerLocked(card.ID, "issue", issue.Amount, issue.Amount, card.ID)
	return *card, nil
}

// ActivateCard moves an issued card into active use.
func (s *CommerceGiftcardTransfer) ActivateCard(cardID string) (GiftCard, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	card, ok := s.cards[cardID]
	if !ok {
		return GiftCard{}, ErrCardNotFound
	}
	if card.State != CardStateIssued {
		return GiftCard{}, ErrStateConflict
	}
	card.State = CardStateActive
	return *card, nil
}

// Balance returns the current balance of one card.
func (s *CommerceGiftcardTransfer) Balance(cardID string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	card, ok := s.cards[cardID]
	if !ok {
		return 0, ErrCardNotFound
	}
	return card.Balance, nil
}

// ConsumeCard spends an amount from an active, unlocked card.
func (s *CommerceGiftcardTransfer) ConsumeCard(cardID, holder string, amount int64) (GiftCard, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	card, ok := s.cards[cardID]
	if !ok {
		return GiftCard{}, ErrCardNotFound
	}
	if card.Holder != holder {
		return GiftCard{}, ErrHolderMismatch
	}
	if card.State != CardStateActive {
		return GiftCard{}, ErrCardNotActive
	}
	if s.isLockedLocked(card) {
		return GiftCard{}, ErrCardLocked
	}
	if amount <= 0 {
		return GiftCard{}, ErrInvalidAmount
	}
	if card.Balance < amount {
		return GiftCard{}, ErrInsufficientBalance
	}

	card.Balance -= amount
	s.appendLedgerLocked(card.ID, "consume", -amount, card.Balance, "")
	return *card, nil
}

// MergeCards moves every source balance into the target as one transaction.
func (s *CommerceGiftcardTransfer) MergeCards(mergeID, targetID string, sourceIDs []string) (MergeResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	canonicalSources := sortedIDs(sourceIDs)

	// Idempotency: a merge id always maps to exactly one receipt. Replaying the
	// same target and source set returns the original receipt and never posts
	// another movement; a reused id with different inputs is a conflict.
	if receipt, exists := s.merges[mergeID]; exists {
		if receipt.TargetID == targetID && sameIDSet(receipt.SourceIDs, canonicalSources) {
			result := MergeResult{Receipt: *receipt}
			if target, ok := s.cards[targetID]; ok {
				result.Target = *target
			}
			if receipt.State == MergeStateFailed {
				return result, ErrMergeFailed
			}
			return result, nil
		}
		return MergeResult{}, ErrMergeConflict
	}

	// Validation phase: nothing is mutated while checking the request.
	target, ok := s.cards[targetID]
	if !ok {
		return MergeResult{}, ErrCardNotFound
	}
	if target.State != CardStateActive {
		return MergeResult{}, ErrCardNotActive
	}
	if s.isLockedLocked(target) {
		return MergeResult{}, ErrCardLocked
	}

	now := s.currentTimeLocked()
	sources := make([]*GiftCard, 0, len(canonicalSources))
	seen := make(map[string]struct{}, len(canonicalSources))
	total := int64(0)
	for _, sourceID := range canonicalSources {
		if sourceID == targetID {
			return MergeResult{}, ErrInvalidSource
		}
		if _, duplicated := seen[sourceID]; duplicated {
			return MergeResult{}, ErrInvalidSource
		}
		seen[sourceID] = struct{}{}

		source, ok := s.cards[sourceID]
		if !ok {
			return MergeResult{}, ErrInvalidSource
		}
		if source.State != CardStateActive {
			return MergeResult{}, ErrInvalidSource
		}
		if cardIsExpired(source, now) {
			return MergeResult{}, ErrInvalidSource
		}
		sources = append(sources, source)
		total += source.Balance
	}

	// Journal snapshots let the transaction restore every source exactly when
	// the target credit cannot be committed.
	type sourceSnapshot struct {
		card      GiftCard
		ledgerLen int
	}
	snapshots := make([]sourceSnapshot, 0, len(sources))
	for _, source := range sources {
		snapshots = append(snapshots, sourceSnapshot{
			card:      *source,
			ledgerLen: len(s.ledgers[source.ID]),
		})
	}
	targetSnapshot := *target
	targetLedgerLen := len(s.ledgers[target.ID])

	// Step 1: mark every source as merged before any balance is credited.
	for _, source := range sources {
		source.State = CardStateMerged
		source.MergeID = mergeID
	}

	// Step 2: zero the sources and record the outgoing movements.
	for _, source := range sources {
		moved := source.Balance
		source.Balance = 0
		if moved != 0 {
			s.appendLedgerLocked(source.ID, "merge-out", -moved, 0, mergeID)
		}
	}

	// Step 3: credit the target. The per-card balance ceiling is the only
	// expected commit failure and triggers a full rollback.
	newTargetBalance := target.Balance + total
	creditReason := ""
	creditFailed := newTargetBalance > s.cfg.MaxBalance
	if creditFailed {
		creditReason = fmt.Sprintf(
			"target balance %d plus merged total %d exceeds per-card limit %d",
			target.Balance, total, s.cfg.MaxBalance,
		)
	} else {
		target.Balance = newTargetBalance
		s.appendLedgerLocked(target.ID, "merge-in", total, newTargetBalance, mergeID)
	}

	if creditFailed {
		// Restore all source states and balances (and drop tentative ledger
		// entries); the target was never modified on this path.
		for _, snapshot := range snapshots {
			current := s.cards[snapshot.card.ID]
			*current = snapshot.card
			if len(s.ledgers[snapshot.card.ID]) > snapshot.ledgerLen {
				s.ledgers[snapshot.card.ID] = s.ledgers[snapshot.card.ID][:snapshot.ledgerLen]
			}
		}
		*target = targetSnapshot
		if len(s.ledgers[target.ID]) > targetLedgerLen {
			s.ledgers[target.ID] = s.ledgers[target.ID][:targetLedgerLen]
		}

		receipt := &MergeRecord{
			MergeID:   mergeID,
			TargetID:  targetID,
			SourceIDs: append([]string(nil), canonicalSources...),
			Amount:    total,
			State:     MergeStateFailed,
			Reason:    creditReason,
		}
		s.merges[mergeID] = receipt
		return MergeResult{Receipt: *receipt, Target: *s.cards[targetID]}, ErrMergeFailed
	}

	// Step 4: commit the single applied receipt for this merge id.
	receipt := &MergeRecord{
		MergeID:   mergeID,
		TargetID:  targetID,
		SourceIDs: append([]string(nil), canonicalSources...),
		Amount:    total,
		State:     MergeStateApplied,
		Reason:    "",
	}
	s.merges[mergeID] = receipt
	return MergeResult{Receipt: *receipt, Target: *target}, nil
}

// SplitCard creates a child card and reduces the parent by the same amount.
func (s *CommerceGiftcardTransfer) SplitCard(cardID, childID string, amount int64) (SplitResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	parent, ok := s.cards[cardID]
	if !ok {
		return SplitResult{}, ErrCardNotFound
	}
	if parent.State != CardStateActive {
		return SplitResult{}, ErrCardNotActive
	}
	if s.isLockedLocked(parent) {
		return SplitResult{}, ErrCardLocked
	}
	if amount <= 0 || amount >= parent.Balance {
		return SplitResult{}, ErrInvalidAmount
	}
	if _, exists := s.cards[childID]; exists {
		return SplitResult{}, ErrCardExists
	}
	if len(s.cards) >= s.cfg.MaxCards {
		return SplitResult{}, ErrCardLimit
	}

	child := &GiftCard{
		ID:        childID,
		Holder:    parent.Holder,
		State:     CardStateActive,
		Balance:   amount,
		ExpiresAt: parent.ExpiresAt,
		ParentID:  parent.ID,
	}
	parent.Balance -= amount
	s.cards[childID] = child

	s.appendLedgerLocked(parent.ID, "split-out", -amount, parent.Balance, childID)
	s.appendLedgerLocked(child.ID, "split-in", amount, child.Balance, parent.ID)
	return SplitResult{Parent: *parent, Child: *child}, nil
}

// CreateTransfer locks a card and issues a one-shot transfer credential.
func (s *CommerceGiftcardTransfer) CreateTransfer(cardID, toHolder string, expiresAt time.Time) (TransferCredential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	card, ok := s.cards[cardID]
	if !ok {
		return TransferCredential{}, ErrCardNotFound
	}
	if card.State != CardStateActive {
		return TransferCredential{}, ErrCardNotActive
	}
	if strings.TrimSpace(toHolder) == "" {
		return TransferCredential{}, ErrInvalidCard
	}
	for _, credential := range s.transfers {
		if credential.CardID == cardID && credential.State == TransferStateOpen {
			return TransferCredential{}, ErrTransferExists
		}
	}
	if s.isLockedLocked(card) {
		return TransferCredential{}, ErrTransferExists
	}

	s.transferSeq++
	credential := &TransferCredential{
		ID:         fmt.Sprintf("cred-%d", s.transferSeq),
		CardID:     cardID,
		FromHolder: card.Holder,
		ToHolder:   toHolder,
		State:      TransferStateOpen,
		ExpiresAt:  expiresAt,
	}
	s.transfers[credential.ID] = credential
	card.TransferID = credential.ID
	return *credential, nil
}

// RedeemTransfer hands the locked balance to a new card owned by the recipient.
func (s *CommerceGiftcardTransfer) RedeemTransfer(credentialID string) (TransferResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	credential, ok := s.transfers[credentialID]
	if !ok {
		return TransferResult{}, ErrTransferNotFound
	}
	if credential.State != TransferStateOpen {
		return TransferResult{Credential: *credential}, ErrTransferClosed
	}

	now := s.currentTimeLocked()
	if !credential.ExpiresAt.IsZero() && !now.Before(credential.ExpiresAt) {
		// Expiry closes the credential and releases the source card so its
		// balance stays usable by the original holder.
		credential.State = TransferStateExpired
		if source, exists := s.cards[credential.CardID]; exists {
			source.TransferID = ""
		}
		return TransferResult{Credential: *credential}, ErrTransferExpired
	}

	source, ok := s.cards[credential.CardID]
	if !ok {
		return TransferResult{Credential: *credential}, ErrCardNotFound
	}

	balance := source.Balance
	s.cardSeq++
	newCardID := fmt.Sprintf("redeem-card-%d", s.cardSeq)
	for {
		if _, exists := s.cards[newCardID]; !exists {
			break
		}
		s.cardSeq++
		newCardID = fmt.Sprintf("redeem-card-%d", s.cardSeq)
	}

	recipientCard := &GiftCard{
		ID:        newCardID,
		Holder:    credential.ToHolder,
		State:     CardStateActive,
		Balance:   balance,
		ExpiresAt: source.ExpiresAt,
	}
	s.cards[newCardID] = recipientCard

	source.Balance = 0
	source.State = CardStateTransferred
	source.TransferID = ""

	s.appendLedgerLocked(source.ID, "transfer-out", -balance, 0, credential.ID)
	s.appendLedgerLocked(recipientCard.ID, "transfer-in", balance, balance, credential.ID)

	credential.State = TransferStateRedeemed
	credential.RedeemedCardID = newCardID
	return TransferResult{Credential: *credential, Card: *recipientCard}, nil
}

// CancelTransfer cancels an open credential and unlocks the source card.
func (s *CommerceGiftcardTransfer) CancelTransfer(credentialID string) (TransferCredential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	credential, ok := s.transfers[credentialID]
	if !ok {
		return TransferCredential{}, ErrTransferNotFound
	}
	if credential.State != TransferStateOpen {
		return *credential, ErrTransferClosed
	}

	credential.State = TransferStateCancelled
	if card, exists := s.cards[credential.CardID]; exists && card.TransferID == credential.ID {
		card.TransferID = ""
	}
	return *credential, nil
}

// Ledger returns the balance movements of one card in sequence order.
func (s *CommerceGiftcardTransfer) Ledger(cardID string) []LedgerEntry {
	s.mu.Lock()
	defer s.mu.Unlock()

	entries := s.ledgers[cardID]
	if len(entries) == 0 {
		return nil
	}
	out := make([]LedgerEntry, len(entries))
	copy(out, entries)
	return out
}

// Cards returns every card sorted by identifier.
func (s *CommerceGiftcardTransfer) Cards() []GiftCard {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]GiftCard, 0, len(s.cards))
	for _, card := range s.cards {
		out = append(out, *card)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Transfers returns every transfer credential sorted by identifier.
func (s *CommerceGiftcardTransfer) Transfers() []TransferCredential {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]TransferCredential, 0, len(s.transfers))
	for _, credential := range s.transfers {
		out = append(out, *credential)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Merges returns every merge receipt sorted by merge identifier.
func (s *CommerceGiftcardTransfer) Merges() []MergeRecord {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]MergeRecord, 0, len(s.merges))
	for _, receipt := range s.merges {
		record := *receipt
		record.SourceIDs = append([]string(nil), receipt.SourceIDs...)
		out = append(out, record)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].MergeID < out[j].MergeID })
	return out
}

// ExportState serialises cards, credentials, merge receipts and ledgers for recovery.
func (s *CommerceGiftcardTransfer) ExportState() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	payload := persistedState{
		Version:     stateVersion,
		Now:         s.now,
		LedgerSeq:   s.ledgerSeq,
		TransferSeq: s.transferSeq,
		CardSeq:     s.cardSeq,
		Ledgers:     make(map[string][]LedgerEntry, len(s.ledgers)),
	}
	for _, card := range s.cards {
		payload.Cards = append(payload.Cards, *card)
	}
	sort.Slice(payload.Cards, func(i, j int) bool { return payload.Cards[i].ID < payload.Cards[j].ID })

	for cardID, entries := range s.ledgers {
		copied := make([]LedgerEntry, len(entries))
		copy(copied, entries)
		payload.Ledgers[cardID] = copied
	}

	for _, credential := range s.transfers {
		payload.Transfers = append(payload.Transfers, *credential)
	}
	sort.Slice(payload.Transfers, func(i, j int) bool {
		return payload.Transfers[i].ID < payload.Transfers[j].ID
	})

	for _, receipt := range s.merges {
		record := *receipt
		record.SourceIDs = append([]string(nil), receipt.SourceIDs...)
		payload.Merges = append(payload.Merges, record)
	}
	sort.Slice(payload.Merges, func(i, j int) bool {
		return payload.Merges[i].MergeID < payload.Merges[j].MergeID
	})

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("export gift card state: %w", err)
	}
	return data, nil
}

// RestoreState replaces the service content with an exported state payload.
// The payload is fully decoded and validated before the live state is touched,
// so a corrupt payload leaves the existing cards and balances intact.
func (s *CommerceGiftcardTransfer) RestoreState(data []byte) error {
	if len(strings.TrimSpace(string(data))) == 0 {
		return fmt.Errorf("%w: empty payload", ErrBadStatePayload)
	}

	var payload persistedState
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadStatePayload, err)
	}
	if payload.Version != stateVersion {
		return fmt.Errorf("%w: unsupported payload version %d", ErrBadStatePayload, payload.Version)
	}

	cards := make(map[string]*GiftCard, len(payload.Cards))
	for index := range payload.Cards {
		card := payload.Cards[index]
		if strings.TrimSpace(card.ID) == "" {
			return fmt.Errorf("%w: card with empty id", ErrBadStatePayload)
		}
		if _, exists := cards[card.ID]; exists {
			return fmt.Errorf("%w: duplicate card id %s", ErrBadStatePayload, card.ID)
		}
		stored := card
		cards[card.ID] = &stored
	}

	ledgers := make(map[string][]LedgerEntry, len(payload.Ledgers))
	for cardID, entries := range payload.Ledgers {
		copied := make([]LedgerEntry, len(entries))
		copy(copied, entries)
		ledgers[cardID] = copied
	}

	transfers := make(map[string]*TransferCredential, len(payload.Transfers))
	for index := range payload.Transfers {
		credential := payload.Transfers[index]
		if strings.TrimSpace(credential.ID) == "" {
			return fmt.Errorf("%w: transfer with empty id", ErrBadStatePayload)
		}
		if _, exists := transfers[credential.ID]; exists {
			return fmt.Errorf("%w: duplicate transfer id %s", ErrBadStatePayload, credential.ID)
		}
		stored := credential
		transfers[credential.ID] = &stored
	}

	merges := make(map[string]*MergeRecord, len(payload.Merges))
	for index := range payload.Merges {
		receipt := payload.Merges[index]
		if strings.TrimSpace(receipt.MergeID) == "" {
			return fmt.Errorf("%w: merge receipt with empty id", ErrBadStatePayload)
		}
		if _, exists := merges[receipt.MergeID]; exists {
			return fmt.Errorf("%w: duplicate merge id %s", ErrBadStatePayload, receipt.MergeID)
		}
		receipt.SourceIDs = append([]string(nil), receipt.SourceIDs...)
		stored := receipt
		merges[receipt.MergeID] = &stored
	}

	s.mu.Lock()
	s.cards = cards
	s.ledgers = ledgers
	s.transfers = transfers
	s.merges = merges
	s.ledgerSeq = payload.LedgerSeq
	s.transferSeq = payload.TransferSeq
	s.cardSeq = payload.CardSeq
	if !payload.Now.IsZero() {
		s.now = payload.Now
	}
	s.mu.Unlock()
	return nil
}
