package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidTxn      = errors.New("invalid transaction")
	ErrTxnExists       = errors.New("transaction already registered")
	ErrTxnNotFound     = errors.New("transaction not found")
	ErrInvalidAmount   = errors.New("invalid amount")
	ErrAmountExceeded  = errors.New("amount exceeds transaction")
	ErrInvalidNotice   = errors.New("invalid notice")
	ErrCaseExists      = errors.New("chargeback case already opened")
	ErrCaseNotFound    = errors.New("chargeback case not found")
	ErrCaseLimit       = errors.New("chargeback case limit reached")
	ErrInvalidDeadline = errors.New("invalid evidence deadline")
	ErrDeadlinePassed  = errors.New("evidence deadline passed")
	ErrInvalidEvidence = errors.New("invalid evidence entry")
	ErrEvidenceExists  = errors.New("evidence entry already submitted")
	ErrEvidenceLimit   = errors.New("evidence entry limit reached")
	ErrNoEvidence      = errors.New("no evidence submitted")
	ErrCaseSealed      = errors.New("evidence package already sealed")
	ErrNotSealed       = errors.New("evidence package not sealed")
	ErrInvalidVerdict  = errors.New("invalid verdict")
	ErrCaseDecided     = errors.New("chargeback case already decided")
	ErrBadSnapshot     = errors.New("malformed chargeback snapshot")
)

// Chargeback case states.
const (
	CaseOpened     = "opened"
	CaseCollecting = "collecting"
	CaseSealed     = "sealed"
	CaseWon        = "won"
	CaseLost       = "lost"
	CaseAutoLost   = "auto_lost"
)

// Verdicts accepted by Decide.
const (
	VerdictWon  = "won"
	VerdictLost = "lost"
)

// Deadline status values returned by DeadlineStatus.
const (
	DeadlineCollecting = "collecting"
	DeadlineExpired    = "expired"
	DeadlineSealed     = "sealed"
	DeadlineDecided    = "decided"
	DeadlineAutoLost   = "auto_lost"
)

// ChargebackConfig carries the hard limits of the case ledger.
type ChargebackConfig struct {
	MaxCases    int
	MaxEvidence int
}

// Transaction is one registered payment transaction.
type Transaction struct {
	TxnID       string
	AmountCents int64
}

// ChargebackCase is one chargeback notification and its evidence state.
type ChargebackCase struct {
	NoticeID      string
	TxnID         string
	AmountCents   int64
	Deadline      time.Time
	OpenedAt      time.Time
	State         string
	Verdict       string
	EvidenceCount int
	SealedAt      time.Time
}

// EvidenceEntry is one frozen evidence item of a case.
type EvidenceEntry struct {
	EntryID    string
	NoticeID   string
	Source     string
	Digest     string
	ReceivedAt time.Time
}

// EvidenceBundle is the sealed package of one case.
type EvidenceBundle struct {
	NoticeID string
	Entries  []EvidenceEntry
	Digest   string
	SealedAt time.Time
}

type caseState struct {
	ChargebackCase
	entries  []EvidenceEntry
	entryIDs map[string]struct{}
	bundle   EvidenceBundle
	sealed   bool
}

func (c *caseState) public() ChargebackCase {
	result := c.ChargebackCase
	result.EvidenceCount = len(c.entries)
	return result
}

// CommerceChargebackEvidence owns chargeback cases and evidence packages.
type CommerceChargebackEvidence struct {
	mu    sync.Mutex
	cfg   ChargebackConfig
	now   time.Time
	txns  map[string]Transaction
	cases map[string]*caseState
}

// NewCommerceChargebackEvidence builds an empty case ledger.
func NewCommerceChargebackEvidence(cfg ChargebackConfig) *CommerceChargebackEvidence {
	return &CommerceChargebackEvidence{
		cfg:   cfg,
		now:   time.Now(),
		txns:  make(map[string]Transaction),
		cases: make(map[string]*caseState),
	}
}

// Config returns the limits the ledger was built with.
func (l *CommerceChargebackEvidence) Config() ChargebackConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// SetClock pins the server clock used when cases are opened and deadlines are judged.
func (l *CommerceChargebackEvidence) SetClock(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now = now
}

