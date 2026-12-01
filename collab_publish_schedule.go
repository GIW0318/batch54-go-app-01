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
	ErrRevisionLimit    = errors.New("content revision limit reached")
	ErrPlanLimit        = errors.New("publish plan limit reached")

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

const (
	scheduleLayout  = "2006-01-02 15:04"
	snapshotVersion = 1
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
//
// Mutating methods take the same mutex. In particular, a plan state change,
// its version lock and the corresponding immutable publish snapshot are
// committed together. Snapshot only reads while holding that mutex, so it can
// never observe a partially updated plan.
type CollabPublishSchedule struct {
	mu        sync.Mutex
	cfg       ScheduleConfig
	nowFn     func() time.Time
	revisions map[string]map[int]ContentRevision
	plans     map[string]PublishPlan
	snapshots map[string]PublishSnapshot
}

// NewCollabPublishSchedule builds an empty calendar with the given limits.
func NewCollabPublishSchedule(cfg ScheduleConfig) *CollabPublishSchedule {
	return &CollabPublishSchedule{
		cfg:       cfg,
		nowFn:     time.Now,
		revisions: make(map[string]map[int]ContentRevision),
		plans:     make(map[string]PublishPlan),
		snapshots: make(map[string]PublishSnapshot),
	}
}

// Config returns the limits the calendar was built with.
func (c *CollabPublishSchedule) Config() ScheduleConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()
	return c.cfg
}

// SetNow moves the calendar clock used for plan creation and locking.
func (c *CollabPublishSchedule) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()
	c.nowFn = func() time.Time { return now }
}

