package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidKey       = errors.New("invalid config key")
	ErrInvalidValue     = errors.New("invalid candidate value")
	ErrInvalidSubmitter = errors.New("invalid submitter")
	ErrApprovalNotFound = errors.New("change approval not found")
	ErrNotSubmitter     = errors.New("only the submitter may edit the draft")
	ErrStateConflict    = errors.New("change approval state conflict")
	ErrSelfApproval     = errors.New("submitter cannot approve the same change")
	ErrPendingLimit     = errors.New("pending approval limit reached")
	ErrBaselineDrift    = errors.New("baseline revision moved since approval")
	ErrCandidateDrift   = errors.New("candidate value moved since approval")
	ErrApprovalExpired  = errors.New("change approval expired")
	ErrBadSnapshot      = errors.New("malformed approval ledger snapshot")
)

// Change approval states.
const (
	ApprovalDraft       = "draft"
	ApprovalPending     = "pending"
	ApprovalApproved    = "approved"
	ApprovalApplied     = "applied"
	ApprovalRejected    = "rejected"
	ApprovalInvalidated = "invalidated"
	ApprovalExpired     = "expired"
)

// ApprovalConfig bounds one approval ledger.
type ApprovalConfig struct {
	ApprovalTTL      time.Duration
	MaxPendingPerKey int
}

// ChangeApproval is one configuration change request.
type ChangeApproval struct {
	ApprovalID      string
	Key             string
	Candidate       string
	CandidateDigest string
	Submitter       string
	Approver        string
	BaseRevision    int
	FrozenDigest    string
	FrozenRevision  int
	State           string
	Reason          string
	CreatedAt       time.Time
	ApprovedAt      time.Time
	ExpiresAt       time.Time
	AppliedAt       time.Time
	AppliedRevision int
}

// ApplyResult is the single outcome of applying one approval.
type ApplyResult struct {
	ApprovalID string
	Key        string
	Value      string
	Revision   int
	State      string
	Duplicate  bool
	AppliedAt  time.Time
}

// ConfigChangeApprovalLedger owns change approvals, frozen baselines and revisions.
type ConfigChangeApprovalLedger struct {
	cfg ApprovalConfig
}

// NewConfigChangeApprovalLedger builds an empty approval ledger.
func NewConfigChangeApprovalLedger(cfg ApprovalConfig) *ConfigChangeApprovalLedger {
	return &ConfigChangeApprovalLedger{cfg: cfg}
}

// Config returns the TTL and pending caps the ledger was built with.
func (c *ConfigChangeApprovalLedger) Config() ApprovalConfig {
	return c.cfg
}

// SetNow moves the clock used for approval expiry.
func (c *ConfigChangeApprovalLedger) SetNow(now time.Time) {
}

// SubmitDraft registers a new draft change for a key.
func (c *ConfigChangeApprovalLedger) SubmitDraft(key, value, submitter string) (ChangeApproval, error) {
	return ChangeApproval{}, errNotImplemented
}

// EditDraft replaces the candidate value of a draft.
func (c *ConfigChangeApprovalLedger) EditDraft(approvalID, value, actor string) (ChangeApproval, error) {
	return ChangeApproval{}, errNotImplemented
}

// SubmitForApproval moves a draft into the pending queue.
func (c *ConfigChangeApprovalLedger) SubmitForApproval(approvalID string) (ChangeApproval, error) {
	return ChangeApproval{}, errNotImplemented
}

// Approve freezes the candidate digest and baseline revision.
func (c *ConfigChangeApprovalLedger) Approve(approvalID, approver string) (ChangeApproval, error) {
	return ChangeApproval{}, errNotImplemented
}

// Reject closes a pending change without applying it.
func (c *ConfigChangeApprovalLedger) Reject(approvalID, approver, reason string) (ChangeApproval, error) {
	return ChangeApproval{}, errNotImplemented
}

// Apply commits an approved change if the baseline and candidate still match.
func (c *ConfigChangeApprovalLedger) Apply(approvalID string) (ApplyResult, error) {
	return ApplyResult{}, errNotImplemented
}

// GetApproval returns one change approval.
func (c *ConfigChangeApprovalLedger) GetApproval(approvalID string) (ChangeApproval, bool) {
	return ChangeApproval{}, false
}

// ListPending lists the pending approvals of a key in submission order.
func (c *ConfigChangeApprovalLedger) ListPending(key string) []ChangeApproval {
	return nil
}

// CurrentRevision returns the committed revision of a key.
func (c *ConfigChangeApprovalLedger) CurrentRevision(key string) (int, error) {
	return 0, errNotImplemented
}

// CurrentValue returns the committed value of a key.
func (c *ConfigChangeApprovalLedger) CurrentValue(key string) (string, bool) {
	return "", false
}

// ExpireApprovals marks approved changes whose deadline has passed as expired.
func (c *ConfigChangeApprovalLedger) ExpireApprovals(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// Snapshot serializes approvals and committed revisions.
func (c *ConfigChangeApprovalLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the ledger with a snapshot.
func (c *ConfigChangeApprovalLedger) Restore(data []byte) error {
	return errNotImplemented
}
