package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidItemID     = errors.New("invalid content item id")
	ErrInvalidPanelID    = errors.New("invalid review panel id")
	ErrInvalidMemberID   = errors.New("invalid panel member id")
	ErrInvalidActionID   = errors.New("invalid enforcement action id")
	ErrPanelExists       = errors.New("review panel already exists")
	ErrPanelActive       = errors.New("content item already has an open panel")
	ErrPanelNotFound     = errors.New("review panel not found")
	ErrPanelClosed       = errors.New("review panel already concluded")
	ErrInvalidMembers    = errors.New("invalid panel member set")
	ErrNotPanelMember    = errors.New("member does not belong to the panel")
	ErrAlreadyVoted      = errors.New("member already voted in this round")
	ErrNoVote            = errors.New("member has not voted in this round")
	ErrInvalidVerdict    = errors.New("invalid review verdict")
	ErrThresholdNotMet   = errors.New("panel vote threshold not met")
	ErrEnforcementFrozen = errors.New("enforcement frozen by an open panel")
	ErrActionExists      = errors.New("enforcement action already recorded")
	ErrBadSnapshot       = errors.New("malformed review panel snapshot")
)

// Review panel states.
const (
	PanelStateOpen      = "panel_open"
	PanelStateConcluded = "concluded"
)

// Review verdicts.
const (
	VerdictUphold = "uphold"
	VerdictRevise = "revise"
	VerdictRemand = "remand"
)

// Enforcement action kinds and states.
const (
	ActionTakedown     = "takedown"
	ActionRelease      = "release"
	ActionStateApplied = "applied"
)

// PanelConfig carries the vote threshold and the minimum panel size.
type PanelConfig struct {
	Threshold  int
	MinMembers int
}

// ReviewVote is one member's current vote in a round.
type ReviewVote struct {
	MemberID string
	Verdict  string
}

// ReviewPanel is one deliberation round of one content item.
type ReviewPanel struct {
	PanelID      string
	ItemID       string
	State        string
	Round        int
	Members      []string
	Votes        []ReviewVote
	FinalVerdict string
	OpenedAt     time.Time
	ConcludedAt  time.Time
}

// PanelTally counts distinct members per verdict.
type PanelTally struct {
	PanelID   string
	Counts    map[string]int
	Total     int
	Threshold int
	Reached   bool
}

// EnforcementAction is one already dispatched disposition.
type EnforcementAction struct {
	ActionID   string
	ItemID     string
	Kind       string
	State      string
	RecordedAt time.Time
}

// EnforcementState is the freeze switch and applied actions of one item.
type EnforcementState struct {
	ItemID  string
	Frozen  bool
	Applied []EnforcementAction
}

// CollabReviewPanel isolates votes by deliberation round and gates new
// enforcement actions while a panel is open.
type CollabReviewPanel struct {
	mu           sync.Mutex
	cfg          PanelConfig
	now          time.Time
	panels       map[string]*ReviewPanel
	itemRounds   map[string]int
	activeByItem map[string]string
	enforcements map[string]*EnforcementState
}

// NewCollabReviewPanel builds an empty review panel coordinator.
func NewCollabReviewPanel(cfg PanelConfig) *CollabReviewPanel {
	if cfg.Threshold <= 0 {
		cfg.Threshold = 2
	}
	if cfg.MinMembers <= 0 {
		cfg.MinMembers = 2
	}
	return &CollabReviewPanel{
		cfg:          cfg,
		panels:       make(map[string]*ReviewPanel),
		itemRounds:   make(map[string]int),
		activeByItem: make(map[string]string),
		enforcements: make(map[string]*EnforcementState),
	}
}

// Config returns the panel threshold configuration.
func (c *CollabReviewPanel) Config() PanelConfig {
	return c.cfg
}

// SetNow moves the coordinator clock.
func (c *CollabReviewPanel) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

func (c *CollabReviewPanel) clock() time.Time {
	if c.now.IsZero() {
		return time.Now()
	}
	return c.now
}

func validVerdict(verdict string) bool {
	switch verdict {
	case VerdictUphold, VerdictRevise, VerdictRemand:
		return true
	}
	return false
}

