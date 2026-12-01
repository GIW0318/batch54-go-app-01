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

const (
	defaultMaxPendingPerUser     = 20
	defaultMaxPendingPerResource = 100
	maxGrantTTL                  = 7 * 24 * time.Hour
	shareSnapshotVersion         = 1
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

type cooldownKey struct {
	userID     string
	resourceID string
}

type snapshotCooldown struct {
	UserID     string    `json:"user_id"`
	ResourceID string    `json:"resource_id"`
	Until      time.Time `json:"until"`
}

type shareSnapshot struct {
	Version       int                `json:"version"`
	Requests      []AccessRequest    `json:"requests"`
	Grants        []Grant            `json:"grants"`
	Cooldowns     []snapshotCooldown `json:"cooldowns"`
	NextRequestID int                `json:"next_request_id"`
	NextGrantID   int                `json:"next_grant_id"`
}

// ShareAccessRequest owns access requests and timed grants.
type ShareAccessRequest struct {
	mu            sync.Mutex
	cfg           ShareConfig
	now           time.Time
	requests      map[string]AccessRequest
	requestOrder  []string
	grants        map[string]Grant
	cooldowns     map[cooldownKey]time.Time
	nextRequestID int
	nextGrantID   int
}

// NewShareAccessRequest builds an empty request book with the given limits.
func NewShareAccessRequest(cfg ShareConfig) *ShareAccessRequest {
	return &ShareAccessRequest{
		cfg:           cfg,
		now:           time.Now(),
		requests:      make(map[string]AccessRequest),
		grants:        make(map[string]Grant),
		cooldowns:     make(map[cooldownKey]time.Time),
		nextRequestID: 1,
		nextGrantID:   1,
	}
}

// Config returns the cooldown, ttl and pending limits.
func (s *ShareAccessRequest) Config() ShareConfig {
	return s.cfg
}

// SetNow moves the clock used for cooldown and grant expiry.
func (s *ShareAccessRequest) SetNow(now time.Time) {
	s.mu.Lock()
	s.now = now
	s.mu.Unlock()
}

// SubmitRequest creates or reuses the pending request of a user and resource.
func (s *ShareAccessRequest) SubmitRequest(userID, resourceID, reason string) (AccessRequest, error) {
	if strings.TrimSpace(userID) == "" {
		return AccessRequest{}, ErrInvalidUserID
	}
	if strings.TrimSpace(resourceID) == "" {
		return AccessRequest{}, ErrInvalidResourceID
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	now := s.nowLocked()

	// A pending request is always reused before cooldown or limit checks.
	for _, requestID := range s.requestOrder {
		request, ok := s.requests[requestID]
		if !ok {
			continue
		}
		if request.State == RequestStatePending &&
			request.UserID == userID && request.ResourceID == resourceID {
			return request, nil
		}
	}

	key := cooldownKey{userID: userID, resourceID: resourceID}
	if until, ok := s.cooldowns[key]; ok {
		if now.Before(until) {
			return AccessRequest{}, ErrCooldown
		}
		delete(s.cooldowns, key)
	}

	userPending := 0
	resourcePending := 0
	for _, requestID := range s.requestOrder {
		request, ok := s.requests[requestID]
		if !ok || request.State != RequestStatePending {
			continue
		}
		if request.UserID == userID {
			userPending++
		}
		if request.ResourceID == resourceID {
			resourcePending++
		}
	}
	if userPending >= s.effectiveUserLimit() {
		return AccessRequest{}, ErrUserPendingLimit
	}
	if resourcePending >= s.effectiveResourceLimit() {
		return AccessRequest{}, ErrResourcePendingLimit
	}

	request := AccessRequest{
		RequestID:  s.newRequestIDLocked(),
		UserID:     userID,
		ResourceID: resourceID,
		Reason:     reason,
		State:      RequestStatePending,
		CreatedAt:  now,
	}
	s.requests[request.RequestID] = request
	s.requestOrder = append(s.requestOrder, request.RequestID)
	return request, nil
}

// PendingRequests returns the pending requests of one user in creation order.
func (s *ShareAccessRequest) PendingRequests(userID string) []AccessRequest {
	s.mu.Lock()
	defer s.mu.Unlock()

	pending := make([]AccessRequest, 0)
	for _, requestID := range s.requestOrder {
		request, ok := s.requests[requestID]
		if !ok {
			continue
		}
		if request.State == RequestStatePending && request.UserID == userID {
			pending = append(pending, request)
		}
	}
	return pending
}

// Approve approves a pending request and returns its timed grant.
func (s *ShareAccessRequest) Approve(requestID, level string, ttl time.Duration) (Grant, error) {
	if !validLevel(level) {
		return Grant{}, ErrInvalidLevel
	}
	if ttl <= 0 || ttl > s.effectiveMaxGrantTTL() {
		return Grant{}, ErrInvalidTTL
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	now := s.nowLocked()

	request, ok := s.requests[requestID]
	if !ok {
		return Grant{}, ErrRequestNotFound
	}
	if request.State != RequestStatePending {
		return Grant{}, ErrRequestState
	}

	// Expire grants before deciding whether the applicant already has access.
	s.expireActiveLocked(now)

	if existing, found := s.bestActiveGrantLocked(request.UserID, request.ResourceID); found {
		if levelRank(existing.Level) >= levelRank(level) {
			request.State = RequestStateApproved
			request.DecidedAt = now
			request.GrantID = existing.GrantID
			s.requests[requestID] = request
			return existing, nil
		}
	}

	grant := Grant{
		GrantID:    s.newGrantIDLocked(),
		ResourceID: request.ResourceID,
		UserID:     request.UserID,
		Level:      level,
		GrantedAt:  now,
		ExpiresAt:  now.Add(ttl),
		State:      GrantStateActive,
		RequestID:  request.RequestID,
	}
	s.grants[grant.GrantID] = grant

	request.State = RequestStateApproved
	request.DecidedAt = now
	request.GrantID = grant.GrantID
	s.requests[requestID] = request
	return grant, nil
}

// Deny rejects a pending request and records the cooldown deadline.
func (s *ShareAccessRequest) Deny(requestID, reason string) (AccessRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	now := s.nowLocked()

	request, ok := s.requests[requestID]
	if !ok {
		return AccessRequest{}, ErrRequestNotFound
	}
	if request.State != RequestStatePending {
		return AccessRequest{}, ErrRequestState
	}

	until := now.Add(s.cfg.Cooldown)
	request.State = RequestStateDenied
	request.DecidedAt = now
	request.CooldownUntil = until
	request.Reason = reason
	s.requests[requestID] = request
	s.cooldowns[cooldownKey{userID: request.UserID, resourceID: request.ResourceID}] = until
	return request, nil
}

// RevokeGrant revokes an active grant immediately.
func (s *ShareAccessRequest) RevokeGrant(grantID, reason string) (Grant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	now := s.nowLocked()

	// Expiry wins if revocation and expiry happen at the same instant.
	s.expireActiveLocked(now)

	grant, ok := s.grants[grantID]
	if !ok {
		return Grant{}, ErrGrantNotFound
	}
	if grant.State != GrantStateActive {
		return Grant{}, ErrGrantState
	}

	grant.State = GrantStateRevoked
	grant.RevokedAt = now
	grant.Reason = reason
	s.grants[grantID] = grant
	return grant, nil
}

// AccessCheck decides one access using live grant state and absolute expiry.
func (s *ShareAccessRequest) AccessCheck(userID, resourceID, level string) (AccessDecision, error) {
	if !validLevel(level) {
		return AccessDecision{}, ErrInvalidLevel
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	now := s.nowLocked()

	// Reclaim before looking up grants so an expiry at exactly now cannot pass.
	s.expireActiveLocked(now)

	grant, found := s.bestActiveGrantLocked(userID, resourceID)
	if !found {
		return AccessDecision{
			Allowed: false,
			Reason:  "no active grant",
		}, nil
	}
	if levelRank(grant.Level) < levelRank(level) {
		return AccessDecision{
			Allowed: false,
			Level:   grant.Level,
			Reason:  fmt.Sprintf("grant level %s is below requested level %s", grant.Level, level),
			GrantID: grant.GrantID,
		}, nil
	}
	return AccessDecision{
		Allowed: true,
		Level:   grant.Level,
		Reason:  "active grant",
		GrantID: grant.GrantID,
	}, nil
}

// GrantState returns a copy of one grant.
func (s *ShareAccessRequest) GrantState(grantID string) (Grant, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	grant, ok := s.grants[grantID]
	return grant, ok
}

// RequestState returns a copy of one request.
func (s *ShareAccessRequest) RequestState(requestID string) (AccessRequest, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	request, ok := s.requests[requestID]
	return request, ok
}

// ExpireGrants reclaims active grants whose absolute expiry has passed.
func (s *ShareAccessRequest) ExpireGrants(now time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	return s.expireActiveLocked(now), nil
}

// CooldownUntil reports an active cooldown for a user and resource.
func (s *ShareAccessRequest) CooldownUntil(userID, resourceID string) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initLocked()
	now := s.nowLocked()

	key := cooldownKey{userID: userID, resourceID: resourceID}
	until, ok := s.cooldowns[key]
	if !ok {
		return time.Time{}, false
	}
	if now.Before(until) {
		return until, true
	}
	delete(s.cooldowns, key)
	return time.Time{}, false
}

// Snapshot serialises the request book for recovery.
func (s *ShareAccessRequest) Snapshot() ([]byte, error) {
	s.mu.Lock()

	requests := make([]AccessRequest, 0, len(s.requests))
	seenRequests := make(map[string]bool, len(s.requests))
	for _, requestID := range s.requestOrder {
		request, ok := s.requests[requestID]
		if !ok {
			continue
		}
		requests = append(requests, request)
		seenRequests[requestID] = true
	}
	for requestID, request := range s.requests {
		if !seenRequests[requestID] {
			requests = append(requests, request)
		}
	}

	grants := make([]Grant, 0, len(s.grants))
	for _, grant := range s.grants {
		grants = append(grants, grant)
	}
	sort.Slice(grants, func(i, j int) bool { return grants[i].GrantID < grants[j].GrantID })

	cooldowns := make([]snapshotCooldown, 0, len(s.cooldowns))
	for key, until := range s.cooldowns {
		cooldowns = append(cooldowns, snapshotCooldown{
			UserID:     key.userID,
			ResourceID: key.resourceID,
			Until:      until,
		})
	}
	sort.Slice(cooldowns, func(i, j int) bool {
		if cooldowns[i].UserID != cooldowns[j].UserID {
			return cooldowns[i].UserID < cooldowns[j].UserID
		}
		return cooldowns[i].ResourceID < cooldowns[j].ResourceID
	})

	nextRequestID := s.nextRequestID
	if nextRequestID < 1 {
		nextRequestID = 1
	}
	nextGrantID := s.nextGrantID
	if nextGrantID < 1 {
		nextGrantID = 1
	}
	snapshot := shareSnapshot{
		Version:       shareSnapshotVersion,
		Requests:      requests,
		Grants:        grants,
		Cooldowns:     cooldowns,
		NextRequestID: nextRequestID,
		NextGrantID:   nextGrantID,
	}
	s.mu.Unlock()

	return json.Marshal(snapshot)
}

// Restore replaces the request book with a snapshot payload.
func (s *ShareAccessRequest) Restore(data []byte) error {
	var snapshot shareSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != shareSnapshotVersion {
		return ErrBadSnapshot
	}

	requests := make(map[string]AccessRequest, len(snapshot.Requests))
	requestOrder := make([]string, 0, len(snapshot.Requests))
	pendingKeys := make(map[cooldownKey]struct{})
	for _, request := range snapshot.Requests {
		if request.RequestID == "" ||
			strings.TrimSpace(request.UserID) == "" ||
			strings.TrimSpace(request.ResourceID) == "" {
			return ErrBadSnapshot
		}
		if !validRequestState(request.State) {
			return ErrBadSnapshot
		}
		if _, exists := requests[request.RequestID]; exists {
			return ErrBadSnapshot
		}
		if request.State == RequestStatePending {
			key := cooldownKey{userID: request.UserID, resourceID: request.ResourceID}
			if _, exists := pendingKeys[key]; exists {
				return ErrBadSnapshot
			}
			pendingKeys[key] = struct{}{}
		}
		requests[request.RequestID] = request
		requestOrder = append(requestOrder, request.RequestID)
	}

	grants := make(map[string]Grant, len(snapshot.Grants))
	for _, grant := range snapshot.Grants {
		if grant.GrantID == "" ||
			strings.TrimSpace(grant.UserID) == "" ||
			strings.TrimSpace(grant.ResourceID) == "" {
			return ErrBadSnapshot
		}
		if !validGrantState(grant.State) || !validLevel(grant.Level) {
			return ErrBadSnapshot
		}
		if _, exists := grants[grant.GrantID]; exists {
			return ErrBadSnapshot
		}
		grants[grant.GrantID] = grant
	}

	cooldowns := make(map[cooldownKey]time.Time, len(snapshot.Cooldowns))
	for _, cooldown := range snapshot.Cooldowns {
		if strings.TrimSpace(cooldown.UserID) == "" || strings.TrimSpace(cooldown.ResourceID) == "" {
			return ErrBadSnapshot
		}
		key := cooldownKey{userID: cooldown.UserID, resourceID: cooldown.ResourceID}
		if _, exists := cooldowns[key]; exists {
			return ErrBadSnapshot
		}
		cooldowns[key] = cooldown.Until
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowLocked()

	// Re-evaluate absolute expiry before publishing the restored state.
	for grantID, grant := range grants {
		if grant.State == GrantStateActive && !grant.ExpiresAt.After(now) {
			grant.State = GrantStateExpired
			grants[grantID] = grant
		}
	}

	activeCooldowns := make(map[cooldownKey]time.Time)
	for key, until := range cooldowns {
		if until.After(now) {
			activeCooldowns[key] = until
		}
	}
	// Denied requests carry the same deadline, so recover a missing map entry too.
	for _, request := range requests {
		if request.State != RequestStateDenied || !request.CooldownUntil.After(now) {
			continue
		}
		key := cooldownKey{userID: request.UserID, resourceID: request.ResourceID}
		if until, exists := activeCooldowns[key]; !exists || request.CooldownUntil.After(until) {
			activeCooldowns[key] = request.CooldownUntil
		}
	}

	s.requests = requests
	s.requestOrder = requestOrder
	s.grants = grants
	s.cooldowns = activeCooldowns
	s.nextRequestID = snapshot.NextRequestID
	s.nextGrantID = snapshot.NextGrantID
	if s.nextRequestID < 1 {
		s.nextRequestID = 1
	}
	if s.nextGrantID < 1 {
		s.nextGrantID = 1
	}
	return nil
}

func (s *ShareAccessRequest) initLocked() {
	if s.requests == nil {
		s.requests = make(map[string]AccessRequest)
	}
	if s.grants == nil {
		s.grants = make(map[string]Grant)
	}
	if s.cooldowns == nil {
		s.cooldowns = make(map[cooldownKey]time.Time)
	}
	if s.nextRequestID < 1 {
		s.nextRequestID = 1
	}
	if s.nextGrantID < 1 {
		s.nextGrantID = 1
	}
}

func (s *ShareAccessRequest) nowLocked() time.Time {
	if s.now.IsZero() {
		s.now = time.Now()
	}
	return s.now
}

func (s *ShareAccessRequest) newRequestIDLocked() string {
	for {
		requestID := fmt.Sprintf("request-%d", s.nextRequestID)
		s.nextRequestID++
		if _, exists := s.requests[requestID]; !exists {
			return requestID
		}
	}
}

func (s *ShareAccessRequest) newGrantIDLocked() string {
	for {
		grantID := fmt.Sprintf("grant-%d", s.nextGrantID)
		s.nextGrantID++
		if _, exists := s.grants[grantID]; !exists {
			return grantID
		}
	}
}

func (s *ShareAccessRequest) effectiveUserLimit() int {
	limit := s.cfg.MaxPendingPerUser
	if limit <= 0 {
		return defaultMaxPendingPerUser
	}
	if limit > defaultMaxPendingPerUser {
		return defaultMaxPendingPerUser
	}
	return limit
}

func (s *ShareAccessRequest) effectiveResourceLimit() int {
	limit := s.cfg.MaxPendingPerResource
	if limit <= 0 {
		return defaultMaxPendingPerResource
	}
	if limit > defaultMaxPendingPerResource {
		return defaultMaxPendingPerResource
	}
	return limit
}

func (s *ShareAccessRequest) effectiveMaxGrantTTL() time.Duration {
	limit := s.cfg.MaxGrantTTL
	if limit <= 0 || limit > maxGrantTTL {
		return maxGrantTTL
	}
	return limit
}

func (s *ShareAccessRequest) expireActiveLocked(now time.Time) int {
	expired := 0
	for grantID, grant := range s.grants {
		if grant.State != GrantStateActive || grant.ExpiresAt.After(now) {
			continue
		}
		grant.State = GrantStateExpired
		s.grants[grantID] = grant
		expired++
	}
	return expired
}

func (s *ShareAccessRequest) bestActiveGrantLocked(userID, resourceID string) (Grant, bool) {
	var best Grant
	found := false
	for _, grant := range s.grants {
		if grant.State != GrantStateActive || grant.UserID != userID || grant.ResourceID != resourceID {
			continue
		}
		if !found || grantIsBetter(grant, best) {
			best = grant
			found = true
		}
	}
	return best, found
}

func grantIsBetter(candidate, current Grant) bool {
	candidateRank := levelRank(candidate.Level)
	currentRank := levelRank(current.Level)
	if candidateRank != currentRank {
		return candidateRank > currentRank
	}
	if !candidate.GrantedAt.Equal(current.GrantedAt) {
		return candidate.GrantedAt.Before(current.GrantedAt)
	}
	return candidate.GrantID < current.GrantID
}

func validLevel(level string) bool {
	return levelRank(level) > 0
}

func levelRank(level string) int {
	switch level {
	case LevelRead:
		return 1
	case LevelComment:
		return 2
	case LevelWrite:
		return 3
	case LevelAdmin:
		return 4
	default:
		return 0
	}
}

func validRequestState(state string) bool {
	switch state {
	case RequestStatePending, RequestStateApproved, RequestStateDenied, RequestStateExpired:
		return true
	default:
		return false
	}
}

func validGrantState(state string) bool {
	switch state {
	case GrantStateActive, GrantStateExpired, GrantStateRevoked:
		return true
	default:
		return false
	}
}
