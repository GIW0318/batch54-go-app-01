package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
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

const (
	snapshotFormat  = "gsb/batch54-go-app-job-03/job_deadletter_quarantine"
	snapshotVersion = 1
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
	byFP     map[string]string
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
		now:      time.Now().UTC(),
		families: make(map[string]QuarantineFamily),
		byFP:     make(map[string]string),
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
	return fingerprintOf(errorClass, failedStep)
}

func fingerprintOf(errorClass, failedStep string) string {
	sum := sha256.Sum256([]byte(errorClass + "\x00" + failedStep))
	return "fp_" + hex.EncodeToString(sum[:])
}

func newFamilyID(seq int) string {
	return fmt.Sprintf("fam-%06d", seq)
}

// cloneFamily returns an independent copy of a family and its attempt history.
func cloneFamily(family QuarantineFamily) QuarantineFamily {
	clone := family
	clone.Attempts = append(make([]AttemptSnapshot, 0, len(family.Attempts)), family.Attempts...)
	return clone
}

// nextAttemptNo returns the strictly increasing number for the next snapshot.
func nextAttemptNo(family QuarantineFamily) int {
	if len(family.Attempts) == 0 {
		return 1
	}
	return family.Attempts[len(family.Attempts)-1].AttemptNo + 1
}

// Quarantine records one failed execution, joining or creating a family.
func (q *JobDeadletterQuarantine) Quarantine(report FailureReport) (QuarantineFamily, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if strings.TrimSpace(report.JobID) == "" ||
		strings.TrimSpace(report.ErrorClass) == "" ||
		strings.TrimSpace(report.FailedStep) == "" {
		return QuarantineFamily{}, ErrInvalidFailure
	}

	fingerprint := fingerprintOf(report.ErrorClass, report.FailedStep)
	now := q.now

	if familyID, found := q.byFP[fingerprint]; found {
		family := q.families[familyID]
		if len(family.Attempts) >= q.cfg.MaxAttemptsPerFamily {
			return QuarantineFamily{}, ErrAttemptLimit
		}
		attempt := AttemptSnapshot{
			AttemptNo:  nextAttemptNo(family),
			JobID:      report.JobID,
			FamilyID:   family.ID,
			Status:     AttemptStateArchived,
			Origin:     AttemptOriginFailure,
			ReplayOf:   0,
			Message:    report.Message,
			RecordedAt: now,
		}
		family.Attempts = append(family.Attempts, attempt)
		family.UpdatedAt = now
		q.families[family.ID] = family
		return cloneFamily(family), nil
	}

	if len(q.families) >= q.cfg.MaxFamilies {
		return QuarantineFamily{}, ErrFamilyLimit
	}

	q.seq++
	familyID := newFamilyID(q.seq)
	family := QuarantineFamily{
		ID:          familyID,
		Fingerprint: fingerprint,
		State:       FamilyStateQuarantined,
		ReplayCount: 0,
		CreatedAt:   now,
		UpdatedAt:   now,
		Attempts: []AttemptSnapshot{{
			AttemptNo:  1,
			JobID:      report.JobID,
			FamilyID:   familyID,
			Status:     AttemptStateArchived,
			Origin:     AttemptOriginFailure,
			ReplayOf:   0,
			Message:    report.Message,
			RecordedAt: now,
		}},
	}
	q.families[familyID] = family
	q.byFP[fingerprint] = familyID
	return cloneFamily(family), nil
}

// FamilyByFingerprint returns the family carrying the fingerprint.
func (q *JobDeadletterQuarantine) FamilyByFingerprint(fingerprint string) (QuarantineFamily, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	familyID, found := q.byFP[fingerprint]
	if !found {
		return QuarantineFamily{}, false
	}
	family, found := q.families[familyID]
	if !found {
		return QuarantineFamily{}, false
	}
	return cloneFamily(family), true
}

