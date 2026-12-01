package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidCampaignID = errors.New("invalid campaign id")
	ErrCampaignExists    = errors.New("campaign already exists")
	ErrCampaignNotFound  = errors.New("campaign not found")
	ErrCampaignLimit     = errors.New("campaign limit reached")
	ErrInvalidAudience   = errors.New("invalid audience member")
	ErrAudienceDuplicate = errors.New("audience member already present")
	ErrAudienceFrozen    = errors.New("campaign audience already frozen")
	ErrCampaignState     = errors.New("campaign state conflict")
	ErrCampaignPausing   = errors.New("campaign is pausing")
	ErrInvalidBatchID    = errors.New("invalid batch id")
	ErrBatchExists       = errors.New("batch already exists")
	ErrBatchInFlight     = errors.New("another batch is in flight")
	ErrBatchNotFound     = errors.New("batch not found")
	ErrInvalidDelivered  = errors.New("invalid delivered count")
	ErrQuotaExhausted    = errors.New("daily quota exhausted")
	ErrNoRecipients      = errors.New("no recipients available")
	ErrBadSnapshot       = errors.New("malformed campaign snapshot")
)

// Campaign lifecycle states.
const (
	CampaignStateDraft          = "draft"
	CampaignStateAudienceFrozen = "audience_frozen"
	CampaignStateSending        = "sending"
	CampaignStatePaused         = "paused"
	CampaignStateCompleted      = "completed"
	CampaignStateCanceled       = "canceled"
)

const snapshotVersion = 1
const dayLayout = "2006-01-02"

// NotifyConfig carries the hard limits of the campaign runner.
type NotifyConfig struct {
	DailyQuota   int
	MaxBatchSize int
	MaxCampaigns int
}

// Campaign is the observable state of one notification campaign.
type Campaign struct {
	ID          string
	State       string
	Audience    []string
	Sent        []string
	Tombstone   []string
	Excluded    []string
	Frozen      bool
	Pausing     bool
	Waiting     bool
	InFlight    string
	BatchSeq    int
	CreatedAt   time.Time
	FrozenAt    time.Time
	CompletedAt time.Time
	CanceledAt  time.Time
}

// DedupeReport lists overlapping members excluded from a campaign.
type DedupeReport struct {
	CampaignID string
	Excluded   []string
	Remaining  []string
}

// BatchDispatch is one batch handed to the delivery layer.
type BatchDispatch struct {
	BatchID    string
	CampaignID string
	Recipients []string
	SentAt     time.Time
}

// QuotaUsage reports the shared daily send quota.
type QuotaUsage struct {
	Day   string
	Used  int
	Limit int
}

type notifyBatch struct {
	id         string
	recipients []string
	reserved   int
	day        string
	sentAt     time.Time
}

type notifyCampaign struct {
	id          string
	state       string
	audience    []string
	sent        map[string]struct{}
	tombstone   map[string]struct{}
	excluded    map[string]struct{}
	frozen      bool
	pausing     bool
	waiting     bool
	inFlight    *notifyBatch
	batchSeq    int
	seenBatches map[string]struct{}
	createdAt   time.Time
	frozenAt    time.Time
	completedAt time.Time
	canceledAt  time.Time
	sentDays    map[string]string
}

// NotifyCampaignAudience owns campaign audiences, shared quota and tombstones.
type NotifyCampaignAudience struct {
	mu            sync.RWMutex
	cfg           NotifyConfig
	now           time.Time
	campaigns     map[string]*notifyCampaign
	usage         map[string]int
	sentOnDay     map[string]map[string]struct{}
	reservedOnDay map[string]map[string]struct{}
	tombstones    map[string]struct{}
}

// NewNotifyCampaignAudience builds an empty campaign runner.
func NewNotifyCampaignAudience(cfg NotifyConfig) *NotifyCampaignAudience {
	now := time.Now()
	runner := &NotifyCampaignAudience{
		cfg:           cfg,
		now:           now,
		campaigns:     make(map[string]*notifyCampaign),
		usage:         map[string]int{dayOf(now): 0},
		sentOnDay:     make(map[string]map[string]struct{}),
		reservedOnDay: make(map[string]map[string]struct{}),
		tombstones:    make(map[string]struct{}),
	}
	return runner
}

// Config returns the limits the runner was built with.
func (n *NotifyCampaignAudience) Config() NotifyConfig {
	return n.cfg
}

