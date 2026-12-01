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
	ErrInvalidSessionID = errors.New("invalid backfill session id")
	ErrSessionExists    = errors.New("backfill session already exists")
	ErrSessionNotFound  = errors.New("backfill session not found")
	ErrSessionLimit     = errors.New("concurrent backfill session limit reached")
	ErrSessionState     = errors.New("backfill session state conflict")
	ErrSessionExpired   = errors.New("backfill session reclaimed after pause expiry")
	ErrAdmissionDenied  = errors.New("backfill admission denied")
	ErrInvalidUnits     = errors.New("invalid quota units")
	ErrBatchExists      = errors.New("backfill batch sequence already used")
	ErrBatchNotFound    = errors.New("backfill batch not found")
	ErrBatchState       = errors.New("backfill batch state conflict")
	ErrBatchTooLarge    = errors.New("backfill batch exceeds size limit")
	ErrInFlightLimit    = errors.New("in-flight backfill batch limit reached")
	ErrQuotaExhausted   = errors.New("outbound quota exhausted")
	ErrBadSnapshot      = errors.New("malformed quota snapshot")
)

const (
	SessionStateAdmitted    = "admitted"
	SessionStateBackfilling = "backfilling"
	SessionStateCaughtUp    = "caught_up"
	SessionStatePaused      = "paused"
	SessionStateReclaimed   = "reclaimed"
	SessionStateEnded       = "ended"
)

const (
	BatchStatePending   = "pending"
	BatchStateClaimed   = "claimed"
	BatchStateSent      = "sent"
	BatchStateConfirmed = "confirmed"
)

const AdmissionReasonBudget = "insufficient_budget"

const (
	hardRealtimeReservePercent = 30
	hardMaxSessions            = 20
	hardMaxInFlightBatches     = 64
	hardMaxBatchSize           = 200
	hardMaxPauseTTL            = 10 * time.Minute
)

type QuotaConfig struct {
	TotalQuota         int
	RealtimeReserve    int
	MaxSessions        int
	MaxInFlightBatches int
	MaxBatchSize       int
	PauseTTL           time.Duration
}

type QuotaView struct {
	Total            int
	RealtimeReserved int
	BackfillCap      int
	Borrowed         int
	RealtimeUsed     int
	Available        int
}

type BackfillSession struct {
	SessionID    string
	State        string
	ConfirmedSeq int64
	PausedAt     time.Time
	Reclaimed    bool
}

type BackfillBatch struct {
	SessionID   string
	Seq         int64
	Count       int
	State       string
	ClaimedAt   time.Time
	SentAt      time.Time
	ConfirmedAt time.Time
}

type AdmissionResult struct {
	Admitted  bool
	Requested int
	Available int
	Reason    string
}

type BackfillProgress struct {
	SessionID        string
	State            string
	ConfirmedSeq     int64
	ConfirmedBatches int
	InFlightBatches  int
	PendingBatches   int
	Reclaimed        bool
}

type quotaSnapshot struct {
	Sessions     []BackfillSession `json:"sessions"`
	Batches      []BackfillBatch   `json:"batches"`
	Borrowed     int               `json:"borrowed"`
	RealtimeUsed int               `json:"realtime_used"`
}

type EventBackfillQuota struct {
	mu       sync.Mutex
	cfg      QuotaConfig
	now      time.Time
	sessions map[string]*BackfillSession
	batches  map[string]map[int64]*BackfillBatch
	borrowed int
	realtime int
}

func NewEventBackfillQuota(cfg QuotaConfig) *EventBackfillQuota {
	return &EventBackfillQuota{
		cfg:      cfg,
		now:      time.Now(),
		sessions: make(map[string]*BackfillSession),
		batches:  make(map[string]map[int64]*BackfillBatch),
	}
}

func (q *EventBackfillQuota) Config() QuotaConfig {
	return q.cfg
}

func (q *EventBackfillQuota) SetNow(now time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.now = now
}

func (q *EventBackfillQuota) Quota() QuotaView {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.quotaViewLocked()
}

