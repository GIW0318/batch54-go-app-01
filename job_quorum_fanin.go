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
	ErrInvalidSetID     = errors.New("invalid fan-in set id")
	ErrInvalidShardID   = errors.New("invalid shard id")
	ErrSetExists        = errors.New("fan-in set already exists")
	ErrSetNotFound      = errors.New("fan-in set not found")
	ErrNoShards         = errors.New("fan-in set has no shards")
	ErrDuplicateShard   = errors.New("duplicate shard in set")
	ErrShardLimit       = errors.New("shard limit reached")
	ErrShardUnknown     = errors.New("shard not part of set")
	ErrShardState       = errors.New("shard state conflict")
	ErrQuorumNotReached = errors.New("quorum not reached")
	ErrSetFinalized     = errors.New("fan-in set already finalized")
	ErrSetFailed        = errors.New("fan-in set already failed")
	ErrBadSnapshot      = errors.New("malformed fan-in snapshot")
)

const (
	SetStateCollecting    = "collecting"
	SetStateQuorumReached = "quorum_reached"
	SetStateFinalizing    = "finalizing"
	SetStateFinalized     = "finalized"
	SetStateFailed        = "failed"
)

const (
	ShardStateRunning   = "running"
	ShardStateSucceeded = "succeeded"
	ShardStateFailed    = "failed"
	ShardStateCanceled  = "canceled"
	ShardStateLate      = "late"
)

type QuorumConfig struct {
	Quorum    int
	Deadline  time.Duration
	MaxShards int
}

type FanInSet struct {
	SetID        string
	State        string
	Quorum       int
	ShardCount   int
	SuccessCount int
	OpenedAt     time.Time
	Deadline     time.Time
	FinalizedAt  time.Time
	Reason       string
}

type ShardReport struct {
	Success bool
	Payload string
	Failure string
}

type ShardOutcome struct {
	SetID      string
	ShardID    string
	State      string
	Payload    string
	Reason     string
	ReportedAt time.Time
	Late       bool
}

type quorumRecord struct {
	outcome ShardOutcome
	success bool
}

type quorumSet struct {
	FanInSet
	shardIDs    []string
	members     map[string]struct{}
	outcomes    map[string]quorumRecord
	lateReports []quorumRecord
}

type quorumSnapshot struct {
	Version int                 `json:"version"`
	Sets    []quorumSetSnapshot `json:"sets"`
}

type quorumSetSnapshot struct {
	SetID        string                  `json:"set_id"`
	State        string                  `json:"state"`
	Quorum       int                     `json:"quorum"`
	ShardCount   int                     `json:"shard_count"`
	SuccessCount int                     `json:"success_count"`
	OpenedAt     time.Time               `json:"opened_at"`
	Deadline     time.Time               `json:"deadline"`
	FinalizedAt  time.Time               `json:"finalized_at"`
	Reason       string                  `json:"reason"`
	ShardIDs     []string                `json:"shard_ids"`
	Outcomes     []quorumOutcomeSnapshot `json:"outcomes"`
	LateReports  []quorumOutcomeSnapshot `json:"late_reports"`
}

type quorumOutcomeSnapshot struct {
	SetID      string    `json:"set_id"`
	ShardID    string    `json:"shard_id"`
	State      string    `json:"state"`
	Payload    string    `json:"payload"`
	Reason     string    `json:"reason"`
	ReportedAt time.Time `json:"reported_at"`
	Late       bool      `json:"late"`
	Success    bool      `json:"success"`
}

type JobQuorumFanIn struct {
	mu   sync.Mutex
	cfg  QuorumConfig
	now  time.Time
	sets map[string]*quorumSet
}

func NewJobQuorumFanIn(cfg QuorumConfig) *JobQuorumFanIn {
	return &JobQuorumFanIn{
		cfg:  cfg,
		now:  time.Now(),
		sets: make(map[string]*quorumSet),
	}
}

func (j *JobQuorumFanIn) Config() QuorumConfig {
	return j.cfg
}

func (j *JobQuorumFanIn) SetNow(now time.Time) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.now = now
}