// Family returns one family by identifier.
func (q *JobDeadletterQuarantine) Family(familyID string) (QuarantineFamily, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	family, found := q.families[familyID]
	if !found {
		return QuarantineFamily{}, false
	}
	return cloneFamily(family), true
}

// Families returns every family ordered by identifier.
func (q *JobDeadletterQuarantine) Families() []QuarantineFamily {
	q.mu.Lock()
	defer q.mu.Unlock()
	families := make([]QuarantineFamily, 0, len(q.families))
	for _, family := range q.families {
		families = append(families, cloneFamily(family))
	}
	sort.Slice(families, func(i, j int) bool {
		return families[i].ID < families[j].ID
	})
	return families
}

// Attempts returns the immutable attempt history of one family in ascending number.
func (q *JobDeadletterQuarantine) Attempts(familyID string) ([]AttemptSnapshot, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	family, found := q.families[familyID]
	if !found {
		return nil, ErrFamilyNotFound
	}
	attempts := append(make([]AttemptSnapshot, 0, len(family.Attempts)), family.Attempts...)
	sort.Slice(attempts, func(i, j int) bool {
		return attempts[i].AttemptNo < attempts[j].AttemptNo
	})
	return attempts, nil
}

// StartReplay reserves the next generation derived from the latest attempt.
func (q *JobDeadletterQuarantine) StartReplay(familyID string) (ReplayTicket, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	family, found := q.families[familyID]
	if !found {
		return ReplayTicket{}, ErrFamilyNotFound
	}
	if family.State != FamilyStateQuarantined {
		return ReplayTicket{}, ErrFamilyState
	}
	if family.ReplayCount >= q.cfg.MaxReplaysPerFamily {
		return ReplayTicket{}, ErrReplayLimit
	}

	basedOn := nextAttemptNo(family) - 1
	attemptNo := basedOn + 1
	now := q.now

	family.State = FamilyStateReplaying
	family.ReplayCount++
	family.UpdatedAt = now
	q.families[familyID] = family

	return ReplayTicket{
		FamilyID:    family.ID,
		AttemptNo:   attemptNo,
		BasedOn:     basedOn,
		Fingerprint: family.Fingerprint,
		IssuedAt:    now,
	}, nil
}

// RecordReplayResult appends the immutable result snapshot of one replay attempt.
func (q *JobDeadletterQuarantine) RecordReplayResult(familyID string, attemptNo int, succeeded bool, message string) (QuarantineFamily, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	family, found := q.families[familyID]
	if !found {
		return QuarantineFamily{}, ErrFamilyNotFound
	}
	if family.State != FamilyStateReplaying {
		return QuarantineFamily{}, ErrFamilyState
	}
	if attemptNo != nextAttemptNo(family) {
		return QuarantineFamily{}, ErrReplayMismatch
	}
	if len(family.Attempts) >= q.cfg.MaxAttemptsPerFamily {
		return QuarantineFamily{}, ErrAttemptLimit
	}

	replayOf := family.Attempts[len(family.Attempts)-1].AttemptNo
	status := AttemptStateFailed
	if succeeded {
		status = AttemptStateSucceeded
	}
	attempt := AttemptSnapshot{
		AttemptNo:  attemptNo,
		FamilyID:   family.ID,
		Status:     status,
		Origin:     AttemptOriginReplay,
		ReplayOf:   replayOf,
		Message:    message,
		RecordedAt: q.now,
	}
	family.Attempts = append(family.Attempts, attempt)
	if succeeded {
		family.State = FamilyStateResolved
	} else {
		family.State = FamilyStateQuarantined
	}
	family.UpdatedAt = q.now
	q.families[familyID] = family
	return cloneFamily(family), nil
}

// Resolve closes a quarantined family after the root cause is addressed.
func (q *JobDeadletterQuarantine) Resolve(familyID, note string) (QuarantineFamily, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	family, found := q.families[familyID]
	if !found {
		return QuarantineFamily{}, ErrFamilyNotFound
	}
	if family.State != FamilyStateQuarantined {
		return QuarantineFamily{}, ErrFamilyState
	}
	family.State = FamilyStateResolved
	family.Resolution = note
	family.UpdatedAt = q.now
	q.families[familyID] = family
	return cloneFamily(family), nil
}

