package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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

// Set lifecycle states.
const (
	SetStateCollecting    = "collecting"
	SetStateQuorumReached = "quorum_reached"
	SetStateFinalizing    = "finalizing"
	SetStateFinalized     = "finalized"
	SetStateFailed        = "failed"
)

// Shard states reported in outcomes.
const (
	ShardStateRunning   = "running"
	ShardStateSucceeded = "succeeded"
	ShardStateFailed    = "failed"
	ShardStateCanceled  = "canceled"
	ShardStateLate      = "late"
)

// QuorumConfig carries the fixed limits of a fan-in set.
type QuorumConfig struct {
	Quorum    int
	Deadline  time.Duration
	MaxShards int
}

// FanInSet is the collection state of one fan-in operation.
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

// ShardReport is one outcome reported by a shard.
type ShardReport struct {
	Success bool
	Payload string
	Failure string
}

// ShardOutcome is the recorded conclusion of a single shard.
type ShardOutcome struct {
	SetID      string
	ShardID    string
	State      string
	Payload    string
	Reason     string
	ReportedAt time.Time
	Late       bool
}

// JobQuorumFanIn owns fan-in sets and their shard outcomes.
type JobQuorumFanIn struct {
	cfg QuorumConfig
}

// NewJobQuorumFanIn builds an empty fan-in registry with the given limits.
func NewJobQuorumFanIn(cfg QuorumConfig) *JobQuorumFanIn {
	return &JobQuorumFanIn{cfg: cfg}
}

// Config returns the limits the registry was built with.
func (j *JobQuorumFanIn) Config() QuorumConfig {
	return j.cfg
}

// SetNow moves the clock used for deadlines and timestamps.
func (j *JobQuorumFanIn) SetNow(now time.Time) {
}

// OpenSet registers a new collecting set for the given shards.
func (j *JobQuorumFanIn) OpenSet(setID string, shardIDs []string) (FanInSet, error) {
	return FanInSet{}, errNotImplemented
}

// ReportShard records one shard result, deduplicated by shard id.
func (j *JobQuorumFanIn) ReportShard(setID, shardID string, report ShardReport) (ShardOutcome, error) {
	return ShardOutcome{}, errNotImplemented
}

// QuorumCount returns the number of distinct successful shards.
func (j *JobQuorumFanIn) QuorumCount(setID string) (int, error) {
	return 0, errNotImplemented
}

// TryFinalize performs the single finalization of a quorum-reached set.
func (j *JobQuorumFanIn) TryFinalize(setID string) (FanInSet, error) {
	return FanInSet{}, errNotImplemented
}

// CancelShard cancels a shard that has not reported yet.
func (j *JobQuorumFanIn) CancelShard(setID, shardID, reason string) (ShardOutcome, error) {
	return ShardOutcome{}, errNotImplemented
}

// DeadlineSweep fails or finalizes sets whose deadline has passed.
func (j *JobQuorumFanIn) DeadlineSweep(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// Results returns the recorded shard outcomes ordered by shard id.
func (j *JobQuorumFanIn) Results(setID string) ([]ShardOutcome, error) {
	return nil, errNotImplemented
}

// LateReports returns the results rejected after finalization, in arrival order.
func (j *JobQuorumFanIn) LateReports(setID string) []ShardOutcome {
	return nil
}

// SetState returns a copy of one set record.
func (j *JobQuorumFanIn) SetState(setID string) (FanInSet, bool) {
	return FanInSet{}, false
}

// OpenSets counts the sets that are neither finalized nor failed.
func (j *JobQuorumFanIn) OpenSets() int {
	return 0
}

// Snapshot serialises the registry for recovery.
func (j *JobQuorumFanIn) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the registry content with a snapshot payload.
func (j *JobQuorumFanIn) Restore(data []byte) error {
	return errNotImplemented
}
