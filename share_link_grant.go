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

const (
	hardMaxRedemptionsPerLink = 1000
	hardMaxLifetimeDays       = 30
	snapshotVersion           = 1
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
	mu sync.RWMutex

	cfg ShareConfig
	now time.Time

	links              map[string]*ShareLink
	credentials        map[string]*ShareCredential
	credentialOrder    []string
	credentialsByLink  map[string][]string
	invalidCredentials map[string]struct{}
	credentialSeq      int
}

type snapshotPayload struct {
	Version           int               `json:"version"`
	Now               time.Time         `json:"now"`
	Links             []ShareLink       `json:"links"`
	Credentials       []ShareCredential `json:"credentials"`
	CredentialSeq     int               `json:"credential_seq"`
	InvalidCredential []string          `json:"invalid_credentials,omitempty"`
}

// NewShareLinkGrant builds an empty share service with the given limits.
func NewShareLinkGrant(cfg ShareConfig) *ShareLinkGrant {
	return &ShareLinkGrant{
		cfg:                cfg,
		now:                time.Now(),
		links:              make(map[string]*ShareLink),
		credentials:        make(map[string]*ShareCredential),
		credentialsByLink:  make(map[string][]string),
		invalidCredentials: make(map[string]struct{}),
	}
}

// Config returns the limits the service was built with.
func (s *ShareLinkGrant) Config() ShareConfig {
	return s.cfg
}

// SetNow fixes the clock used for expiry checks.
func (s *ShareLinkGrant) SetNow(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

// Now returns the clock used for expiry checks.
func (s *ShareLinkGrant) Now() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.now
}

// CreateLink creates one active share link.
func (s *ShareLinkGrant) CreateLink(spec LinkSpec) (ShareLink, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.createLinkLocked(spec)
}

func (s *ShareLinkGrant) createLinkLocked(spec LinkSpec) (ShareLink, error) {
	linkID := strings.TrimSpace(spec.LinkID)
	if linkID == "" {
		return ShareLink{}, ErrInvalidLinkID
	}
	if _, exists := s.links[linkID]; exists {
		return ShareLink{}, ErrLinkExists
	}

	resourceID := strings.TrimSpace(spec.ResourceID)
	if resourceID == "" {
		return ShareLink{}, ErrInvalidResource
	}
	ownerID := strings.TrimSpace(spec.OwnerID)
	if ownerID == "" {
		return ShareLink{}, ErrInvalidOwnerID
	}

	ownerRank, ownerOK := permissionRank(spec.OwnerPermission)
	if !ownerOK {
		return ShareLink{}, ErrInvalidPermission
	}
	grantRank, grantOK := permissionRank(spec.Permission)
	if !grantOK {
		return ShareLink{}, ErrInvalidPermission
	}
	if grantRank > ownerRank {
		return ShareLink{}, ErrPermissionTooHigh
	}

	maxAllowed := s.cfg.MaxRedemptionsPerLink
	if maxAllowed > hardMaxRedemptionsPerLink {
		maxAllowed = hardMaxRedemptionsPerLink
	}
	if spec.MaxRedemptions <= 0 || spec.MaxRedemptions > maxAllowed {
		return ShareLink{}, ErrInvalidLimit
	}

	if spec.ExpiresAt.IsZero() || !spec.ExpiresAt.After(s.now) {
		return ShareLink{}, ErrInvalidExpiry
	}
	maxDays := s.cfg.MaxLifetimeDays
	if maxDays > hardMaxLifetimeDays {
		maxDays = hardMaxLifetimeDays
	}
	if maxDays < 0 {
		maxDays = 0
	}
	if spec.ExpiresAt.After(s.now.Add(time.Duration(maxDays) * 24 * time.Hour)) {
		return ShareLink{}, ErrLifetimeExceeded
	}

	link := &ShareLink{
		LinkID:         linkID,
		ResourceID:     resourceID,
		OwnerID:        ownerID,
		Permission:     spec.Permission,
		Remaining:      spec.MaxRedemptions,
		MaxRedemptions: spec.MaxRedemptions,
		ExpiresAt:      spec.ExpiresAt,
		Generation:     1,
		State:          LinkStateActive,
	}
	s.links[linkID] = link
	return *link, nil
}