func (j *JobQuorumFanIn) currentTimeLocked() time.Time {
	if j.now.IsZero() {
		return time.Now()
	}
	return j.now
}

func (j *JobQuorumFanIn) setLocked(setID string) (*quorumSet, error) {
	record, exists := j.sets[setID]
	if !exists {
		return nil, ErrSetNotFound
	}
	return record, nil
}

func (j *JobQuorumFanIn) OpenSet(setID string, shardIDs []string) (FanInSet, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	if strings.TrimSpace(setID) == "" {
		return FanInSet{}, ErrInvalidSetID
	}
	if j.sets == nil {
		j.sets = make(map[string]*quorumSet)
	}
	if _, exists := j.sets[setID]; exists {
		return FanInSet{}, ErrSetExists
	}
	if len(shardIDs) == 0 {
		return FanInSet{}, ErrNoShards
	}

	members := make(map[string]struct{}, len(shardIDs))
	registeredShardIDs := make([]string, len(shardIDs))
	for index, shardID := range shardIDs {
		if strings.TrimSpace(shardID) == "" {
			return FanInSet{}, ErrInvalidShardID
		}
		if _, duplicated := members[shardID]; duplicated {
			return FanInSet{}, ErrDuplicateShard
		}
		members[shardID] = struct{}{}
		registeredShardIDs[index] = shardID
	}
	if len(registeredShardIDs) > j.cfg.MaxShards {
		return FanInSet{}, ErrShardLimit
	}

	openedAt := j.currentTimeLocked()
	record := &quorumSet{
		FanInSet: FanInSet{
			SetID:      setID,
			State:      SetStateCollecting,
			Quorum:     j.cfg.Quorum,
			ShardCount: len(registeredShardIDs),
			OpenedAt:   openedAt,
			Deadline:   openedAt.Add(j.cfg.Deadline),
		},
		shardIDs: registeredShardIDs,
		members:  members,
		outcomes: make(map[string]quorumRecord, len(registeredShardIDs)),
	}
	j.sets[setID] = record

	return record.FanInSet, nil
}

func (j *JobQuorumFanIn) ReportShard(setID, shardID string, report ShardReport) (ShardOutcome, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	record, err := j.setLocked(setID)
	if err != nil {
		return ShardOutcome{}, err
	}
	reportedAt := j.currentTimeLocked()

	if record.State == SetStateFinalized {
		lateOutcome := ShardOutcome{
			SetID:      setID,
			ShardID:    shardID,
			State:      ShardStateLate,
			Payload:    report.Payload,
			Reason:     report.Failure,
			ReportedAt: reportedAt,
			Late:       true,
		}
		record.lateReports = append(record.lateReports, quorumRecord{
			outcome: lateOutcome,
			success: report.Success,
		})
		return lateOutcome, ErrSetFinalized
	}

	if record.State == SetStateFailed {
		return ShardOutcome{}, ErrSetFailed
	}

	if _, registered := record.members[shardID]; !registered {
		rejectedOutcome := ShardOutcome{
			SetID:      setID,
			ShardID:    shardID,
			State:      ShardStateFailed,
			Payload:    report.Payload,
			Reason:     ErrShardUnknown.Error(),
			ReportedAt: reportedAt,
		}
		return rejectedOutcome, ErrShardUnknown
	}

	if existing, exists := record.outcomes[shardID]; exists {
		if existing.outcome.State == ShardStateCanceled {
			return existing.outcome, ErrShardState
		}
		return existing.outcome, nil
	}

	state := ShardStateFailed
	if report.Success {
		state = ShardStateSucceeded
	}
	outcome := ShardOutcome{
		SetID:      setID,
		ShardID:    shardID,
		State:      state,
		Payload:    report.Payload,
		Reason:     report.Failure,
		ReportedAt: reportedAt,
	}
	record.outcomes[shardID] = quorumRecord{
		outcome: outcome,
		success: report.Success,
	}

	if report.Success {
		record.SuccessCount++
		if record.State == SetStateCollecting && record.SuccessCount >= record.Quorum {
			record.State = SetStateQuorumReached
		}
	}

	return outcome, nil
}