// SetNow moves the runner clock.
func (n *NotifyCampaignAudience) SetNow(now time.Time) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.now = now
	if _, ok := n.usage[dayOf(now)]; !ok {
		n.usage[dayOf(now)] = 0
	}
}

// CreateCampaign registers a draft campaign with a stable audience.
func (n *NotifyCampaignAudience) CreateCampaign(campaignID string, audience []string) (Campaign, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if strings.TrimSpace(campaignID) == "" {
		return Campaign{}, ErrInvalidCampaignID
	}
	if _, ok := n.campaigns[campaignID]; ok {
		return Campaign{}, ErrCampaignExists
	}
	if len(audience) == 0 {
		return Campaign{}, ErrInvalidAudience
	}

	members := make(map[string]struct{}, len(audience))
	for _, member := range audience {
		if strings.TrimSpace(member) == "" {
			return Campaign{}, ErrInvalidAudience
		}
		members[member] = struct{}{}
	}
	if len(n.campaigns) >= n.cfg.MaxCampaigns {
		return Campaign{}, ErrCampaignLimit
	}

	c := &notifyCampaign{
		id:          campaignID,
		state:       CampaignStateDraft,
		audience:    sortedCopy(members),
		sent:        make(map[string]struct{}),
		tombstone:   make(map[string]struct{}),
		excluded:    make(map[string]struct{}),
		seenBatches: make(map[string]struct{}),
		createdAt:   n.now,
		sentDays:    make(map[string]string),
	}
	n.campaigns[campaignID] = c
	return n.viewLocked(c), nil
}

// FreezeAudience freezes the campaign audience into a stable identity set.
func (n *NotifyCampaignAudience) FreezeAudience(campaignID string) (Campaign, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	c, err := n.campaignLocked(campaignID)
	if err != nil {
		return Campaign{}, err
	}
	if c.state != CampaignStateDraft {
		return Campaign{}, ErrCampaignState
	}
	n.freezeLocked(c)
	return n.viewLocked(c), nil
}

// DedupeAcrossCampaigns finds members already covered by same-day campaigns.
func (n *NotifyCampaignAudience) DedupeAcrossCampaigns(campaignID string) (DedupeReport, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	c, err := n.campaignLocked(campaignID)
	if err != nil {
		return DedupeReport{}, err
	}
	if c.state != CampaignStateDraft {
		return DedupeReport{}, ErrCampaignState
	}

	covered := n.coverageForDedupeLocked(c, dayOf(c.createdAt))
	excluded := make(map[string]struct{})
	remaining := make([]string, 0, len(c.audience))
	for _, member := range c.audience {
		if _, ok := covered[member]; ok {
			excluded[member] = struct{}{}
			continue
		}
		remaining = append(remaining, member)
	}
	c.excluded = excluded
	return DedupeReport{
		CampaignID: campaignID,
		Excluded:   sortedCopy(excluded),
		Remaining:  remaining,
	}, nil
}

// Start freezes the audience and starts the campaign in one step.
func (n *NotifyCampaignAudience) Start(campaignID string) (Campaign, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	c, err := n.campaignLocked(campaignID)
	if err != nil {
		return Campaign{}, err
	}
	switch c.state {
	case CampaignStateDraft:
		n.freezeLocked(c)
	case CampaignStateAudienceFrozen:
		// Already frozen by FreezeAudience; start without changing the audience.
	default:
		return Campaign{}, ErrCampaignState
	}

	c.state = CampaignStateSending
	c.pausing = false
	c.waiting = false
	return n.viewLocked(c), nil
}