// Redeem consumes one quota unit and issues a credential.
func (s *ShareLinkGrant) Redeem(linkID, subject string) (RedeemResult, error) {
	linkID = strings.TrimSpace(linkID)
	subject = strings.TrimSpace(subject)
	if subject == "" {
		return RedeemResult{}, ErrInvalidSubject
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	link, ok := s.links[linkID]
	if !ok {
		return RedeemResult{}, ErrLinkNotFound
	}

	switch link.State {
	case LinkStateActive:
		if !s.now.Before(link.ExpiresAt) {
			link.State = LinkStateExpired
			return RedeemResult{}, ErrLinkExpired
		}
	case LinkStateExhausted:
		return RedeemResult{}, ErrLinkExhausted
	case LinkStateExpired:
		return RedeemResult{}, ErrLinkExpired
	case LinkStateRevoked:
		return RedeemResult{}, ErrLinkRevoked
	default:
		return RedeemResult{}, ErrLinkTerminal
	}

	if link.Remaining <= 0 {
		link.Remaining = 0
		link.State = LinkStateExhausted
		return RedeemResult{}, ErrLinkExhausted
	}

	credentialID := s.nextCredentialIDLocked()
	credential := &ShareCredential{
		CredentialID: credentialID,
		LinkID:       link.LinkID,
		Generation:   link.Generation,
		Subject:      subject,
		Permission:   link.Permission,
		ResourceID:   link.ResourceID,
		IssuedAt:     s.now,
		ExpiresAt:    link.ExpiresAt,
	}

	link.Remaining--
	if link.Remaining == 0 {
		link.State = LinkStateExhausted
	}

	s.credentials[credentialID] = credential
	s.credentialOrder = append(s.credentialOrder, credentialID)
	s.credentialsByLink[link.LinkID] = append(s.credentialsByLink[link.LinkID], credentialID)

	return RedeemResult{Credential: *credential, Remaining: link.Remaining}, nil
}

func (s *ShareLinkGrant) nextCredentialIDLocked() string {
	for {
		s.credentialSeq++
		id := fmt.Sprintf("cred-%d", s.credentialSeq)
		if _, exists := s.credentials[id]; !exists {
			return id
		}
	}
}

// Remaining returns the remaining redemption count of one link.
func (s *ShareLinkGrant) Remaining(linkID string) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	link, ok := s.links[strings.TrimSpace(linkID)]
	if !ok {
		return 0, ErrLinkNotFound
	}
	return link.Remaining, nil
}

// Revoke terminates one active link and bumps its generation.
func (s *ShareLinkGrant) Revoke(linkID, reason string) (ShareLink, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	link, ok := s.links[strings.TrimSpace(linkID)]
	if !ok {
		return ShareLink{}, ErrLinkNotFound
	}

	if link.State == LinkStateActive && !s.now.Before(link.ExpiresAt) {
		link.State = LinkStateExpired
	}
	if link.State != LinkStateActive {
		return ShareLink{}, ErrLinkTerminal
	}

	link.State = LinkStateRevoked
	link.RevokeReason = reason
	link.Generation++
	link.Remaining = 0
	return *link, nil
}

