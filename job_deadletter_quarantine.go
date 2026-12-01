package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidFailure = errors.New("invalid failure report")
	ErrFamilyNotFound = errors.New("quarantine family not found")
	ErrFamilyLimit    = errors.New("quarantine family limit reached")
	ErrAttemptLimit   = errors.New("attempt limit reached for family")
	ErrReplayLimit    = errors.New("replay limit reached for family")
	ErrFamilyState    = errors.New("quarantine family state conflict")
	ErrReplayMismatch = errors.New("replay ticket does not match latest attempt")
	ErrBadSnapshot    = errors.New("malformed quarantine snapshot")
)

// Family lifecycle states.
const (
	FamilyStateQuarantined = "quarantined"
	FamilyStateReplaying   = "replaying"
	FamilyStateResolved    = "resolved"
	FamilyStateDiscarded   = "discarded"
)

// Attempt snapshot states.
const (
	AttemptStateArchived  = "archived"
	AttemptStateSucceeded = "succeeded"
	AttemptStateFailed    = "failed"
)

// Attempt origins.
const (
	AttemptOriginFailure = "failure"
	AttemptOriginReplay  = "replay"
)

// QuarantineConfig carries the hard limits of the quarantine area.
type QuarantineConfig struct {
	MaxFamilies          int
	MaxAttemptsPerFamily int
	MaxReplaysPerFamily  int
}

// FailureReport is one failed execution reported by a job runner.
type FailureReport struct {
	JobID      string
	ErrorClass string
	FailedStep string
	Message    string
	OccurredAt time.Time
}

// AttemptSnapshot is one immutable entry in a quarantine family history.
type AttemptSnapshot struct {
	AttemptNo  int
	JobID      string
	FamilyID   string
	Status     string
	Origin     string
	ReplayOf   int
	Message    string
	RecordedAt time.Time
}

// QuarantineFamily groups failures that share one failure fingerprint.
type QuarantineFamily struct {
	ID          string
	Fingerprint string
	State       string
	ReplayCount int
	Resolution  string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Attempts    []AttemptSnapshot
}

// ReplayTicket reserves the next attempt number of one family.
type ReplayTicket struct {
	FamilyID    string
	AttemptNo   int
	BasedOn     int
	Fingerprint string
	IssuedAt    time.Time
}

// JobDeadletterQuarantine owns quarantined failure families and their history.
type JobDeadletterQuarantine struct {
	mu sync.Mutex

	cfg      QuarantineConfig
	now      time.Time
	seq      int
	families map[string]QuarantineFamily
}

// NewJobDeadletterQuarantine builds an empty quarantine area with the given limits.
func NewJobDeadletterQuarantine(cfg QuarantineConfig) *JobDeadletterQuarantine {
	if cfg.MaxFamilies <= 0 {
		cfg.MaxFamilies = 1000
	}
	if cfg.MaxAttemptsPerFamily <= 0 {
		cfg.MaxAttemptsPerFamily = 100
	}
	if cfg.MaxReplaysPerFamily <= 0 {
		cfg.MaxReplaysPerFamily = 2
	}
	return &JobDeadletterQuarantine{
		cfg:      cfg,
		families: make(map[string]QuarantineFamily),
	}
}

// Config returns the limits the quarantine area was built with.
func (q *JobDeadletterQuarantine) Config() QuarantineConfig {
	return q.cfg
}

// SetNow fixes the clock used for attempt timestamps and replay tickets.
func (q *JobDeadletterQuarantine) SetNow(now time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.now = now
}

// FingerprintOf derives the failure fingerprint from error class and failed step.
func (q *JobDeadletterQuarantine) FingerprintOf(errorClass, failedStep string) string {
	return ""
}

// Quarantine records one failed execution, joining or creating a family.
func (q *JobDeadletterQuarantine) Quarantine(report FailureReport) (QuarantineFamily, error) {
	return QuarantineFamily{}, errNotImplemented
}

// FamilyByFingerprint returns the newest family carrying the fingerprint.
func (q *JobDeadletterQuarantine) FamilyByFingerprint(fingerprint string) (QuarantineFamily, bool) {
	return QuarantineFamily{}, false
}

// Family returns one family by identifier.
func (q *JobDeadletterQuarantine) Family(familyID string) (QuarantineFamily, bool) {
	return QuarantineFamily{}, false
}

// Families returns every family ordered by identifier.
func (q *JobDeadletterQuarantine) Families() []QuarantineFamily {
	return nil
}

// Attempts returns the immutable attempt history of one family.
func (q *JobDeadletterQuarantine) Attempts(familyID string) ([]AttemptSnapshot, error) {
	return nil, errNotImplemented
}

// StartReplay reserves the next generation derived from the latest attempt.
func (q *JobDeadletterQuarantine) StartReplay(familyID string) (ReplayTicket, error) {
	return ReplayTicket{}, errNotImplemented
}

// RecordReplayResult appends the immutable result snapshot of one replay attempt.
func (q *JobDeadletterQuarantine) RecordReplayResult(familyID string, attemptNo int, succeeded bool, message string) (QuarantineFamily, error) {
	return QuarantineFamily{}, errNotImplemented
}

// Resolve closes a quarantined family after the root cause is addressed.
func (q *JobDeadletterQuarantine) Resolve(familyID, note string) (QuarantineFamily, error) {
	return QuarantineFamily{}, errNotImplemented
}

// Discard closes a quarantined family as dropped without another replay.
func (q *JobDeadletterQuarantine) Discard(familyID, note string) (QuarantineFamily, error) {
	return QuarantineFamily{}, errNotImplemented
}

// Snapshot serialises families, attempt history and the family sequence.
func (q *JobDeadletterQuarantine) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the quarantine content with a snapshot payload.
func (q *JobDeadletterQuarantine) Restore(data []byte) error {
	return errNotImplemented
}
