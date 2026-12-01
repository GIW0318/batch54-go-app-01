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

type noticeRecord struct {
	state       NoticeState
	timeZone    string
	startMinute int
	endMinute   int
}

type summaryRecord struct {
	state NoticeState
}

// NotifyQuietWindow owns recipients, quiet windows and held notices.
type NotifyQuietWindow struct {
	mu         sync.Mutex
	cfg        NotifyConfig
	recipients map[string]Recipient
	notices    map[string]*noticeRecord
	summaries  map[string]*summaryRecord
}

// NewNotifyQuietWindow builds an empty quiet window gate.
func NewNotifyQuietWindow(cfg NotifyConfig) *NotifyQuietWindow {
	return &NotifyQuietWindow{
		cfg:        cfg,
		recipients: make(map[string]Recipient),
		notices:    make(map[string]*noticeRecord),
		summaries:  make(map[string]*summaryRecord),
	}
}

// Config returns the limits the gate was built with.
func (g *NotifyQuietWindow) Config() NotifyConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetRecipient registers the time zone and quiet window of one receiver.
func (g *NotifyQuietWindow) SetRecipient(recipientID, timeZone string, startMinute, endMinute int) (Recipient, error) {
	if _, err := loadZone(timeZone); err != nil {
		return Recipient{}, err
	}
	if !validWindow(startMinute, endMinute) {
		return Recipient{}, ErrInvalidWindow
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInit()

	recipient := Recipient{
		ID:          recipientID,
		TimeZone:    timeZone,
		StartMinute: startMinute,
		EndMinute:   endMinute,
	}
	g.recipients[recipientID] = recipient
	return recipient, nil
}

// Recipient returns one registered receiver.
func (g *NotifyQuietWindow) Recipient(recipientID string) (Recipient, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	recipient, ok := g.recipients[recipientID]
	return recipient, ok
}

// Schedule places one notification at an instant for a receiver.
func (g *NotifyQuietWindow) Schedule(noticeID, recipientID string, at time.Time, urgency string) (NoticeState, error) {
	if strings.TrimSpace(noticeID) == "" {
		return NoticeState{}, ErrInvalidNotice
	}
	if !validUrgency(urgency) {
		return NoticeState{}, ErrInvalidUrgency
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInit()

	recipient, ok := g.recipients[recipientID]
	if !ok {
		return NoticeState{}, ErrRecipientNotFound
	}
	if _, exists := g.notices[noticeID]; exists {
		return NoticeState{}, ErrNoticeExists
	}
	if _, exists := g.summaries[noticeID]; exists {
		return NoticeState{}, ErrNoticeExists
	}
	if len(g.notices) >= g.cfg.MaxNotices {
		return NoticeState{}, ErrNoticeLimit
	}

	loc, _ := time.LoadLocation(recipient.TimeZone)
	record := &noticeRecord{
		timeZone:    recipient.TimeZone,
		startMinute: recipient.StartMinute,
		endMinute:   recipient.EndMinute,
		state: NoticeState{
			NoticeID:    noticeID,
			RecipientID: recipientID,
			Urgency:     urgency,
			State:       NoticeScheduled,
			ScheduledAt: at,
			ReleaseAt:   at,
		},
	}

	if urgency == UrgencyUrgent {
		record.state.State = NoticeReleased
		record.state.Deliveries = 1
		g.notices[noticeID] = record
		return copyNotice(record.state), nil
	}

	verdict := evaluateWindow(recipientID, loc, recipient.StartMinute, recipient.EndMinute, at)
	if verdict.InWindow {
		record.state.State = NoticeHeld
		record.state.ReleaseAt = verdict.WindowEnd
		g.notices[noticeID] = record
		g.addHeld(record)
		return g.heldNoticeState(record), nil
	}

	g.notices[noticeID] = record
	return copyNotice(record.state), nil
}

// EvaluateWindow judges one instant against the receiver local window.
func (g *NotifyQuietWindow) EvaluateWindow(recipientID string, at time.Time) (WindowVerdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	recipient, ok := g.recipients[recipientID]
	if !ok {
		return WindowVerdict{}, ErrRecipientNotFound
	}
	loc, err := loadZone(recipient.TimeZone)
	if err != nil {
		return WindowVerdict{}, err
	}
	return evaluateWindow(recipientID, loc, recipient.StartMinute, recipient.EndMinute, at), nil
}

// Hold parks one scheduled notification until its window ends.
func (g *NotifyQuietWindow) Hold(noticeID string) (NoticeState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.notices[noticeID]
	if !ok {
		return NoticeState{}, ErrNoticeNotFound
	}
	switch record.state.State {
	case NoticeHeld:
		return copyNotice(record.state), ErrNoticeHeld
	case NoticeReleased:
		return copyNotice(record.state), ErrAlreadyReleased
	case NoticeCancelled:
		return copyNotice(record.state), ErrAlreadyCancelled
	case NoticeScheduled:
	default:
		return copyNotice(record.state), ErrNotHeld
	}

	loc, err := loadZone(record.timeZone)
	if err != nil {
		return copyNotice(record.state), err
	}
	verdict := evaluateWindow(record.state.RecipientID, loc, record.startMinute, record.endMinute, record.state.ScheduledAt)
	record.state.State = NoticeHeld
	record.state.ReleaseAt = verdict.WindowEnd
	g.addHeld(record)
	return g.heldNoticeState(record), nil
}

// RescheduleHeld re-holds a held notification under a new zone and window.
func (g *NotifyQuietWindow) RescheduleHeld(noticeID, timeZone string, startMinute, endMinute int) (NoticeState, error) {
	loc, err := loadZone(timeZone)
	if err != nil {
		return NoticeState{}, err
	}
	if !validWindow(startMinute, endMinute) {
		return NoticeState{}, ErrInvalidWindow
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.notices[noticeID]
	if !ok {
		if _, summaryOK := g.summaries[noticeID]; summaryOK {
			return NoticeState{}, ErrNotHeld
		}
		return NoticeState{}, ErrNoticeNotFound
	}
	switch record.state.State {
	case NoticeHeld:
	case NoticeReleased:
		return copyNotice(record.state), ErrAlreadyReleased
	case NoticeCancelled:
		return copyNotice(record.state), ErrAlreadyCancelled
	default:
		return copyNotice(record.state), ErrNotHeld
	}

	// A reschedule applies only to this notification. Pull it out of a merged
	// summary first so that sibling notices keep their old release instants.
	g.removeFromSummary(record)

	record.timeZone = timeZone
	record.startMinute = startMinute
	record.endMinute = endMinute
	verdict := evaluateWindow(record.state.RecipientID, loc, startMinute, endMinute, record.state.ScheduledAt)
	record.state.ReleaseAt = verdict.WindowEnd
	record.state.State = NoticeHeld
	g.addHeld(record)
	return g.heldNoticeState(record), nil
}

// Release sends a held or scheduled notification at most once.
func (g *NotifyQuietWindow) Release(noticeID string, at time.Time) (NoticeState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if summary, ok := g.summaries[noticeID]; ok {
		return g.releaseSummary(summary, at)
	}
	record, ok := g.notices[noticeID]
	if !ok {
		return NoticeState{}, ErrNoticeNotFound
	}
	switch record.state.State {
	case NoticeReleased:
		return copyNotice(record.state), nil
	case NoticeCancelled:
		return copyNotice(record.state), ErrAlreadyCancelled
	}

	record.state.State = NoticeReleased
	record.state.ReleaseAt = at
	record.state.Deliveries++
	g.refreshSummaryFor(record.state.RecipientID)
	return copyNotice(record.state), nil
}

// Cancel discards a notification that has not been released.
func (g *NotifyQuietWindow) Cancel(noticeID string) (NoticeState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if summary, ok := g.summaries[noticeID]; ok {
		return g.cancelSummary(summary)
	}
	record, ok := g.notices[noticeID]
	if !ok {
		return NoticeState{}, ErrNoticeNotFound
	}
	switch record.state.State {
	case NoticeReleased:
		return copyNotice(record.state), ErrAlreadyReleased
	case NoticeCancelled:
		return copyNotice(record.state), nil
	}

	record.state.State = NoticeCancelled
	g.refreshSummaryFor(record.state.RecipientID)
	return copyNotice(record.state), nil
}

// SetUrgency marks one held notification urgent and releases it once.
func (g *NotifyQuietWindow) SetUrgency(noticeID, urgency string) (NoticeState, error) {
	if !validUrgency(urgency) {
		return NoticeState{}, ErrInvalidUrgency
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if summary, ok := g.summaries[noticeID]; ok {
		if urgency == UrgencyUrgent && summary.state.State == NoticeHeld {
			return g.releaseSummary(summary, time.Now())
		}
		if summary.state.State == NoticeCancelled {
			return copyNotice(summary.state), ErrAlreadyCancelled
		}
		summary.state.Urgency = urgency
		return copyNotice(summary.state), nil
	}

	record, ok := g.notices[noticeID]
	if !ok {
		return NoticeState{}, ErrNoticeNotFound
	}
	record.state.Urgency = urgency
	switch record.state.State {
	case NoticeCancelled:
		return copyNotice(record.state), ErrAlreadyCancelled
	case NoticeReleased:
		return copyNotice(record.state), nil
	}
	if urgency == UrgencyUrgent {
		g.removeFromSummary(record)
		record.state.State = NoticeReleased
		record.state.ReleaseAt = time.Now()
		record.state.Deliveries++
		g.refreshSummaryFor(record.state.RecipientID)
	}
	return g.noticeState(noticeID), nil
}

// ListHeld lists the held notices of one receiver, earliest release first.
func (g *NotifyQuietWindow) ListHeld(recipientID string) []NoticeState {
	g.mu.Lock()
	defer g.mu.Unlock()

	held := make([]NoticeState, 0)
	for _, record := range g.notices {
		if record.state.RecipientID != recipientID || record.state.State != NoticeHeld {
			continue
		}
		if record.state.Deliveries != 0 {
			continue
		}
		if g.isMerged(record.state.NoticeID) {
			continue
		}
		held = append(held, copyNotice(record.state))
	}
	if summary, ok := g.summaries[summaryID(recipientID)]; ok && summary.state.State == NoticeHeld {
		held = append(held, copyNotice(summary.state))
	}

	sort.Slice(held, func(i, j int) bool {
		if held[i].ReleaseAt.Equal(held[j].ReleaseAt) {
			return held[i].NoticeID < held[j].NoticeID
		}
		return held[i].ReleaseAt.Before(held[j].ReleaseAt)
	})
	return held
}

// Notice returns one notification state.
func (g *NotifyQuietWindow) Notice(noticeID string) (NoticeState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if summary, ok := g.summaries[noticeID]; ok {
		return copyNotice(summary.state), true
	}
	record, ok := g.notices[noticeID]
	if !ok {
		return NoticeState{}, false
	}
	return copyNotice(record.state), true
}

// Snapshot serialises recipients, notices and hold records.
func (g *NotifyQuietWindow) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snap := snapshot{
		Version:    snapshotVersion,
		Config:     g.cfg,
		Recipients: make([]persistedRecipient, 0, len(g.recipients)),
		Notices:    make([]persistedNotice, 0, len(g.notices)),
		Summaries:  make([]persistedSummary, 0, len(g.summaries)),
	}
	for _, recipient := range g.recipients {
		snap.Recipients = append(snap.Recipients, persistedRecipient{Recipient: recipient})
	}
	sort.Slice(snap.Recipients, func(i, j int) bool {
		return snap.Recipients[i].ID < snap.Recipients[j].ID
	})
	for _, record := range g.notices {
		snap.Notices = append(snap.Notices, persistedNotice{
			State:       copyNotice(record.state),
			TimeZone:    record.timeZone,
			StartMinute: record.startMinute,
			EndMinute:   record.endMinute,
		})
	}
	sort.Slice(snap.Notices, func(i, j int) bool {
		return snap.Notices[i].State.NoticeID < snap.Notices[j].State.NoticeID
	})
	for _, summary := range g.summaries {
		snap.Summaries = append(snap.Summaries, persistedSummary{State: copyNotice(summary.state)})
	}
	sort.Slice(snap.Summaries, func(i, j int) bool {
		return snap.Summaries[i].State.NoticeID < snap.Summaries[j].State.NoticeID
	})
	return json.Marshal(snap)
}

// Restore reloads a snapshot produced by Snapshot.
func (g *NotifyQuietWindow) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	recipients, notices, summaries, err := decodeSnapshot(snap)
	if err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snap.Config
	g.recipients = recipients
	g.notices = notices
	g.summaries = summaries
	return nil
}

func (g *NotifyQuietWindow) ensureInit() {
	if g.recipients == nil {
		g.recipients = make(map[string]Recipient)
	}
	if g.notices == nil {
		g.notices = make(map[string]*noticeRecord)
	}
	if g.summaries == nil {
		g.summaries = make(map[string]*summaryRecord)
	}
}

func (g *NotifyQuietWindow) noticeState(noticeID string) NoticeState {
	record := g.notices[noticeID]
	if record == nil {
		return NoticeState{}
	}
	return copyNotice(record.state)
}

func (g *NotifyQuietWindow) heldNoticeState(record *noticeRecord) NoticeState {
	if record != nil && g.isMerged(record.state.NoticeID) {
		if summary, ok := g.summaries[summaryID(record.state.RecipientID)]; ok {
			return copyNotice(summary.state)
		}
	}
	if record == nil {
		return NoticeState{}
	}
	return copyNotice(record.state)
}

func (g *NotifyQuietWindow) addHeld(record *noticeRecord) {
	if record == nil || record.state.State != NoticeHeld {
		return
	}
	individualHeld := g.countIndividualHeld(record.state.RecipientID)
	if !g.isMerged(record.state.NoticeID) {
		individualHeld--
	}
	if individualHeld < maxInt(g.cfg.MaxHeldPerRecipient, 0) {
		return
	}
	g.mergeIntoSummary(record)
}

func (g *NotifyQuietWindow) countIndividualHeld(recipientID string) int {
	count := 0
	for _, record := range g.notices {
		if record.state.RecipientID == recipientID && record.state.State == NoticeHeld && !g.isMerged(record.state.NoticeID) {
			count++
		}
	}
	return count
}

func (g *NotifyQuietWindow) mergeIntoSummary(record *noticeRecord) {
	id := summaryID(record.state.RecipientID)
	summary, ok := g.summaries[id]
	if !ok || summary.state.State != NoticeHeld {
		summary = &summaryRecord{state: NoticeState{
			NoticeID:    id,
			RecipientID: record.state.RecipientID,
			Urgency:     UrgencyNormal,
			State:       NoticeHeld,
			ScheduledAt: record.state.ScheduledAt,
			ReleaseAt:   record.state.ReleaseAt,
		}}
		g.summaries[id] = summary
	}
	if !containsID(summary.state.MergedIDs, record.state.NoticeID) {
		summary.state.MergedIDs = append(summary.state.MergedIDs, record.state.NoticeID)
		sort.Strings(summary.state.MergedIDs)
	}
	if summary.state.ScheduledAt.IsZero() || record.state.ScheduledAt.Before(summary.state.ScheduledAt) {
		summary.state.ScheduledAt = record.state.ScheduledAt
	}
	if summary.state.ReleaseAt.IsZero() || record.state.ReleaseAt.Before(summary.state.ReleaseAt) {
		summary.state.ReleaseAt = record.state.ReleaseAt
	}
}

func (g *NotifyQuietWindow) isMerged(noticeID string) bool {
	for _, summary := range g.summaries {
		if summary.state.State != NoticeHeld {
			continue
		}
		if containsID(summary.state.MergedIDs, noticeID) {
			if record, ok := g.notices[noticeID]; ok && record.state.State == NoticeHeld {
				return true
			}
		}
	}
	return false
}

func (g *NotifyQuietWindow) removeFromSummary(record *noticeRecord) {
	if record == nil {
		return
	}
	for id, summary := range g.summaries {
		if !containsID(summary.state.MergedIDs, record.state.NoticeID) {
			continue
		}
		summary.state.MergedIDs = removeID(summary.state.MergedIDs, record.state.NoticeID)
		if len(summary.state.MergedIDs) == 0 {
			delete(g.summaries, id)
			continue
		}
		g.refreshSummary(summary)
	}
}

func (g *NotifyQuietWindow) refreshSummaryFor(recipientID string) {
	if summary, ok := g.summaries[summaryID(recipientID)]; ok {
		g.refreshSummary(summary)
	}
}

func (g *NotifyQuietWindow) refreshSummary(summary *summaryRecord) {
	if summary == nil || summary.state.State != NoticeHeld {
		return
	}
	var releaseAt time.Time
	deliveries := 0
	for _, noticeID := range summary.state.MergedIDs {
		record, ok := g.notices[noticeID]
		if !ok {
			continue
		}
		deliveries += record.state.Deliveries
		if record.state.State != NoticeHeld {
			continue
		}
		if releaseAt.IsZero() || record.state.ReleaseAt.Before(releaseAt) {
			releaseAt = record.state.ReleaseAt
		}
	}
	summary.state.Deliveries = deliveries
	if releaseAt.IsZero() {
		allReleased := true
		for _, noticeID := range summary.state.MergedIDs {
			record, ok := g.notices[noticeID]
			if !ok || record.state.State != NoticeReleased {
				allReleased = false
				break
			}
		}
		if allReleased && len(summary.state.MergedIDs) > 0 {
			summary.state.State = NoticeReleased
		} else {
			for _, noticeID := range summary.state.MergedIDs {
				if record, ok := g.notices[noticeID]; ok && record.state.State == NoticeCancelled {
					summary.state.State = NoticeCancelled
					break
				}
			}
		}
	} else {
		summary.state.ReleaseAt = releaseAt
	}
}

func (g *NotifyQuietWindow) releaseSummary(summary *summaryRecord, at time.Time) (NoticeState, error) {
	switch summary.state.State {
	case NoticeReleased:
		return copyNotice(summary.state), nil
	case NoticeCancelled:
		return copyNotice(summary.state), ErrAlreadyCancelled
	}
	delivered := 0
	for _, noticeID := range summary.state.MergedIDs {
		record, ok := g.notices[noticeID]
		if !ok {
			continue
		}
		switch record.state.State {
		case NoticeHeld:
			record.state.State = NoticeReleased
			record.state.ReleaseAt = at
			record.state.Deliveries++
			delivered++
		case NoticeScheduled:
			record.state.State = NoticeReleased
			record.state.ReleaseAt = at
			record.state.Deliveries++
			delivered++
		}
	}
	summary.state.State = NoticeReleased
	summary.state.ReleaseAt = at
	summary.state.Deliveries += delivered
	return copyNotice(summary.state), nil
}

func (g *NotifyQuietWindow) cancelSummary(summary *summaryRecord) (NoticeState, error) {
	switch summary.state.State {
	case NoticeReleased:
		return copyNotice(summary.state), ErrAlreadyReleased
	case NoticeCancelled:
		return copyNotice(summary.state), nil
	}
	for _, noticeID := range summary.state.MergedIDs {
		record, ok := g.notices[noticeID]
		if !ok {
			continue
		}
		if record.state.State != NoticeReleased && record.state.State != NoticeCancelled {
			record.state.State = NoticeCancelled
		}
	}
	summary.state.State = NoticeCancelled
	return copyNotice(summary.state), nil
}

func loadZone(timeZone string) (*time.Location, error) {
	if strings.TrimSpace(timeZone) == "" {
		return nil, ErrInvalidTimeZone
	}
	loc, err := time.LoadLocation(timeZone)
	if err != nil {
		return nil, ErrInvalidTimeZone
	}
	return loc, nil
}

func validWindow(startMinute, endMinute int) bool {
	if startMinute < 0 || endMinute < 0 || startMinute > 24*60 || endMinute > 24*60 {
		return false
	}
	return startMinute != endMinute
}

func validUrgency(urgency string) bool {
	return urgency == UrgencyNormal || urgency == UrgencyUrgent
}

func evaluateWindow(recipientID string, loc *time.Location, startMinute, endMinute int, at time.Time) WindowVerdict {
	local := at.In(loc)
	minute := local.Hour()*60 + local.Minute()
	year, month, day := local.Date()

	var windowStart, windowEnd time.Time
	inWindow := false

	if startMinute < endMinute {
		windowStart = localDateAt(loc, year, month, day, startMinute)
		windowEnd = localDateAt(loc, year, month, day, endMinute)
		if minute >= startMinute && minute < endMinute {
			inWindow = true
		} else if minute >= endMinute {
			nextDay := time.Date(year, month, day+1, 0, 0, 0, 0, loc)
			ny, nm, nd := nextDay.Date()
			windowStart = localDateAt(loc, ny, nm, nd, startMinute)
			windowEnd = localDateAt(loc, ny, nm, nd, endMinute)
		}
	} else {
		if minute >= startMinute {
			windowStart = localDateAt(loc, year, month, day, startMinute)
			nextDay := time.Date(year, month, day+1, 0, 0, 0, 0, loc)
			ny, nm, nd := nextDay.Date()
			windowEnd = localDateAt(loc, ny, nm, nd, endMinute)
			inWindow = true
		} else if minute < endMinute {
			previousDay := time.Date(year, month, day-1, 0, 0, 0, 0, loc)
			py, pm, pd := previousDay.Date()
			windowStart = localDateAt(loc, py, pm, pd, startMinute)
			windowEnd = localDateAt(loc, year, month, day, endMinute)
			inWindow = true
		} else {
			windowStart = localDateAt(loc, year, month, day, startMinute)
			nextDay := time.Date(year, month, day+1, 0, 0, 0, 0, loc)
			ny, nm, nd := nextDay.Date()
			windowEnd = localDateAt(loc, ny, nm, nd, endMinute)
		}
	}

	releaseAt := at
	if inWindow {
		releaseAt = windowEnd
	}
	return WindowVerdict{
		RecipientID: recipientID,
		InWindow:    inWindow,
		LocalTime:   local,
		WindowStart: windowStart,
		WindowEnd:   windowEnd,
		ReleaseAt:   releaseAt,
	}
}

func localDateAt(loc *time.Location, year int, month time.Month, day, minute int) time.Time {
	return time.Date(year, month, day, minute/60, minute%60, 0, 0, loc)
}

func copyNotice(state NoticeState) NoticeState {
	if state.MergedIDs != nil {
		state.MergedIDs = append([]string(nil), state.MergedIDs...)
	}
	return state
}

func summaryID(recipientID string) string {
	return SummaryNoticePrefix + recipientID
}

func containsID(ids []string, id string) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}
	return false
}