// Validate checks one credential against its link generation.
func (s *ShareLinkGrant) Validate(credentialID, subject string) (AccessDecision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	credential, ok := s.credentials[strings.TrimSpace(credentialID)]
	if !ok {
		return AccessDecision{}, ErrCredentialNotFound
	}

	decision := AccessDecision{
		ResourceID: credential.ResourceID,
		Permission: credential.Permission,
	}

	link, ok := s.links[credential.LinkID]
	if !ok {
		decision.Reason = AccessReasonGenerationMismatch
		return decision, nil
	}

	if link.State == LinkStateRevoked {
		decision.Reason = AccessReasonLinkRevoked
		return decision, nil
	}
	if link.State == LinkStateExpired {
		decision.Reason = AccessReasonLinkExpired
		return decision, nil
	}
	if !s.now.Before(link.ExpiresAt) {
		if link.State == LinkStateActive {
			link.State = LinkStateExpired
		}
		decision.Reason = AccessReasonLinkExpired
		return decision, nil
	}

	if link.Generation != credential.Generation {
		decision.Reason = AccessReasonGenerationMismatch
		return decision, nil
	}
	if _, invalid := s.invalidCredentials[credential.CredentialID]; invalid {
		decision.Reason = AccessReasonGenerationMismatch
		return decision, nil
	}
	if strings.TrimSpace(subject) != credential.Subject {
		decision.Reason = AccessReasonSubjectMismatch
		return decision, nil
	}
	if !s.now.Before(credential.ExpiresAt) {
		decision.Reason = AccessReasonCredentialExpired
		return decision, nil
	}

	decision.Allowed = true
	decision.Reason = AccessReasonOK
	return decision, nil
}

// PurgeExpired moves expired active links into the expired state.
func (s *ShareLinkGrant) PurgeExpired() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	count := 0
	for _, link := range s.links {
		if link.State == LinkStateActive && !s.now.Before(link.ExpiresAt) {
			link.State = LinkStateExpired
			count++
		}
	}
	return count, nil
}

// Rebuild creates a fresh link for the same resource as a terminal link.
func (s *ShareLinkGrant) Rebuild(oldLinkID string, spec LinkSpec) (ShareLink, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	old, ok := s.links[strings.TrimSpace(oldLinkID)]
	if !ok {
		return ShareLink{}, ErrLinkNotFound
	}

	if old.State == LinkStateActive {
		if !s.now.Before(old.ExpiresAt) {
			old.State = LinkStateExpired
		} else {
			return ShareLink{}, ErrLinkActive
		}
	}

	if old.ResourceID != strings.TrimSpace(spec.ResourceID) {
		return ShareLink{}, ErrResourceMismatch
	}

	rebuilt, err := s.createLinkLocked(spec)
	if err != nil {
		return ShareLink{}, err
	}

	for _, credentialID := range s.credentialsByLink[old.LinkID] {
		s.invalidCredentials[credentialID] = struct{}{}
	}
	return rebuilt, nil
}

// Link returns a copy of one link.
func (s *ShareLinkGrant) Link(linkID string) (ShareLink, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	link, ok := s.links[strings.TrimSpace(linkID)]
	if !ok {
		return ShareLink{}, false
	}
	return *link, true
}

// Credential returns a copy of one credential.
func (s *ShareLinkGrant) Credential(credentialID string) (ShareCredential, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	credential, ok := s.credentials[strings.TrimSpace(credentialID)]
	if !ok {
		return ShareCredential{}, false
	}
	return *credential, true
}

// Credentials returns the credentials issued by one link in issue order.
func (s *ShareLinkGrant) Credentials(linkID string) []ShareCredential {
	s.mu.RLock()
	defer s.mu.RUnlock()

	ids := s.credentialsByLink[strings.TrimSpace(linkID)]
	credentials := make([]ShareCredential, 0, len(ids))
	for _, credentialID := range ids {
		if credential, ok := s.credentials[credentialID]; ok {
			credentials = append(credentials, *credential)
		}
	}
	return credentials
}

// Snapshot serialises links, credentials and the share clock.
func (s *ShareLinkGrant) Snapshot() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	links := make([]ShareLink, 0, len(s.links))
	for _, link := range s.links {
		links = append(links, *link)
	}
	sort.Slice(links, func(i, j int) bool { return links[i].LinkID < links[j].LinkID })

	credentials := make([]ShareCredential, 0, len(s.credentials))
	for _, credentialID := range s.credentialOrder {
		if credential, ok := s.credentials[credentialID]; ok {
			credentials = append(credentials, *credential)
		}
	}

	invalid := make([]string, 0, len(s.invalidCredentials))
	for credentialID := range s.invalidCredentials {
		invalid = append(invalid, credentialID)
	}
	sort.Strings(invalid)

	return json.Marshal(snapshotPayload{
		Version:           snapshotVersion,
		Now:               s.now,
		Links:             links,
		Credentials:       credentials,
		CredentialSeq:     s.credentialSeq,
		InvalidCredential: invalid,
	})
}

