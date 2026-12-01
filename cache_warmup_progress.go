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
	ErrInvalidPlanID    = errors.New("invalid warmup plan id")
	ErrInvalidWorkerID  = errors.New("invalid warmup worker id")
	ErrPlanExists       = errors.New("warmup plan already exists")
	ErrPlanNotFound     = errors.New("warmup plan not found")
	ErrEmptyPlan        = errors.New("warmup plan has no entries")
	ErrEntryLimit       = errors.New("warmup entry limit reached")
	ErrDuplicateKey     = errors.New("duplicate warmup entry key")
	ErrInvalidPriority  = errors.New("invalid warmup priority")
	ErrInvalidClaimSize = errors.New("invalid claim size")
	ErrStagedLimit      = errors.New("staged entry limit reached")
	ErrConcurrencyLimit = errors.New("claim concurrency limit reached")
	ErrPlanNotRunning   = errors.New("warmup plan is not running")
	ErrPlanAborted      = errors.New("warmup plan is aborted")
	ErrPlanNotAborted   = errors.New("warmup plan is not aborted")
	ErrTokenNotFound    = errors.New("warmup token not found")
	ErrTokenSettled     = errors.New("warmup token already settled")
	ErrTokenExpired     = errors.New("warmup token expired")
	ErrBadSnapshot      = errors.New("malformed warmup snapshot")
)

// Entry states of the warmup bitmap.
const (
	EntryStatePending   = "pending"
	EntryStateClaimed   = "claimed"
	EntryStateCommitted = "committed"
)

// Plan states.
const (
	PlanStateRunning   = "running"
	PlanStateThrottled = "throttled"
	PlanStateCompleted = "completed"
	PlanStateAborted   = "aborted"
)

// Token states.
const (
	TokenStateOpen    = "open"
	TokenStateSettled = "settled"
	TokenStateExpired = "expired"
)

// Warmup priorities; lower numbers are fetched first.
const (
	PriorityHigh = 1
	PriorityLow  = 2
)

const (
	defaultWarmupMaxEntries  = 50000
	defaultWarmupConcurrency = 16
	defaultWarmupMaxStaged   = 2000
	defaultWarmupTokenTTL    = 30 * time.Second
	throttledConcurrency     = 2
	snapshotVersion          = 1
)

// WarmupConfig carries the hard limits of one warmup plan.
type WarmupConfig struct {
	MaxEntries  int
	Concurrency int
	MaxStaged   int
	TokenTTL    time.Duration
}

// WarmupEntry is one cache key with its fetch priority.
type WarmupEntry struct {
	Key      string
	Priority int
}

// WarmupPlan is the plan-level progress view.
type WarmupPlan struct {
	PlanID     string
	State      string
	Generation int
	Total      int
	Claimed    int
	Committed  int
}

// WarmupClaim is one lease handed to a fetch worker.
type WarmupClaim struct {
	TokenID    string
	PlanID     string
	Key        string
	Generation int
	Priority   int
	ExpiresAt  time.Time
}

// WarmupItemState is the atomically updated state of one entry.
type WarmupItemState struct {
	Key      string
	Priority int
	State    string
}

// PriorityProgress is one priority slice of the bitmap.
type PriorityProgress struct {
	Priority  int
	Pending   int
	Claimed   int
	Committed int
}

// WarmupBitmap is the entry-level progress of one plan.
type WarmupBitmap struct {
	PlanID     string
	Generation int
	Pending    int
	Claimed    int
	Committed  int
	Priorities []PriorityProgress
}

// WarmupToken is the settlement record of one claim.
type WarmupToken struct {
	TokenID    string
	PlanID     string
	Key        string
	Generation int
	State      string
	ExpiresAt  time.Time
}

type warmupEntry struct {
	Key      string
	Priority int
	State    string
	TokenID  string
	sequence int
}

type warmupPlan struct {
	PlanID     string
	State      string
	Generation int
	Entries    []*warmupEntry
	ByKey      map[string]*warmupEntry
	Cursors    [2]int
	Pending    int
	Claimed    int
	Committed  int
	OpenTokens int
}

type planSnapshot struct {
	PlanID     string          `json:"plan_id"`
	State      string          `json:"state"`
	Generation int             `json:"generation"`
	Total      int             `json:"total"`
	Claimed    int             `json:"claimed"`
	Committed  int             `json:"committed"`
	Entries    []entrySnapshot `json:"entries"`
}