func (j *JobQuorumFanIn) QuorumCount(setID string) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	record, err := j.setLocked(setID)
	if err != nil {
		return 0, err
	}
	return record.SuccessCount, nil
}

func (j *JobQuorumFanIn) TryFinalize(setID string) (FanInSet, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	record, err := j.setLocked(setID)
	if err != nil {
		return FanInSet{}, err
	}

	if record.State == SetStateFinalized {
		return record.FanInSet, nil
	}
	if record.State == SetStateFailed {
		return FanInSet{}, ErrSetFailed
	}
	if record.State != SetStateQuorumReached || record.SuccessCount < record.Quorum {
		return FanInSet{}, ErrQuorumNotReached
	}

	record.State = SetStateFinalized
	record.FinalizedAt = j.currentTimeLocked()
	return record.FanInSet, nil
}

func (j *JobQuorumFanIn) CancelShard(setID, shardID, reason string) (ShardOutcome, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	record, err := j.setLocked(setID)
	if err != nil {
		return ShardOutcome{}, err
	}

	switch record.State {
	case SetStateFinalized:
		return ShardOutcome{}, ErrSetFinalized
	case SetStateFailed:
		return ShardOutcome{}, ErrSetFailed
	}

	if _, registered := record.members[shardID]; !registered {
		return ShardOutcome{}, ErrShardUnknown
	}
	if existing, exists := record.outcomes[shardID]; exists {
		return existing.outcome, ErrShardState
	}

	outcome := ShardOutcome{
		SetID:      setID,
		ShardID:    shardID,
		State:      ShardStateCanceled,
		Reason:     reason,
		ReportedAt: j.currentTimeLocked(),
	}
	record.outcomes[shardID] = quorumRecord{outcome: outcome}
	return outcome, nil
}

func (j *JobQuorumFanIn) DeadlineSweep(now time.Time) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	setIDs := make([]string, 0, len(j.sets))
	for setID := range j.sets {
		setIDs = append(setIDs, setID)
	}
	sort.Strings(setIDs)

	transitioned := 0
	for _, setID := range setIDs {
		record := j.sets[setID]
		if record.State == SetStateFinalized || record.State == SetStateFailed {
			continue
		}
		if now.Before(record.Deadline) {
			continue
		}

		if record.SuccessCount >= record.Quorum {
			record.State = SetStateFinalized
			record.FinalizedAt = now
		} else {
			record.State = SetStateFailed
			record.Reason = fmt.Sprintf(
				"deadline reached at %s with %d of %d successful shards",
				now.UTC().Format(time.RFC3339Nano),
				record.SuccessCount,
				record.Quorum,
			)
		}
		transitioned++
	}

	return transitioned, nil
}

func (j *JobQuorumFanIn) Results(setID string) ([]ShardOutcome, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	record, err := j.setLocked(setID)
	if err != nil {
		return nil, err
	}

	shardIDs := make([]string, 0, len(record.outcomes))
	for shardID := range record.outcomes {
		shardIDs = append(shardIDs, shardID)
	}
	sort.Strings(shardIDs)

	results := make([]ShardOutcome, 0, len(shardIDs))
	for _, shardID := range shardIDs {
		results = append(results, record.outcomes[shardID].outcome)
	}
	return results, nil
}

func (j *JobQuorumFanIn) LateReports(setID string) []ShardOutcome {
	j.mu.Lock()
	defer j.mu.Unlock()

	record, exists := j.sets[setID]
	if !exists {
		return nil
	}

	reports := make([]ShardOutcome, 0, len(record.lateReports))
	for _, stored := range record.lateReports {
		reports = append(reports, stored.outcome)
	}
	return reports
}

func (j *JobQuorumFanIn) SetState(setID string) (FanInSet, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()

	record, exists := j.sets[setID]
	if !exists {
		return FanInSet{}, false
	}
	return record.FanInSet, true
}

