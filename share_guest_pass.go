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

const (
	hardMaxPassDuration      = 30 * 24 * time.Hour
	hardMaxResourcesPerGuest = 50
	hardMaxPassesPerSponsor  = 100
	snapshotVersion          = 1
)

var (
	ErrInvalidPass      = errors.New("invalid guest pass")
	ErrPassExists       = errors.New("guest pass already exists")
	ErrPassNotFound     = errors.New("guest pass not found")
	ErrInvalidLevel     = errors.New("invalid permission level")
	ErrInvalidExpiry    = errors.New("invalid expiry")
	ErrPassTooLong      = errors.New("guest pass exceeds the maximum duration")
	ErrSponsorLimit     = errors.New("sponsor pass limit reached")
	ErrResourceLimit    = errors.New("guest resource limit reached")
	ErrInvalidResource  = errors.New("invalid resource")
	ErrResourceExists   = errors.New("resource already registered")
	ErrResourceNotFound = errors.New("resource not found")
	ErrResourceNotBound = errors.New("resource is not bound to the pass")
	ErrGuestCannotGrant = errors.New("a guest cannot issue passes")
	ErrRegrantDenied    = errors.New("guest pass cannot be regranted")
	ErrPassNotActive    = errors.New("guest pass is not active")
	ErrPassClosed       = errors.New("guest pass is closed")
	ErrPassExpired      = errors.New("guest pass expired")
	ErrPassRevoked      = errors.New("guest pass revoked")
	ErrGuaranteeLost    = errors.New("sponsor guarantee lost")
	ErrReadOnly         = errors.New("guest pass is read only")
	ErrGuestMismatch    = errors.New("guest identity mismatch")
	ErrInvalidAction    = errors.New("invalid access action")
	ErrSponsorDeparted  = errors.New("sponsor has departed")
	ErrInvalidSponsor   = errors.New("invalid sponsor status")
	ErrStateConflict    = errors.New("state conflict")
	ErrBadPassState     = errors.New("malformed guest pass state")

	// ErrSponsorPaused identifies the temporary suspension gate. It unwraps to
	// ErrReadOnly because suspension only preserves read-only authority.
	ErrSponsorPaused = fmt.Errorf("sponsor employment is paused: %w", ErrReadOnly)
)

// Sponsor employment states.
const (
	SponsorStateActive   = "active"
	SponsorStatePaused   = "paused"
	SponsorStateDeparted = "departed"
)

// Guest pass states.
const (
	PassStatePending       = "pending"
	PassStateActive        = "active"
	PassStateReadOnly      = "readonly"
	PassStateExpired       = "expired"
	PassStateRevoked       = "revoked"
	PassStateGuaranteeLost = "guarantee_lost"
)

// Access actions and permission levels.
const (
	AccessActionRead  = "read"
	AccessActionWrite = "write"
)

const (
	decisionAllowed          = "allowed"
	decisionPassNotFound     = "pass_not_found"
	decisionGuestMismatch    = "guest_mismatch"
	decisionInvalidAction    = "invalid_action"
	decisionResourceNotFound = "resource_not_found"
	decisionResourceNotBound = "resource_not_bound"
	decisionExpired          = "expired"
	decisionRevoked          = "revoked"
	decisionGuaranteeLost    = "guarantee_lost"
	decisionNotActive        = "not_active"
	decisionReadOnly         = "read_only"
	decisionStateConflict    = "state_conflict"
)

// PassConfig carries the hard limits of one guest pass service.
type PassConfig struct {
	MaxPassDuration      time.Duration
	MaxResourcesPerGuest int
	MaxPassesPerSponsor  int
}

// PassRequest is the issuance payload of one guest pass.
type PassRequest struct {
	PassID      string
	GuestID     string
	SponsorID   string
	ResourceIDs []string
	Level       string
	ExpiresAt   time.Time
}

// GuestPass is the stored state of one external guest pass.
type GuestPass struct {
	ID          string
	GuestID     string
	SponsorID   string
	ResourceIDs []string
	Level       string
	State       string
	ExpiresAt   time.Time
	CreatedAt   time.Time
}

// AccessDecision is the outcome of one access check.
type AccessDecision struct {
	PassID         string
	GuestID        string
	ResourceID     string
	Allowed        bool
	EffectiveLevel string
	Reason         string
}