type entrySnapshot struct {
	Key      string `json:"key"`
	Priority int    `json:"priority"`
	State    string `json:"state"`
}

type tokenSnapshot struct {
	TokenID    string    `json:"token_id"`
	PlanID     string    `json:"plan_id"`
	Key        string    `json:"key"`
	Generation int       `json:"generation"`
	State      string    `json:"state"`
	ExpiresAt  time.Time `json:"expires_at"`
}

type warmupSnapshot struct {
	Version   int             `json:"version"`
	NextToken uint64          `json:"next_token"`
	Plans     []planSnapshot  `json:"plans"`
	Tokens    []tokenSnapshot `json:"tokens"`
}

// CacheWarmupProgress tracks warmup plans by entry state and leases fetches
// with generation-scoped tokens.
type CacheWarmupProgress struct {
	mu        sync.RWMutex
	cfg       WarmupConfig
	now       time.Time
	plans     map[string]*warmupPlan
	tokens    map[string]*WarmupToken
	nextToken uint64
}

// NewCacheWarmupProgress builds an empty warmup coordinator.
func NewCacheWarmupProgress(cfg WarmupConfig) *CacheWarmupProgress {
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = defaultWarmupMaxEntries
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = defaultWarmupConcurrency
	}
	if cfg.MaxStaged <= 0 {
		cfg.MaxStaged = defaultWarmupMaxStaged
	}
	if cfg.TokenTTL <= 0 {
		cfg.TokenTTL = defaultWarmupTokenTTL
	}
	return &CacheWarmupProgress{
		cfg:       cfg,
		now:       time.Now(),
		plans:     make(map[string]*warmupPlan),
		tokens:    make(map[string]*WarmupToken),
		nextToken: 1,
	}
}

// Config returns the warmup budgets.
func (w *CacheWarmupProgress) Config() WarmupConfig {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.cfg
}

// SetNow moves the coordinator clock.
func (w *CacheWarmupProgress) SetNow(now time.Time) {
	w.mu.Lock()
	w.now = now
	w.mu.Unlock()
}

// CreatePlan seeds a running plan with all entries in pending state.
func (w *CacheWarmupProgress) CreatePlan(planID string, entries []WarmupEntry) (WarmupPlan, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if strings.TrimSpace(planID) == "" {
		return WarmupPlan{}, ErrInvalidPlanID
	}
	if _, exists := w.plans[planID]; exists {
		return WarmupPlan{}, ErrPlanExists
	}
	if len(entries) == 0 {
		return WarmupPlan{}, ErrEmptyPlan
	}
	if len(entries) > w.cfg.MaxEntries {
		return WarmupPlan{}, ErrEntryLimit
	}

	byKey := make(map[string]*warmupEntry, len(entries))
	planEntries := make([]*warmupEntry, 0, len(entries))
	for index, entry := range entries {
		if entry.Priority != PriorityHigh && entry.Priority != PriorityLow {
			return WarmupPlan{}, ErrInvalidPriority
		}
		if _, exists := byKey[entry.Key]; exists {
			return WarmupPlan{}, ErrDuplicateKey
		}
		stored := &warmupEntry{
			Key:      entry.Key,
			Priority: entry.Priority,
			State:    EntryStatePending,
			sequence: index,
		}
		byKey[entry.Key] = stored
		planEntries = append(planEntries, stored)
	}

	plan := &warmupPlan{
		PlanID:     planID,
		State:      PlanStateRunning,
		Generation: 1,
		Entries:    planEntries,
		ByKey:      byKey,
		Pending:    len(planEntries),
	}
	w.plans[planID] = plan
	return w.planViewLocked(plan), nil
}