func (j *JobQuorumFanIn) OpenSets() int {
	j.mu.Lock()
	defer j.mu.Unlock()

	count := 0
	for _, record := range j.sets {
		if record.State != SetStateFinalized && record.State != SetStateFailed {
			count++
		}
	}
	return count
}

func snapshotOutcomeFrom(outcome ShardOutcome, success bool) quorumOutcomeSnapshot {
	return quorumOutcomeSnapshot{
		SetID:      outcome.SetID,
		ShardID:    outcome.ShardID,
		State:      outcome.State,
		Payload:    outcome.Payload,
		Reason:     outcome.Reason,
		ReportedAt: outcome.ReportedAt,
		Late:       outcome.Late,
		Success:    success,
	}
}

func outcomeFromSnapshot(snapshot quorumOutcomeSnapshot) ShardOutcome {
	return ShardOutcome{
		SetID:      snapshot.SetID,
		ShardID:    snapshot.ShardID,
		State:      snapshot.State,
		Payload:    snapshot.Payload,
		Reason:     snapshot.Reason,
		ReportedAt: snapshot.ReportedAt,
		Late:       snapshot.Late,
	}
}

func (j *JobQuorumFanIn) Snapshot() ([]byte, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	setIDs := make([]string, 0, len(j.sets))
	for setID := range j.sets {
		setIDs = append(setIDs, setID)
	}
	sort.Strings(setIDs)

	snapshot := quorumSnapshot{
		Version: 1,
		Sets:    make([]quorumSetSnapshot, 0, len(setIDs)),
	}

	for _, setID := range setIDs {
		record := j.sets[setID]
		setSnapshot := quorumSetSnapshot{
			SetID:        record.SetID,
			State:        record.State,
			Quorum:       record.Quorum,
			ShardCount:   record.ShardCount,
			SuccessCount: record.SuccessCount,
			OpenedAt:     record.OpenedAt,
			Deadline:     record.Deadline,
			FinalizedAt:  record.FinalizedAt,
			Reason:       record.Reason,
			ShardIDs:     append([]string(nil), record.shardIDs...),
			Outcomes:     make([]quorumOutcomeSnapshot, 0, len(record.outcomes)),
			LateReports:  make([]quorumOutcomeSnapshot, 0, len(record.lateReports)),
		}

		shardIDs := make([]string, 0, len(record.outcomes))
		for shardID := range record.outcomes {
			shardIDs = append(shardIDs, shardID)
		}
		sort.Strings(shardIDs)
		for _, shardID := range shardIDs {
			stored := record.outcomes[shardID]
			setSnapshot.Outcomes = append(setSnapshot.Outcomes, snapshotOutcomeFrom(stored.outcome, stored.success))
		}
		for _, stored := range record.lateReports {
			setSnapshot.LateReports = append(setSnapshot.LateReports, snapshotOutcomeFrom(stored.outcome, stored.success))
		}

		snapshot.Sets = append(snapshot.Sets, setSnapshot)
	}

	return json.Marshal(snapshot)
}