// Restore replaces the service content with a snapshot payload.
func (s *ShareLinkGrant) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotVersion || payload.Now.IsZero() {
		return ErrBadSnapshot
	}

	links := make(map[string]*ShareLink, len(payload.Links))
	for i := range payload.Links {
		link := payload.Links[i]
		if !validSnapshotLink(link) {
			return ErrBadSnapshot
		}
		if _, exists := links[link.LinkID]; exists {
			return ErrBadSnapshot
		}
		linkCopy := link
		links[link.LinkID] = &linkCopy
	}

	credentials := make(map[string]*ShareCredential, len(payload.Credentials))
	credentialsByLink := make(map[string][]string)
	credentialOrder := make([]string, 0, len(payload.Credentials))
	for i := range payload.Credentials {
		credential := payload.Credentials[i]
		if !validSnapshotCredential(credential) {
			return ErrBadSnapshot
		}
		if _, exists := credentials[credential.CredentialID]; exists {
			return ErrBadSnapshot
		}
		if _, exists := links[credential.LinkID]; !exists {
			return ErrBadSnapshot
		}
		credentialCopy := credential
		credentials[credential.CredentialID] = &credentialCopy
		credentialOrder = append(credentialOrder, credential.CredentialID)
		credentialsByLink[credential.LinkID] = append(credentialsByLink[credential.LinkID], credential.CredentialID)
	}

	invalidCredentials := make(map[string]struct{}, len(payload.InvalidCredential))
	for _, credentialID := range payload.InvalidCredential {
		if _, exists := credentials[credentialID]; !exists {
			return ErrBadSnapshot
		}
		invalidCredentials[credentialID] = struct{}{}
	}
	if payload.CredentialSeq < 0 {
		return ErrBadSnapshot
	}

	for _, link := range links {
		if link.State == LinkStateActive && !payload.Now.Before(link.ExpiresAt) {
			link.State = LinkStateExpired
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = payload.Now
	s.links = links
	s.credentials = credentials
	s.credentialOrder = credentialOrder
	s.credentialsByLink = credentialsByLink
	s.invalidCredentials = invalidCredentials
	s.credentialSeq = payload.CredentialSeq
	return nil
}

func validSnapshotLink(link ShareLink) bool {
	if strings.TrimSpace(link.LinkID) == "" ||
		strings.TrimSpace(link.ResourceID) == "" ||
		strings.TrimSpace(link.OwnerID) == "" ||
		!validPermission(link.Permission) ||
		link.Generation < 1 ||
		link.MaxRedemptions < 1 ||
		link.MaxRedemptions > hardMaxRedemptionsPerLink ||
		link.Remaining < 0 ||
		link.Remaining > link.MaxRedemptions ||
		link.ExpiresAt.IsZero() {
		return false
	}

	switch link.State {
	case LinkStateActive:
		return link.Remaining > 0
	case LinkStateExhausted, LinkStateRevoked:
		return link.Remaining == 0
	case LinkStateExpired:
		return true
	default:
		return false
	}
}

func validSnapshotCredential(credential ShareCredential) bool {
	return strings.TrimSpace(credential.CredentialID) != "" &&
		strings.TrimSpace(credential.LinkID) != "" &&
		strings.TrimSpace(credential.Subject) != "" &&
		strings.TrimSpace(credential.ResourceID) != "" &&
		validPermission(credential.Permission) &&
		credential.Generation >= 1 &&
		!credential.ExpiresAt.IsZero()
}

func permissionRank(permission string) (int, bool) {
	switch permission {
	case PermissionRead:
		return 1, true
	case PermissionWrite:
		return 2, true
	case PermissionAdmin:
		return 3, true
	default:
		return 0, false
	}
}

func validPermission(permission string) bool {
	_, ok := permissionRank(permission)
	return ok
}