func hasMember(members []string, memberID string) bool {
	for _, member := range members {
		if member == memberID {
			return true
		}
	}
	return false
}

func copyPanel(panel *ReviewPanel) ReviewPanel {
	out := *panel
	out.Members = append([]string(nil), panel.Members...)
	out.Votes = append([]ReviewVote(nil), panel.Votes...)
	return out
}

func copyEnforcement(state *EnforcementState) EnforcementState {
	out := *state
	out.Applied = append([]EnforcementAction(nil), state.Applied...)
	return out
}

func (c *CollabReviewPanel) enforcementLocked(itemID string) *EnforcementState {
	state, ok := c.enforcements[itemID]
	if !ok {
		state = &EnforcementState{ItemID: itemID}
		c.enforcements[itemID] = state
	}
	return state
}

// OpenPanel opens one round and freezes new enforcement actions for the item.
func (c *CollabReviewPanel) OpenPanel(itemID, panelID string, members []string) (ReviewPanel, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(itemID) == "" {
		return ReviewPanel{}, ErrInvalidItemID
	}
	if strings.TrimSpace(panelID) == "" {
		return ReviewPanel{}, ErrInvalidPanelID
	}
	if len(members) < c.cfg.MinMembers {
		return ReviewPanel{}, ErrInvalidMembers
	}
	seen := make(map[string]bool, len(members))
	for _, member := range members {
		if strings.TrimSpace(member) == "" || seen[member] {
			return ReviewPanel{}, ErrInvalidMembers
		}
		seen[member] = true
	}
	if _, ok := c.panels[panelID]; ok {
		return ReviewPanel{}, ErrPanelExists
	}
	if _, ok := c.activeByItem[itemID]; ok {
		return ReviewPanel{}, ErrPanelActive
	}

	c.itemRounds[itemID]++
	panel := &ReviewPanel{
		PanelID:  panelID,
		ItemID:   itemID,
		State:    PanelStateOpen,
		Round:    c.itemRounds[itemID],
		Members:  append([]string(nil), members...),
		Votes:    []ReviewVote{},
		OpenedAt: c.clock(),
	}
	c.panels[panelID] = panel
	c.activeByItem[itemID] = panelID
	c.enforcementLocked(itemID).Frozen = true
	return copyPanel(panel), nil
}

// CastVote records the first vote of one member in the current round.
func (c *CollabReviewPanel) CastVote(panelID, memberID, verdict string) (ReviewPanel, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	panel, ok := c.panels[panelID]
	if !ok {
		return ReviewPanel{}, ErrPanelNotFound
	}
	if panel.State == PanelStateConcluded {
		return ReviewPanel{}, ErrPanelClosed
	}
	if !hasMember(panel.Members, memberID) {
		return ReviewPanel{}, ErrNotPanelMember
	}
	if !validVerdict(verdict) {
		return ReviewPanel{}, ErrInvalidVerdict
	}
	for _, vote := range panel.Votes {
		if vote.MemberID == memberID {
			return ReviewPanel{}, ErrAlreadyVoted
		}
	}
	panel.Votes = append(panel.Votes, ReviewVote{MemberID: memberID, Verdict: verdict})
	return copyPanel(panel), nil
}

// ChangeVote replaces a member's vote without adding a second vote.
func (c *CollabReviewPanel) ChangeVote(panelID, memberID, verdict string) (ReviewPanel, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	panel, ok := c.panels[panelID]
	if !ok {
		return ReviewPanel{}, ErrPanelNotFound
	}
	if panel.State == PanelStateConcluded {
		return ReviewPanel{}, ErrPanelClosed
	}
	if !hasMember(panel.Members, memberID) {
		return ReviewPanel{}, ErrNotPanelMember
	}
	if !validVerdict(verdict) {
		return ReviewPanel{}, ErrInvalidVerdict
	}
	for i, vote := range panel.Votes {
		if vote.MemberID == memberID {
			panel.Votes[i].Verdict = verdict
			return copyPanel(panel), nil
		}
	}
	return ReviewPanel{}, ErrNoVote
}