type guestPassSnapshot struct {
	Version   int               `json:"version"`
	Now       time.Time         `json:"now"`
	Passes    []GuestPass       `json:"passes"`
	Sponsors  map[string]string `json:"sponsors"`
	Resources map[string]string `json:"resources"`
}

// ShareGuestPass owns guest passes, sponsor states and the resource registry.
type ShareGuestPass struct {
	mu        sync.Mutex
	cfg       PassConfig
	now       time.Time
	passes    map[string]*GuestPass
	sponsors  map[string]string
	resources map[string]string
}

// NewShareGuestPass builds an empty service with the given limits.
func NewShareGuestPass(cfg PassConfig) *ShareGuestPass {
	return &ShareGuestPass{
		cfg:       normalizePassConfig(cfg),
		passes:    make(map[string]*GuestPass),
		sponsors:  make(map[string]string),
		resources: make(map[string]string),
	}
}

// Config returns the limits the service was built with.
func (s *ShareGuestPass) Config() PassConfig {
	return s.cfg
}

// SetNow sets the service clock used by expiry checks.
func (s *ShareGuestPass) SetNow(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

func normalizePassConfig(cfg PassConfig) PassConfig {
	if cfg.MaxPassDuration <= 0 || cfg.MaxPassDuration > hardMaxPassDuration {
		cfg.MaxPassDuration = hardMaxPassDuration
	}
	if cfg.MaxResourcesPerGuest <= 0 || cfg.MaxResourcesPerGuest > hardMaxResourcesPerGuest {
		cfg.MaxResourcesPerGuest = hardMaxResourcesPerGuest
	}
	if cfg.MaxPassesPerSponsor <= 0 || cfg.MaxPassesPerSponsor > hardMaxPassesPerSponsor {
		cfg.MaxPassesPerSponsor = hardMaxPassesPerSponsor
	}
	return cfg
}

func (s *ShareGuestPass) clockLocked() time.Time {
	if !s.now.IsZero() {
		return s.now
	}
	return time.Now().UTC()
}

func validLevel(level string) bool {
	return level == AccessActionRead || level == AccessActionWrite
}

func validSponsorState(state string) bool {
	switch state {
	case SponsorStateActive, SponsorStatePaused, SponsorStateDeparted:
		return true
	default:
		return false
	}
}

func validPassState(state string) bool {
	switch state {
	case PassStatePending, PassStateActive, PassStateReadOnly,
		PassStateExpired, PassStateRevoked, PassStateGuaranteeLost:
		return true
	default:
		return false
	}
}

func clonePass(pass *GuestPass) GuestPass {
	copied := *pass
	copied.ResourceIDs = make([]string, len(pass.ResourceIDs))
	copy(copied.ResourceIDs, pass.ResourceIDs)
	return copied
}

func dedupeResourceIDs(resourceIDs []string) ([]string, error) {
	result := make([]string, 0, len(resourceIDs))
	seen := make(map[string]struct{}, len(resourceIDs))
	for _, resourceID := range resourceIDs {
		resourceID = strings.TrimSpace(resourceID)
		if resourceID == "" {
			return nil, ErrInvalidResource
		}
		if _, exists := seen[resourceID]; exists {
			continue
		}
		seen[resourceID] = struct{}{}
		result = append(result, resourceID)
	}
	return result, nil
}

func isResourceCountedPass(pass *GuestPass, now time.Time) bool {
	if !pass.ExpiresAt.After(now) {
		return false
	}
	return isOpenPassState(pass.State)
}

func isOpenPassState(state string) bool {
	switch state {
	case PassStatePending, PassStateActive, PassStateReadOnly:
		return true
	default:
		return false
	}
}

func isReclaimablePass(pass *GuestPass, now time.Time) bool {
	return isOpenPassState(pass.State) && !pass.ExpiresAt.After(now)
}

func (s *ShareGuestPass) guestResourceCountLocked(guestID string, now time.Time) int {
	total := 0
	for _, pass := range s.passes {
		if pass.GuestID != guestID || !isResourceCountedPass(pass, now) {
			continue
		}
		total += len(pass.ResourceIDs)
	}
	return total
}

func (s *ShareGuestPass) sponsorPassCountLocked(sponsorID string) int {
	total := 0
	for _, pass := range s.passes {
		if pass.SponsorID == sponsorID {
			total++
		}
	}
	return total
}

func (s *ShareGuestPass) hasGuestPassLocked(guestID string) bool {
	for _, pass := range s.passes {
		if pass.GuestID == guestID {
			return true
		}
	}
	return false
}

func accessDecision(passID, guestID, resourceID, reason string) AccessDecision {
	return AccessDecision{
		PassID:     passID,
		GuestID:    guestID,
		ResourceID: resourceID,
		Allowed:    false,
		Reason:     reason,
	}
}

// RegisterResource adds one resource that can be bound to a pass.
func (s *ShareGuestPass) RegisterResource(resourceID string) error {
	resourceID = strings.TrimSpace(resourceID)
	if resourceID == "" {
		return ErrInvalidResource
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.resources[resourceID]; exists {
		return ErrResourceExists
	}
	s.resources[resourceID] = ""
	return nil
}

// DeleteResource removes a resource from the registry without touching bindings.
func (s *ShareGuestPass) DeleteResource(resourceID string) error {
	resourceID = strings.TrimSpace(resourceID)
	if resourceID == "" {
		return ErrInvalidResource
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.resources[resourceID]; !exists {
		return ErrResourceNotFound
	}
	delete(s.resources, resourceID)
	return nil
}

// TransferResourceOwnership changes the owner of one resource. It never changes
// the sponsoring pass, its guarantee or its absolute expiry.
func (s *ShareGuestPass) TransferResourceOwnership(resourceID, newOwnerID string) error {
	resourceID = strings.TrimSpace(resourceID)
	newOwnerID = strings.TrimSpace(newOwnerID)
	if resourceID == "" || newOwnerID == "" {
		return ErrInvalidResource
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.resources[resourceID]; !exists {
		return ErrResourceNotFound
	}
	s.resources[resourceID] = newOwnerID
	return nil
}

// IssuePass creates a pending guest pass.
func (s *ShareGuestPass) IssuePass(req PassRequest) (GuestPass, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.clockLocked()
	passID := strings.TrimSpace(req.PassID)
	guestID := strings.TrimSpace(req.GuestID)
	sponsorID := strings.TrimSpace(req.SponsorID)
	level := strings.TrimSpace(req.Level)

	if passID == "" || guestID == "" || sponsorID == "" || guestID == sponsorID {
		return GuestPass{}, ErrInvalidPass
	}
	if !validLevel(level) {
		return GuestPass{}, ErrInvalidLevel
	}
	if req.ExpiresAt.IsZero() || !req.ExpiresAt.After(now) {
		return GuestPass{}, ErrInvalidExpiry
	}
	if req.ExpiresAt.Sub(now) > s.cfg.MaxPassDuration {
		return GuestPass{}, ErrPassTooLong
	}
	if _, exists := s.passes[passID]; exists {
		return GuestPass{}, ErrPassExists
	}
	if s.hasGuestPassLocked(sponsorID) {
		return GuestPass{}, ErrGuestCannotGrant
	}

	switch s.sponsors[sponsorID] {
	case SponsorStateDeparted:
		return GuestPass{}, ErrSponsorDeparted
	case SponsorStatePaused:
		return GuestPass{}, ErrSponsorPaused
	}
	if s.sponsorPassCountLocked(sponsorID) >= s.cfg.MaxPassesPerSponsor {
		return GuestPass{}, ErrSponsorLimit
	}

	resourceIDs, err := dedupeResourceIDs(req.ResourceIDs)
	if err != nil {
		return GuestPass{}, err
	}
	for _, resourceID := range resourceIDs {
		if _, exists := s.resources[resourceID]; !exists {
			return GuestPass{}, ErrResourceNotFound
		}
	}
	if s.guestResourceCountLocked(guestID, now)+len(resourceIDs) > s.cfg.MaxResourcesPerGuest {
		return GuestPass{}, ErrResourceLimit
	}

	pass := &GuestPass{
		ID:          passID,
		GuestID:     guestID,
		SponsorID:   sponsorID,
		ResourceIDs: resourceIDs,
		Level:       level,
		State:       PassStatePending,
		ExpiresAt:   req.ExpiresAt,
		CreatedAt:   now,
	}
	s.passes[passID] = pass
	return clonePass(pass), nil
}

// ActivatePass moves a pending pass into service according to sponsor status.
func (s *ShareGuestPass) ActivatePass(passID string) (GuestPass, error) {
	passID = strings.TrimSpace(passID)

	s.mu.Lock()
	defer s.mu.Unlock()

	pass, exists := s.passes[passID]
	if !exists {
		return GuestPass{}, ErrPassNotFound
	}
	if pass.State != PassStatePending {
		return GuestPass{}, ErrStateConflict
	}

	now := s.clockLocked()
	if !pass.ExpiresAt.After(now) {
		pass.State = PassStateExpired
		return GuestPass{}, ErrPassExpired
	}

	switch s.sponsors[pass.SponsorID] {
	case SponsorStateDeparted:
		pass.State = PassStateGuaranteeLost
		return GuestPass{}, ErrGuaranteeLost
	case SponsorStatePaused:
		pass.State = PassStateReadOnly
	default:
		pass.State = PassStateActive
	}
	return clonePass(pass), nil
}

// BindResources adds registered resources to a pass that is not closed yet.
func (s *ShareGuestPass) BindResources(passID string, resourceIDs []string) (GuestPass, error) {
	passID = strings.TrimSpace(passID)

	s.mu.Lock()
	defer s.mu.Unlock()

	pass, exists := s.passes[passID]
	if !exists {
		return GuestPass{}, ErrPassNotFound
	}

	now := s.clockLocked()
	switch pass.State {
	case PassStatePending, PassStateActive, PassStateReadOnly:
		if !pass.ExpiresAt.After(now) {
			pass.State = PassStateExpired
			return GuestPass{}, ErrPassExpired
		}
	case PassStateRevoked, PassStateExpired, PassStateGuaranteeLost:
		return GuestPass{}, ErrPassClosed
	default:
		return GuestPass{}, ErrPassClosed
	}

	additions, err := dedupeResourceIDs(resourceIDs)
	if err != nil {
		return GuestPass{}, err
	}
	for _, resourceID := range additions {
		if _, exists := s.resources[resourceID]; !exists {
			return GuestPass{}, ErrResourceNotFound
		}
	}

	bound := make(map[string]struct{}, len(pass.ResourceIDs)+len(additions))
	for _, resourceID := range pass.ResourceIDs {
		bound[resourceID] = struct{}{}
	}
	netNew := make([]string, 0, len(additions))
	for _, resourceID := range additions {
		if _, alreadyBound := bound[resourceID]; alreadyBound {
			continue
		}
		bound[resourceID] = struct{}{}
		netNew = append(netNew, resourceID)
	}

	if s.guestResourceCountLocked(pass.GuestID, now)+len(netNew) > s.cfg.MaxResourcesPerGuest {
		return GuestPass{}, ErrResourceLimit
	}

	pass.ResourceIDs = append(pass.ResourceIDs, netNew...)
	return clonePass(pass), nil
}

// GetPass returns one guest pass.
func (s *ShareGuestPass) GetPass(passID string) (GuestPass, error) {
	passID = strings.TrimSpace(passID)

	s.mu.Lock()
	defer s.mu.Unlock()

	pass, exists := s.passes[passID]
	if !exists {
		return GuestPass{}, ErrPassNotFound
	}
	return clonePass(pass), nil
}

// RevokePass revokes one unexpired open pass.
func (s *ShareGuestPass) RevokePass(passID string) error {
	passID = strings.TrimSpace(passID)

	s.mu.Lock()
	defer s.mu.Unlock()

	pass, exists := s.passes[passID]
	if !exists {
		return ErrPassNotFound
	}
	if pass.State == PassStateRevoked {
		return ErrStateConflict
	}
	if pass.State == PassStateExpired || pass.State == PassStateGuaranteeLost {
		return ErrStateConflict
	}
	if pass.State != PassStatePending && pass.State != PassStateActive && pass.State != PassStateReadOnly {
		return ErrStateConflict
	}
	if !pass.ExpiresAt.After(s.clockLocked()) {
		pass.State = PassStateExpired
		return ErrPassExpired
	}

	pass.State = PassStateRevoked
	return nil
}

// SetSponsorStatus records a sponsor employment change and applies the fixed
// pause/resume/departure state transitions to their passes.
func (s *ShareGuestPass) SetSponsorStatus(sponsorID, status string) ([]GuestPass, error) {
	sponsorID = strings.TrimSpace(sponsorID)
	status = strings.TrimSpace(status)
	if sponsorID == "" || !validSponsorState(status) {
		return nil, ErrInvalidSponsor
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.sponsors[sponsorID] = status
	updated := make([]GuestPass, 0)
	for _, pass := range s.passes {
		if pass.SponsorID != sponsorID {
			continue
		}

		switch status {
		case SponsorStatePaused:
			if pass.State == PassStateActive {
				pass.State = PassStateReadOnly
			}
		case SponsorStateActive:
			if pass.State == PassStateReadOnly {
				pass.State = PassStateActive
			}
		case SponsorStateDeparted:
			if pass.State == PassStateActive || pass.State == PassStateReadOnly {
				pass.State = PassStateGuaranteeLost
			}
		}
		updated = append(updated, clonePass(pass))
	}

	sort.Slice(updated, func(i, j int) bool {
		return updated[i].ID < updated[j].ID
	})
	return updated, nil
}

// SponsorStatus returns the recorded employment status of one sponsor.
func (s *ShareGuestPass) SponsorStatus(sponsorID string) string {
	sponsorID = strings.TrimSpace(sponsorID)

	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sponsors[sponsorID]
}

// CheckAccess decides one read or write on one bound resource. Every decision
// reads the stored pass state, absolute expiry and current sponsor status.
func (s *ShareGuestPass) CheckAccess(passID, guestID, resourceID, action string) (AccessDecision, error) {
	passID = strings.TrimSpace(passID)
	guestID = strings.TrimSpace(guestID)
	resourceID = strings.TrimSpace(resourceID)
	action = strings.TrimSpace(action)

	s.mu.Lock()
	defer s.mu.Unlock()

	pass, exists := s.passes[passID]
	if !exists {
		return accessDecision(passID, guestID, resourceID, decisionPassNotFound), ErrPassNotFound
	}

	now := s.clockLocked()
	sponsorStatus := s.sponsors[pass.SponsorID]
	expired := !pass.ExpiresAt.After(now)

	if pass.GuestID != guestID {
		return accessDecision(passID, guestID, resourceID, decisionGuestMismatch), ErrGuestMismatch
	}
	if action != AccessActionRead && action != AccessActionWrite {
		return accessDecision(passID, guestID, resourceID, decisionInvalidAction), ErrInvalidAction
	}
	if _, exists := s.resources[resourceID]; !exists {
		return accessDecision(passID, guestID, resourceID, decisionResourceNotFound), ErrResourceNotFound
	}

	bound := false
	for _, boundResourceID := range pass.ResourceIDs {
		if boundResourceID == resourceID {
			bound = true
			break
		}
	}
	if !bound {
		return accessDecision(passID, guestID, resourceID, decisionResourceNotBound), ErrResourceNotBound
	}

	if pass.State == PassStateRevoked {
		return accessDecision(passID, guestID, resourceID, decisionRevoked), ErrPassRevoked
	}
	if pass.State == PassStateGuaranteeLost || sponsorStatus == SponsorStateDeparted {
		return accessDecision(passID, guestID, resourceID, decisionGuaranteeLost), ErrGuaranteeLost
	}
	if expired || pass.State == PassStateExpired {
		if expired && isOpenPassState(pass.State) {
			pass.State = PassStateExpired
		}
		return accessDecision(passID, guestID, resourceID, decisionExpired), ErrPassExpired
	}
	if pass.State == PassStatePending {
		return accessDecision(passID, guestID, resourceID, decisionNotActive), ErrPassNotActive
	}

	readOnly := pass.State == PassStateReadOnly || sponsorStatus == SponsorStatePaused || pass.Level == AccessActionRead
	if readOnly {
		decision := accessDecision(passID, guestID, resourceID, decisionReadOnly)
		decision.EffectiveLevel = AccessActionRead
		if action == AccessActionWrite {
			return decision, ErrReadOnly
		}
		decision.Allowed = true
		decision.Reason = decisionAllowed
		return decision, nil
	}

	if pass.State != PassStateActive || (sponsorStatus != "" && sponsorStatus != SponsorStateActive) {
		return accessDecision(passID, guestID, resourceID, decisionStateConflict), ErrStateConflict
	}

	decision := accessDecision(passID, guestID, resourceID, decisionAllowed)
	decision.Allowed = true
	decision.EffectiveLevel = pass.Level
	return decision, nil
}

// RegrantPass rejects every transfer attempt atomically and never copies the
// credential or guest identity to another subject.
func (s *ShareGuestPass) RegrantPass(passID, newGuestID string) error {
	_ = passID
	_ = newGuestID

	s.mu.Lock()
	defer s.mu.Unlock()
	return ErrRegrantDenied
}

// ReclaimExpired marks every unclosed pass at or past its absolute expiry.
func (s *ShareGuestPass) ReclaimExpired() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.clockLocked()
	count := 0
	for _, pass := range s.passes {
		if !isReclaimablePass(pass, now) {
			continue
		}
		pass.State = PassStateExpired
		count++
	}
	return count, nil
}

// Passes returns every guest pass sorted by identifier.
func (s *ShareGuestPass) Passes() []GuestPass {
	s.mu.Lock()
	defer s.mu.Unlock()

	passes := make([]GuestPass, 0, len(s.passes))
	for _, pass := range s.passes {
		passes = append(passes, clonePass(pass))
	}
	sort.Slice(passes, func(i, j int) bool {
		return passes[i].ID < passes[j].ID
	})
	return passes
}

// ExportState serialises passes, sponsor states, resource registry and clock.
func (s *ShareGuestPass) ExportState() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	passes := make([]GuestPass, 0, len(s.passes))
	for _, pass := range s.passes {
		passes = append(passes, clonePass(pass))
	}
	sort.Slice(passes, func(i, j int) bool {
		return passes[i].ID < passes[j].ID
	})

	sponsors := make(map[string]string, len(s.sponsors))
	for sponsorID, status := range s.sponsors {
		sponsors[sponsorID] = status
	}
	resources := make(map[string]string, len(s.resources))
	for resourceID, ownerID := range s.resources {
		resources[resourceID] = ownerID
	}

	payload := guestPassSnapshot{
		Version:   snapshotVersion,
		Now:       s.clockLocked(),
		Passes:    passes,
		Sponsors:  sponsors,
		Resources: resources,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadPassState, err)
	}
	return data, nil
}

// RestoreState validates a complete snapshot before atomically replacing state.
func (s *ShareGuestPass) RestoreState(data []byte) error {
	var payload guestPassSnapshot
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadPassState, err)
	}
	if payload.Version != snapshotVersion {
		return ErrBadPassState
	}

	passes := make(map[string]*GuestPass, len(payload.Passes))
	for _, restoredPass := range payload.Passes {
		if strings.TrimSpace(restoredPass.ID) == "" ||
			strings.TrimSpace(restoredPass.GuestID) == "" ||
			strings.TrimSpace(restoredPass.SponsorID) == "" ||
			!validPassState(restoredPass.State) ||
			!validLevel(restoredPass.Level) ||
			restoredPass.ExpiresAt.IsZero() {
			return ErrBadPassState
		}
		for _, resourceID := range restoredPass.ResourceIDs {
			if strings.TrimSpace(resourceID) == "" {
				return ErrBadPassState
			}
		}
		if _, exists := passes[restoredPass.ID]; exists {
			return ErrBadPassState
		}
		passCopy := restoredPass
		passCopy.ResourceIDs = append([]string(nil), restoredPass.ResourceIDs...)
		passes[passCopy.ID] = &passCopy
	}

	sponsors := make(map[string]string, len(payload.Sponsors))
	for sponsorID, status := range payload.Sponsors {
		if strings.TrimSpace(sponsorID) == "" || !validSponsorState(status) {
			return ErrBadPassState
		}
		sponsors[sponsorID] = status
	}

	resources := make(map[string]string, len(payload.Resources))
	for resourceID, ownerID := range payload.Resources {
		if strings.TrimSpace(resourceID) == "" {
			return ErrBadPassState
		}
		resources[resourceID] = ownerID
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.passes = passes
	s.sponsors = sponsors
	s.resources = resources
	if !payload.Now.IsZero() {
		s.now = payload.Now
	}
	return nil
}