func (q *EventBackfillQuota) Admit(sessionID string, requested int) (AdmissionResult, error) {
	if strings.TrimSpace(sessionID) == "" {
		return AdmissionResult{}, ErrInvalidSessionID
	}
	if requested < 0 {
		q.mu.Lock()
		available := q.quotaViewLocked().Available
		q.mu.Unlock()
		return AdmissionResult{Requested: requested, Available: available}, ErrInvalidUnits
	}

	q.mu.Lock()
	defer q.mu.Unlock()

	available := q.quotaViewLocked().Available
	if existing, ok := q.sessions[sessionID]; ok && existing.State != SessionStateReclaimed {
		return AdmissionResult{
			Admitted:  false,
			Requested: requested,
			Available: available,
		}, ErrSessionExists
	}

	activeSessions := 0
	for _, session := range q.sessions {
		if session.State != SessionStateReclaimed {
			activeSessions++
		}
	}
	if activeSessions >= q.maxSessionsLocked() {
		return AdmissionResult{
			Admitted:  false,
			Requested: requested,
			Available: available,
		}, ErrSessionLimit
	}

	if requested > available {
		return AdmissionResult{
			Admitted:  false,
			Requested: requested,
			Available: available,
			Reason:    AdmissionReasonBudget,
		}, ErrAdmissionDenied
	}

	session, exists := q.sessions[sessionID]
	if !exists {
		session = &BackfillSession{SessionID: sessionID}
		q.sessions[sessionID] = session
		q.batches[sessionID] = make(map[int64]*BackfillBatch)
	}
	session.State = SessionStateBackfilling
	session.Reclaimed = false
	session.PausedAt = time.Time{}

	return AdmissionResult{
		Admitted:  true,
		Requested: requested,
		Available: available,
	}, nil
}

func (q *EventBackfillQuota) ClaimBatch(sessionID string, seq int64, count int) (BackfillBatch, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	session, ok := q.sessions[sessionID]
	if !ok {
		return BackfillBatch{}, ErrSessionNotFound
	}
	if session.State != SessionStateBackfilling {
		return BackfillBatch{}, ErrSessionState
	}
	if seq <= 0 {
		return BackfillBatch{}, ErrBatchExists
	}
	if _, exists := q.batches[sessionID][seq]; exists {
		return BackfillBatch{}, ErrBatchExists
	}
	if count < 1 || count > q.maxBatchSizeLocked() {
		return BackfillBatch{}, ErrBatchTooLarge
	}
	if q.inFlightBatchCountLocked(sessionID) >= q.maxInFlightBatchesLocked() {
		return BackfillBatch{}, ErrInFlightLimit
	}

	view := q.quotaViewLocked()
	if count > view.Available {
		return BackfillBatch{}, ErrQuotaExhausted
	}

	batch := &BackfillBatch{
		SessionID: sessionID,
		Seq:       seq,
		Count:     count,
		State:     BatchStateClaimed,
		ClaimedAt: q.clockLocked(),
	}
	q.batches[sessionID][seq] = batch
	q.borrowed += count

	return *batch, nil
}

func (q *EventBackfillQuota) SendBatch(sessionID string, seq int64) (BackfillBatch, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	batch, ok := q.batchLocked(sessionID, seq)
	if !ok {
		return BackfillBatch{}, ErrBatchNotFound
	}
	if batch.State != BatchStateClaimed {
		return BackfillBatch{}, ErrBatchState
	}

	batch.State = BatchStateSent
	batch.SentAt = q.clockLocked()
	return *batch, nil
}

func (q *EventBackfillQuota) ConfirmBatch(sessionID string, seq int64) (BackfillBatch, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	batch, ok := q.batchLocked(sessionID, seq)
	if !ok {
		return BackfillBatch{}, ErrBatchNotFound
	}
	if batch.State != BatchStateSent {
		return BackfillBatch{}, ErrBatchState
	}

	batch.State = BatchStateConfirmed
	batch.ConfirmedAt = q.clockLocked()
	q.borrowed -= batch.Count
	q.advanceConfirmedProgressLocked(q.sessions[sessionID])

	return *batch, nil
}