func tallyPanel(panel *ReviewPanel, threshold int) PanelTally {
	counts := map[string]int{
		VerdictUphold: 0,
		VerdictRevise: 0,
		VerdictRemand: 0,
	}
	for _, vote := range panel.Votes {
		counts[vote.Verdict]++
	}
	tally := PanelTally{
		PanelID:   panel.PanelID,
		Counts:    counts,
		Total:     len(panel.Votes),
		Threshold: threshold,
	}
	for _, count := range counts {
		if count >= threshold {
			tally.Reached = true
			break
		}
	}
	return tally
}

// Tally returns the distinct vote counts of one panel.
func (c *CollabReviewPanel) Tally(panelID string) (PanelTally, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	panel, ok := c.panels[panelID]
	if !ok {
		return PanelTally{}, ErrPanelNotFound
	}
	return tallyPanel(panel, c.cfg.Threshold), nil
}

// Conclude forms the final verdict when the threshold is met.
func (c *CollabReviewPanel) Conclude(panelID string) (ReviewPanel, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	panel, ok := c.panels[panelID]
	if !ok {
		return ReviewPanel{}, ErrPanelNotFound
	}
	if panel.State == PanelStateConcluded {
		return ReviewPanel{}, ErrPanelClosed
	}
	tally := tallyPanel(panel, c.cfg.Threshold)
	if !tally.Reached {
		return ReviewPanel{}, ErrThresholdNotMet
	}
	final := ""
	best := -1
	for _, verdict := range []string{VerdictUphold, VerdictRevise, VerdictRemand} {
		if count := tally.Counts[verdict]; count > best {
			best = count
			final = verdict
		}
	}
	panel.State = PanelStateConcluded
	panel.FinalVerdict = final
	panel.ConcludedAt = c.clock()
	delete(c.activeByItem, panel.ItemID)
	if state, ok := c.enforcements[panel.ItemID]; ok {
		state.Frozen = false
	}
	return copyPanel(panel), nil
}

// FreezeEnforcement switches the enforcement gate of one item.
func (c *CollabReviewPanel) FreezeEnforcement(itemID string, frozen bool) (EnforcementState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(itemID) == "" {
		return EnforcementState{}, ErrInvalidItemID
	}
	state := c.enforcementLocked(itemID)
	state.Frozen = frozen
	return copyEnforcement(state), nil
}

// SubmitAction dispatches a new enforcement action when the item is not frozen.
func (c *CollabReviewPanel) SubmitAction(itemID, actionID, kind string) (EnforcementAction, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(itemID) == "" {
		return EnforcementAction{}, ErrInvalidItemID
	}
	if strings.TrimSpace(actionID) == "" {
		return EnforcementAction{}, ErrInvalidActionID
	}
	state := c.enforcementLocked(itemID)
	if state.Frozen {
		return EnforcementAction{}, ErrEnforcementFrozen
	}
	for _, action := range state.Applied {
		if action.ActionID == actionID {
			return EnforcementAction{}, ErrActionExists
		}
	}
	action := EnforcementAction{
		ActionID:   actionID,
		ItemID:     itemID,
		Kind:       kind,
		State:      ActionStateApplied,
		RecordedAt: c.clock(),
	}
	state.Applied = append(state.Applied, action)
	return action, nil
}

// GetPanel returns a copy of one review panel.
func (c *CollabReviewPanel) GetPanel(panelID string) (ReviewPanel, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	panel, ok := c.panels[panelID]
	if !ok {
		return ReviewPanel{}, false
	}
	return copyPanel(panel), true
}

// ActivePanel returns the open panel of one content item.
func (c *CollabReviewPanel) ActivePanel(itemID string) (ReviewPanel, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	panelID, ok := c.activeByItem[itemID]
	if !ok {
		return ReviewPanel{}, false
	}
	panel, ok := c.panels[panelID]
	if !ok {
		return ReviewPanel{}, false
	}
	return copyPanel(panel), true
}

