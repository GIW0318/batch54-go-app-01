package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidUserID        = errors.New("invalid user id")
	ErrInvalidResourceID    = errors.New("invalid resource id")
	ErrInvalidLevel         = errors.New("invalid access level")
	ErrInvalidTTL           = errors.New("invalid grant ttl")
	ErrCooldown             = errors.New("request cooldown is active")
	ErrRequestNotFound      = errors.New("access request not found")
	ErrRequestState         = errors.New("access request state conflict")
	ErrUserPendingLimit     = errors.New("user pending request limit reached")
	ErrResourcePendingLimit = errors.New("resource pending request limit reached")
	ErrGrantNotFound        = errors.New("grant not found")
	ErrGrantState           = errors.New("grant state conflict")
	ErrBadSnapshot          = errors.New("malformed access request snapshot")
)

// Access request states.
const (
	RequestStatePending  = "pending"
	RequestStateApproved = "approved"
	RequestStateDenied   = "denied"
	RequestStateExpired  = "expired"
)

// Grant states.
const (
	GrantStateActive  = "active"
	GrantStateExpired = "expired"
	GrantStateRevoked = "revoked"
)

// Access levels from lowest to highest.
const (
	LevelRead    = "read"
	LevelComment = "comment"
	LevelWrite   = "write"
	LevelAdmin   = "admin"
)

// ShareConfig carries the cooldown, grant ttl and pending limits.
type ShareConfig struct {
	Cooldown              time.Duration
	MaxGrantTTL           time.Duration
	MaxPendingPerUser     int
	MaxPendingPerResource int
}

// AccessRequest is one request for access to a resource.
type AccessRequest struct {
	RequestID     string
	UserID        string
	ResourceID    string
	Reason        string
	State         string
	CreatedAt     time.Time
	DecidedAt     time.Time
	CooldownUntil time.Time
	GrantID       string
}

// Grant is one time-boxed access grant.
type Grant struct {
	GrantID    string
	ResourceID string
	UserID     string
	Level      string
	GrantedAt  time.Time
	ExpiresAt  time.Time
	State      string
	RequestID  string
	RevokedAt  time.Time
	Reason     string
}

// AccessDecision is the result of one access check.
type AccessDecision struct {
	Allowed bool
	Level   string
	Reason  string
	GrantID string
}

// ShareAccessRequest owns access requests and timed grants.
type ShareAccessRequest struct {
	cfg ShareConfig
}

// NewShareAccessRequest builds an empty request book with the given limits.
func NewShareAccessRequest(cfg ShareConfig) *ShareAccessRequest {
	return &ShareAccessRequest{cfg: cfg}
}

// Config returns the cooldown, ttl and pending limits.
func (s *ShareAccessRequest) Config() ShareConfig {
	return s.cfg
}

// SetNow moves the clock used for cooldown and grant expiry.
func (s *ShareAccessRequest) SetNow(now time.Time) {
}

// SubmitRequest creates or reuses the pending request of a user and resource.
func (s *ShareAccessRequest) SubmitRequest(userID, resourceID, reason string) (AccessRequest, error) {
	return AccessRequest{}, errNotImplemented
}

// PendingRequests returns the pending requests of one user in creation order.
func (s *ShareAccessRequest) PendingRequests(userID string) []AccessRequest {
	return nil
}

// Approve approves a pending request and returns its timed grant.
func (s *ShareAccessRequest) Approve(requestID, level string, ttl time.Duration) (Grant, error) {
	return Grant{}, errNotImplemented
}

// Deny rejects a pending request and records the cooldown deadline.
func (s *ShareAccessRequest) Deny(requestID, reason string) (AccessRequest, error) {
	return AccessRequest{}, errNotImplemented
}

// RevokeGrant revokes an active grant immediately.
func (s *ShareAccessRequest) RevokeGrant(grantID, reason string) (Grant, error) {
	return Grant{}, errNotImplemented
}

// AccessCheck decides one access using live grant state and absolute expiry.
func (s *ShareAccessRequest) AccessCheck(userID, resourceID, level string) (AccessDecision, error) {
	return AccessDecision{}, errNotImplemented
}

// GrantState returns a copy of one grant.
func (s *ShareAccessRequest) GrantState(grantID string) (Grant, bool) {
	return Grant{}, false
}

// RequestState returns a copy of one request.
func (s *ShareAccessRequest) RequestState(requestID string) (AccessRequest, bool) {
	return AccessRequest{}, false
}

// ExpireGrants reclaims active grants whose absolute expiry has passed.
func (s *ShareAccessRequest) ExpireGrants(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// CooldownUntil reports an active cooldown for a user and resource.
func (s *ShareAccessRequest) CooldownUntil(userID, resourceID string) (time.Time, bool) {
	return time.Time{}, false
}

// Snapshot serialises the request book for recovery.
func (s *ShareAccessRequest) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the request book with a snapshot payload.
func (s *ShareAccessRequest) Restore(data []byte) error {
	return errNotImplemented
}