func (q *EventBackfillQuota) PauseSession(sessionID string) (BackfillSession, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	session, ok := q.sessions[sessionID]
	if !ok {
		return BackfillSession{}, ErrSessionNotFound
	}
	if session.State != SessionStateBackfilling {
		return BackfillSession{}, ErrSessionState
	}

	session.State = SessionStatePaused
	session.PausedAt = q.clockLocked()
	q.returnActiveBatchesToPendingLocked(sessionID)

	return *session, nil
}

func (q *EventBackfillQuota) ResumeSession(sessionID string) (BackfillSession, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	session, ok := q.sessions[sessionID]
	if !ok {
		return BackfillSession{}, ErrSessionNotFound
	}
	if session.State == SessionStateReclaimed {
		return BackfillSession{}, ErrSessionExpired
	}
	if session.State != SessionStatePaused {
		return BackfillSession{}, ErrSessionState
	}

	if q.clockLocked().Sub(session.PausedAt) > q.pauseTTLLocked() {
		q.reclaimSessionLocked(session)
		return BackfillSession{}, ErrSessionExpired
	}

	session.State = SessionStateBackfilling
	session.PausedAt = time.Time{}
	return *session, nil
}

func (q *EventBackfillQuota) ReclaimPaused() []BackfillSession {
	q.mu.Lock()
	defer q.mu.Unlock()

	expiredIDs := make([]string, 0)
	for sessionID, session := range q.sessions {
		if session.State == SessionStatePaused && q.clockLocked().Sub(session.PausedAt) > q.pauseTTLLocked() {
			expiredIDs = append(expiredIDs, sessionID)
		}
	}
	sort.Strings(expiredIDs)

	reclaimed := make([]BackfillSession, 0, len(expiredIDs))
	for _, sessionID := range expiredIDs {
		session := q.sessions[sessionID]
		q.reclaimSessionLocked(session)
		reclaimed = append(reclaimed, *session)
	}
	return reclaimed
}

func (q *EventBackfillQuota) Progress(sessionID string) (BackfillProgress, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	session, ok := q.sessions[sessionID]
	if !ok {
		return BackfillProgress{}, ErrSessionNotFound
	}

	progress := BackfillProgress{
		SessionID:    sessionID,
		State:        session.State,
		ConfirmedSeq: session.ConfirmedSeq,
		Reclaimed:    session.Reclaimed,
	}
	for _, batch := range q.batches[sessionID] {
		switch batch.State {
		case BatchStateClaimed, BatchStateSent:
			progress.InFlightBatches++
		case BatchStatePending:
			progress.PendingBatches++
		case BatchStateConfirmed:
			progress.ConfirmedBatches++
		}
	}
	return progress, nil
}

func (q *EventBackfillQuota) RealtimeEmit(units int) (QuotaView, error) {
	if units <= 0 {
		return QuotaView{}, ErrInvalidUnits
	}

	q.mu.Lock()
	defer q.mu.Unlock()

	total := q.totalQuotaLocked()
	if q.realtime+units > total {
		return QuotaView{}, ErrQuotaExhausted
	}

	q.realtime += units
	q.preemptOverReserveLocked(q.realtime)
	return q.quotaViewLocked(), nil
}