// SaveContent stores one revision of a content item.
func (c *CollabPublishSchedule) SaveContent(contentID string, revision int, body string) (ContentRevision, error) {
	if strings.TrimSpace(contentID) == "" {
		return ContentRevision{}, ErrInvalidContentID
	}
	if revision <= 0 {
		return ContentRevision{}, ErrInvalidRevision
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()

	content := c.revisions[contentID]
	if content == nil {
		content = make(map[int]ContentRevision)
		c.revisions[contentID] = content
	}
	if _, exists := content[revision]; exists {
		return ContentRevision{}, ErrRevisionExists
	}
	if c.cfg.MaxRevisions > 0 && len(content) >= c.cfg.MaxRevisions {
		return ContentRevision{}, ErrRevisionLimit
	}

	record := ContentRevision{
		ContentID: contentID,
		Revision:  revision,
		Body:      body,
		SavedAt:   c.nowLocked(),
	}
	content[revision] = record
	return record, nil
}

// ContentRevisionAt returns one saved revision of a content item.
func (c *CollabPublishSchedule) ContentRevisionAt(contentID string, revision int) (ContentRevision, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()

	content, ok := c.revisions[contentID]
	if !ok {
		return ContentRevision{}, false
	}
	record, ok := content[revision]
	return record, ok
}

// CreatePlan opens a publication plan in the declared effective zone.
func (c *CollabPublishSchedule) CreatePlan(planID, contentID, zone, scheduledLocal string) (PublishPlan, error) {
	if strings.TrimSpace(planID) == "" {
		return PublishPlan{}, ErrInvalidPlanID
	}
	if strings.TrimSpace(contentID) == "" {
		return PublishPlan{}, ErrContentNotFound
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()

	if len(c.revisions[contentID]) == 0 {
		return PublishPlan{}, ErrContentNotFound
	}

	effectiveZone := strings.TrimSpace(zone)
	if effectiveZone == "" {
		effectiveZone = strings.TrimSpace(c.cfg.DefaultZone)
	}
	loc, err := loadZone(effectiveZone)
	if err != nil {
		return PublishPlan{}, ErrInvalidZone
	}

	scheduledAt, err := parseScheduleLocal(scheduledLocal, loc)
	if err != nil {
		return PublishPlan{}, ErrInvalidScheduleTime
	}
	if _, exists := c.plans[planID]; exists {
		return PublishPlan{}, ErrPlanExists
	}
	if c.cfg.MaxPlansPerContent > 0 && c.planCountForContentLocked(contentID) >= c.cfg.MaxPlansPerContent {
		return PublishPlan{}, ErrPlanLimit
	}

	now := c.nowLocked()
	plan := PublishPlan{
		PlanID:         planID,
		ContentID:      contentID,
		Zone:           effectiveZone,
		ScheduledLocal: scheduledLocal,
		ScheduledAt:    scheduledAt,
		State:          PlanStateDraft,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	c.plans[planID] = plan
	return plan, nil
}

// Reschedule moves a plan without touching its version lock.
func (c *CollabPublishSchedule) Reschedule(planID, scheduledLocal string) (PublishPlan, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()

	plan, ok := c.plans[planID]
	if !ok {
		return PublishPlan{}, ErrPlanNotFound
	}
	switch plan.State {
	case PlanStateDraft, PlanStateScheduled, PlanStatePending:
	default:
		return PublishPlan{}, ErrStateConflict
	}

	loc, err := loadZone(plan.Zone)
	if err != nil {
		return PublishPlan{}, ErrInvalidZone
	}
	scheduledAt, err := parseScheduleLocal(scheduledLocal, loc)
	if err != nil {
		return PublishPlan{}, ErrInvalidScheduleTime
	}
	if c.hasContentClaimLocked(plan.ContentID, scheduledAt, plan.PlanID) {
		return PublishPlan{}, ErrContentConflict
	}

	now := c.nowLocked()
	plan.ScheduledLocal = scheduledLocal
	plan.ScheduledAt = scheduledAt
	plan.UpdatedAt = now
	if plan.VersionLock > 0 {
		if c.insideLeadWindowLocked(plan, now) {
			plan.State = PlanStatePending
		} else {
			plan.State = PlanStateScheduled
		}
	}
	c.plans[planID] = plan
	return plan, nil
}

// LockVersion pins the content revision a plan will publish.
func (c *CollabPublishSchedule) LockVersion(planID string, revision int) (PublishPlan, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()

	plan, ok := c.plans[planID]
	if !ok {
		return PublishPlan{}, ErrPlanNotFound
	}
	switch plan.State {
	case PlanStateDraft:
	case PlanStateScheduled, PlanStatePending:
		return PublishPlan{}, ErrVersionLocked
	default:
		return PublishPlan{}, ErrStateConflict
	}
	if revision <= 0 {
		return PublishPlan{}, ErrInvalidRevision
	}
	content, ok := c.revisions[plan.ContentID]
	if !ok {
		return PublishPlan{}, ErrRevisionNotFound
	}
	if _, ok := content[revision]; !ok {
		return PublishPlan{}, ErrRevisionNotFound
	}
	if c.hasContentClaimLocked(plan.ContentID, plan.ScheduledAt, plan.PlanID) {
		return PublishPlan{}, ErrContentConflict
	}

	now := c.nowLocked()
	plan.VersionLock = revision
	plan.State = PlanStateScheduled
	plan.LockedAt = now
	plan.UpdatedAt = now
	c.plans[planID] = plan
	return plan, nil
}

// PublishDue marks plans ready inside the lead window and publishes due ones.
func (c *CollabPublishSchedule) PublishDue(now time.Time) ([]PublishResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()

	c.nowFn = func() time.Time { return now }

	planIDs := make([]string, 0, len(c.plans))
	for planID := range c.plans {
		planIDs = append(planIDs, planID)
	}
	sort.Strings(planIDs)

	results := make([]PublishResult, 0)
	for _, planID := range planIDs {
		plan := c.plans[planID]
		if plan.State != PlanStateScheduled && plan.State != PlanStatePending {
			continue
		}
		if !c.insideLeadWindowLocked(plan, now) {
			if plan.State == PlanStatePending {
				plan.State = PlanStateScheduled
				plan.UpdatedAt = now
				c.plans[planID] = plan
			}
			continue
		}

		if now.Before(plan.ScheduledAt) {
			if plan.State == PlanStateScheduled {
				plan.State = PlanStatePending
				plan.UpdatedAt = now
				c.plans[planID] = plan
			}
			continue
		}

		if plan.VersionLock <= 0 {
			continue
		}
		revision, ok := c.revisionLocked(plan.ContentID, plan.VersionLock)
		if !ok {
			continue
		}

		snapshotID := publishSnapshotID(plan.PlanID, plan.VersionLock)
		plan.State = PlanStatePublished
		plan.PublishedAt = now
		plan.PublishedVersion = plan.VersionLock
		plan.SnapshotID = snapshotID
		plan.UpdatedAt = now
		c.plans[planID] = plan

		snapshot := PublishSnapshot{
			SnapshotID:  snapshotID,
			PlanID:      plan.PlanID,
			ContentID:   plan.ContentID,
			Version:     plan.VersionLock,
			Body:        revision.Body,
			PublishedAt: now,
		}
		c.snapshots[plan.PlanID] = snapshot
		results = append(results, PublishResult{
			PlanID:      plan.PlanID,
			ContentID:   plan.ContentID,
			Version:     plan.VersionLock,
			SnapshotID:  snapshotID,
			PublishedAt: now,
		})
	}
	return results, nil
}

// Withdraw cancels a plan that has not been published yet.
func (c *CollabPublishSchedule) Withdraw(planID, reason string) (PublishPlan, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()

	plan, ok := c.plans[planID]
	if !ok {
		return PublishPlan{}, ErrPlanNotFound
	}
	switch plan.State {
	case PlanStatePublished:
		return plan, ErrAlreadyPublished
	case PlanStateScheduled, PlanStatePending:
	default:
		return plan, ErrStateConflict
	}

	plan.State = PlanStateWithdrawn
	plan.WithdrawReason = reason
	plan.UpdatedAt = c.nowLocked()
	c.plans[planID] = plan
	return plan, nil
}

// Archive takes published content offline while keeping its publish snapshot.
func (c *CollabPublishSchedule) Archive(planID string) (PublishPlan, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()

	plan, ok := c.plans[planID]
	if !ok {
		return PublishPlan{}, ErrPlanNotFound
	}
	if plan.State != PlanStatePublished {
		return plan, ErrStateConflict
	}

	plan.State = PlanStateArchived
	plan.ArchivedAt = c.nowLocked()
	plan.UpdatedAt = plan.ArchivedAt
	c.plans[planID] = plan
	return plan, nil
}

// GetPlan returns a copy of the plan record.
func (c *CollabPublishSchedule) GetPlan(planID string) (PublishPlan, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()

	plan, ok := c.plans[planID]
	return plan, ok
}

// PlanSnapshot returns the immutable snapshot of a published plan.
func (c *CollabPublishSchedule) PlanSnapshot(planID string) (PublishSnapshot, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()

	snapshot, ok := c.snapshots[planID]
	return snapshot, ok
}

type scheduleSnapshot struct {
	Version   int               `json:"version"`
	Config    ScheduleConfig    `json:"config"`
	Revisions []ContentRevision `json:"revisions"`
	Plans     []PublishPlan     `json:"plans"`
	Snapshots []PublishSnapshot `json:"snapshots"`
}

// Snapshot serialises content, plans and publish snapshots for recovery.
func (c *CollabPublishSchedule) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()

	contentIDs := make([]string, 0, len(c.revisions))
	for contentID := range c.revisions {
		contentIDs = append(contentIDs, contentID)
	}
	sort.Strings(contentIDs)

	revisions := make([]ContentRevision, 0)
	for _, contentID := range contentIDs {
		content := c.revisions[contentID]
		revisionNumbers := make([]int, 0, len(content))
		for revision := range content {
			revisionNumbers = append(revisionNumbers, revision)
		}
		sort.Ints(revisionNumbers)
		for _, revision := range revisionNumbers {
			revisions = append(revisions, content[revision])
		}
	}

	planIDs := make([]string, 0, len(c.plans))
	for planID := range c.plans {
		planIDs = append(planIDs, planID)
	}
	sort.Strings(planIDs)
	plans := make([]PublishPlan, 0, len(planIDs))
	for _, planID := range planIDs {
		plans = append(plans, c.plans[planID])
	}

	snapshotIDs := make([]string, 0, len(c.snapshots))
	for planID := range c.snapshots {
		snapshotIDs = append(snapshotIDs, planID)
	}
	sort.Strings(snapshotIDs)
	snapshots := make([]PublishSnapshot, 0, len(snapshotIDs))
	for _, planID := range snapshotIDs {
		snapshots = append(snapshots, c.snapshots[planID])
	}

	payload := scheduleSnapshot{
		Version:   snapshotVersion,
		Config:    c.cfg,
		Revisions: revisions,
		Plans:     plans,
		Snapshots: snapshots,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the calendar content with a snapshot payload.
//
// The payload is parsed and fully validated before the current state is
// touched. Assignment therefore happens all at once after a valid restore.
func (c *CollabPublishSchedule) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload scheduleSnapshot
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	restored, err := buildRestoredState(payload)
	if err != nil {
		return ErrBadSnapshot
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()
	c.cfg = restored.cfg
	c.revisions = restored.revisions
	c.plans = restored.plans
	c.snapshots = restored.snapshots
	return nil
}

type restoredState struct {
	cfg       ScheduleConfig
	revisions map[string]map[int]ContentRevision
	plans     map[string]PublishPlan
	snapshots map[string]PublishSnapshot
}

func buildRestoredState(payload scheduleSnapshot) (restoredState, error) {
	if payload.Config.MaxRevisions < 0 || payload.Config.MaxPlansPerContent < 0 {
		return restoredState{}, ErrBadSnapshot
	}
	if strings.TrimSpace(payload.Config.DefaultZone) != "" {
		if _, err := loadZone(payload.Config.DefaultZone); err != nil {
			return restoredState{}, ErrBadSnapshot
		}
	}

	revisions := make(map[string]map[int]ContentRevision)
	for _, revision := range payload.Revisions {
		if strings.TrimSpace(revision.ContentID) == "" || revision.Revision <= 0 {
			return restoredState{}, ErrBadSnapshot
		}
		content := revisions[revision.ContentID]
		if content == nil {
			content = make(map[int]ContentRevision)
			revisions[revision.ContentID] = content
		}
		if _, exists := content[revision.Revision]; exists {
			return restoredState{}, ErrBadSnapshot
		}
		content[revision.Revision] = revision
		if payload.Config.MaxRevisions > 0 && len(content) > payload.Config.MaxRevisions {
			return restoredState{}, ErrBadSnapshot
		}
	}

	plans := make(map[string]PublishPlan)
	planCounts := make(map[string]int)
	for _, plan := range payload.Plans {
		if strings.TrimSpace(plan.PlanID) == "" || strings.TrimSpace(plan.ContentID) == "" {
			return restoredState{}, ErrBadSnapshot
		}
		if _, exists := plans[plan.PlanID]; exists {
			return restoredState{}, ErrBadSnapshot
		}
		if len(revisions[plan.ContentID]) == 0 {
			return restoredState{}, ErrBadSnapshot
		}
		loc, err := loadZone(plan.Zone)
		if err != nil {
			return restoredState{}, ErrBadSnapshot
		}
		parsed, err := parseScheduleLocal(plan.ScheduledLocal, loc)
		if err != nil || !parsed.Equal(plan.ScheduledAt) {
			return restoredState{}, ErrBadSnapshot
		}
		if !validPlanState(plan.State) {
			return restoredState{}, ErrBadSnapshot
		}
		if err := validatePlanRecord(plan, revisions[plan.ContentID], payload.Snapshots); err != nil {
			return restoredState{}, err
		}
		plans[plan.PlanID] = plan
		planCounts[plan.ContentID]++
		if payload.Config.MaxPlansPerContent > 0 && planCounts[plan.ContentID] > payload.Config.MaxPlansPerContent {
			return restoredState{}, ErrBadSnapshot
		}
	}

	// Reject a payload that claims two active pending publications for one
	// content item at the same instant.
	for _, plan := range plans {
		if plan.State != PlanStateScheduled && plan.State != PlanStatePending {
			continue
		}
		for otherID, other := range plans {
			if otherID == plan.PlanID || other.ContentID != plan.ContentID || !other.ScheduledAt.Equal(plan.ScheduledAt) {
				continue
			}
			if other.State == PlanStateScheduled || other.State == PlanStatePending {
				return restoredState{}, ErrBadSnapshot
			}
		}
	}

	snapshots := make(map[string]PublishSnapshot)
	for _, snapshot := range payload.Snapshots {
		if snapshot.SnapshotID == "" || snapshot.PlanID == "" || snapshot.ContentID == "" || snapshot.Version <= 0 {
			return restoredState{}, ErrBadSnapshot
		}
		if _, exists := snapshots[snapshot.PlanID]; exists {
			return restoredState{}, ErrBadSnapshot
		}
		plan, ok := plans[snapshot.PlanID]
		if !ok {
			return restoredState{}, ErrBadSnapshot
		}
		if plan.ContentID != snapshot.ContentID || plan.VersionLock != snapshot.Version || plan.SnapshotID != snapshot.SnapshotID {
			return restoredState{}, ErrBadSnapshot
		}
		if plan.State != PlanStatePublished && plan.State != PlanStateArchived {
			return restoredState{}, ErrBadSnapshot
		}
		if !plan.PublishedAt.Equal(snapshot.PublishedAt) {
			return restoredState{}, ErrBadSnapshot
		}
		content, ok := revisions[snapshot.ContentID]
		if !ok {
			return restoredState{}, ErrBadSnapshot
		}
		revision, ok := content[snapshot.Version]
		if !ok || revision.Body != snapshot.Body {
			return restoredState{}, ErrBadSnapshot
		}
		snapshots[snapshot.PlanID] = snapshot
	}

	for _, plan := range plans {
		if plan.State == PlanStatePublished || plan.State == PlanStateArchived {
			if _, ok := snapshots[plan.PlanID]; !ok {
				return restoredState{}, ErrBadSnapshot
			}
		}
	}

	return restoredState{
		cfg:       payload.Config,
		revisions: revisions,
		plans:     plans,
		snapshots: snapshots,
	}, nil
}

func validatePlanRecord(plan PublishPlan, content map[int]ContentRevision, snapshots []PublishSnapshot) error {
	if plan.CreatedAt.IsZero() || plan.UpdatedAt.IsZero() {
		return ErrBadSnapshot
	}
	if plan.VersionLock < 0 {
		return ErrBadSnapshot
	}

	switch plan.State {
	case PlanStateDraft:
		if plan.VersionLock != 0 || !plan.LockedAt.IsZero() || !plan.PublishedAt.IsZero() || plan.PublishedVersion != 0 || plan.SnapshotID != "" || !plan.ArchivedAt.IsZero() {
			return ErrBadSnapshot
		}
	case PlanStateScheduled, PlanStatePending:
		if plan.VersionLock <= 0 || plan.LockedAt.IsZero() || !plan.PublishedAt.IsZero() || plan.PublishedVersion != 0 || plan.SnapshotID != "" || !plan.ArchivedAt.IsZero() {
			return ErrBadSnapshot
		}
		if _, ok := content[plan.VersionLock]; !ok {
			return ErrBadSnapshot
		}
	case PlanStateWithdrawn:
		if plan.VersionLock <= 0 || plan.LockedAt.IsZero() || !plan.PublishedAt.IsZero() || plan.PublishedVersion != 0 || plan.SnapshotID != "" || !plan.ArchivedAt.IsZero() {
			return ErrBadSnapshot
		}
		if _, ok := content[plan.VersionLock]; !ok {
			return ErrBadSnapshot
		}
	case PlanStatePublished, PlanStateArchived:
		if plan.VersionLock <= 0 || plan.LockedAt.IsZero() || plan.PublishedAt.IsZero() || plan.PublishedVersion != plan.VersionLock || plan.SnapshotID == "" {
			return ErrBadSnapshot
		}
		if plan.State == PlanStatePublished && !plan.ArchivedAt.IsZero() {
			return ErrBadSnapshot
		}
		if plan.State == PlanStateArchived && plan.ArchivedAt.IsZero() {
			return ErrBadSnapshot
		}
		if _, ok := content[plan.VersionLock]; !ok {
			return ErrBadSnapshot
		}
		found := false
		for _, snapshot := range snapshots {
			if snapshot.PlanID == plan.PlanID && snapshot.SnapshotID == plan.SnapshotID && snapshot.PublishedAt.Equal(plan.PublishedAt) {
				found = true
				break
			}
		}
		if !found {
			return ErrBadSnapshot
		}
	}
	return nil
}

func validPlanState(state string) bool {
	switch state {
	case PlanStateDraft, PlanStateScheduled, PlanStatePending, PlanStatePublished, PlanStateWithdrawn, PlanStateArchived:
		return true
	default:
		return false
	}
}

func (c *CollabPublishSchedule) ensureInitLocked() {
	if c.nowFn == nil {
		c.nowFn = time.Now
	}
	if c.revisions == nil {
		c.revisions = make(map[string]map[int]ContentRevision)
	}
	if c.plans == nil {
		c.plans = make(map[string]PublishPlan)
	}
	if c.snapshots == nil {
		c.snapshots = make(map[string]PublishSnapshot)
	}
}

func (c *CollabPublishSchedule) nowLocked() time.Time {
	return c.nowFn()
}

func (c *CollabPublishSchedule) revisionLocked(contentID string, revision int) (ContentRevision, bool) {
	content, ok := c.revisions[contentID]
	if !ok {
		return ContentRevision{}, false
	}
	record, ok := content[revision]
	return record, ok
}

func (c *CollabPublishSchedule) planCountForContentLocked(contentID string) int {
	count := 0
	for _, plan := range c.plans {
		if plan.ContentID == contentID {
			count++
		}
	}
	return count
}

func (c *CollabPublishSchedule) hasContentClaimLocked(contentID string, at time.Time, exceptPlanID string) bool {
	for planID, plan := range c.plans {
		if planID == exceptPlanID || plan.ContentID != contentID || !plan.ScheduledAt.Equal(at) {
			continue
		}
		switch plan.State {
		case PlanStateScheduled, PlanStatePending, PlanStatePublished:
			return true
		}
	}
	return false
}

func (c *CollabPublishSchedule) insideLeadWindowLocked(plan PublishPlan, now time.Time) bool {
	return !now.Before(plan.ScheduledAt.Add(-c.cfg.PublishLead))
}

func publishSnapshotID(planID string, revision int) string {
	return planID + "@" + strconv.Itoa(revision)
}

func parseScheduleLocal(local string, loc *time.Location) (time.Time, error) {
	return time.ParseInLocation(scheduleLayout, local, loc)
}

func loadZone(zone string) (*time.Location, error) {
	zone = strings.TrimSpace(zone)
	if zone == "" {
		return nil, ErrInvalidZone
	}
	if loc, err := time.LoadLocation(zone); err == nil {
		return loc, nil
	}

	candidate := zone
	upper := strings.ToUpper(candidate)
	if strings.HasPrefix(upper, "UTC") {
		candidate = candidate[3:]
	} else if strings.HasPrefix(upper, "GMT") {
		candidate = candidate[3:]
	}
	if candidate == "" || candidate[0] != '+' && candidate[0] != '-' {
		return nil, ErrInvalidZone
	}

	seconds, ok := parseOffsetSeconds(candidate)
	if !ok {
		return nil, ErrInvalidZone
	}
	return time.FixedZone(zone, seconds), nil
}

func parseOffsetSeconds(offset string) (int, bool) {
	if len(offset) < 2 || offset[0] != '+' && offset[0] != '-' {
		return 0, false
	}
	sign := 1
	if offset[0] == '-' {
		sign = -1
	}
	value := offset[1:]

	var hours, minutes int
	switch {
	case strings.Contains(value, ":"):
		parts := strings.Split(value, ":")
		if len(parts) != 2 || len(parts[0]) == 0 || len(parts[1]) == 0 {
			return 0, false
		}
		var err error
		hours, err = strconv.Atoi(parts[0])
		if err != nil {
			return 0, false
		}
		minutes, err = strconv.Atoi(parts[1])
		if err != nil {
			return 0, false
		}
	case len(value) == 4:
		var err error
		hours, err = strconv.Atoi(value[:2])
		if err != nil {
			return 0, false
		}
		minutes, err = strconv.Atoi(value[2:])
		if err != nil {
			return 0, false
		}
	default:
		var err error
		hours, err = strconv.Atoi(value)
		if err != nil {
			return 0, false
		}
	}
	if hours < 0 || hours > 23 || minutes < 0 || minutes > 59 {
		return 0, false
	}
	return sign * (hours*3600 + minutes*60), true
}
