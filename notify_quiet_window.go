package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidNotice     = errors.New("invalid notice")
	ErrNoticeExists      = errors.New("notice already scheduled")
	ErrNoticeNotFound    = errors.New("notice not found")
	ErrNoticeLimit       = errors.New("notice limit reached")
	ErrRecipientNotFound = errors.New("recipient not found")
	ErrInvalidTimeZone   = errors.New("invalid time zone")
	ErrInvalidWindow     = errors.New("invalid quiet window")
	ErrInvalidUrgency    = errors.New("invalid urgency")
	ErrNoticeHeld        = errors.New("notice already held")
	ErrNotHeld           = errors.New("notice is not held")
	ErrAlreadyReleased   = errors.New("notice already released")
	ErrAlreadyCancelled  = errors.New("notice is cancelled")
	ErrNotInWindow       = errors.New("time is outside the quiet window")
	ErrHoldLimit         = errors.New("recipient hold limit reached")
	ErrBadSnapshot       = errors.New("malformed quiet window snapshot")
)

// Notice states.
const (
	NoticeScheduled = "scheduled"
	NoticeHeld      = "held"
	NoticeReleased  = "released"
	NoticeCancelled = "cancelled"
)

// Urgency values.
const (
	UrgencyNormal = "normal"
	UrgencyUrgent = "urgent"
)

// SummaryNoticePrefix marks the merged hold summary of one recipient.
const SummaryNoticePrefix = "summary:"

// NotifyConfig carries the hard limits of the quiet window gate.
type NotifyConfig struct {
	MaxHeldPerRecipient int
	MaxNotices          int
}

// Recipient is one receiver with a time zone and a local quiet window.
type Recipient struct {
	ID          string
	TimeZone    string
	StartMinute int
	EndMinute   int
}

// NoticeState is the scheduling state of one notification.
type NoticeState struct {
	NoticeID    string
	RecipientID string
	Urgency     string
	State       string
	ScheduledAt time.Time
	ReleaseAt   time.Time
	Deliveries  int
	MergedIDs   []string
}

// WindowVerdict reports where one instant falls in a recipient window.
type WindowVerdict struct {
	RecipientID string
	InWindow    bool
	LocalTime   time.Time
	WindowStart time.Time
	WindowEnd   time.Time
	ReleaseAt   time.Time
}

// NotifyQuietWindow owns recipients, quiet windows and held notices.
type NotifyQuietWindow struct {
	cfg NotifyConfig
}

// NewNotifyQuietWindow builds an empty quiet window gate.
func NewNotifyQuietWindow(cfg NotifyConfig) *NotifyQuietWindow {
	return &NotifyQuietWindow{cfg: cfg}
}

// Config returns the limits the gate was built with.
func (g *NotifyQuietWindow) Config() NotifyConfig {
	return g.cfg
}

// SetRecipient registers the time zone and quiet window of one receiver.
func (g *NotifyQuietWindow) SetRecipient(recipientID, timeZone string, startMinute, endMinute int) (Recipient, error) {
	return Recipient{}, errNotImplemented
}

// Recipient returns one registered receiver.
func (g *NotifyQuietWindow) Recipient(recipientID string) (Recipient, bool) {
	return Recipient{}, false
}

// Schedule places one notification at an instant for a receiver.
func (g *NotifyQuietWindow) Schedule(noticeID, recipientID string, at time.Time, urgency string) (NoticeState, error) {
	return NoticeState{}, errNotImplemented
}

// EvaluateWindow judges one instant against the receiver local window.
func (g *NotifyQuietWindow) EvaluateWindow(recipientID string, at time.Time) (WindowVerdict, error) {
	return WindowVerdict{}, errNotImplemented
}

// Hold parks one scheduled notification until its window ends.
func (g *NotifyQuietWindow) Hold(noticeID string) (NoticeState, error) {
	return NoticeState{}, errNotImplemented
}

// RescheduleHeld re-holds a held notification under a new zone and window.
func (g *NotifyQuietWindow) RescheduleHeld(noticeID, timeZone string, startMinute, endMinute int) (NoticeState, error) {
	return NoticeState{}, errNotImplemented
}

// Release sends a held or scheduled notification at most once.
func (g *NotifyQuietWindow) Release(noticeID string, at time.Time) (NoticeState, error) {
	return NoticeState{}, errNotImplemented
}

// Cancel discards a notification that has not been released.
func (g *NotifyQuietWindow) Cancel(noticeID string) (NoticeState, error) {
	return NoticeState{}, errNotImplemented
}

// SetUrgency marks one held notification urgent and releases it once.
func (g *NotifyQuietWindow) SetUrgency(noticeID, urgency string) (NoticeState, error) {
	return NoticeState{}, errNotImplemented
}

// ListHeld lists the held notices of one receiver, earliest release first.
func (g *NotifyQuietWindow) ListHeld(recipientID string) []NoticeState {
	return nil
}

// Notice returns one notification state.
func (g *NotifyQuietWindow) Notice(noticeID string) (NoticeState, bool) {
	return NoticeState{}, false
}

// Snapshot serialises recipients, notices and hold records.
func (g *NotifyQuietWindow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore reloads a snapshot produced by Snapshot.
func (g *NotifyQuietWindow) Restore(data []byte) error {
	return errNotImplemented
}