// RegisterTransaction records the transaction amount used for case caps.
func (l *CommerceChargebackEvidence) RegisterTransaction(txnID string, amountCents int64) error {
	if !hasText(txnID) {
		return ErrInvalidTxn
	}
	if amountCents <= 0 {
		return ErrInvalidAmount
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureStateLocked()

	if _, exists := l.txns[txnID]; exists {
		return ErrTxnExists
	}
	l.txns[txnID] = Transaction{TxnID: txnID, AmountCents: amountCents}
	return nil
}

// OpenCase opens the single chargeback case of one notification.
func (l *CommerceChargebackEvidence) OpenCase(noticeID, txnID string, amountCents int64, deadline time.Time) (ChargebackCase, error) {
	if !hasText(noticeID) {
		return ChargebackCase{}, ErrInvalidNotice
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.ensureStateLocked()

	if _, exists := l.cases[noticeID]; exists {
		return ChargebackCase{}, ErrCaseExists
	}
	txn, exists := l.txns[txnID]
	if !exists {
		return ChargebackCase{}, ErrTxnNotFound
	}
	if amountCents <= 0 {
		return ChargebackCase{}, ErrInvalidAmount
	}
	if !deadline.After(l.now) {
		return ChargebackCase{}, ErrInvalidDeadline
	}
	if amountCents > txn.AmountCents {
		return ChargebackCase{}, ErrAmountExceeded
	}
	if l.cfg.MaxCases <= 0 || len(l.cases) >= l.cfg.MaxCases {
		return ChargebackCase{}, ErrCaseLimit
	}

	c := &caseState{
		ChargebackCase: ChargebackCase{
			NoticeID:    noticeID,
			TxnID:       txnID,
			AmountCents: amountCents,
			Deadline:    deadline,
			OpenedAt:    l.now,
			State:       CaseOpened,
		},
		entryIDs: make(map[string]struct{}),
	}
	l.cases[noticeID] = c
	return c.public(), nil
}

// Case returns one chargeback case by notification identifier.
func (l *CommerceChargebackEvidence) Case(noticeID string) (ChargebackCase, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	c, exists := l.cases[noticeID]
	if !exists {
		return ChargebackCase{}, false
	}
	return c.public(), true
}

// SubmitEvidence adds one evidence entry to an open or collecting case.
func (l *CommerceChargebackEvidence) SubmitEvidence(noticeID, entryID, source, digest string, at time.Time) (EvidenceEntry, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	c, exists := l.cases[noticeID]
	if !exists {
		return EvidenceEntry{}, ErrCaseNotFound
	}
	if c.sealed || c.State == CaseSealed {
		return EvidenceEntry{}, ErrCaseSealed
	}
	switch c.State {
	case CaseWon, CaseLost, CaseAutoLost:
		return EvidenceEntry{}, ErrCaseDecided
	case CaseOpened, CaseCollecting:
		if !at.Before(c.Deadline) {
			return EvidenceEntry{}, ErrDeadlinePassed
		}
	default:
		return EvidenceEntry{}, ErrCaseDecided
	}
	if !hasText(entryID) || !hasText(source) || !hasText(digest) {
		return EvidenceEntry{}, ErrInvalidEvidence
	}
	if _, duplicate := c.entryIDs[entryID]; duplicate {
		return EvidenceEntry{}, ErrEvidenceExists
	}
	if l.cfg.MaxEvidence <= 0 || len(c.entries) >= l.cfg.MaxEvidence {
		return EvidenceEntry{}, ErrEvidenceLimit
	}

	entry := EvidenceEntry{
		EntryID:    entryID,
		NoticeID:   noticeID,
		Source:     source,
		Digest:     digest,
		ReceivedAt: at,
	}
	c.entries = append(c.entries, entry)
	c.entryIDs[entryID] = struct{}{}
	if c.State == CaseOpened {
		c.State = CaseCollecting
	}
	c.EvidenceCount = len(c.entries)
	return entry, nil
}

// Evidence returns a detached copy of the case evidence in receipt order.
func (l *CommerceChargebackEvidence) Evidence(noticeID string) ([]EvidenceEntry, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	c, exists := l.cases[noticeID]
	if !exists {
		return nil, ErrCaseNotFound
	}
	if c.sealed {
		return copyEntries(c.bundle.Entries), nil
	}
	return orderedCopy(c.entries), nil
}

// Seal closes the evidence package of a case before its deadline.
func (l *CommerceChargebackEvidence) Seal(noticeID string, at time.Time) (EvidenceBundle, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	c, exists := l.cases[noticeID]
	if !exists {
		return EvidenceBundle{}, ErrCaseNotFound
	}
	if c.sealed || c.State == CaseSealed {
		return EvidenceBundle{}, ErrCaseSealed
	}
	switch c.State {
	case CaseOpened, CaseCollecting:
	case CaseWon, CaseLost, CaseAutoLost:
		return EvidenceBundle{}, ErrCaseDecided
	default:
		return EvidenceBundle{}, ErrCaseDecided
	}
	if !at.Before(c.Deadline) {
		return EvidenceBundle{}, ErrDeadlinePassed
	}
	if len(c.entries) == 0 {
		return EvidenceBundle{}, ErrNoEvidence
	}

	entries := orderedCopy(c.entries)
	bundle := EvidenceBundle{
		NoticeID: noticeID,
		Entries:  entries,
		Digest:   bundleDigest(noticeID, entries),
		SealedAt: at,
	}
	c.bundle = copyBundle(bundle)
	c.sealed = true
	c.State = CaseSealed
	c.SealedAt = at
	return copyBundle(bundle), nil
}

// Decide records the issuer verdict of a sealed case.
func (l *CommerceChargebackEvidence) Decide(noticeID, verdict string, at time.Time) (ChargebackCase, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	c, exists := l.cases[noticeID]
	if !exists {
		return ChargebackCase{}, ErrCaseNotFound
	}
	if verdict != VerdictWon && verdict != VerdictLost {
		return ChargebackCase{}, ErrInvalidVerdict
	}
	switch c.State {
	case CaseWon, CaseLost, CaseAutoLost:
		return ChargebackCase{}, ErrCaseDecided
	case CaseSealed:
		c.State = verdict
		c.Verdict = verdict
		return c.public(), nil
	default:
		return ChargebackCase{}, ErrNotSealed
	}
}

// DeadlineStatus reports where a case stands against its deadline.
func (l *CommerceChargebackEvidence) DeadlineStatus(noticeID string, now time.Time) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	c, exists := l.cases[noticeID]
	if !exists {
		return "", ErrCaseNotFound
	}
	switch c.State {
	case CaseSealed:
		return DeadlineSealed, nil
	case CaseWon, CaseLost:
		return DeadlineDecided, nil
	case CaseAutoLost:
		return DeadlineAutoLost, nil
	case CaseOpened, CaseCollecting:
		if !now.Before(c.Deadline) {
			return DeadlineExpired, nil
		}
		return DeadlineCollecting, nil
	default:
		return "", ErrCaseNotFound
	}
}

// SettleOverdue auto-loses every unsealed case whose deadline has passed.
func (l *CommerceChargebackEvidence) SettleOverdue(now time.Time) ([]ChargebackCase, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	settled := make([]ChargebackCase, 0)
	for _, c := range l.cases {
		if c.State != CaseOpened && c.State != CaseCollecting {
			continue
		}
		if now.Before(c.Deadline) {
			continue
		}
		c.State = CaseAutoLost
		c.Verdict = VerdictLost
		settled = append(settled, c.public())
	}
	sort.Slice(settled, func(i, j int) bool {
		return settled[i].NoticeID < settled[j].NoticeID
	})
	return settled, nil
}

// PendingCases lists the cases still owing evidence, earliest deadline first.
func (l *CommerceChargebackEvidence) PendingCases(now time.Time) []ChargebackCase {
	l.mu.Lock()
	defer l.mu.Unlock()

	pending := make([]ChargebackCase, 0)
	for _, c := range l.cases {
		if c.State != CaseOpened && c.State != CaseCollecting {
			continue
		}
		if !now.Before(c.Deadline) {
			continue
		}
		pending = append(pending, c.public())
	}
	sort.Slice(pending, func(i, j int) bool {
		if pending[i].Deadline.Equal(pending[j].Deadline) {
			return pending[i].NoticeID < pending[j].NoticeID
		}
		return pending[i].Deadline.Before(pending[j].Deadline)
	})
	return pending
}

// DeclaredAmount returns the declared chargeback amount of one transaction.
func (l *CommerceChargebackEvidence) DeclaredAmount(txnID string) int64 {
	l.mu.Lock()
	defer l.mu.Unlock()

	var total int64
	for _, c := range l.cases {
		if c.TxnID == txnID {
			total += c.AmountCents
		}
	}
	return total
}

const (
	snapshotFormat  = "commerce-chargeback-evidence"
	snapshotVersion = 1
)

type ledgerSnapshot struct {
	Format       string           `json:"format"`
	Version      int              `json:"version"`
	Checksum     string           `json:"checksum"`
	Config       ChargebackConfig `json:"config"`
	Now          time.Time        `json:"now"`
	Transactions []Transaction    `json:"transactions"`
	Cases        []snapshotCase   `json:"cases"`
}

type snapshotCase struct {
	NoticeID      string          `json:"notice_id"`
	TxnID         string          `json:"txn_id"`
	AmountCents   int64           `json:"amount_cents"`
	Deadline      time.Time       `json:"deadline"`
	OpenedAt      time.Time       `json:"opened_at"`
	State         string          `json:"state"`
	Verdict       string          `json:"verdict,omitempty"`
	EvidenceCount int             `json:"evidence_count"`
	SealedAt      time.Time       `json:"sealed_at,omitempty"`
	BundleDigest  string          `json:"bundle_digest,omitempty"`
	Evidence      []EvidenceEntry `json:"evidence"`
}

// Snapshot serialises transactions, cases and evidence entries.
func (l *CommerceChargebackEvidence) Snapshot() ([]byte, error) {
	l.mu.Lock()
	snapshot := l.snapshotLocked()
	l.mu.Unlock()

	snapshot.Checksum = ""
	payload, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	snapshot.Checksum = hex.EncodeToString(sum[:])
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func (l *CommerceChargebackEvidence) snapshotLocked() ledgerSnapshot {
	snapshot := ledgerSnapshot{
		Format:       snapshotFormat,
		Version:      snapshotVersion,
		Config:       l.cfg,
		Now:          l.now,
		Transactions: make([]Transaction, 0, len(l.txns)),
		Cases:        make([]snapshotCase, 0, len(l.cases)),
	}

	txnIDs := make([]string, 0, len(l.txns))
	for txnID := range l.txns {
		txnIDs = append(txnIDs, txnID)
	}
	sort.Strings(txnIDs)
	for _, txnID := range txnIDs {
		snapshot.Transactions = append(snapshot.Transactions, l.txns[txnID])
	}

	noticeIDs := make([]string, 0, len(l.cases))
	for noticeID := range l.cases {
		noticeIDs = append(noticeIDs, noticeID)
	}
	sort.Strings(noticeIDs)
	for _, noticeID := range noticeIDs {
		c := l.cases[noticeID]
		sc := snapshotCase{
			NoticeID:      c.NoticeID,
			TxnID:         c.TxnID,
			AmountCents:   c.AmountCents,
			Deadline:      c.Deadline,
			OpenedAt:      c.OpenedAt,
			State:         c.State,
			Verdict:       c.Verdict,
			EvidenceCount: len(c.entries),
			SealedAt:      c.SealedAt,
			Evidence:      orderedCopy(c.entries),
		}
		if c.sealed {
			sc.BundleDigest = c.bundle.Digest
		}
		snapshot.Cases = append(snapshot.Cases, sc)
	}
	return snapshot
}

// Restore reloads a snapshot produced by Snapshot.
func (l *CommerceChargebackEvidence) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot ledgerSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Format != snapshotFormat || snapshot.Version != snapshotVersion || snapshot.Checksum == "" {
		return ErrBadSnapshot
	}
	checksum := snapshot.Checksum
	snapshot.Checksum = ""
	payload, err := json.Marshal(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(payload)
	if checksum != hex.EncodeToString(sum[:]) {
		return ErrBadSnapshot
	}

	txns, cases, err := buildRestoredState(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	l.mu.Lock()
	l.cfg = snapshot.Config
	l.now = snapshot.Now
	l.txns = txns
	l.cases = cases
	l.mu.Unlock()
	return nil
}

func buildRestoredState(snapshot ledgerSnapshot) (map[string]Transaction, map[string]*caseState, error) {
	txns := make(map[string]Transaction, len(snapshot.Transactions))
	for _, txn := range snapshot.Transactions {
		if !hasText(txn.TxnID) || txn.AmountCents <= 0 {
			return nil, nil, ErrBadSnapshot
		}
		if _, duplicate := txns[txn.TxnID]; duplicate {
			return nil, nil, ErrBadSnapshot
		}
		txns[txn.TxnID] = txn
	}

	if snapshot.Config.MaxCases <= 0 {
		if len(snapshot.Cases) > 0 {
			return nil, nil, ErrBadSnapshot
		}
	} else if len(snapshot.Cases) > snapshot.Config.MaxCases {
		return nil, nil, ErrBadSnapshot
	}

	cases := make(map[string]*caseState, len(snapshot.Cases))
	for _, sc := range snapshot.Cases {
		if !hasText(sc.NoticeID) || sc.AmountCents <= 0 || !sc.Deadline.After(sc.OpenedAt) ||
			sc.EvidenceCount != len(sc.Evidence) {
			return nil, nil, ErrBadSnapshot
		}
		if _, duplicate := cases[sc.NoticeID]; duplicate {
			return nil, nil, ErrBadSnapshot
		}
		txn, exists := txns[sc.TxnID]
		if !exists || sc.AmountCents > txn.AmountCents {
			return nil, nil, ErrBadSnapshot
		}
		if snapshot.Config.MaxEvidence <= 0 {
			if len(sc.Evidence) > 0 {
				return nil, nil, ErrBadSnapshot
			}
		} else if len(sc.Evidence) > snapshot.Config.MaxEvidence {
			return nil, nil, ErrBadSnapshot
		}

		entries := orderedCopy(sc.Evidence)
		entryIDs := make(map[string]struct{}, len(entries))
		for _, entry := range entries {
			if entry.NoticeID != sc.NoticeID || !hasText(entry.EntryID) || !hasText(entry.Source) || !hasText(entry.Digest) {
				return nil, nil, ErrBadSnapshot
			}
			if _, duplicate := entryIDs[entry.EntryID]; duplicate {
				return nil, nil, ErrBadSnapshot
			}
			entryIDs[entry.EntryID] = struct{}{}
		}

		c := &caseState{
			ChargebackCase: ChargebackCase{
				NoticeID:      sc.NoticeID,
				TxnID:         sc.TxnID,
				AmountCents:   sc.AmountCents,
				Deadline:      sc.Deadline,
				OpenedAt:      sc.OpenedAt,
				State:         sc.State,
				Verdict:       sc.Verdict,
				EvidenceCount: len(entries),
				SealedAt:      sc.SealedAt,
			},
			entries:  entries,
			entryIDs: entryIDs,
		}

		switch sc.State {
		case CaseOpened:
			if len(entries) != 0 || sc.Verdict != "" || !sc.SealedAt.IsZero() || sc.BundleDigest != "" {
				return nil, nil, ErrBadSnapshot
			}
		case CaseCollecting:
			if len(entries) == 0 || sc.Verdict != "" || !sc.SealedAt.IsZero() || sc.BundleDigest != "" {
				return nil, nil, ErrBadSnapshot
			}
		case CaseSealed:
			if len(entries) == 0 || sc.Verdict != "" || sc.BundleDigest == "" ||
				sc.BundleDigest != bundleDigest(sc.NoticeID, entries) {
				return nil, nil, ErrBadSnapshot
			}
			c.sealed = true
			c.bundle = EvidenceBundle{
				NoticeID: sc.NoticeID,
				Entries:  copyEntries(entries),
				Digest:   sc.BundleDigest,
				SealedAt: sc.SealedAt,
			}
		case CaseWon, CaseLost:
			if len(entries) == 0 || sc.Verdict != sc.State || sc.BundleDigest == "" ||
				sc.BundleDigest != bundleDigest(sc.NoticeID, entries) {
				return nil, nil, ErrBadSnapshot
			}
			c.sealed = true
			c.bundle = EvidenceBundle{
				NoticeID: sc.NoticeID,
				Entries:  copyEntries(entries),
				Digest:   sc.BundleDigest,
				SealedAt: sc.SealedAt,
			}
		case CaseAutoLost:
			if !sc.SealedAt.IsZero() || sc.BundleDigest != "" ||
				(sc.Verdict != "" && sc.Verdict != VerdictLost && sc.Verdict != CaseAutoLost) {
				return nil, nil, ErrBadSnapshot
			}
		default:
			return nil, nil, ErrBadSnapshot
		}
		cases[sc.NoticeID] = c
	}
	return txns, cases, nil
}

func hasText(value string) bool {
	return strings.TrimSpace(value) != ""
}

func (l *CommerceChargebackEvidence) ensureStateLocked() {
	if l.txns == nil {
		l.txns = make(map[string]Transaction)
	}
	if l.cases == nil {
		l.cases = make(map[string]*caseState)
	}
}

func copyEntries(entries []EvidenceEntry) []EvidenceEntry {
	out := make([]EvidenceEntry, len(entries))
	copy(out, entries)
	return out
}

func orderedCopy(entries []EvidenceEntry) []EvidenceEntry {
	out := copyEntries(entries)
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].ReceivedAt.Before(out[j].ReceivedAt)
	})
	return out
}

func copyBundle(bundle EvidenceBundle) EvidenceBundle {
	bundle.Entries = copyEntries(bundle.Entries)
	return bundle
}

func bundleDigest(noticeID string, entries []EvidenceEntry) string {
	h := sha256.New()
	write := func(value string) {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(value)))
		_, _ = h.Write(size[:])
		_, _ = h.Write([]byte(value))
	}

	write("commerce-chargeback-evidence/v1")
	write(noticeID)
	for _, entry := range entries {
		write(entry.EntryID)
		write(entry.NoticeID)
		write(entry.Source)
		write(entry.Digest)
		write(entry.ReceivedAt.UTC().Format(time.RFC3339Nano))
	}
	return hex.EncodeToString(h.Sum(nil))
}
