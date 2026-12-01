package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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

// ShareGrantPropagation owns grants, pending upgrades and conflict copies.
type ShareGrantPropagation struct {
	cfg ShareConfig
}

// NewShareGrantPropagation builds an empty sharing module.
func NewShareGrantPropagation(cfg ShareConfig) *ShareGrantPropagation {
	return &ShareGrantPropagation{cfg: cfg}
}

// Config returns the limits the module was built with.
func (s *ShareGrantPropagation) Config() ShareConfig {
	return s.cfg
}

// SetNow moves the module clock.
func (s *ShareGrantPropagation) SetNow(now time.Time) {
}

// AddCollaborator adds one collaborator with an initial level.
func (s *ShareGrantPropagation) AddCollaborator(resourceID, collaboratorID, level string) (GrantView, error) {
	return GrantView{}, errNotImplemented
}

// SetLevel applies a downgrade immediately or rejects an unconfirmed upgrade.
func (s *ShareGrantPropagation) SetLevel(resourceID, collaboratorID, level, actorID string) (GrantView, error) {
	return GrantView{}, errNotImplemented
}

// Downgrade applies a lower level immediately.
func (s *ShareGrantPropagation) Downgrade(resourceID, collaboratorID, level, actorID string) (GrantView, error) {
	return GrantView{}, errNotImplemented
}

// RequestUpgrade opens a pending upgrade for the collaborator to confirm.
func (s *ShareGrantPropagation) RequestUpgrade(resourceID, collaboratorID, level, actorID string) (GrantChange, error) {
	return GrantChange{}, errNotImplemented
}

// ConfirmUpgrade applies a pending upgrade.
func (s *ShareGrantPropagation) ConfirmUpgrade(changeID string) (GrantChange, error) {
	return GrantChange{}, errNotImplemented
}

// RejectUpgrade rejects a pending upgrade without changing the level.
func (s *ShareGrantPropagation) RejectUpgrade(changeID string) (GrantChange, error) {
	return GrantChange{}, errNotImplemented
}

// ValidateWrite checks a write against the server-side current level.
func (s *ShareGrantPropagation) ValidateWrite(resourceID, collaboratorID, sessionID, body string) (WriteDecision, error) {
	return WriteDecision{}, errNotImplemented
}

// PendingUpgrades lists pending upgrade changes of one resource.
func (s *ShareGrantPropagation) PendingUpgrades(resourceID string) []GrantChange {
	return nil
}

// GrantFor returns one collaborator's current grant view.
func (s *ShareGrantPropagation) GrantFor(resourceID, collaboratorID string) (GrantView, bool) {
	return GrantView{}, false
}

// SetResourceBody stores the resource body for write comparisons.
func (s *ShareGrantPropagation) SetResourceBody(resourceID, body string) error {
	return errNotImplemented
}

// ResourceBody returns the current resource body.
func (s *ShareGrantPropagation) ResourceBody(resourceID string) (string, error) {
	return "", errNotImplemented
}

// ConflictCopies lists conflict copies created for one resource.
func (s *ShareGrantPropagation) ConflictCopies(resourceID string) []ConflictCopy {
	return nil
}

// Changes lists grant changes of one resource.
func (s *ShareGrantPropagation) Changes(resourceID string) []GrantChange {
	return nil
}

// Snapshot serialises grants, changes, bodies and conflict copies.
func (s *ShareGrantPropagation) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the module content with a snapshot payload.
func (s *ShareGrantPropagation) Restore(data []byte) error {
	return errNotImplemented
}