// SendBatch dispatches the next batch of eligible members.
func (n *NotifyCampaignAudience) SendBatch(campaignID, batchID string) (BatchDispatch, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	c, err := n.campaignLocked(campaignID)
	if err != nil {
		return BatchDispatch{}, err
	}
	if strings.TrimSpace(batchID) == "" {
		return BatchDispatch{}, ErrInvalidBatchID
	}
	if c.state != CampaignStateSending {
		return BatchDispatch{}, ErrCampaignState
	}
	if c.pausing {
		return BatchDispatch{}, ErrCampaignPausing
	}
	if _, ok := c.seenBatches[batchID]; ok {
		return BatchDispatch{}, ErrBatchExists
	}
	if c.inFlight != nil {
		return BatchDispatch{}, ErrBatchInFlight
	}

	day := dayOf(n.now)
	recipients := n.nextRecipientsLocked(c, day)
	if len(recipients) == 0 {
		return BatchDispatch{}, ErrNoRecipients
	}
	if n.usage[day]+len(recipients) > n.cfg.DailyQuota {
		c.waiting = true
		return BatchDispatch{}, ErrQuotaExhausted
	}

	n.usage[day] += len(recipients)
	dayReserved := n.reservedMembersLocked(day)
	for _, member := range recipients {
		dayReserved[member] = struct{}{}
	}
	batch := &notifyBatch{
		id:         batchID,
		recipients: append([]string(nil), recipients...),
		reserved:   len(recipients),
		day:        day,
		sentAt:     n.now,
	}
	c.inFlight = batch
	c.batchSeq++
	c.seenBatches[batchID] = struct{}{}
	c.waiting = false

	return BatchDispatch{
		BatchID:    batchID,
		CampaignID: campaignID,
		Recipients: append([]string(nil), recipients...),
		SentAt:     n.now,
	}, nil
}

// CompleteBatch records the delivery receipt of an in-flight batch.
func (n *NotifyCampaignAudience) CompleteBatch(campaignID, batchID string, delivered int) (Campaign, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	c, err := n.campaignLocked(campaignID)
	if err != nil {
		return Campaign{}, err
	}
	if strings.TrimSpace(batchID) == "" {
		return Campaign{}, ErrInvalidBatchID
	}
	if c.state != CampaignStateSending {
		return Campaign{}, ErrCampaignState
	}
	if c.inFlight == nil || c.inFlight.id != batchID {
		return Campaign{}, ErrBatchNotFound
	}
	if delivered < 0 || delivered > len(c.inFlight.recipients) {
		return Campaign{}, ErrInvalidDelivered
	}

	batch := c.inFlight
	for i := 0; i < delivered; i++ {
		member := batch.recipients[i]
		c.sent[member] = struct{}{}
		c.sentDays[member] = batch.day
		n.sentMembersLocked(batch.day)[member] = struct{}{}
	}
	n.releaseReservationLocked(batch, delivered)
	c.inFlight = nil

	if c.pausing {
		c.state = CampaignStatePaused
		c.pausing = false
		c.waiting = false
	} else if len(n.nextRecipientsLocked(c, dayOf(n.now))) == 0 {
		c.state = CampaignStateCompleted
		c.completedAt = n.now
		c.waiting = false
	}
	return n.viewLocked(c), nil
}

// Pause stops new batches and waits for in-flight receipts.
func (n *NotifyCampaignAudience) Pause(campaignID string) (Campaign, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	c, err := n.campaignLocked(campaignID)
	if err != nil {
		return Campaign{}, err
	}
	if c.state != CampaignStateSending || c.pausing {
		return Campaign{}, ErrCampaignState
	}
	if c.inFlight != nil {
		c.pausing = true
		c.waiting = false
		return n.viewLocked(c), nil
	}
	c.state = CampaignStatePaused
	c.waiting = false
	return n.viewLocked(c), nil
}

// Resume continues a paused campaign after the sent set.
func (n *NotifyCampaignAudience) Resume(campaignID string) (Campaign, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	c, err := n.campaignLocked(campaignID)
	if err != nil {
		return Campaign{}, err
	}
	if c.state != CampaignStatePaused {
		return Campaign{}, ErrCampaignState
	}
	c.state = CampaignStateSending
	c.pausing = false
	c.waiting = false
	return n.viewLocked(c), nil
}

// Cancel writes a tombstone for unsent members and keeps sent notices.
func (n *NotifyCampaignAudience) Cancel(campaignID string) (Campaign, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	c, err := n.campaignLocked(campaignID)
	if err != nil {
		return Campaign{}, err
	}
	switch c.state {
	case CampaignStateDraft, CampaignStateAudienceFrozen, CampaignStateSending, CampaignStatePaused:
	default:
		return Campaign{}, ErrCampaignState
	}

	if c.inFlight != nil {
		n.releaseReservationLocked(c.inFlight, 0)
		c.inFlight = nil
	}
	for _, member := range c.audience {
		if _, sent := c.sent[member]; sent {
			continue
		}
		c.tombstone[member] = struct{}{}
		n.tombstones[member] = struct{}{}
	}
	c.state = CampaignStateCanceled
	c.pausing = false
	c.waiting = false
	c.canceledAt = n.now
	return n.viewLocked(c), nil
}