// ClaimBatch hands out up to max pending entries to one worker.
func (w *CacheWarmupProgress) ClaimBatch(planID, workerID string, max int) ([]WarmupClaim, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	plan, ok := w.plans[planID]
	if !ok {
		return nil, ErrPlanNotFound
	}
	if plan.State == PlanStateAborted {
		return nil, ErrPlanAborted
	}
	if plan.State == PlanStateCompleted {
		return nil, ErrPlanNotRunning
	}
	if strings.TrimSpace(workerID) == "" {
		return nil, ErrInvalidWorkerID
	}
	if max <= 0 {
		return nil, ErrInvalidClaimSize
	}

	priorities := []int{PriorityHigh, PriorityLow}
	if plan.State == PlanStateThrottled {
		priorities = []int{PriorityHigh}
	}
	candidates := make([]*warmupEntry, 0, minInt(max, plan.Pending))
	for _, priority := range priorities {
		slot := prioritySlot(priority)
		index := plan.Cursors[slot]
		for index < len(plan.Entries) && len(candidates) < max {
			entry := plan.Entries[index]
			index++
			if entry.Priority != priority || entry.State != EntryStatePending {
				continue
			}
			candidates = append(candidates, entry)
		}
		plan.Cursors[slot] = index
		if len(candidates) == max {
			break
		}
	}
	if len(candidates) == 0 {
		return []WarmupClaim{}, nil
	}

	stagedRemaining := w.cfg.MaxStaged - plan.Claimed
	if stagedRemaining <= 0 {
		w.rewindCandidatesLocked(plan, candidates)
		return nil, ErrStagedLimit
	}
	concurrency := w.cfg.Concurrency
	if plan.State == PlanStateThrottled && concurrency > throttledConcurrency {
		concurrency = throttledConcurrency
	}
	concurrencyRemaining := concurrency - plan.OpenTokens
	if concurrencyRemaining <= 0 {
		w.rewindCandidatesLocked(plan, candidates)
		return nil, ErrConcurrencyLimit
	}

	issue := len(candidates)
	if issue > stagedRemaining {
		issue = stagedRemaining
	}
	if issue > concurrencyRemaining {
		issue = concurrencyRemaining
	}
	w.rewindCandidatesLocked(plan, candidates[issue:])

	claims := make([]WarmupClaim, 0, issue)
	expiresAt := w.now.Add(w.cfg.TokenTTL)
	for _, entry := range candidates[:issue] {
		tokenID := w.nextTokenIDLocked()
		entry.State = EntryStateClaimed
		entry.TokenID = tokenID
		plan.Pending--
		plan.Claimed++
		plan.OpenTokens++
		w.tokens[tokenID] = &WarmupToken{
			TokenID:    tokenID,
			PlanID:     plan.PlanID,
			Key:        entry.Key,
			Generation: plan.Generation,
			State:      TokenStateOpen,
			ExpiresAt:  expiresAt,
		}
		claims = append(claims, WarmupClaim{
			TokenID:    tokenID,
			PlanID:     plan.PlanID,
			Key:        entry.Key,
			Generation: plan.Generation,
			Priority:   entry.Priority,
			ExpiresAt:  expiresAt,
		})
	}
	return claims, nil
}

// CommitEntry commits one claimed entry and settles its token.
func (w *CacheWarmupProgress) CommitEntry(planID, tokenID string) (WarmupItemState, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	plan, ok := w.plans[planID]
	if !ok {
		return WarmupItemState{}, ErrPlanNotFound
	}
	token, ok := w.tokens[tokenID]
	if !ok || token.PlanID != planID {
		return WarmupItemState{}, ErrTokenNotFound
	}
	switch token.State {
	case TokenStateSettled:
		return WarmupItemState{}, ErrTokenSettled
	case TokenStateExpired:
		return WarmupItemState{}, ErrTokenExpired
	case TokenStateOpen:
		// A lease is invalid at its expiry instant even if the periodic sweep
		// has not observed it yet.
		if !w.now.Before(token.ExpiresAt) || token.Generation != plan.Generation {
			w.expireTokenLocked(plan, token, true)
			return WarmupItemState{}, ErrTokenExpired
		}
	}

	entry, ok := plan.ByKey[token.Key]
	if !ok {
		return WarmupItemState{}, ErrTokenNotFound
	}
	if entry.State != EntryStateClaimed || entry.TokenID != token.TokenID {
		// This is only reachable for a stale/corrupt lease. Make sure it can
		// never be used to advance a newer generation's bitmap.
		token.State = TokenStateExpired
		return WarmupItemState{}, ErrTokenExpired
	}

	entry.State = EntryStateCommitted
	entry.TokenID = ""
	token.State = TokenStateSettled
	plan.Claimed--
	plan.Committed++
	plan.OpenTokens--
	if plan.Committed == len(plan.Entries) {
		plan.State = PlanStateCompleted
	}
	return WarmupItemState{Key: entry.Key, Priority: entry.Priority, State: entry.State}, nil
}

