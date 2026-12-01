package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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

// NotifyCampaignAudience owns campaign audiences, shared quota and tombstones.
type NotifyCampaignAudience struct {
	cfg NotifyConfig
}

// NewNotifyCampaignAudience builds an empty campaign runner.
func NewNotifyCampaignAudience(cfg NotifyConfig) *NotifyCampaignAudience {
	return &NotifyCampaignAudience{cfg: cfg}
}

// Config returns the limits the runner was built with.
func (n *NotifyCampaignAudience) Config() NotifyConfig {
	return n.cfg
}

// SetNow moves the runner clock.
func (n *NotifyCampaignAudience) SetNow(now time.Time) {
}

// CreateCampaign registers a draft campaign with a stable audience.
func (n *NotifyCampaignAudience) CreateCampaign(campaignID string, audience []string) (Campaign, error) {
	return Campaign{}, errNotImplemented
}

// FreezeAudience freezes the campaign audience into a stable identity set.
func (n *NotifyCampaignAudience) FreezeAudience(campaignID string) (Campaign, error) {
	return Campaign{}, errNotImplemented
}

// DedupeAcrossCampaigns finds members already covered by same-day campaigns.
func (n *NotifyCampaignAudience) DedupeAcrossCampaigns(campaignID string) (DedupeReport, error) {
	return DedupeReport{}, errNotImplemented
}

// Start freezes the audience and starts the campaign in one step.
func (n *NotifyCampaignAudience) Start(campaignID string) (Campaign, error) {
	return Campaign{}, errNotImplemented
}

// SendBatch dispatches the next batch of eligible members.
func (n *NotifyCampaignAudience) SendBatch(campaignID, batchID string) (BatchDispatch, error) {
	return BatchDispatch{}, errNotImplemented
}

// CompleteBatch records the delivery receipt of an in-flight batch.
func (n *NotifyCampaignAudience) CompleteBatch(campaignID, batchID string, delivered int) (Campaign, error) {
	return Campaign{}, errNotImplemented
}

// Pause stops new batches and waits for in-flight receipts.
func (n *NotifyCampaignAudience) Pause(campaignID string) (Campaign, error) {
	return Campaign{}, errNotImplemented
}

// Resume continues a paused campaign after the sent set.
func (n *NotifyCampaignAudience) Resume(campaignID string) (Campaign, error) {
	return Campaign{}, errNotImplemented
}

// Cancel writes a tombstone for unsent members and keeps sent notices.
func (n *NotifyCampaignAudience) Cancel(campaignID string) (Campaign, error) {
	return Campaign{}, errNotImplemented
}

// Reopen returns a canceled campaign to the frozen audience state.
func (n *NotifyCampaignAudience) Reopen(campaignID string) (Campaign, error) {
	return Campaign{}, errNotImplemented
}

// AddAudienceMember appends a member before the audience is frozen.
func (n *NotifyCampaignAudience) AddAudienceMember(campaignID, userID string) error {
	return errNotImplemented
}

// CampaignState returns a copy of one campaign.
func (n *NotifyCampaignAudience) CampaignState(campaignID string) (Campaign, bool) {
	return Campaign{}, false
}

// DailyUsage returns the shared quota usage of one day.
func (n *NotifyCampaignAudience) DailyUsage(day string) (QuotaUsage, bool) {
	return QuotaUsage{}, false
}

// Snapshot serialises campaigns, quota usage and sent sets.
func (n *NotifyCampaignAudience) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the runner content with a snapshot payload.
func (n *NotifyCampaignAudience) Restore(data []byte) error {
	return errNotImplemented
}
