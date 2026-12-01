package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidPlanID       = errors.New("invalid publish plan id")
	ErrInvalidContentID    = errors.New("invalid content id")
	ErrInvalidZone         = errors.New("invalid effective time zone")
	ErrInvalidScheduleTime = errors.New("invalid schedule time")

	ErrPlanExists       = errors.New("publish plan already exists")
	ErrPlanNotFound     = errors.New("publish plan not found")
	ErrContentNotFound  = errors.New("content has no revision")
	ErrRevisionExists   = errors.New("content revision already saved")
	ErrRevisionNotFound = errors.New("content revision not found")
	ErrInvalidRevision  = errors.New("invalid content revision")

	ErrVersionLocked    = errors.New("publish plan already has a version lock")
	ErrContentConflict  = errors.New("another plan of the same content claims this instant")
	ErrStateConflict    = errors.New("publish plan state conflict")
	ErrAlreadyPublished = errors.New("content already published, archive it instead")

	ErrBadSnapshot = errors.New("malformed publish schedule snapshot")
)

// Publish plan states.
const (
	PlanStateDraft     = "draft"
	PlanStateScheduled = "scheduled"
	PlanStatePending   = "pending"
	PlanStatePublished = "published"
	PlanStateWithdrawn = "withdrawn"
	PlanStateArchived  = "archived"
)

// ScheduleConfig carries the limits of the publish calendar.
type ScheduleConfig struct {
	DefaultZone        string
	PublishLead        time.Duration
	MaxRevisions       int
	MaxPlansPerContent int
}

// ContentRevision is one saved revision of an editable content item.
type ContentRevision struct {
	ContentID string
	Revision  int
	Body      string
	SavedAt   time.Time
}

// PublishPlan is one scheduled publication of a content revision.
type PublishPlan struct {
	PlanID           string
	ContentID        string
	Zone             string
	ScheduledLocal   string
	ScheduledAt      time.Time
	VersionLock      int
	State            string
	CreatedAt        time.Time
	UpdatedAt        time.Time
	LockedAt         time.Time
	PublishedAt      time.Time
	PublishedVersion int
	SnapshotID       string
	WithdrawReason   string
	ArchivedAt       time.Time
}

// PublishResult reports one plan that reached its publication instant.
type PublishResult struct {
	PlanID      string
	ContentID   string
	Version     int
	SnapshotID  string
	PublishedAt time.Time
}

// PublishSnapshot is the immutable body frozen at publication time.
type PublishSnapshot struct {
	SnapshotID  string
	PlanID      string
	ContentID   string
	Version     int
	Body        string
	PublishedAt time.Time
}

// CollabPublishSchedule owns the content publish calendar.
type CollabPublishSchedule struct {
	cfg ScheduleConfig
}

// NewCollabPublishSchedule builds an empty calendar with the given limits.
func NewCollabPublishSchedule(cfg ScheduleConfig) *CollabPublishSchedule {
	return &CollabPublishSchedule{cfg: cfg}
}

// Config returns the limits the calendar was built with.
func (c *CollabPublishSchedule) Config() ScheduleConfig {
	return c.cfg
}

// SetNow moves the calendar clock used for plan creation and locking.
func (c *CollabPublishSchedule) SetNow(now time.Time) {
}

// SaveContent stores one revision of a content item.
func (c *CollabPublishSchedule) SaveContent(contentID string, revision int, body string) (ContentRevision, error) {
	return ContentRevision{}, errNotImplemented
}

// ContentRevisionAt returns one saved revision of a content item.
func (c *CollabPublishSchedule) ContentRevisionAt(contentID string, revision int) (ContentRevision, bool) {
	return ContentRevision{}, false
}

// CreatePlan opens a publication plan in the declared effective zone.
func (c *CollabPublishSchedule) CreatePlan(planID, contentID, zone, scheduledLocal string) (PublishPlan, error) {
	return PublishPlan{}, errNotImplemented
}

// Reschedule moves a plan without touching its version lock.
func (c *CollabPublishSchedule) Reschedule(planID, scheduledLocal string) (PublishPlan, error) {
	return PublishPlan{}, errNotImplemented
}

// LockVersion pins the content revision a plan will publish.
func (c *CollabPublishSchedule) LockVersion(planID string, revision int) (PublishPlan, error) {
	return PublishPlan{}, errNotImplemented
}

// PublishDue marks plans ready inside the lead window and publishes due ones.
func (c *CollabPublishSchedule) PublishDue(now time.Time) ([]PublishResult, error) {
	return nil, errNotImplemented
}

// Withdraw cancels a plan that has not been published yet.
func (c *CollabPublishSchedule) Withdraw(planID, reason string) (PublishPlan, error) {
	return PublishPlan{}, errNotImplemented
}

// Archive takes published content offline while keeping its publish snapshot.
func (c *CollabPublishSchedule) Archive(planID string) (PublishPlan, error) {
	return PublishPlan{}, errNotImplemented
}

// GetPlan returns a copy of the plan record.
func (c *CollabPublishSchedule) GetPlan(planID string) (PublishPlan, bool) {
	return PublishPlan{}, false
}

// PlanSnapshot returns the immutable snapshot of a published plan.
func (c *CollabPublishSchedule) PlanSnapshot(planID string) (PublishSnapshot, bool) {
	return PublishSnapshot{}, false
}

// Snapshot serialises content, plans and publish snapshots for recovery.
func (c *CollabPublishSchedule) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the calendar content with a snapshot payload.
func (c *CollabPublishSchedule) Restore(data []byte) error {
	return errNotImplemented
}