// ReportBackpressure switches the plan between throttled and running.
func (w *CacheWarmupProgress) ReportBackpressure(planID string, active bool) (WarmupPlan, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	plan, ok := w.plans[planID]
	if !ok {
		return WarmupPlan{}, ErrPlanNotFound
	}
	switch plan.State {
	case PlanStateAborted:
		return WarmupPlan{}, ErrPlanAborted
	case PlanStateCompleted:
		return WarmupPlan{}, ErrPlanNotRunning
	}
	if active {
		plan.State = PlanStateThrottled
	} else {
		plan.State = PlanStateRunning
	}
	return w.planViewLocked(plan), nil
}

// Bitmap returns the entry-level progress of one plan.
func (w *CacheWarmupProgress) Bitmap(planID string) (WarmupBitmap, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	plan, ok := w.plans[planID]
	if !ok {
		return WarmupBitmap{}, ErrPlanNotFound
	}
	return w.bitmapLocked(plan), nil
}

// AbortPlan stops a running plan and keeps the bitmap for a later resume.
func (w *CacheWarmupProgress) AbortPlan(planID, reason string) (WarmupPlan, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	plan, ok := w.plans[planID]
	if !ok {
		return WarmupPlan{}, ErrPlanNotFound
	}
	switch plan.State {
	case PlanStateAborted:
		return WarmupPlan{}, ErrPlanAborted
	case PlanStateCompleted:
		return WarmupPlan{}, ErrPlanNotRunning
	}
	plan.State = PlanStateAborted
	return w.planViewLocked(plan), nil
}

// ResumePlan restarts an aborted plan from its bitmap.
func (w *CacheWarmupProgress) ResumePlan(planID string) (WarmupPlan, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	plan, ok := w.plans[planID]
	if !ok {
		return WarmupPlan{}, ErrPlanNotFound
	}
	if plan.State != PlanStateAborted {
		return WarmupPlan{}, ErrPlanNotAborted
	}

	plan.Generation++
	for _, token := range w.tokens {
		if token.PlanID == planID && token.State == TokenStateOpen {
			token.State = TokenStateExpired
		}
	}
	for _, entry := range plan.Entries {
		if entry.State == EntryStateClaimed {
			entry.State = EntryStatePending
			entry.TokenID = ""
			plan.Claimed--
			plan.Pending++
			w.rewindCursorLocked(plan, entry)
		}
	}
	plan.OpenTokens = 0
	plan.State = PlanStateRunning
	return w.planViewLocked(plan), nil
}

// PlanState returns the plan-level view.
func (w *CacheWarmupProgress) PlanState(planID string) (WarmupPlan, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	plan, ok := w.plans[planID]
	if !ok {
		return WarmupPlan{}, false
	}
	return w.planViewLocked(plan), true
}

// ExpireTokens reverts claimed-but-uncommitted entries whose tokens are due.
// Committed entries are never reverted by token expiry.
func (w *CacheWarmupProgress) ExpireTokens(planID string, limit int) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	plan, ok := w.plans[planID]
	if !ok {
		return 0, ErrPlanNotFound
	}
	if limit <= 0 || plan.OpenTokens == 0 {
		return 0, nil
	}

	expired := 0
	for _, token := range w.tokens {
		if expired >= limit {
			break
		}
		if token.PlanID != planID || token.State != TokenStateOpen {
			continue
		}
		if w.now.Before(token.ExpiresAt) {
			continue
		}
		if w.expireTokenLocked(plan, token, true) {
			expired++
		}
	}
	return expired, nil
}

// TokenState returns one token record.
func (w *CacheWarmupProgress) TokenState(tokenID string) (WarmupToken, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	token, ok := w.tokens[tokenID]
	if !ok {
		return WarmupToken{}, false
	}
	return *token, true
}

