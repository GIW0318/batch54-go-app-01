package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidLinkID      = errors.New("invalid share link id")
	ErrLinkExists         = errors.New("share link already exists")
	ErrLinkNotFound       = errors.New("share link not found")
	ErrInvalidResource    = errors.New("invalid resource id")
	ErrInvalidOwnerID     = errors.New("invalid owner id")
	ErrInvalidPermission  = errors.New("invalid permission")
	ErrPermissionTooHigh  = errors.New("permission above owner level")
	ErrInvalidLimit       = errors.New("invalid redemption limit")
	ErrInvalidExpiry      = errors.New("invalid expiry")
	ErrLifetimeExceeded   = errors.New("link lifetime exceeded")
	ErrLinkExhausted      = errors.New("share link exhausted")
	ErrLinkExpired        = errors.New("share link expired")
	ErrLinkRevoked        = errors.New("share link revoked")
	ErrLinkTerminal       = errors.New("share link is in a terminal state")
	ErrLinkActive         = errors.New("share link still active")
	ErrResourceMismatch   = errors.New("resource does not match the old link")
	ErrInvalidSubject     = errors.New("invalid credential subject")
	ErrCredentialNotFound = errors.New("credential not found")
	ErrBadSnapshot        = errors.New("malformed share snapshot")
)

// Link states.
const (
	LinkStateActive    = "active"
	LinkStateExhausted = "exhausted"
	LinkStateExpired   = "expired"
	LinkStateRevoked   = "revoked"
)

// Permission levels.
const (
	PermissionRead  = "read"
	PermissionWrite = "write"
	PermissionAdmin = "admin"
)

// Access decision reasons.
const (
	AccessReasonOK                 = "ok"
	AccessReasonLinkRevoked        = "link_revoked"
	AccessReasonLinkExpired        = "link_expired"
	AccessReasonGenerationMismatch = "generation_mismatch"
	AccessReasonCredentialExpired  = "credential_expired"
	AccessReasonSubjectMismatch    = "subject_mismatch"
)

// ShareConfig carries the hard limits of the share service.
type ShareConfig struct {
	MaxRedemptionsPerLink int
	MaxLifetimeDays       int
}

// LinkSpec is the creation payload of one share link.
type LinkSpec struct {
	LinkID          string
	ResourceID      string
	OwnerID         string
	OwnerPermission string
	Permission      string
	MaxRedemptions  int
	ExpiresAt       time.Time
}

// ShareLink binds one resource and permission level to a shrinking quota.
type ShareLink struct {
	LinkID         string
	ResourceID     string
	OwnerID        string
	Permission     string
	Remaining      int
	MaxRedemptions int
	ExpiresAt      time.Time
	Generation     int
	State          string
	RevokeReason   string
}

// ShareCredential is one issued access grant.
type ShareCredential struct {
	CredentialID string
	LinkID       string
	Generation   int
	Subject      string
	Permission   string
	ResourceID   string
	IssuedAt     time.Time
	ExpiresAt    time.Time
}

// RedeemResult is the outcome of one redemption.
type RedeemResult struct {
	Credential ShareCredential
	Remaining  int
}

// AccessDecision is the outcome of one credential check.
type AccessDecision struct {
	Allowed    bool
	Reason     string
	ResourceID string
	Permission string
}

// ShareLinkGrant owns links, credentials and the share clock.
type ShareLinkGrant struct {
	cfg ShareConfig
}

// NewShareLinkGrant builds an empty share service with the given limits.
func NewShareLinkGrant(cfg ShareConfig) *ShareLinkGrant {
	return &ShareLinkGrant{cfg: cfg}
}

// Config returns the limits the service was built with.
func (s *ShareLinkGrant) Config() ShareConfig {
	return s.cfg
}

// SetNow fixes the clock used for expiry checks.
func (s *ShareLinkGrant) SetNow(now time.Time) {
}

// Now returns the clock used for expiry checks.
func (s *ShareLinkGrant) Now() time.Time {
	return time.Time{}
}

// CreateLink creates one active share link.
func (s *ShareLinkGrant) CreateLink(spec LinkSpec) (ShareLink, error) {
	return ShareLink{}, errNotImplemented
}

// Redeem consumes one quota unit and issues a credential.
func (s *ShareLinkGrant) Redeem(linkID, subject string) (RedeemResult, error) {
	return RedeemResult{}, errNotImplemented
}

// Remaining returns the remaining redemption count of one link.
func (s *ShareLinkGrant) Remaining(linkID string) (int, error) {
	return 0, errNotImplemented
}

// Revoke terminates one active link and bumps its generation.
func (s *ShareLinkGrant) Revoke(linkID, reason string) (ShareLink, error) {
	return ShareLink{}, errNotImplemented
}

// Validate checks one credential against its link generation.
func (s *ShareLinkGrant) Validate(credentialID, subject string) (AccessDecision, error) {
	return AccessDecision{}, errNotImplemented
}

// PurgeExpired moves expired active links into the expired state.
func (s *ShareLinkGrant) PurgeExpired() (int, error) {
	return 0, errNotImplemented
}

// Rebuild creates a fresh link for the same resource as a terminal link.
func (s *ShareLinkGrant) Rebuild(oldLinkID string, spec LinkSpec) (ShareLink, error) {
	return ShareLink{}, errNotImplemented
}

// Link returns a copy of one link.
func (s *ShareLinkGrant) Link(linkID string) (ShareLink, bool) {
	return ShareLink{}, false
}

// Credential returns a copy of one credential.
func (s *ShareLinkGrant) Credential(credentialID string) (ShareCredential, bool) {
	return ShareCredential{}, false
}

// Credentials returns the credentials issued by one link in issue order.
func (s *ShareLinkGrant) Credentials(linkID string) []ShareCredential {
	return nil
}

// Snapshot serialises links, credentials and the share clock.
func (s *ShareLinkGrant) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the service content with a snapshot payload.
func (s *ShareLinkGrant) Restore(data []byte) error {
	return errNotImplemented
}
