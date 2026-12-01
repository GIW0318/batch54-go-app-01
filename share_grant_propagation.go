package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidCollaborator  = errors.New("invalid collaborator")
	ErrInvalidLevel         = errors.New("invalid grant level")
	ErrCollaboratorExists   = errors.New("collaborator already exists")
	ErrCollaboratorLimit    = errors.New("collaborator limit reached")
	ErrCollaboratorNotFound = errors.New("collaborator not found")
	ErrResourceNotFound     = errors.New("resource not found")
	ErrLevelUnchanged       = errors.New("grant level unchanged")
	ErrConfirmationRequired = errors.New("upgrade requires confirmation")
	ErrNotDowngrade         = errors.New("target level is not a downgrade")
	ErrPendingUpgradeExists = errors.New("pending upgrade already exists")
	ErrChangeState          = errors.New("grant change state conflict")
	ErrChangeNotFound       = errors.New("grant change not found")
	ErrChangeStale          = errors.New("grant change is stale")
	ErrInvalidSession       = errors.New("invalid write session")
	ErrBadSnapshot          = errors.New("malformed grant snapshot")
)

// Grant levels from least to most privileged.
const (
	GrantLevelView    = "view"
	GrantLevelComment = "comment"
	GrantLevelEdit    = "edit"
	GrantLevelManage  = "manage"
)

// Grant change kinds.
const (
	GrantChangeUpgrade   = "upgrade"
	GrantChangeDowngrade = "downgrade"
)

// Grant change states.
const (
	GrantChangeApplied  = "applied"
	GrantChangePending  = "pending_confirmation"
	GrantChangeRejected = "rejected"
)

// Grant view refresh states.
const (
	ViewStateConsistent     = "consistent"
	ViewStatePendingRefresh = "pending_refresh"
	ViewStateRefreshed      = "refreshed"
)

const (
	defaultMaxCollaborators   = 500
	defaultMaxPendingUpgrades = 1
	shareSnapshotVersion      = 1
)

// ShareConfig carries the hard limits of the sharing module.
type ShareConfig struct {
	MaxCollaborators   int
	MaxPendingUpgrades int
}

// GrantView is one collaborator's view of a resource grant.
type GrantView struct {
	ResourceID     string
	CollaboratorID string
	Level          string
	ViewVersion    int
	RefreshState   string
	UpdatedAt      time.Time
}

// GrantChange records one requested level change.
type GrantChange struct {
	ID             string
	ResourceID     string
	CollaboratorID string
	FromLevel      string
	ToLevel        string
	Kind           string
	State          string
	RequestedBy    string
	RequestedAt    time.Time
	ConfirmedAt    time.Time
	RejectedAt     time.Time
}

// ConflictCopy preserves a write that was denied by the current level.
type ConflictCopy struct {
	ID             string
	ResourceID     string
	CollaboratorID string
	SessionID      string
	Body           string
	CreatedAt      time.Time
}

// WriteDecision is the outcome of one write validation.
type WriteDecision struct {
	Allowed        bool
	Level          string
	ConflictCopyID string
	Reason         string
}

type resourceState struct {
	id      string
	body    string
	bodySet bool
	grants  map[string]GrantView
}

// ShareGrantPropagation owns grants, pending upgrades and conflict copies.
type ShareGrantPropagation struct {
	mu sync.RWMutex

	cfg       ShareConfig
	now       time.Time
	resources map[string]*resourceState
	changes   []GrantChange
	changeIdx map[string]int
	copies    []ConflictCopy
	copyIdx   map[string]int
	copyKeys  map[string]string

	nextChangeSeq int
	nextCopySeq   int
}

// NewShareGrantPropagation builds an empty sharing module.
func NewShareGrantPropagation(cfg ShareConfig) *ShareGrantPropagation {
	cfg = normalizeShareConfig(cfg)
	return &ShareGrantPropagation{
		cfg:           cfg,
		now:           time.Now().UTC(),
		resources:     make(map[string]*resourceState),
		changeIdx:     make(map[string]int),
		copyIdx:       make(map[string]int),
		copyKeys:      make(map[string]string),
		nextChangeSeq: 1,
		nextCopySeq:   1,
	}
}