// Snapshot serialises the coordinator for recovery.
func (w *CacheWarmupProgress) Snapshot() ([]byte, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	planIDs := make([]string, 0, len(w.plans))
	for planID := range w.plans {
		planIDs = append(planIDs, planID)
	}
	sort.Strings(planIDs)

	snapshot := warmupSnapshot{
		Version:   snapshotVersion,
		NextToken: w.nextToken,
		Plans:     make([]planSnapshot, 0, len(planIDs)),
	}
	for _, planID := range planIDs {
		plan := w.plans[planID]
		entries := make([]entrySnapshot, 0, len(plan.Entries))
		for _, entry := range plan.Entries {
			entries = append(entries, entrySnapshot{
				Key:      entry.Key,
				Priority: entry.Priority,
				State:    entry.State,
			})
		}
		snapshot.Plans = append(snapshot.Plans, planSnapshot{
			PlanID:     plan.PlanID,
			State:      plan.State,
			Generation: plan.Generation,
			Total:      len(plan.Entries),
			Claimed:    plan.Claimed,
			Committed:  plan.Committed,
			Entries:    entries,
		})
	}

	tokenIDs := make([]string, 0, len(w.tokens))
	for tokenID := range w.tokens {
		tokenIDs = append(tokenIDs, tokenID)
	}
	sort.Strings(tokenIDs)
	snapshot.Tokens = make([]tokenSnapshot, 0, len(tokenIDs))
	for _, tokenID := range tokenIDs {
		token := w.tokens[tokenID]
		snapshot.Tokens = append(snapshot.Tokens, tokenSnapshot{
			TokenID:    token.TokenID,
			PlanID:     token.PlanID,
			Key:        token.Key,
			Generation: token.Generation,
			State:      token.State,
			ExpiresAt:  token.ExpiresAt,
		})
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the coordinator content with a snapshot payload.
func (w *CacheWarmupProgress) Restore(data []byte) error {
	var snapshot warmupSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	plans := make(map[string]*warmupPlan, len(snapshot.Plans))
	for _, savedPlan := range snapshot.Plans {
		if strings.TrimSpace(savedPlan.PlanID) == "" || savedPlan.Generation <= 0 {
			return ErrBadSnapshot
		}
		if _, exists := plans[savedPlan.PlanID]; exists {
			return ErrBadSnapshot
		}
		if !validPlanState(savedPlan.State) || len(savedPlan.Entries) == 0 {
			return ErrBadSnapshot
		}
		if len(savedPlan.Entries) > w.cfg.MaxEntries {
			return ErrBadSnapshot
		}

		plan := &warmupPlan{
			PlanID:     savedPlan.PlanID,
			State:      savedPlan.State,
			Generation: savedPlan.Generation,
			Entries:    make([]*warmupEntry, 0, len(savedPlan.Entries)),
			ByKey:      make(map[string]*warmupEntry, len(savedPlan.Entries)),
		}
		for index, savedEntry := range savedPlan.Entries {
			if savedEntry.Priority != PriorityHigh && savedEntry.Priority != PriorityLow {
				return ErrBadSnapshot
			}
			if !validEntryState(savedEntry.State) {
				return ErrBadSnapshot
			}
			if _, exists := plan.ByKey[savedEntry.Key]; exists {
				return ErrBadSnapshot
			}
			entry := &warmupEntry{
				Key:      savedEntry.Key,
				Priority: savedEntry.Priority,
				State:    savedEntry.State,
				sequence: index,
			}
			switch entry.State {
			case EntryStatePending:
				plan.Pending++
			case EntryStateClaimed:
				plan.Claimed++
			case EntryStateCommitted:
				plan.Committed++
			}
			plan.ByKey[entry.Key] = entry
			plan.Entries = append(plan.Entries, entry)
		}
		if savedPlan.Total != len(plan.Entries) || savedPlan.Claimed != plan.Claimed || savedPlan.Committed != plan.Committed {
			return ErrBadSnapshot
		}
		if plan.State == PlanStateCompleted {
			if plan.Committed != len(plan.Entries) {
				return ErrBadSnapshot
			}
		} else if plan.Committed == len(plan.Entries) {
			return ErrBadSnapshot
		}
		plans[plan.PlanID] = plan
	}

	tokens := make(map[string]*WarmupToken, len(snapshot.Tokens))
	openByEntry := make(map[*warmupEntry]string, len(snapshot.Tokens))
	for _, savedToken := range snapshot.Tokens {
		if savedToken.TokenID == "" || savedToken.Generation <= 0 {
			return ErrBadSnapshot
		}
		if _, exists := tokens[savedToken.TokenID]; exists {
			return ErrBadSnapshot
		}
		if !validTokenState(savedToken.State) {
			return ErrBadSnapshot
		}
		plan, ok := plans[savedToken.PlanID]
		if !ok {
			return ErrBadSnapshot
		}
		entry, ok := plan.ByKey[savedToken.Key]
		if !ok {
			return ErrBadSnapshot
		}
		token := &WarmupToken{
			TokenID:    savedToken.TokenID,
			PlanID:     savedToken.PlanID,
			Key:        savedToken.Key,
			Generation: savedToken.Generation,
			State:      savedToken.State,
			ExpiresAt:  savedToken.ExpiresAt,
		}
		switch token.State {
		case TokenStateOpen:
			if token.Generation != plan.Generation || entry.State != EntryStateClaimed {
				return ErrBadSnapshot
			}
			if _, exists := openByEntry[entry]; exists {
				return ErrBadSnapshot
			}
			openByEntry[entry] = token.TokenID
			entry.TokenID = token.TokenID
			plan.OpenTokens++
		case TokenStateSettled:
			if entry.State != EntryStateCommitted {
				return ErrBadSnapshot
			}
		}
		tokens[token.TokenID] = token
	}
	for _, plan := range plans {
		if plan.OpenTokens != plan.Claimed {
			return ErrBadSnapshot
		}
		for _, entry := range plan.Entries {
			if entry.State == EntryStateClaimed && entry.TokenID == "" {
				return ErrBadSnapshot
			}
		}
	}

	nextToken := snapshot.NextToken
	if nextToken == 0 {
		nextToken = 1
	}
	w.plans = plans
	w.tokens = tokens
	w.nextToken = nextToken
	return nil
}

func (w *CacheWarmupProgress) planViewLocked(plan *warmupPlan) WarmupPlan {
	return WarmupPlan{
		PlanID:     plan.PlanID,
		State:      plan.State,
		Generation: plan.Generation,
		Total:      len(plan.Entries),
		Claimed:    plan.Claimed,
		Committed:  plan.Committed,
	}
}

func (w *CacheWarmupProgress) bitmapLocked(plan *warmupPlan) WarmupBitmap {
	view := WarmupBitmap{
		PlanID:     plan.PlanID,
		Generation: plan.Generation,
		Pending:    plan.Pending,
		Claimed:    plan.Claimed,
		Committed:  plan.Committed,
		Priorities: []PriorityProgress{
			{Priority: PriorityHigh},
			{Priority: PriorityLow},
		},
	}
	for _, entry := range plan.Entries {
		index := 0
		if entry.Priority == PriorityLow {
			index = 1
		}
		switch entry.State {
		case EntryStatePending:
			view.Priorities[index].Pending++
		case EntryStateClaimed:
			view.Priorities[index].Claimed++
		case EntryStateCommitted:
			view.Priorities[index].Committed++
		}
	}
	return view
}

func (w *CacheWarmupProgress) nextTokenIDLocked() string {
	for {
		tokenID := fmt.Sprintf("warmup-token-%d", w.nextToken)
		w.nextToken++
		if _, exists := w.tokens[tokenID]; !exists {
			return tokenID
		}
	}
}

// expireTokenLocked marks token expired. If active is true, the token must
// still own the entry before the bitmap is reverted. The return value reports
// whether an entry was actually returned to pending.
func (w *CacheWarmupProgress) expireTokenLocked(plan *warmupPlan, token *WarmupToken, active bool) bool {
	if token.State != TokenStateOpen {
		return false
	}
	token.State = TokenStateExpired
	if !active || token.Generation != plan.Generation {
		return false
	}
	entry, ok := plan.ByKey[token.Key]
	if !ok || entry.State != EntryStateClaimed || entry.TokenID != token.TokenID {
		return false
	}
	entry.State = EntryStatePending
	entry.TokenID = ""
	plan.Claimed--
	plan.Pending++
	plan.OpenTokens--
	w.rewindCursorLocked(plan, entry)
	return true
}

func (w *CacheWarmupProgress) rewindCursorLocked(plan *warmupPlan, entry *warmupEntry) {
	slot := prioritySlot(entry.Priority)
	if entry.sequence < plan.Cursors[slot] {
		plan.Cursors[slot] = entry.sequence
	}
}

func (w *CacheWarmupProgress) rewindCandidatesLocked(plan *warmupPlan, entries []*warmupEntry) {
	for _, entry := range entries {
		w.rewindCursorLocked(plan, entry)
	}
}

func prioritySlot(priority int) int {
	if priority == PriorityLow {
		return 1
	}
	return 0
}

func validPlanState(state string) bool {
	switch state {
	case PlanStateRunning, PlanStateThrottled, PlanStateCompleted, PlanStateAborted:
		return true
	default:
		return false
	}
}

func validEntryState(state string) bool {
	switch state {
	case EntryStatePending, EntryStateClaimed, EntryStateCommitted:
		return true
	default:
		return false
	}
}

func validTokenState(state string) bool {
	switch state {
	case TokenStateOpen, TokenStateSettled, TokenStateExpired:
		return true
	default:
		return false
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