func (q *EventBackfillQuota) Snapshot() ([]byte, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	data, err := json.Marshal(q.snapshotLocked())
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

func (q *EventBackfillQuota) Restore(data []byte) error {
	var snapshot quotaSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}

	sessions, batches, borrowed, err := validatedSnapshot(&snapshot)
	if err != nil {
		return err
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	q.sessions = sessions
	q.batches = batches
	q.borrowed = borrowed
	q.realtime = snapshot.RealtimeUsed
	return nil
}

func (q *EventBackfillQuota) clockLocked() time.Time {
	if q.now.IsZero() {
		return time.Now()
	}
	return q.now
}

func (q *EventBackfillQuota) totalQuotaLocked() int {
	if q.cfg.TotalQuota > 0 {
		return q.cfg.TotalQuota
	}
	return 0
}

func (q *EventBackfillQuota) reserveLocked() int {
	total := q.totalQuotaLocked()
	required := (3*total + 9) / 10
	reserve := q.cfg.RealtimeReserve
	if reserve < required {
		reserve = required
	}
	if reserve < 0 {
		reserve = required
	}
	if reserve > total {
		reserve = total
	}
	return reserve
}

func (q *EventBackfillQuota) maxSessionsLocked() int {
	return hardCappedLimit(q.cfg.MaxSessions, hardMaxSessions)
}

func (q *EventBackfillQuota) maxInFlightBatchesLocked() int {
	return hardCappedLimit(q.cfg.MaxInFlightBatches, hardMaxInFlightBatches)
}

func (q *EventBackfillQuota) maxBatchSizeLocked() int {
	return hardCappedLimit(q.cfg.MaxBatchSize, hardMaxBatchSize)
}

func (q *EventBackfillQuota) pauseTTLLocked() time.Duration {
	ttl := q.cfg.PauseTTL
	if ttl <= 0 || ttl > hardMaxPauseTTL {
		return hardMaxPauseTTL
	}
	return ttl
}

func hardCappedLimit(configured, hardLimit int) int {
	if configured <= 0 || configured > hardLimit {
		return hardLimit
	}
	return configured
}

func (q *EventBackfillQuota) quotaViewLocked() QuotaView {
	total := q.totalQuotaLocked()
	reserve := q.reserveLocked()
	backfillCap := total - reserve
	if backfillCap < 0 {
		backfillCap = 0
	}

	realtimePressure := q.realtime - reserve
	if realtimePressure < 0 {
		realtimePressure = 0
	}

	available := backfillCap - q.borrowed - realtimePressure
	if available < 0 {
		available = 0
	}

	return QuotaView{
		Total:            total,
		RealtimeReserved: reserve,
		BackfillCap:      backfillCap,
		Borrowed:         q.borrowed,
		RealtimeUsed:     q.realtime,
		Available:        available,
	}
}

func (q *EventBackfillQuota) batchLocked(sessionID string, seq int64) (*BackfillBatch, bool) {
	batches, ok := q.batches[sessionID]
	if !ok {
		return nil, false
	}
	batch, ok := batches[seq]
	return batch, ok
}

func (q *EventBackfillQuota) inFlightBatchCountLocked(sessionID string) int {
	count := 0
	for _, batch := range q.batches[sessionID] {
		if batch.State == BatchStateClaimed || batch.State == BatchStateSent {
			count++
		}
	}
	return count
}

func (q *EventBackfillQuota) returnActiveBatchesToPendingLocked(sessionID string) {
	for _, batch := range q.batches[sessionID] {
		if batch.State != BatchStateClaimed && batch.State != BatchStateSent {
			continue
		}
		q.borrowed -= batch.Count
		batch.State = BatchStatePending
	}
}

func (q *EventBackfillQuota) reclaimSessionLocked(session *BackfillSession) {
	q.returnActiveBatchesToPendingLocked(session.SessionID)
	session.State = SessionStateReclaimed
	session.Reclaimed = true
}

func (q *EventBackfillQuota) advanceConfirmedProgressLocked(session *BackfillSession) {
	var contiguousSeq int64
	for seq := int64(1); ; seq++ {
		batch := q.batches[session.SessionID][seq]
		if batch == nil || batch.State != BatchStateConfirmed {
			break
		}
		contiguousSeq = seq
	}
	if contiguousSeq > session.ConfirmedSeq {
		session.ConfirmedSeq = contiguousSeq
	}
}

func (q *EventBackfillQuota) preemptOverReserveLocked(newRealtimeUsed int) {
	if newRealtimeUsed <= q.reserveLocked() {
		return
	}

	victims := make([]*BackfillBatch, 0)
	for _, batches := range q.batches {
		for _, batch := range batches {
			if batch.State == BatchStateClaimed || batch.State == BatchStateSent {
				victims = append(victims, batch)
			}
		}
	}

	sort.SliceStable(victims, func(i, j int) bool {
		older, newer := victims[i], victims[j]
		if !older.ClaimedAt.Equal(newer.ClaimedAt) {
			return older.ClaimedAt.After(newer.ClaimedAt)
		}
		if older.Seq != newer.Seq {
			return older.Seq > newer.Seq
		}
		return older.SessionID > newer.SessionID
	})

	for _, batch := range victims {
		q.borrowed -= batch.Count
		batch.State = BatchStatePending
	}
}

func (q *EventBackfillQuota) snapshotLocked() quotaSnapshot {
	snapshot := quotaSnapshot{
		Sessions:     make([]BackfillSession, 0, len(q.sessions)),
		Batches:      make([]BackfillBatch, 0),
		Borrowed:     q.borrowed,
		RealtimeUsed: q.realtime,
	}

	sessionIDs := make([]string, 0, len(q.sessions))
	for sessionID := range q.sessions {
		sessionIDs = append(sessionIDs, sessionID)
	}
	sort.Strings(sessionIDs)

	for _, sessionID := range sessionIDs {
		session := q.sessions[sessionID]
		snapshot.Sessions = append(snapshot.Sessions, *session)

		seqs := make([]int64, 0, len(q.batches[sessionID]))
		for seq := range q.batches[sessionID] {
			seqs = append(seqs, seq)
		}
		sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
		for _, seq := range seqs {
			snapshot.Batches = append(snapshot.Batches, *q.batches[sessionID][seq])
		}
	}
	return snapshot
}

func validatedSnapshot(snapshot *quotaSnapshot) (map[string]*BackfillSession, map[string]map[int64]*BackfillBatch, int, error) {
	if snapshot.Borrowed < 0 || snapshot.RealtimeUsed < 0 {
		return nil, nil, 0, ErrBadSnapshot
	}

	sessions := make(map[string]*BackfillSession, len(snapshot.Sessions))
	for index := range snapshot.Sessions {
		session := snapshot.Sessions[index]
		if session.SessionID == "" || session.ConfirmedSeq < 0 || !validSessionState(session.State) {
			return nil, nil, 0, ErrBadSnapshot
		}
		if _, exists := sessions[session.SessionID]; exists {
			return nil, nil, 0, ErrBadSnapshot
		}
		if session.Reclaimed && session.State != SessionStateReclaimed {
			return nil, nil, 0, ErrBadSnapshot
		}
		if session.State == SessionStateReclaimed && !session.Reclaimed {
			return nil, nil, 0, ErrBadSnapshot
		}
		copied := session
		sessions[session.SessionID] = &copied
	}

	batches := make(map[string]map[int64]*BackfillBatch, len(sessions))
	borrowed := 0
	for index := range snapshot.Batches {
		batch := snapshot.Batches[index]
		if batch.SessionID == "" || batch.Seq <= 0 || batch.Count <= 0 || batch.Count > hardMaxBatchSize || !validBatchState(batch.State) {
			return nil, nil, 0, ErrBadSnapshot
		}
		if _, ok := sessions[batch.SessionID]; !ok {
			return nil, nil, 0, ErrBadSnapshot
		}
		if batches[batch.SessionID] == nil {
			batches[batch.SessionID] = make(map[int64]*BackfillBatch)
		}
		if _, exists := batches[batch.SessionID][batch.Seq]; exists {
			return nil, nil, 0, ErrBadSnapshot
		}

		copied := batch
		batches[batch.SessionID][batch.Seq] = &copied
		if batch.State == BatchStateClaimed || batch.State == BatchStateSent {
			borrowed += batch.Count
		}
	}

	for sessionID := range sessions {
		if batches[sessionID] == nil {
			batches[sessionID] = make(map[int64]*BackfillBatch)
		}
	}
	if borrowed != snapshot.Borrowed {
		return nil, nil, 0, ErrBadSnapshot
	}

	return sessions, batches, borrowed, nil
}

func validSessionState(state string) bool {
	switch state {
	case SessionStateAdmitted, SessionStateBackfilling, SessionStateCaughtUp,
		SessionStatePaused, SessionStateReclaimed, SessionStateEnded:
		return true
	default:
		return false
	}
}

func validBatchState(state string) bool {
	switch state {
	case BatchStatePending, BatchStateClaimed, BatchStateSent, BatchStateConfirmed:
		return true
	default:
		return false
	}
}