func recordFromSnapshot(setSnapshot quorumSetSnapshot) (*quorumSet, error) {
	if strings.TrimSpace(setSnapshot.SetID) == "" ||
		len(setSnapshot.ShardIDs) == 0 ||
		setSnapshot.ShardCount != len(setSnapshot.ShardIDs) ||
		setSnapshot.OpenedAt.IsZero() ||
		setSnapshot.Deadline.IsZero() {
		return nil, ErrBadSnapshot
	}

	members := make(map[string]struct{}, len(setSnapshot.ShardIDs))
	shardIDs := make([]string, len(setSnapshot.ShardIDs))
	for index, shardID := range setSnapshot.ShardIDs {
		if strings.TrimSpace(shardID) == "" {
			return nil, ErrBadSnapshot
		}
		if _, exists := members[shardID]; exists {
			return nil, ErrBadSnapshot
		}
		members[shardID] = struct{}{}
		shardIDs[index] = shardID
	}

	switch setSnapshot.State {
	case SetStateCollecting:
		if setSnapshot.SuccessCount >= setSnapshot.Quorum {
			return nil, ErrBadSnapshot
		}
	case SetStateQuorumReached:
		if setSnapshot.SuccessCount < setSnapshot.Quorum {
			return nil, ErrBadSnapshot
		}
	case SetStateFinalized:
		if setSnapshot.FinalizedAt.IsZero() || setSnapshot.SuccessCount < setSnapshot.Quorum {
			return nil, ErrBadSnapshot
		}
	case SetStateFailed:
		if strings.TrimSpace(setSnapshot.Reason) == "" || setSnapshot.SuccessCount >= setSnapshot.Quorum {
			return nil, ErrBadSnapshot
		}
	default:
		return nil, ErrBadSnapshot
	}

	outcomes := make(map[string]quorumRecord, len(setSnapshot.Outcomes))
	successCount := 0
	for _, outcomeSnapshot := range setSnapshot.Outcomes {
		if outcomeSnapshot.SetID != setSnapshot.SetID ||
			strings.TrimSpace(outcomeSnapshot.ShardID) == "" ||
			outcomeSnapshot.ReportedAt.IsZero() {
			return nil, ErrBadSnapshot
		}
		if _, exists := outcomes[outcomeSnapshot.ShardID]; exists {
			return nil, ErrBadSnapshot
		}
		if _, registered := members[outcomeSnapshot.ShardID]; !registered {
			return nil, ErrBadSnapshot
		}

		switch outcomeSnapshot.State {
		case ShardStateSucceeded:
			successCount++
			outcomeSnapshot.Success = true
		case ShardStateFailed, ShardStateCanceled:
			outcomeSnapshot.Success = false
		default:
			return nil, ErrBadSnapshot
		}

		outcomes[outcomeSnapshot.ShardID] = quorumRecord{
			outcome: outcomeFromSnapshot(outcomeSnapshot),
			success: outcomeSnapshot.Success,
		}
	}
	if successCount != setSnapshot.SuccessCount {
		return nil, ErrBadSnapshot
	}

	lateReports := make([]quorumRecord, 0, len(setSnapshot.LateReports))
	for _, outcomeSnapshot := range setSnapshot.LateReports {
		if outcomeSnapshot.SetID != setSnapshot.SetID ||
			strings.TrimSpace(outcomeSnapshot.ShardID) == "" ||
			outcomeSnapshot.ReportedAt.IsZero() ||
			outcomeSnapshot.State != ShardStateLate ||
			!outcomeSnapshot.Late {
			return nil, ErrBadSnapshot
		}
		lateReports = append(lateReports, quorumRecord{
			outcome: outcomeFromSnapshot(outcomeSnapshot),
			success: outcomeSnapshot.Success,
		})
	}

	return &quorumSet{
		FanInSet: FanInSet{
			SetID:        setSnapshot.SetID,
			State:        setSnapshot.State,
			Quorum:       setSnapshot.Quorum,
			ShardCount:   setSnapshot.ShardCount,
			SuccessCount: setSnapshot.SuccessCount,
			OpenedAt:     setSnapshot.OpenedAt,
			Deadline:     setSnapshot.Deadline,
			FinalizedAt:  setSnapshot.FinalizedAt,
			Reason:       setSnapshot.Reason,
		},
		shardIDs:    shardIDs,
		members:     members,
		outcomes:    outcomes,
		lateReports: lateReports,
	}, nil
}

func (j *JobQuorumFanIn) Restore(data []byte) error {
	var snapshot quorumSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != 1 {
		return ErrBadSnapshot
	}

	rebuiltSets := make(map[string]*quorumSet, len(snapshot.Sets))
	for _, setSnapshot := range snapshot.Sets {
		record, err := recordFromSnapshot(setSnapshot)
		if err != nil {
			return ErrBadSnapshot
		}
		if _, exists := rebuiltSets[record.SetID]; exists {
			return ErrBadSnapshot
		}
		rebuiltSets[record.SetID] = record
	}

	j.mu.Lock()
	defer j.mu.Unlock()
	j.sets = rebuiltSets
	return nil
}