func removeID(ids []string, id string) []string {
	out := ids[:0]
	for _, candidate := range ids {
		if candidate != id {
			out = append(out, candidate)
		}
	}
	return out
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

const snapshotVersion = 1

type snapshot struct {
	Version    int                  `json:"version"`
	Config     NotifyConfig         `json:"config"`
	Recipients []persistedRecipient `json:"recipients"`
	Notices    []persistedNotice    `json:"notices"`
	Summaries  []persistedSummary   `json:"summaries"`
}

type persistedRecipient struct {
	Recipient
}

type persistedNotice struct {
	State       NoticeState `json:"state"`
	TimeZone    string      `json:"time_zone"`
	StartMinute int         `json:"start_minute"`
	EndMinute   int         `json:"end_minute"`
}

type persistedSummary struct {
	State NoticeState `json:"state"`
}

func decodeSnapshot(snap snapshot) (map[string]Recipient, map[string]*noticeRecord, map[string]*summaryRecord, error) {
	if snap.Version != snapshotVersion {
		return nil, nil, nil, ErrBadSnapshot
	}
	recipients := make(map[string]Recipient, len(snap.Recipients))
	for _, persisted := range snap.Recipients {
		recipient := persisted.Recipient
		if _, err := loadZone(recipient.TimeZone); err != nil {
			return nil, nil, nil, ErrBadSnapshot
		}
		if !validWindow(recipient.StartMinute, recipient.EndMinute) {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := recipients[recipient.ID]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		recipients[recipient.ID] = recipient
	}

	notices := make(map[string]*noticeRecord, len(snap.Notices))
	for _, persisted := range snap.Notices {
		state := copyNotice(persisted.State)
		if state.NoticeID == "" || state.RecipientID == "" {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, ok := recipients[state.RecipientID]; !ok {
			return nil, nil, nil, ErrBadSnapshot
		}
		if state.State != NoticeScheduled && state.State != NoticeHeld && state.State != NoticeReleased && state.State != NoticeCancelled {
			return nil, nil, nil, ErrBadSnapshot
		}
		if !validUrgency(state.Urgency) || state.Deliveries < 0 {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := notices[state.NoticeID]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, err := loadZone(persisted.TimeZone); err != nil {
			return nil, nil, nil, ErrBadSnapshot
		}
		if !validWindow(persisted.StartMinute, persisted.EndMinute) {
			return nil, nil, nil, ErrBadSnapshot
		}
		notices[state.NoticeID] = &noticeRecord{
			state:       state,
			timeZone:    persisted.TimeZone,
			startMinute: persisted.StartMinute,
			endMinute:   persisted.EndMinute,
		}
	}

	summaries := make(map[string]*summaryRecord, len(snap.Summaries))
	mergedSeen := make(map[string]bool)
	for _, persisted := range snap.Summaries {
		state := copyNotice(persisted.State)
		if state.NoticeID == "" || state.RecipientID == "" {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, ok := recipients[state.RecipientID]; !ok {
			return nil, nil, nil, ErrBadSnapshot
		}
		if !strings.HasPrefix(state.NoticeID, SummaryNoticePrefix) {
			return nil, nil, nil, ErrBadSnapshot
		}
		if state.State != NoticeHeld && state.State != NoticeReleased && state.State != NoticeCancelled {
			return nil, nil, nil, ErrBadSnapshot
		}
		if !validUrgency(state.Urgency) || state.Deliveries < 0 {
			return nil, nil, nil, ErrBadSnapshot
		}
		if _, exists := summaries[state.NoticeID]; exists {
			return nil, nil, nil, ErrBadSnapshot
		}
		for _, noticeID := range state.MergedIDs {
			if _, ok := notices[noticeID]; !ok {
				return nil, nil, nil, ErrBadSnapshot
			}
			if mergedSeen[noticeID] {
				return nil, nil, nil, ErrBadSnapshot
			}
			mergedSeen[noticeID] = true
		}
		summaries[state.NoticeID] = &summaryRecord{state: state}
	}

	return recipients, notices, summaries, nil
}