// Discard closes a quarantined family as dropped without another replay.
func (q *JobDeadletterQuarantine) Discard(familyID, note string) (QuarantineFamily, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	family, found := q.families[familyID]
	if !found {
		return QuarantineFamily{}, ErrFamilyNotFound
	}
	if family.State != FamilyStateQuarantined {
		return QuarantineFamily{}, ErrFamilyState
	}
	family.State = FamilyStateDiscarded
	family.Resolution = note
	family.UpdatedAt = q.now
	q.families[familyID] = family
	return cloneFamily(family), nil
}

// snapshotFile is the on-disk/exported envelope of the whole quarantine area.
type snapshotFile struct {
	Format   string             `json:"format"`
	Version  int                `json:"version"`
	Seq      int                `json:"seq"`
	Families []QuarantineFamily `json:"families"`
}

// Snapshot serialises families, attempt history and the family sequence.
func (q *JobDeadletterQuarantine) Snapshot() ([]byte, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	payload := snapshotFile{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Seq:      q.seq,
		Families: make([]QuarantineFamily, 0, len(q.families)),
	}
	for _, family := range q.families {
		payload.Families = append(payload.Families, cloneFamily(family))
	}
	sort.Slice(payload.Families, func(i, j int) bool {
		return payload.Families[i].ID < payload.Families[j].ID
	})
	return json.Marshal(payload)
}

// Restore replaces the quarantine content with a validated snapshot payload.
func (q *JobDeadletterQuarantine) Restore(data []byte) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotFile
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != 0 && payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if payload.Families == nil {
		return ErrBadSnapshot
	}

	families := make(map[string]QuarantineFamily, len(payload.Families))
	byFingerprint := make(map[string]string, len(payload.Families))
	seq := payload.Seq

	for _, raw := range payload.Families {
		family := raw
		if !validSnapshotFamily(family) {
			return ErrBadSnapshot
		}
		if _, exists := families[family.ID]; exists {
			return ErrBadSnapshot
		}
		if _, duplicate := byFingerprint[family.Fingerprint]; duplicate {
			return ErrBadSnapshot
		}
		attempts := append(make([]AttemptSnapshot, 0, len(family.Attempts)), family.Attempts...)
		sort.Slice(attempts, func(i, j int) bool {
			return attempts[i].AttemptNo < attempts[j].AttemptNo
		})
		family.Attempts = attempts
		families[family.ID] = family
		byFingerprint[family.Fingerprint] = family.ID
	}

	if seq < len(families) {
		seq = len(families)
	}

	q.families = families
	q.byFP = byFingerprint
	q.seq = seq
	return nil
}

// validSnapshotFamily checks the invariant shape of one restored family.
func validSnapshotFamily(family QuarantineFamily) bool {
	if strings.TrimSpace(family.ID) == "" || strings.TrimSpace(family.Fingerprint) == "" {
		return false
	}
	switch family.State {
	case FamilyStateQuarantined, FamilyStateReplaying, FamilyStateResolved, FamilyStateDiscarded:
	default:
		return false
	}
	if family.ReplayCount < 0 || family.CreatedAt.IsZero() || family.UpdatedAt.IsZero() {
		return false
	}
	if len(family.Attempts) == 0 {
		return false
	}
	for index, attempt := range family.Attempts {
		if attempt.AttemptNo != index+1 {
			return false
		}
		if attempt.FamilyID != family.ID {
			return false
		}
		switch attempt.Status {
		case AttemptStateArchived, AttemptStateSucceeded, AttemptStateFailed:
		default:
			return false
		}
		switch attempt.Origin {
		case AttemptOriginFailure, AttemptOriginReplay:
		default:
			return false
		}
		if attempt.RecordedAt.IsZero() {
			return false
		}
	}
	return true
}
