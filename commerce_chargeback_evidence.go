package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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

// CommerceChargebackEvidence owns chargeback cases and evidence packages.
type CommerceChargebackEvidence struct {
	cfg ChargebackConfig
}

// NewCommerceChargebackEvidence builds an empty case ledger.
func NewCommerceChargebackEvidence(cfg ChargebackConfig) *CommerceChargebackEvidence {
	return &CommerceChargebackEvidence{cfg: cfg}
}

// Config returns the limits the ledger was built with.
func (l *CommerceChargebackEvidence) Config() ChargebackConfig {
	return l.cfg
}

// SetClock pins the server clock used when cases are opened.
func (l *CommerceChargebackEvidence) SetClock(now time.Time) {
}

// RegisterTransaction records the transaction amount used for case caps.
func (l *CommerceChargebackEvidence) RegisterTransaction(txnID string, amountCents int64) error {
	return errNotImplemented
}

// OpenCase opens the single chargeback case of one notification.
func (l *CommerceChargebackEvidence) OpenCase(noticeID, txnID string, amountCents int64, deadline time.Time) (ChargebackCase, error) {
	return ChargebackCase{}, errNotImplemented
}

// Case returns one chargeback case by notification identifier.
func (l *CommerceChargebackEvidence) Case(noticeID string) (ChargebackCase, bool) {
	return ChargebackCase{}, false
}

// SubmitEvidence adds one frozen evidence entry to a collecting case.
func (l *CommerceChargebackEvidence) SubmitEvidence(noticeID, entryID, source, digest string, at time.Time) (EvidenceEntry, error) {
	return EvidenceEntry{}, errNotImplemented
}

// Evidence returns the frozen evidence entries of a case.
func (l *CommerceChargebackEvidence) Evidence(noticeID string) ([]EvidenceEntry, error) {
	return nil, errNotImplemented
}

// Seal closes the evidence package of a case before its deadline.
func (l *CommerceChargebackEvidence) Seal(noticeID string, at time.Time) (EvidenceBundle, error) {
	return EvidenceBundle{}, errNotImplemented
}

// Decide records the issuer verdict of a sealed case.
func (l *CommerceChargebackEvidence) Decide(noticeID, verdict string, at time.Time) (ChargebackCase, error) {
	return ChargebackCase{}, errNotImplemented
}

// DeadlineStatus reports where a case stands against its deadline.
func (l *CommerceChargebackEvidence) DeadlineStatus(noticeID string, now time.Time) (string, error) {
	return "", errNotImplemented
}

// SettleOverdue auto-loses every unsealed case whose deadline has passed.
func (l *CommerceChargebackEvidence) SettleOverdue(now time.Time) ([]ChargebackCase, error) {
	return nil, errNotImplemented
}

// PendingCases lists the cases still owing evidence, earliest deadline first.
func (l *CommerceChargebackEvidence) PendingCases(now time.Time) []ChargebackCase {
	return nil
}

// DeclaredAmount returns the declared chargeback amount of one transaction.
func (l *CommerceChargebackEvidence) DeclaredAmount(txnID string) int64 {
	return 0
}

// Snapshot serialises transactions, cases and evidence entries.
func (l *CommerceChargebackEvidence) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore reloads a snapshot produced by Snapshot.
func (l *CommerceChargebackEvidence) Restore(data []byte) error {
	return errNotImplemented
}