// Config returns the limits the module was built with.
func (s *ShareGrantPropagation) Config() ShareConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return normalizeShareConfig(s.cfg)
}

// SetNow moves the module clock.
func (s *ShareGrantPropagation) SetNow(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitializedLocked()
	s.now = now
}

// AddCollaborator adds one collaborator with an initial level.
func (s *ShareGrantPropagation) AddCollaborator(resourceID, collaboratorID, level string) (GrantView, error) {
	if err := validateGrantInput(resourceID, collaboratorID, level); err != nil {
		return GrantView{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitializedLocked()

	resource, ok := s.resources[resourceID]
	if !ok {
		resource = &resourceState{
			id:     resourceID,
			grants: make(map[string]GrantView),
		}
		s.resources[resourceID] = resource
	}
	if _, exists := resource.grants[collaboratorID]; exists {
		return GrantView{}, ErrCollaboratorExists
	}
	if len(resource.grants) >= s.cfg.MaxCollaborators {
		return GrantView{}, ErrCollaboratorLimit
	}

	view := GrantView{
		ResourceID:     resourceID,
		CollaboratorID: collaboratorID,
		Level:          level,
		ViewVersion:    1,
		RefreshState:   ViewStateConsistent,
		UpdatedAt:      s.now,
	}
	resource.grants[collaboratorID] = view
	return view, nil
}

// SetLevel applies a downgrade immediately or rejects an unconfirmed upgrade.
func (s *ShareGrantPropagation) SetLevel(resourceID, collaboratorID, level, actorID string) (GrantView, error) {
	if err := validateGrantInput(resourceID, collaboratorID, level); err != nil {
		return GrantView{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitializedLocked()

	resource, grant, err := s.grantLocked(resourceID, collaboratorID)
	if err != nil {
		return GrantView{}, err
	}
	currentRank, _ := grantRank(grant.Level)
	targetRank, _ := grantRank(level)
	switch {
	case targetRank < currentRank:
		return s.applyDowngradeLocked(resource, collaboratorID, grant, level, actorID), nil
	case targetRank > currentRank:
		return GrantView{}, ErrConfirmationRequired
	default:
		return GrantView{}, ErrLevelUnchanged
	}
}

// Downgrade applies a lower level immediately.
func (s *ShareGrantPropagation) Downgrade(resourceID, collaboratorID, level, actorID string) (GrantView, error) {
	if err := validateGrantInput(resourceID, collaboratorID, level); err != nil {
		return GrantView{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitializedLocked()

	resource, grant, err := s.grantLocked(resourceID, collaboratorID)
	if err != nil {
		return GrantView{}, err
	}
	currentRank, _ := grantRank(grant.Level)
	targetRank, _ := grantRank(level)
	if targetRank == currentRank {
		return GrantView{}, ErrLevelUnchanged
	}
	if targetRank > currentRank {
		return GrantView{}, ErrNotDowngrade
	}
	return s.applyDowngradeLocked(resource, collaboratorID, grant, level, actorID), nil
}

// RequestUpgrade opens a pending upgrade for the collaborator to confirm.
func (s *ShareGrantPropagation) RequestUpgrade(resourceID, collaboratorID, level, actorID string) (GrantChange, error) {
	if err := validateGrantInput(resourceID, collaboratorID, level); err != nil {
		return GrantChange{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitializedLocked()

	_, grant, err := s.grantLocked(resourceID, collaboratorID)
	if err != nil {
		return GrantChange{}, err
	}
	currentRank, _ := grantRank(grant.Level)
	targetRank, _ := grantRank(level)
	if targetRank == currentRank {
		return GrantChange{}, ErrLevelUnchanged
	}
	if targetRank < currentRank {
		return GrantChange{}, ErrNotDowngrade
	}
	if s.pendingUpgradeCountLocked(resourceID, collaboratorID) >= s.cfg.MaxPendingUpgrades {
		return GrantChange{}, ErrPendingUpgradeExists
	}

	change := GrantChange{
		ResourceID:     resourceID,
		CollaboratorID: collaboratorID,
		FromLevel:      grant.Level,
		ToLevel:        level,
		Kind:           GrantChangeUpgrade,
		State:          GrantChangePending,
		RequestedBy:    actorID,
		RequestedAt:    s.now,
	}
	return s.appendChangeLocked(change), nil
}

// ConfirmUpgrade applies a pending upgrade.
func (s *ShareGrantPropagation) ConfirmUpgrade(changeID string) (GrantChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitializedLocked()

	index, change, ok := s.changeLocked(changeID)
	if !ok {
		return GrantChange{}, ErrChangeNotFound
	}
	if change.State != GrantChangePending {
		return change, ErrChangeState
	}

	resource, grant, err := s.grantLocked(change.ResourceID, change.CollaboratorID)
	if err != nil {
		return GrantChange{}, err
	}
	if grant.Level != change.FromLevel {
		change.State = GrantChangeRejected
		change.RejectedAt = s.now
		s.changes[index] = change
		return change, ErrChangeStale
	}

	grant.Level = change.ToLevel
	grant.ViewVersion++
	grant.RefreshState = ViewStatePendingRefresh
	grant.UpdatedAt = s.now
	resource.grants[change.CollaboratorID] = grant

	change.State = GrantChangeApplied
	change.ConfirmedAt = s.now
	s.changes[index] = change
	return change, nil
}

// RejectUpgrade rejects a pending upgrade without changing the level.
func (s *ShareGrantPropagation) RejectUpgrade(changeID string) (GrantChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitializedLocked()

	index, change, ok := s.changeLocked(changeID)
	if !ok {
		return GrantChange{}, ErrChangeNotFound
	}
	if change.State != GrantChangePending {
		return change, ErrChangeState
	}

	change.State = GrantChangeRejected
	change.RejectedAt = s.now
	s.changes[index] = change
	return change, nil
}

// ValidateWrite checks a write against the server-side current level.
func (s *ShareGrantPropagation) ValidateWrite(resourceID, collaboratorID, sessionID, body string) (WriteDecision, error) {
	if isBlank(resourceID) || isBlank(collaboratorID) {
		return WriteDecision{}, ErrInvalidCollaborator
	}
	if isBlank(sessionID) {
		return WriteDecision{}, ErrInvalidSession
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitializedLocked()

	_, grant, err := s.grantLocked(resourceID, collaboratorID)
	if err != nil {
		return WriteDecision{}, err
	}

	rank, ok := grantRank(grant.Level)
	if !ok {
		return WriteDecision{}, ErrInvalidLevel
	}
	decision := WriteDecision{Level: grant.Level}
	if rank >= 2 {
		decision.Allowed = true
		return decision, nil
	}

	decision.Reason = fmt.Sprintf("write denied: current server level is %s", grant.Level)
	key := conflictCopyKey(resourceID, collaboratorID, sessionID, body)
	if copyID, exists := s.copyKeys[key]; exists {
		decision.ConflictCopyID = copyID
		return decision, nil
	}

	copyID := s.nextCopyIDLocked()
	conflictCopy := ConflictCopy{
		ID:             copyID,
		ResourceID:     resourceID,
		CollaboratorID: collaboratorID,
		SessionID:      sessionID,
		Body:           body,
		CreatedAt:      s.now,
	}
	s.copies = append(s.copies, conflictCopy)
	s.copyIdx[copyID] = len(s.copies) - 1
	s.copyKeys[key] = copyID
	decision.ConflictCopyID = copyID
	return decision, nil
}

// PendingUpgrades lists pending upgrade changes of one resource.
func (s *ShareGrantPropagation) PendingUpgrades(resourceID string) []GrantChange {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var pending []GrantChange
	for _, change := range s.changes {
		if change.ResourceID == resourceID && change.Kind == GrantChangeUpgrade && change.State == GrantChangePending {
			pending = append(pending, change)
		}
	}
	return pending
}

// GrantFor returns one collaborator's current grant view.
func (s *ShareGrantPropagation) GrantFor(resourceID, collaboratorID string) (GrantView, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	resource, ok := s.resources[resourceID]
	if !ok {
		return GrantView{}, false
	}
	view, ok := resource.grants[collaboratorID]
	return view, ok
}

// SetResourceBody stores the resource body for write comparisons.
func (s *ShareGrantPropagation) SetResourceBody(resourceID, body string) error {
	if isBlank(resourceID) {
		return ErrInvalidCollaborator
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitializedLocked()

	resource, ok := s.resources[resourceID]
	if !ok {
		return ErrResourceNotFound
	}
	resource.body = body
	resource.bodySet = true
	return nil
}

// ResourceBody returns the current resource body.
func (s *ShareGrantPropagation) ResourceBody(resourceID string) (string, error) {
	if isBlank(resourceID) {
		return "", ErrInvalidCollaborator
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	resource, ok := s.resources[resourceID]
	if !ok {
		return "", ErrResourceNotFound
	}
	return resource.body, nil
}

// ConflictCopies lists conflict copies created for one resource.
func (s *ShareGrantPropagation) ConflictCopies(resourceID string) []ConflictCopy {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var copies []ConflictCopy
	for _, conflictCopy := range s.copies {
		if conflictCopy.ResourceID == resourceID {
			copies = append(copies, conflictCopy)
		}
	}
	return copies
}

// Changes lists grant changes of one resource.
func (s *ShareGrantPropagation) Changes(resourceID string) []GrantChange {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var changes []GrantChange
	for _, change := range s.changes {
		if change.ResourceID == resourceID {
			changes = append(changes, change)
		}
	}
	return changes
}

type shareSnapshot struct {
	Version   int                     `json:"version"`
	Resources []shareSnapshotResource `json:"resources"`
	Changes   []GrantChange           `json:"changes"`
	Copies    []ConflictCopy          `json:"copies"`
}

type shareSnapshotResource struct {
	ID      string      `json:"id"`
	Body    string      `json:"body"`
	BodySet bool        `json:"body_set"`
	Grants  []GrantView `json:"grants"`
}

// Snapshot serialises grants, changes, bodies and conflict copies.
func (s *ShareGrantPropagation) Snapshot() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	resourceIDs := make([]string, 0, len(s.resources))
	for resourceID := range s.resources {
		resourceIDs = append(resourceIDs, resourceID)
	}
	sort.Strings(resourceIDs)

	snapshot := shareSnapshot{
		Version:   shareSnapshotVersion,
		Resources: make([]shareSnapshotResource, 0, len(resourceIDs)),
		Changes:   append([]GrantChange(nil), s.changes...),
		Copies:    append([]ConflictCopy(nil), s.copies...),
	}
	for _, resourceID := range resourceIDs {
		resource := s.resources[resourceID]
		collaboratorIDs := make([]string, 0, len(resource.grants))
		for collaboratorID := range resource.grants {
			collaboratorIDs = append(collaboratorIDs, collaboratorID)
		}
		sort.Strings(collaboratorIDs)

		grants := make([]GrantView, 0, len(collaboratorIDs))
		for _, collaboratorID := range collaboratorIDs {
			grants = append(grants, resource.grants[collaboratorID])
		}
		snapshot.Resources = append(snapshot.Resources, shareSnapshotResource{
			ID:      resource.id,
			Body:    resource.body,
			BodySet: resource.bodySet,
			Grants:  grants,
		})
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the module content with a snapshot payload.
func (s *ShareGrantPropagation) Restore(data []byte) error {
	var snapshot shareSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if snapshot.Version != shareSnapshotVersion {
		return fmt.Errorf("%w: unsupported version %d", ErrBadSnapshot, snapshot.Version)
	}

	s.mu.RLock()
	cfg := normalizeShareConfig(s.cfg)
	s.mu.RUnlock()

	resources := make(map[string]*resourceState, len(snapshot.Resources))
	for _, restoredResource := range snapshot.Resources {
		if isBlank(restoredResource.ID) {
			return fmt.Errorf("%w: blank resource id", ErrBadSnapshot)
		}
		if _, exists := resources[restoredResource.ID]; exists {
			return fmt.Errorf("%w: duplicate resource %q", ErrBadSnapshot, restoredResource.ID)
		}
		if len(restoredResource.Grants) > cfg.MaxCollaborators {
			return fmt.Errorf("%w: collaborator limit exceeded", ErrBadSnapshot)
		}
		if !restoredResource.BodySet && restoredResource.Body != "" {
			return fmt.Errorf("%w: body present without body state", ErrBadSnapshot)
		}

		resource := &resourceState{
			id:      restoredResource.ID,
			body:    restoredResource.Body,
			bodySet: restoredResource.BodySet,
			grants:  make(map[string]GrantView, len(restoredResource.Grants)),
		}
		for _, grant := range restoredResource.Grants {
			if grant.ResourceID != restoredResource.ID || isBlank(grant.CollaboratorID) {
				return fmt.Errorf("%w: invalid grant identity", ErrBadSnapshot)
			}
			if _, valid := grantRank(grant.Level); !valid {
				return fmt.Errorf("%w: invalid grant level", ErrBadSnapshot)
			}
			if grant.ViewVersion < 1 || !validViewState(grant.RefreshState) {
				return fmt.Errorf("%w: invalid grant view", ErrBadSnapshot)
			}
			if _, exists := resource.grants[grant.CollaboratorID]; exists {
				return fmt.Errorf("%w: duplicate collaborator %q", ErrBadSnapshot, grant.CollaboratorID)
			}
			resource.grants[grant.CollaboratorID] = grant
		}
		resources[restoredResource.ID] = resource
	}

	changes := make([]GrantChange, 0, len(snapshot.Changes))
	changeIdx := make(map[string]int, len(snapshot.Changes))
	pendingByCollaborator := make(map[string]int)
	for _, change := range snapshot.Changes {
		if isBlank(change.ID) {
			return fmt.Errorf("%w: blank change id", ErrBadSnapshot)
		}
		if _, exists := changeIdx[change.ID]; exists {
			return fmt.Errorf("%w: duplicate change %q", ErrBadSnapshot, change.ID)
		}
		resource, exists := resources[change.ResourceID]
		if !exists {
			return fmt.Errorf("%w: change resource missing", ErrBadSnapshot)
		}
		if _, exists := resource.grants[change.CollaboratorID]; !exists {
			return fmt.Errorf("%w: change collaborator missing", ErrBadSnapshot)
		}
		fromRank, fromOK := grantRank(change.FromLevel)
		toRank, toOK := grantRank(change.ToLevel)
		if !fromOK || !toOK {
			return fmt.Errorf("%w: change level invalid", ErrBadSnapshot)
		}
		if change.Kind != GrantChangeUpgrade && change.Kind != GrantChangeDowngrade {
			return fmt.Errorf("%w: change kind invalid", ErrBadSnapshot)
		}
		if change.State != GrantChangeApplied && change.State != GrantChangePending && change.State != GrantChangeRejected {
			return fmt.Errorf("%w: change state invalid", ErrBadSnapshot)
		}
		if change.Kind == GrantChangeUpgrade && toRank <= fromRank {
			return fmt.Errorf("%w: upgrade direction invalid", ErrBadSnapshot)
		}
		if change.Kind == GrantChangeDowngrade && toRank >= fromRank {
			return fmt.Errorf("%w: downgrade direction invalid", ErrBadSnapshot)
		}
		if change.Kind == GrantChangeUpgrade && change.State == GrantChangePending {
			key := resourceCollaboratorKey(change.ResourceID, change.CollaboratorID)
			pendingByCollaborator[key]++
			if pendingByCollaborator[key] > cfg.MaxPendingUpgrades {
				return fmt.Errorf("%w: pending upgrade limit exceeded", ErrBadSnapshot)
			}
		}
		changeIdx[change.ID] = len(changes)
		changes = append(changes, change)
	}

	copies := make([]ConflictCopy, 0, len(snapshot.Copies))
	copyIdx := make(map[string]int, len(snapshot.Copies))
	copyKeys := make(map[string]string, len(snapshot.Copies))
	for _, conflictCopy := range snapshot.Copies {
		if isBlank(conflictCopy.ID) {
			return fmt.Errorf("%w: blank conflict copy id", ErrBadSnapshot)
		}
		if _, exists := copyIdx[conflictCopy.ID]; exists {
			return fmt.Errorf("%w: duplicate conflict copy %q", ErrBadSnapshot, conflictCopy.ID)
		}
		if isBlank(conflictCopy.SessionID) {
			return fmt.Errorf("%w: blank conflict copy session", ErrBadSnapshot)
		}
		resource, exists := resources[conflictCopy.ResourceID]
		if !exists {
			return fmt.Errorf("%w: conflict copy resource missing", ErrBadSnapshot)
		}
		if _, exists := resource.grants[conflictCopy.CollaboratorID]; !exists {
			return fmt.Errorf("%w: conflict copy collaborator missing", ErrBadSnapshot)
		}
		key := conflictCopyKey(
			conflictCopy.ResourceID,
			conflictCopy.CollaboratorID,
			conflictCopy.SessionID,
			conflictCopy.Body,
		)
		if _, exists := copyKeys[key]; exists {
			return fmt.Errorf("%w: duplicate conflict copy content", ErrBadSnapshot)
		}
		copyIdx[conflictCopy.ID] = len(copies)
		copyKeys[key] = conflictCopy.ID
		copies = append(copies, conflictCopy)
	}

	nextChangeSeq := nextChangeSequence(changes)
	nextCopySeq := nextCopySequence(copies)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = cfg
	if s.now.IsZero() {
		s.now = time.Now().UTC()
	}
	s.resources = resources
	s.changes = changes
	s.changeIdx = changeIdx
	s.copies = copies
	s.copyIdx = copyIdx
	s.copyKeys = copyKeys
	s.nextChangeSeq = nextChangeSeq
	s.nextCopySeq = nextCopySeq
	return nil
}

func normalizeShareConfig(cfg ShareConfig) ShareConfig {
	if cfg.MaxCollaborators <= 0 {
		cfg.MaxCollaborators = defaultMaxCollaborators
	}
	if cfg.MaxPendingUpgrades <= 0 {
		cfg.MaxPendingUpgrades = defaultMaxPendingUpgrades
	}
	return cfg
}

func validateGrantInput(resourceID, collaboratorID, level string) error {
	if isBlank(resourceID) || isBlank(collaboratorID) {
		return ErrInvalidCollaborator
	}
	if _, ok := grantRank(level); !ok {
		return ErrInvalidLevel
	}
	return nil
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func grantRank(level string) (int, bool) {
	switch level {
	case GrantLevelView:
		return 0, true
	case GrantLevelComment:
		return 1, true
	case GrantLevelEdit:
		return 2, true
	case GrantLevelManage:
		return 3, true
	default:
		return 0, false
	}
}

func validViewState(state string) bool {
	switch state {
	case ViewStateConsistent, ViewStatePendingRefresh, ViewStateRefreshed:
		return true
	default:
		return false
	}
}

func resourceCollaboratorKey(resourceID, collaboratorID string) string {
	return fmt.Sprintf("%d:%s|%d:%s", len(resourceID), resourceID, len(collaboratorID), collaboratorID)
}

func conflictCopyKey(resourceID, collaboratorID, sessionID, body string) string {
	return fmt.Sprintf("%d:%s|%d:%s|%d:%s|%d:%s",
		len(resourceID), resourceID,
		len(collaboratorID), collaboratorID,
		len(sessionID), sessionID,
		len(body), body,
	)
}

func nextChangeSequence(changes []GrantChange) int {
	next := 1
	for _, change := range changes {
		if !strings.HasPrefix(change.ID, "change-") {
			continue
		}
		sequence, err := strconv.Atoi(strings.TrimPrefix(change.ID, "change-"))
		if err == nil && sequence >= next {
			next = sequence + 1
		}
	}
	return next
}

func nextCopySequence(copies []ConflictCopy) int {
	next := 1
	for _, conflictCopy := range copies {
		if !strings.HasPrefix(conflictCopy.ID, "copy-") {
			continue
		}
		sequence, err := strconv.Atoi(strings.TrimPrefix(conflictCopy.ID, "copy-"))
		if err == nil && sequence >= next {
			next = sequence + 1
		}
	}
	return next
}

func (s *ShareGrantPropagation) ensureInitializedLocked() {
	s.cfg = normalizeShareConfig(s.cfg)
	if s.now.IsZero() {
		s.now = time.Now().UTC()
	}
	if s.resources == nil {
		s.resources = make(map[string]*resourceState)
	}
	if s.changeIdx == nil {
		s.changeIdx = make(map[string]int)
	}
	if s.copyIdx == nil {
		s.copyIdx = make(map[string]int)
	}
	if s.copyKeys == nil {
		s.copyKeys = make(map[string]string)
	}
	if s.nextChangeSeq < 1 {
		s.nextChangeSeq = 1
	}
	if s.nextCopySeq < 1 {
		s.nextCopySeq = 1
	}
}

func (s *ShareGrantPropagation) grantLocked(resourceID, collaboratorID string) (*resourceState, GrantView, error) {
	resource, ok := s.resources[resourceID]
	if !ok || resource == nil {
		return nil, GrantView{}, ErrCollaboratorNotFound
	}
	grant, ok := resource.grants[collaboratorID]
	if !ok {
		return nil, GrantView{}, ErrCollaboratorNotFound
	}
	return resource, grant, nil
}

func (s *ShareGrantPropagation) applyDowngradeLocked(resource *resourceState, collaboratorID string, grant GrantView, level, actorID string) GrantView {
	fromLevel := grant.Level
	grant.Level = level
	grant.ViewVersion++
	grant.RefreshState = ViewStatePendingRefresh
	grant.UpdatedAt = s.now
	resource.grants[collaboratorID] = grant

	change := GrantChange{
		ResourceID:     grant.ResourceID,
		CollaboratorID: collaboratorID,
		FromLevel:      fromLevel,
		ToLevel:        level,
		Kind:           GrantChangeDowngrade,
		State:          GrantChangeApplied,
		RequestedBy:    actorID,
		RequestedAt:    s.now,
		ConfirmedAt:    s.now,
	}
	s.appendChangeLocked(change)
	return grant
}

func (s *ShareGrantPropagation) pendingUpgradeCountLocked(resourceID, collaboratorID string) int {
	count := 0
	for _, change := range s.changes {
		if change.ResourceID == resourceID &&
			change.CollaboratorID == collaboratorID &&
			change.Kind == GrantChangeUpgrade &&
			change.State == GrantChangePending {
			count++
		}
	}
	return count
}

func (s *ShareGrantPropagation) appendChangeLocked(change GrantChange) GrantChange {
	change.ID = s.nextChangeIDLocked()
	s.changes = append(s.changes, change)
	s.changeIdx[change.ID] = len(s.changes) - 1
	return change
}

func (s *ShareGrantPropagation) changeLocked(changeID string) (int, GrantChange, bool) {
	index, ok := s.changeIdx[changeID]
	if !ok || index < 0 || index >= len(s.changes) {
		return 0, GrantChange{}, false
	}
	return index, s.changes[index], true
}

func (s *ShareGrantPropagation) nextChangeIDLocked() string {
	for {
		id := fmt.Sprintf("change-%d", s.nextChangeSeq)
		s.nextChangeSeq++
		if _, exists := s.changeIdx[id]; !exists {
			return id
		}
	}
}

func (s *ShareGrantPropagation) nextCopyIDLocked() string {
	for {
		id := fmt.Sprintf("copy-%d", s.nextCopySeq)
		s.nextCopySeq++
		if _, exists := s.copyIdx[id]; !exists {
			return id
		}
	}
}