// Enforcements returns the enforcement switch and applied actions of one item.
func (c *CollabReviewPanel) Enforcements(itemID string) (EnforcementState, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	state, ok := c.enforcements[itemID]
	if !ok {
		return EnforcementState{}, false
	}
	return copyEnforcement(state), true
}

type panelSnapshot struct {
	Config       PanelConfig        `json:"config"`
	Now          time.Time          `json:"now"`
	Panels       []ReviewPanel      `json:"panels"`
	ItemRounds   map[string]int     `json:"item_rounds"`
	ActiveByItem map[string]string  `json:"active_by_item"`
	Enforcements []EnforcementState `json:"enforcements"`
}

// Snapshot serialises the coordinator for recovery.
func (c *CollabReviewPanel) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	snap := panelSnapshot{
		Config:       c.cfg,
		Now:          c.now,
		Panels:       make([]ReviewPanel, 0, len(c.panels)),
		ItemRounds:   make(map[string]int, len(c.itemRounds)),
		ActiveByItem: make(map[string]string, len(c.activeByItem)),
		Enforcements: make([]EnforcementState, 0, len(c.enforcements)),
	}
	for _, panel := range c.panels {
		snap.Panels = append(snap.Panels, copyPanel(panel))
	}
	for itemID, round := range c.itemRounds {
		snap.ItemRounds[itemID] = round
	}
	for itemID, panelID := range c.activeByItem {
		snap.ActiveByItem[itemID] = panelID
	}
	for _, state := range c.enforcements {
		snap.Enforcements = append(snap.Enforcements, copyEnforcement(state))
	}
	return json.Marshal(snap)
}

func validateSnapshot(snap *panelSnapshot) error {
	if snap.Panels == nil || snap.ItemRounds == nil || snap.ActiveByItem == nil || snap.Enforcements == nil {
		return ErrBadSnapshot
	}
	panelIDs := make(map[string]bool, len(snap.Panels))
	for _, panel := range snap.Panels {
		if strings.TrimSpace(panel.PanelID) == "" || strings.TrimSpace(panel.ItemID) == "" {
			return ErrBadSnapshot
		}
		if panel.State != PanelStateOpen && panel.State != PanelStateConcluded {
			return ErrBadSnapshot
		}
		if panelIDs[panel.PanelID] {
			return ErrBadSnapshot
		}
		panelIDs[panel.PanelID] = true
		for _, vote := range panel.Votes {
			if !validVerdict(vote.Verdict) || !hasMember(panel.Members, vote.MemberID) {
				return ErrBadSnapshot
			}
		}
		if panel.State == PanelStateConcluded && !validVerdict(panel.FinalVerdict) {
			return ErrBadSnapshot
		}
	}
	for itemID, panelID := range snap.ActiveByItem {
		if !panelIDs[panelID] || strings.TrimSpace(itemID) == "" {
			return ErrBadSnapshot
		}
	}
	for _, state := range snap.Enforcements {
		if strings.TrimSpace(state.ItemID) == "" {
			return ErrBadSnapshot
		}
	}
	return nil
}

// Restore replaces the coordinator content with a snapshot payload.
func (c *CollabReviewPanel) Restore(data []byte) error {
	var snap panelSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snap); err != nil {
		return err
	}

	panels := make(map[string]*ReviewPanel, len(snap.Panels))
	for _, panel := range snap.Panels {
		panel := panel
		panels[panel.PanelID] = &panel
	}
	itemRounds := make(map[string]int, len(snap.ItemRounds))
	for itemID, round := range snap.ItemRounds {
		itemRounds[itemID] = round
	}
	activeByItem := make(map[string]string, len(snap.ActiveByItem))
	for itemID, panelID := range snap.ActiveByItem {
		activeByItem[itemID] = panelID
	}
	enforcements := make(map[string]*EnforcementState, len(snap.Enforcements))
	for _, state := range snap.Enforcements {
		state := state
		enforcements[state.ItemID] = &state
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = snap.Config
	c.now = snap.Now
	c.panels = panels
	c.itemRounds = itemRounds
	c.activeByItem = activeByItem
	c.enforcements = enforcements
	return nil
}
