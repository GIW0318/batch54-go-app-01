package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidCaseID       = errors.New("invalid merge case id")
	ErrInvalidProfileID    = errors.New("invalid profile id")
	ErrInvalidRelations    = errors.New("invalid relation count")
	ErrSameProfile         = errors.New("keep profile and merged profile are identical")
	ErrCaseExists          = errors.New("merge case already exists")
	ErrCaseNotFound        = errors.New("merge case not found")
	ErrCaseTerminal        = errors.New("merge case already terminal")
	ErrCaseExpired         = errors.New("merge case expired")
	ErrCaseLimit           = errors.New("open merge case limit reached")
	ErrProfileNotFound     = errors.New("profile not found")
	ErrProfileExists       = errors.New("profile already registered")
	ErrProfileNotActive    = errors.New("profile is not active")
	ErrProfileFrozen       = errors.New("profile frozen by a merge case")
	ErrConsentActor        = errors.New("profile is not a party of the merge case")
	ErrDuplicateConsent    = errors.New("profile already responded")
	ErrConsentWindowClosed = errors.New("merge consent window closed")
	ErrNotBothConfirmed    = errors.New("both profiles must confirm before merge")
	ErrMergeConflict       = errors.New("keep profile changed after the case was opened")
	ErrBadSnapshot         = errors.New("malformed merge snapshot")
)

// Merge case states.
const (
	MergeStateAwaiting  = "awaiting_confirmation"
	MergeStateMergeable = "mergeable"
	MergeStateMerged    = "merged"
	MergeStateRejected  = "rejected"
	MergeStateCancelled = "cancelled"
	MergeStateExpired   = "expired"
)

// Profile states.
const (
	ProfileStateActive = "active"
	ProfileStateFrozen = "frozen"
	ProfileStateMerged = "merged"
)

// Consent states.
const (
	ConsentStateConfirmed = "confirmed"
	ConsentStateDeclined  = "declined"
)

// MergeConfig carries the consent window and the open case ceiling.
type MergeConfig struct {
	ConsentWindow time.Duration
	MaxOpenCases  int
}

// CustomerProfile is one customer archive that may be frozen by a case.
type CustomerProfile struct {
	ProfileID   string
	DisplayName string
	State       string
	Version     int
	Relations   int
}

// CustomerMergeCase freezes two profiles and tracks their confirmations.
type CustomerMergeCase struct {
	CaseID          string
	KeepProfileID   string
	MergedProfileID string
	State           string
	OpenedAt        time.Time
	ExpiresAt       time.Time
	Confirmed       int
}

// MergeConsent is one side's answer to a merge case.
type MergeConsent struct {
	CaseID      string
	ProfileID   string
	State       string
	Reason      string
	RespondedAt time.Time
}

// MergeReceipt is the single outcome of an executed merge.
type MergeReceipt struct {
	ReceiptID       string
	CaseID          string
	KeepProfileID   string
	MergedProfileID string
	RelationsMoved  int
	CreatedAt       time.Time
}

// CoordCustomerMergeConsent freezes profiles, collects two confirmations and
// executes an idempotent merge.
type CoordCustomerMergeConsent struct {
	cfg MergeConfig
	now time.Time
}

// NewCoordCustomerMergeConsent builds an empty merge coordinator.
func NewCoordCustomerMergeConsent(cfg MergeConfig) *CoordCustomerMergeConsent {
	if cfg.ConsentWindow <= 0 {
		cfg.ConsentWindow = 30 * time.Minute
	}
	if cfg.MaxOpenCases <= 0 {
		cfg.MaxOpenCases = 1000
	}
	return &CoordCustomerMergeConsent{cfg: cfg}
}

// Config returns the coordinator budgets.
func (c *CoordCustomerMergeConsent) Config() MergeConfig {
	return c.cfg
}

// SetNow moves the coordinator clock.
func (c *CoordCustomerMergeConsent) SetNow(now time.Time) {
	c.now = now
}

// RegisterProfile adds an active customer profile with a relation count.
func (c *CoordCustomerMergeConsent) RegisterProfile(profileID, displayName string, relations int) (CustomerProfile, error) {
	return CustomerProfile{}, errNotImplemented
}

// OpenCase freezes both profiles and opens a merge case awaiting two answers.
func (c *CoordCustomerMergeConsent) OpenCase(caseID, keepProfileID, mergedProfileID string) (CustomerMergeCase, error) {
	return CustomerMergeCase{}, errNotImplemented
}

// Consent records one side's confirmation.
func (c *CoordCustomerMergeConsent) Consent(caseID, profileID string) (MergeConsent, error) {
	return MergeConsent{}, errNotImplemented
}

// Decline records one side's refusal and releases both profiles.
func (c *CoordCustomerMergeConsent) Decline(caseID, profileID, reason string) (MergeConsent, error) {
	return MergeConsent{}, errNotImplemented
}

// ExecuteMerge merges the two profiles once both sides confirmed.
func (c *CoordCustomerMergeConsent) ExecuteMerge(caseID string) (MergeReceipt, error) {
	return MergeReceipt{}, errNotImplemented
}

// CancelCase abandons a case before the merge and releases both profiles.
func (c *CoordCustomerMergeConsent) CancelCase(caseID, reason string) (CustomerMergeCase, error) {
	return CustomerMergeCase{}, errNotImplemented
}

// WriteProfile reports whether a profile accepts writes; a frozen profile
// returns the blocking case id.
func (c *CoordCustomerMergeConsent) WriteProfile(profileID string) (string, error) {
	return "", errNotImplemented
}

// CaseState returns a copy of one merge case.
func (c *CoordCustomerMergeConsent) CaseState(caseID string) (CustomerMergeCase, bool) {
	return CustomerMergeCase{}, false
}

// ProfileState returns a copy of one profile.
func (c *CoordCustomerMergeConsent) ProfileState(profileID string) (CustomerProfile, bool) {
	return CustomerProfile{}, false
}

// Consents returns the answers of a case in arrival order.
func (c *CoordCustomerMergeConsent) Consents(caseID string) []MergeConsent {
	return nil
}

// Receipt returns the merge receipt of a case.
func (c *CoordCustomerMergeConsent) Receipt(caseID string) (MergeReceipt, bool) {
	return MergeReceipt{}, false
}

// Snapshot serialises the coordinator for recovery.
func (c *CoordCustomerMergeConsent) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the coordinator content with a snapshot payload.
func (c *CoordCustomerMergeConsent) Restore(data []byte) error {
	return errNotImplemented
}