// Reopen returns a canceled campaign to the frozen audience state.
func (n *NotifyCampaignAudience) Reopen(campaignID string) (Campaign, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	c, err := n.campaignLocked(campaignID)
	if err != nil {
		return Campaign{}, err
	}
	if c.state != CampaignStateCanceled {
		return Campaign{}, ErrCampaignState
	}
	c.state = CampaignStateAudienceFrozen
	c.frozen = true
	c.pausing = false
	c.waiting = false
	c.canceledAt = time.Time{}
	c.inFlight = nil
	return n.viewLocked(c), nil
}

// AddAudienceMember appends a member before the audience is frozen.
func (n *NotifyCampaignAudience) AddAudienceMember(campaignID, userID string) error {
	n.mu.Lock()
	defer n.mu.Unlock()

	c, err := n.campaignLocked(campaignID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(userID) == "" {
		return ErrInvalidAudience
	}
	if c.frozen || c.state != CampaignStateDraft {
		return ErrAudienceFrozen
	}
	for _, member := range c.audience {
		if member == userID {
			return ErrAudienceDuplicate
		}
	}
	c.audience = append(c.audience, userID)
	sort.Strings(c.audience)
	return nil
}

// CampaignState returns a copy of one campaign.
func (n *NotifyCampaignAudience) CampaignState(campaignID string) (Campaign, bool) {
	n.mu.RLock()
	defer n.mu.RUnlock()

	c, ok := n.campaigns[campaignID]
	if !ok {
		return Campaign{}, false
	}
	return n.viewLocked(c), true
}

// DailyUsage returns the shared quota usage of one day.
func (n *NotifyCampaignAudience) DailyUsage(day string) (QuotaUsage, bool) {
	n.mu.RLock()
	defer n.mu.RUnlock()

	used, ok := n.usage[day]
	if !ok {
		return QuotaUsage{}, false
	}
	return QuotaUsage{Day: day, Used: used, Limit: n.cfg.DailyQuota}, true
}

type batchSnapshot struct {
	ID         string    `json:"id"`
	Recipients []string  `json:"recipients"`
	Reserved   int       `json:"reserved"`
	Day        string    `json:"day"`
	SentAt     time.Time `json:"sent_at"`
}

type campaignSnapshot struct {
	ID          string            `json:"id"`
	State       string            `json:"state"`
	Audience    []string          `json:"audience"`
	Sent        []string          `json:"sent"`
	Tombstone   []string          `json:"tombstone"`
	Excluded    []string          `json:"excluded"`
	Frozen      bool              `json:"frozen"`
	Pausing     bool              `json:"pausing"`
	Waiting     bool              `json:"waiting"`
	InFlight    *batchSnapshot    `json:"in_flight,omitempty"`
	BatchSeq    int               `json:"batch_seq"`
	SeenBatches []string          `json:"seen_batches"`
	CreatedAt   time.Time         `json:"created_at"`
	FrozenAt    time.Time         `json:"frozen_at"`
	CompletedAt time.Time         `json:"completed_at"`
	CancelledAt time.Time         `json:"cancelled_at"`
	SentDays    map[string]string `json:"sent_days"`
}

type usageSnapshot struct {
	Day  string `json:"day"`
	Used int    `json:"used"`
}

type snapshotPayload struct {
	Version   int                `json:"version"`
	Campaigns []campaignSnapshot `json:"campaigns"`
	Usage     []usageSnapshot    `json:"usage"`
}

// Snapshot serialises campaigns, quota usage and sent sets.
func (n *NotifyCampaignAudience) Snapshot() ([]byte, error) {
	n.mu.RLock()
	defer n.mu.RUnlock()

	payload := snapshotPayload{Version: snapshotVersion}
	ids := make([]string, 0, len(n.campaigns))
	for id := range n.campaigns {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	payload.Campaigns = make([]campaignSnapshot, 0, len(ids))
	for _, id := range ids {
		c := n.campaigns[id]
		cs := campaignSnapshot{
			ID:          c.id,
			State:       c.state,
			Audience:    cloneStrings(c.audience),
			Sent:        sortedCopy(c.sent),
			Tombstone:   sortedCopy(c.tombstone),
			Excluded:    sortedCopy(c.excluded),
			Frozen:      c.frozen,
			Pausing:     c.pausing,
			Waiting:     c.waiting,
			BatchSeq:    c.batchSeq,
			SeenBatches: sortedCopy(c.seenBatches),
			CreatedAt:   c.createdAt,
			FrozenAt:    c.frozenAt,
			CompletedAt: c.completedAt,
			CancelledAt: c.canceledAt,
			SentDays:    cloneStringMap(c.sentDays),
		}
		if c.inFlight != nil {
			cs.InFlight = &batchSnapshot{
				ID:         c.inFlight.id,
				Recipients: cloneStrings(c.inFlight.recipients),
				Reserved:   c.inFlight.reserved,
				Day:        c.inFlight.day,
				SentAt:     c.inFlight.sentAt,
			}
		}
		payload.Campaigns = append(payload.Campaigns, cs)
	}

	days := make([]string, 0, len(n.usage))
	for day := range n.usage {
		days = append(days, day)
	}
	sort.Strings(days)
	payload.Usage = make([]usageSnapshot, 0, len(days))
	for _, day := range days {
		payload.Usage = append(payload.Usage, usageSnapshot{Day: day, Used: n.usage[day]})
	}
	return json.Marshal(payload)
}

// Restore replaces the runner content with a snapshot payload.
func (n *NotifyCampaignAudience) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	campaigns := make(map[string]*notifyCampaign, len(payload.Campaigns))
	usage := make(map[string]int, len(payload.Usage))
	for _, item := range payload.Usage {
		if strings.TrimSpace(item.Day) == "" || item.Used < 0 || item.Used > n.cfg.DailyQuota {
			return ErrBadSnapshot
		}
		if _, err := time.Parse(dayLayout, item.Day); err != nil {
			return ErrBadSnapshot
		}
		if _, ok := usage[item.Day]; ok {
			return ErrBadSnapshot
		}
		usage[item.Day] = item.Used
	}
	if n.cfg.MaxCampaigns >= 0 && len(payload.Campaigns) > n.cfg.MaxCampaigns {
		return ErrBadSnapshot
	}

	for _, item := range payload.Campaigns {
		if strings.TrimSpace(item.ID) == "" || !validState(item.State) {
			return ErrBadSnapshot
		}
		if _, ok := campaigns[item.ID]; ok {
			return ErrBadSnapshot
		}
		audienceSet, ok := normalizeSnapshotSet(item.Audience, false)
		if !ok {
			return ErrBadSnapshot
		}
		audience := sortedCopy(audienceSet)
		sent, ok := normalizeSnapshotSet(item.Sent, false)
		if !ok {
			return ErrBadSnapshot
		}
		tombstone, ok := normalizeSnapshotSet(item.Tombstone, false)
		if !ok {
			return ErrBadSnapshot
		}
		excluded, ok := normalizeSnapshotSet(item.Excluded, false)
		if !ok {
			return ErrBadSnapshot
		}
		seenBatches, ok := normalizeSnapshotSet(item.SeenBatches, false)
		if !ok {
			return ErrBadSnapshot
		}
		for member := range sent {
			if _, ok := audienceSet[member]; !ok {
				return ErrBadSnapshot
			}
		}
		for member := range tombstone {
			if _, ok := audienceSet[member]; !ok {
				return ErrBadSnapshot
			}
			if _, ok := sent[member]; ok {
				return ErrBadSnapshot
			}
		}
		sentDays := make(map[string]string, len(item.SentDays))
		for member, day := range item.SentDays {
			if strings.TrimSpace(member) == "" || strings.TrimSpace(day) == "" {
				return ErrBadSnapshot
			}
			if _, ok := sent[member]; !ok {
				return ErrBadSnapshot
			}
			if _, err := time.Parse(dayLayout, day); err != nil {
				return ErrBadSnapshot
			}
			sentDays[member] = day
		}
		for member := range sent {
			if _, ok := sentDays[member]; !ok {
				return ErrBadSnapshot
			}
		}

		var inFlight *notifyBatch
		if item.InFlight != nil {
			if item.State != CampaignStateSending || strings.TrimSpace(item.InFlight.ID) == "" {
				return ErrBadSnapshot
			}
			recipientsSet, ok := normalizeSnapshotSet(item.InFlight.Recipients, true)
			if !ok || item.InFlight.Reserved != len(recipientsSet) || item.InFlight.Reserved == 0 || item.InFlight.Reserved > n.cfg.MaxBatchSize {
				return ErrBadSnapshot
			}
			recipients := sortedCopy(recipientsSet)
			if _, err := time.Parse(dayLayout, item.InFlight.Day); err != nil {
				return ErrBadSnapshot
			}
			if used, ok := usage[item.InFlight.Day]; !ok || used < item.InFlight.Reserved {
				return ErrBadSnapshot
			}
			inFlight = &notifyBatch{
				id:         item.InFlight.ID,
				recipients: recipients,
				reserved:   item.InFlight.Reserved,
				day:        item.InFlight.Day,
				sentAt:     item.InFlight.SentAt,
			}
			if _, ok := seenBatches[item.InFlight.ID]; !ok {
				return ErrBadSnapshot
			}
		}
		if item.State != CampaignStateSending && (item.InFlight != nil || item.Pausing) {
			return ErrBadSnapshot
		}
		if item.BatchSeq < 0 {
			return ErrBadSnapshot
		}

		campaigns[item.ID] = &notifyCampaign{
			id:          item.ID,
			state:       item.State,
			audience:    audience,
			sent:        sent,
			tombstone:   tombstone,
			excluded:    excluded,
			frozen:      item.Frozen,
			pausing:     item.Pausing,
			waiting:     item.Waiting,
			inFlight:    inFlight,
			batchSeq:    item.BatchSeq,
			seenBatches: seenBatches,
			createdAt:   item.CreatedAt,
			frozenAt:    item.FrozenAt,
			completedAt: item.CompletedAt,
			canceledAt:  item.CancelledAt,
			sentDays:    sentDays,
		}
	}

	sentOnDay := make(map[string]map[string]struct{})
	reservedOnDay := make(map[string]map[string]struct{})
	tombstones := make(map[string]struct{})
	for _, c := range campaigns {
		for member, day := range c.sentDays {
			members := sentOnDay[day]
			if members == nil {
				members = make(map[string]struct{})
				sentOnDay[day] = members
			}
			members[member] = struct{}{}
		}
		for member := range c.tombstone {
			tombstones[member] = struct{}{}
		}
		if c.inFlight != nil {
			members := reservedOnDay[c.inFlight.day]
			if members == nil {
				members = make(map[string]struct{})
				reservedOnDay[c.inFlight.day] = members
			}
			for _, member := range c.inFlight.recipients {
				members[member] = struct{}{}
			}
		}
	}

	n.mu.Lock()
	n.campaigns = campaigns
	n.usage = usage
	n.sentOnDay = sentOnDay
	n.reservedOnDay = reservedOnDay
	n.tombstones = tombstones
	n.mu.Unlock()
	return nil
}

func (n *NotifyCampaignAudience) campaignLocked(campaignID string) (*notifyCampaign, error) {
	c, ok := n.campaigns[campaignID]
	if !ok {
		return nil, ErrCampaignNotFound
	}
	return c, nil
}

func (n *NotifyCampaignAudience) freezeLocked(c *notifyCampaign) {
	audience := make([]string, 0, len(c.audience))
	for _, member := range c.audience {
		if _, ok := c.excluded[member]; ok {
			continue
		}
		if _, ok := c.sent[member]; ok {
			continue
		}
		if _, ok := c.tombstone[member]; ok {
			continue
		}
		audience = append(audience, member)
	}
	sort.Strings(audience)
	c.audience = audience
	c.frozen = true
	c.frozenAt = n.now
	c.state = CampaignStateAudienceFrozen
}

func (n *NotifyCampaignAudience) coverageForDedupeLocked(target *notifyCampaign, day string) map[string]struct{} {
	covered := make(map[string]struct{})
	for id, other := range n.campaigns {
		if id == target.id || dayOf(other.createdAt) != day {
			continue
		}
		for _, member := range other.audience {
			covered[member] = struct{}{}
		}
		for member := range other.sent {
			covered[member] = struct{}{}
		}
	}
	return covered
}

func (n *NotifyCampaignAudience) coverageForSendLocked(target *notifyCampaign, day string) map[string]struct{} {
	covered := make(map[string]struct{})
	targetDay := dayOf(target.createdAt)
	for id, other := range n.campaigns {
		if id == target.id {
			continue
		}
		if dayOf(other.createdAt) == targetDay || dayOf(other.createdAt) == day {
			for _, member := range other.audience {
				covered[member] = struct{}{}
			}
			for member := range other.sent {
				covered[member] = struct{}{}
			}
		}
	}
	return covered
}

func (n *NotifyCampaignAudience) nextRecipientsLocked(c *notifyCampaign, day string) []string {
	if n.cfg.MaxBatchSize <= 0 {
		return nil
	}
	covered := n.coverageForSendLocked(c, day)
	daySent := n.sentOnDay[day]
	dayReserved := n.reservedOnDay[day]
	capacity := n.cfg.MaxBatchSize
	if capacity > len(c.audience) {
		capacity = len(c.audience)
	}
	recipients := make([]string, 0, capacity)
	for _, member := range c.audience {
		if len(recipients) >= n.cfg.MaxBatchSize {
			break
		}
		if _, ok := c.sent[member]; ok {
			continue
		}
		if _, ok := c.excluded[member]; ok {
			continue
		}
		if _, ok := c.tombstone[member]; ok {
			continue
		}
		if _, ok := n.tombstones[member]; ok {
			continue
		}
		if _, ok := daySent[member]; ok {
			continue
		}
		if _, ok := dayReserved[member]; ok {
			continue
		}
		if _, ok := covered[member]; ok {
			continue
		}
		recipients = append(recipients, member)
	}
	return recipients
}

func (n *NotifyCampaignAudience) releaseReservationLocked(batch *notifyBatch, delivered int) {
	release := len(batch.recipients) - delivered
	if release < 0 {
		release = 0
	}
	if used := n.usage[batch.day]; used >= release {
		n.usage[batch.day] = used - release
	} else {
		n.usage[batch.day] = 0
	}
	if reserved := n.reservedOnDay[batch.day]; reserved != nil {
		for _, member := range batch.recipients {
			delete(reserved, member)
		}
	}
}

func (n *NotifyCampaignAudience) sentMembersLocked(day string) map[string]struct{} {
	members := n.sentOnDay[day]
	if members == nil {
		members = make(map[string]struct{})
		n.sentOnDay[day] = members
	}
	return members
}

func (n *NotifyCampaignAudience) reservedMembersLocked(day string) map[string]struct{} {
	members := n.reservedOnDay[day]
	if members == nil {
		members = make(map[string]struct{})
		n.reservedOnDay[day] = members
	}
	return members
}

func (n *NotifyCampaignAudience) viewLocked(c *notifyCampaign) Campaign {
	inFlight := ""
	if c.inFlight != nil {
		inFlight = c.inFlight.id
	}
	return Campaign{
		ID:          c.id,
		State:       c.state,
		Audience:    cloneStrings(c.audience),
		Sent:        sortedCopy(c.sent),
		Tombstone:   sortedCopy(c.tombstone),
		Excluded:    sortedCopy(c.excluded),
		Frozen:      c.frozen,
		Pausing:     c.pausing,
		Waiting:     c.waiting,
		InFlight:    inFlight,
		BatchSeq:    c.batchSeq,
		CreatedAt:   c.createdAt,
		FrozenAt:    c.frozenAt,
		CompletedAt: c.completedAt,
		CanceledAt:  c.canceledAt,
	}
}

func dayOf(t time.Time) string {
	return t.Format(dayLayout)
}

func validState(state string) bool {
	switch state {
	case CampaignStateDraft, CampaignStateAudienceFrozen, CampaignStateSending,
		CampaignStatePaused, CampaignStateCompleted, CampaignStateCanceled:
		return true
	default:
		return false
	}
}

func normalizeSnapshotSet(members []string, requireMembers bool) (map[string]struct{}, bool) {
	if requireMembers && len(members) == 0 {
		return nil, false
	}
	set := make(map[string]struct{}, len(members))
	for _, member := range members {
		if strings.TrimSpace(member) == "" {
			return nil, false
		}
		// Duplicates are canonicalised rather than treated as corruption.
		set[member] = struct{}{}
	}
	return set, true
}

func sortedCopy(set map[string]struct{}) []string {
	members := make([]string, 0, len(set))
	for member := range set {
		members = append(members, member)
	}
	sort.Strings(members)
	return members
}

func cloneStrings(values []string) []string {
	return append([]string(nil), values...)
}

func cloneStringMap(values map[string]string) map[string]string {
	cloned := make(map[string]string, len(values))
	for key, value := range values {
		cloned[key] = value
	}
	return cloned
}
