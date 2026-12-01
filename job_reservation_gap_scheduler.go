package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrInvalidJob                = errors.New("invalid job")
	ErrJobExists                 = errors.New("job already exists")
	ErrJobNotFound               = errors.New("job not found")
	ErrJobLimit                  = errors.New("job limit reached")
	ErrInvalidReservation        = errors.New("invalid reservation")
	ErrReservationNotFound       = errors.New("reservation not found")
	ErrReservationLimit          = errors.New("reservation limit reached")
	ErrReservationNotDue         = errors.New("reservation start time has not been reached")
	ErrReservationBlocked        = errors.New("reservation could not start")
	ErrCapacityExceeded          = errors.New("capacity exceeded")
	ErrJobAlreadyOccupied        = errors.New("job already holds a reservation or a fill")
	ErrFillWouldDelayReservation = errors.New("fill would delay a reservation")
	ErrGapUnavailable            = errors.New("gap unavailable")
	ErrStateConflict             = errors.New("state conflict")
	ErrBadPlan                   = errors.New("malformed scheduler plan")
)

// Job lifecycle states.
const (
	JobStateQueued    = "queued"
	JobStateReserved  = "reserved"
	JobStateFilling   = "filling"
	JobStateRunning   = "running"
	JobStateCompleted = "completed"
	JobStateFailed    = "failed"
)

// Reservation lifecycle states.
const (
	ReservationStatePending = "pending"
	ReservationStateActive  = "active"
	ReservationStateUsed    = "used"
	ReservationStateFailed  = "failed"
)

// Fill lifecycle states.
const (
	FillStateActive   = "active"
	FillStateReleased = "released"
)

const planVersion = 1

const defaultGapHorizon = 4 * time.Hour

var (
	reservationIDSeq atomic.Uint64
	fillIDSeq        atomic.Uint64
)

func newReservationID() string {
	return "resv-" + strconv.FormatUint(reservationIDSeq.Add(1), 10)
}

func newFillID() string {
	return "fill-" + strconv.FormatUint(fillIDSeq.Add(1), 10)
}

// SchedulerConfig carries the hard limits of one scheduler instance.
type SchedulerConfig struct {
	Capacity        int
	MaxJobs         int
	MaxReservations int
	Horizon         time.Duration
}

// JobSpec is the submission payload of one queued job.
type JobSpec struct {
	ID        string
	Units     int
	Estimate  time.Duration
	WorstCase time.Duration
}

// JobRecord is the scheduler view of one job.
type JobRecord struct {
	ID            string
	State         string
	Units         int
	Estimate      time.Duration
	WorstCase     time.Duration
	ReservationID string
	FillID        string
}

// Reservation is a future capacity window promised to one job.
type Reservation struct {
	ID            string
	JobID         string
	Units         int
	Start         time.Time
	End           time.Time
	State         string
	StartedAt     time.Time
	BlockingJobID string
	Reason        string
}

// GapCandidate is a free window that may accept a short job.
type GapCandidate struct {
	JobID             string
	Start             time.Time
	End               time.Time
	Units             int
	NextReservationID string
}

// FillRecord is one short job placed inside a gap.
type FillRecord struct {
	ID         string
	JobID      string
	Units      int
	Start      time.Time
	WorstEnd   time.Time
	ReleasedAt time.Time
	State      string
}

// planDocument is the serialisable snapshot of a scheduler.
type planDocument struct {
	Version      int             `json:"version"`
	Config       SchedulerConfig `json:"config"`
	Jobs         []JobRecord     `json:"jobs"`
	Reservations []Reservation   `json:"reservations"`
	Fills        []FillRecord    `json:"fills"`
}

// JobReservationGapScheduler owns queued jobs, future reservations and gap fills.
type JobReservationGapScheduler struct {
	mu           sync.Mutex
	cfg          SchedulerConfig
	now          time.Time
	jobs         map[string]*JobRecord
	reservations map[string]*Reservation
	fills        map[string]*FillRecord
}

// NewJobReservationGapScheduler builds an empty scheduler with the given limits.
func NewJobReservationGapScheduler(cfg SchedulerConfig) *JobReservationGapScheduler {
	return &JobReservationGapScheduler{
		cfg:          cfg,
		jobs:         make(map[string]*JobRecord),
		reservations: make(map[string]*Reservation),
		fills:        make(map[string]*FillRecord),
	}
}

// Config returns the limits the scheduler was built with.
func (s *JobReservationGapScheduler) Config() SchedulerConfig {
	return s.cfg
}

// SetNow sets the scheduler clock used by every time-sensitive operation.
func (s *JobReservationGapScheduler) SetNow(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

func (s *JobReservationGapScheduler) currentTimeLocked() time.Time {
	if s.now.IsZero() {
		return time.Now()
	}
	return s.now
}

// occupationErrorFor maps a job's current state to the rejection error for an
// operation that requires the job to be queued.
func occupationErrorFor(job *JobRecord) error {
	switch job.State {
	case JobStateQueued:
		return nil
	case JobStateReserved, JobStateFilling:
		return ErrJobAlreadyOccupied
	default:
		return ErrStateConflict
	}
}

// capacityCheckLocked evaluates whether adding extraUnits over the half-open
// interval [lo, hi) stays within Capacity at every instant. It returns false
// together with the sorted job IDs of the holders present at the first
// overflow sample. The reservation identified by excludeReservationID (the
// reservation being started) is treated as the extra workload instead of an
// existing holder.
//
// Live reservations occupy their worst-case window [Start, End); unreleased
// fills occupy from Start onwards and never expire at WorstEnd.
func (s *JobReservationGapScheduler) capacityCheckLocked(lo, hi time.Time, extraUnits int, excludeReservationID string) (bool, []string) {
	sampleTimes := map[time.Time]struct{}{lo: {}}
	for _, reservation := range s.reservations {
		if reservation.ID == excludeReservationID || reservation.State == ReservationStateFailed {
			continue
		}
		if !reservation.Start.Before(lo) && reservation.Start.Before(hi) {
			sampleTimes[reservation.Start] = struct{}{}
		}
	}
	for _, fill := range s.fills {
		if fill.State != FillStateActive {
			continue
		}
		if !fill.Start.Before(lo) && fill.Start.Before(hi) {
			sampleTimes[fill.Start] = struct{}{}
		}
	}

	times := make([]time.Time, 0, len(sampleTimes))
	for at := range sampleTimes {
		times = append(times, at)
	}
	sort.Slice(times, func(i, j int) bool { return times[i].Before(times[j]) })

	for _, at := range times {
		used := extraUnits
		blockerSet := make(map[string]struct{})
		for _, reservation := range s.reservations {
			if reservation.ID == excludeReservationID || reservation.State == ReservationStateFailed {
				continue
			}
			if !at.Before(reservation.Start) && at.Before(reservation.End) {
				used += reservation.Units
				blockerSet[reservation.JobID] = struct{}{}
			}
		}
		for _, fill := range s.fills {
			if fill.State != FillStateActive {
				continue
			}
			if !at.Before(fill.Start) {
				used += fill.Units
				blockerSet[fill.JobID] = struct{}{}
			}
		}
		if used > s.cfg.Capacity {
			blockers := make([]string, 0, len(blockerSet))
			for jobID := range blockerSet {
				blockers = append(blockers, jobID)
			}
			sort.Strings(blockers)
			return false, blockers
		}
	}
	return true, nil
}

// markReservationFailedLocked transitions a pending reservation to failed,
// records the blocker/reason and returns its job to the queue while keeping
// the original window and submission information untouched.
func (s *JobReservationGapScheduler) markReservationFailedLocked(reservation *Reservation, blockingJobID, reason string) {
	reservation.State = ReservationStateFailed
	reservation.BlockingJobID = blockingJobID
	reservation.Reason = reason
	if job := s.jobs[reservation.JobID]; job != nil {
		job.State = JobStateQueued
		job.ReservationID = ""
	}
}

// SubmitJob registers a queued job.
func (s *JobReservationGapScheduler) SubmitJob(spec JobSpec) (JobRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(spec.ID) == "" {
		return JobRecord{}, ErrInvalidJob
	}
	if _, exists := s.jobs[spec.ID]; exists {
		return JobRecord{}, ErrJobExists
	}
	if spec.Units <= 0 {
		return JobRecord{}, ErrInvalidJob
	}
	if spec.WorstCase <= 0 {
		return JobRecord{}, ErrInvalidJob
	}
	if spec.Estimate < 0 || spec.Estimate > spec.WorstCase {
		return JobRecord{}, ErrInvalidJob
	}
	if s.cfg.MaxJobs > 0 && len(s.jobs) >= s.cfg.MaxJobs {
		return JobRecord{}, ErrJobLimit
	}

	job := &JobRecord{
		ID:        spec.ID,
		State:     JobStateQueued,
		Units:     spec.Units,
		Estimate:  spec.Estimate,
		WorstCase: spec.WorstCase,
	}
	s.jobs[job.ID] = job
	return *job, nil
}

// CreateReservation promises a future capacity window to a queued job.
func (s *JobReservationGapScheduler) CreateReservation(jobID string, start time.Time) (Reservation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	job := s.jobs[jobID]
	if job == nil {
		return Reservation{}, ErrJobNotFound
	}
	if err := occupationErrorFor(job); err != nil {
		return Reservation{}, err
	}

	now := s.currentTimeLocked()
	if !start.After(now) {
		return Reservation{}, ErrInvalidReservation
	}
	if job.Units > s.cfg.Capacity {
		return Reservation{}, ErrCapacityExceeded
	}

	end := start.Add(job.WorstCase)
	if ok, _ := s.capacityCheckLocked(start, end, job.Units, ""); !ok {
		return Reservation{}, ErrCapacityExceeded
	}
	if s.cfg.MaxReservations > 0 && len(s.reservations) >= s.cfg.MaxReservations {
		return Reservation{}, ErrReservationLimit
	}

	reservation := &Reservation{
		ID:    newReservationID(),
		JobID: job.ID,
		Units: job.Units,
		Start: start,
		End:   end,
		State: ReservationStatePending,
	}
	s.reservations[reservation.ID] = reservation

	job.State = JobStateReserved
	job.ReservationID = reservation.ID
	return *reservation, nil
}

// FindGaps lists the current window up to the nearest scheduling boundary
// that can host the queued job. Returns an empty slice (never an error) when
// no feasible window exists.
func (s *JobReservationGapScheduler) FindGaps(jobID string) ([]GapCandidate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	job := s.jobs[jobID]
	if job == nil {
		return nil, ErrJobNotFound
	}
	if job.State != JobStateQueued {
		return nil, occupationErrorFor(job)
	}

	now := s.currentTimeLocked()
	horizon := s.cfg.Horizon
	if horizon <= 0 {
		horizon = defaultGapHorizon
	}

	endpoint := now.Add(horizon)
	nextReservationID := ""

	considerBoundary := func(at time.Time, reservationID string) {
		if at.IsZero() || !at.After(now) {
			return
		}
		switch {
		case at.Before(endpoint):
			endpoint = at
			nextReservationID = reservationID
		case at.Equal(endpoint) && reservationID != "" && nextReservationID == "":
			nextReservationID = reservationID
		}
	}

	for _, reservation := range s.reservations {
		if reservation.State == ReservationStateFailed {
			continue
		}
		// A future pending reservation start is the hard deadline of the gap
		// preceding it. Its window end is another placeholder boundary.
		if reservation.State == ReservationStatePending && reservation.Start.After(now) {
			considerBoundary(reservation.Start, reservation.ID)
		}
		if reservation.End.After(now) {
			considerBoundary(reservation.End, "")
		}
	}
	for _, fill := range s.fills {
		if fill.State == FillStateActive && fill.WorstEnd.After(now) {
			considerBoundary(fill.WorstEnd, "")
		}
	}

	if endpoint.Sub(now) < job.WorstCase {
		return []GapCandidate{}, nil
	}
	if ok, _ := s.capacityCheckLocked(now, now.Add(job.WorstCase), job.Units, ""); !ok {
		return []GapCandidate{}, nil
	}

	return []GapCandidate{{
		JobID:             job.ID,
		Start:             now,
		End:               endpoint,
		Units:             job.Units,
		NextReservationID: nextReservationID,
	}}, nil
}

// TryFillGap places the job into the supplied gap candidate using its worst
// case duration. All validation happens before any state mutation, so a
// rejected fill never leaves a half-created placeholder.
func (s *JobReservationGapScheduler) TryFillGap(jobID string, gap GapCandidate) (FillRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	job := s.jobs[jobID]
	if job == nil {
		return FillRecord{}, ErrJobNotFound
	}
	if err := occupationErrorFor(job); err != nil {
		return FillRecord{}, err
	}

	start := gap.Start
	if start.IsZero() {
		start = s.currentTimeLocked()
	}
	worstEnd := start.Add(job.WorstCase)

	// Rule: the fill's worst-case end must be strictly before the nearest
	// pending reservation start; equality would already delay it.
	var deadline time.Time
	for _, reservation := range s.reservations {
		if reservation.State != ReservationStatePending {
			continue
		}
		if !reservation.Start.Before(start) && (deadline.IsZero() || reservation.Start.Before(deadline)) {
			deadline = reservation.Start
		}
	}
	if !deadline.IsZero() && !worstEnd.Before(deadline) {
		return FillRecord{}, ErrFillWouldDelayReservation
	}

	// Capacity is checked over the full worst-case interval against live
	// reservations and unreleased fills.
	if ok, _ := s.capacityCheckLocked(start, worstEnd, job.Units, ""); !ok {
		return FillRecord{}, ErrCapacityExceeded
	}

	fill := &FillRecord{
		ID:       newFillID(),
		JobID:    job.ID,
		Units:    job.Units,
		Start:    start,
		WorstEnd: worstEnd,
		State:    FillStateActive,
	}
	s.fills[fill.ID] = fill

	job.State = JobStateFilling
	job.FillID = fill.ID
	return *fill, nil
}

// StartByReservation starts a pending reservation at or after its reserved
// start time. When the due window still lacks capacity (for example an
// unreleased overrun fill), the reservation is marked failed with the
// blocking job, the job returns to the queue and ErrReservationBlocked is
// returned. The original window is never moved.
func (s *JobReservationGapScheduler) StartByReservation(reservationID string) (JobRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.currentTimeLocked()
	reservation := s.reservations[reservationID]
	if reservation == nil {
		return JobRecord{}, ErrReservationNotFound
	}
	if reservation.State != ReservationStatePending {
		return JobRecord{}, ErrStateConflict
	}
	if now.Before(reservation.Start) {
		return JobRecord{}, ErrReservationNotDue
	}

	ok, blockers := s.capacityCheckLocked(reservation.Start, reservation.End, reservation.Units, reservation.ID)
	if !ok {
		blockingJobID := ""
		if len(blockers) > 0 {
			blockingJobID = blockers[0]
		}
		reason := fmt.Sprintf("capacity unavailable at reserved start %s", reservation.Start.Format(time.RFC3339))
		s.markReservationFailedLocked(reservation, blockingJobID, reason)
		return JobRecord{}, ErrReservationBlocked
	}

	reservation.State = ReservationStateUsed
	reservation.StartedAt = reservation.Start
	if job := s.jobs[reservation.JobID]; job != nil {
		job.State = JobStateRunning
	}
	return *s.jobs[reservation.JobID], nil
}

// MarkReservationFailed records that a pending reservation could not start.
// Used or already failed reservations cannot be marked again.
func (s *JobReservationGapScheduler) MarkReservationFailed(reservationID, blockingJobID, reason string) (Reservation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	reservation := s.reservations[reservationID]
	if reservation == nil {
		return Reservation{}, ErrReservationNotFound
	}
	if reservation.State != ReservationStatePending {
		return Reservation{}, ErrStateConflict
	}

	s.markReservationFailedLocked(reservation, blockingJobID, reason)
	return *reservation, nil
}

// ReleaseFill releases the capacity held by an active fill at the given
// actual end time and completes its job.
func (s *JobReservationGapScheduler) ReleaseFill(jobID string, actualEnd time.Time) (FillRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	job := s.jobs[jobID]
	if job == nil {
		return FillRecord{}, ErrJobNotFound
	}

	fill := s.fills[job.FillID]
	if fill == nil {
		for _, candidate := range s.fills {
			if candidate.JobID == jobID && candidate.State == FillStateActive {
				fill = candidate
				break
			}
		}
	}
	if fill == nil || fill.State != FillStateActive {
		return FillRecord{}, ErrStateConflict
	}
	if actualEnd.Before(fill.Start) {
		return FillRecord{}, ErrStateConflict
	}

	fill.State = FillStateReleased
	fill.ReleasedAt = actualEnd
	job.State = JobStateCompleted
	return *fill, nil
}

// CompleteJob finishes a job started from a reservation.
func (s *JobReservationGapScheduler) CompleteJob(jobID string) (JobRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	job := s.jobs[jobID]
	if job == nil {
		return JobRecord{}, ErrJobNotFound
	}
	if job.State != JobStateRunning {
		return JobRecord{}, ErrStateConflict
	}
	job.State = JobStateCompleted
	return *job, nil
}

// CapacityAt reports how many units are occupied at one instant by live
// reservation windows and fills (unreleased fills hold capacity from their
// start until release; released fills only cover [Start, ReleasedAt)).
func (s *JobReservationGapScheduler) CapacityAt(at time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	total := 0
	for _, reservation := range s.reservations {
		if reservation.State == ReservationStateFailed {
			continue
		}
		if !at.Before(reservation.Start) && at.Before(reservation.End) {
			total += reservation.Units
		}
	}
	for _, fill := range s.fills {
		switch fill.State {
		case FillStateActive:
			if !at.Before(fill.Start) {
				total += fill.Units
			}
		case FillStateReleased:
			if !at.Before(fill.Start) && at.Before(fill.ReleasedAt) {
				total += fill.Units
			}
		}
	}
	return total, nil
}

// Jobs returns every registered job sorted by identifier.
func (s *JobReservationGapScheduler) Jobs() []JobRecord {
	s.mu.Lock()
	defer s.mu.Unlock()

	jobs := make([]JobRecord, 0, len(s.jobs))
	for _, job := range s.jobs {
		jobs = append(jobs, *job)
	}
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].ID < jobs[j].ID })
	return jobs
}

// Reservations returns every reservation sorted by identifier.
func (s *JobReservationGapScheduler) Reservations() []Reservation {
	s.mu.Lock()
	defer s.mu.Unlock()

	reservations := make([]Reservation, 0, len(s.reservations))
	for _, reservation := range s.reservations {
		reservations = append(reservations, *reservation)
	}
	sort.Slice(reservations, func(i, j int) bool { return reservations[i].ID < reservations[j].ID })
	return reservations
}

// Fills returns every fill sorted by identifier.
func (s *JobReservationGapScheduler) Fills() []FillRecord {
	s.mu.Lock()
	defer s.mu.Unlock()

	fills := make([]FillRecord, 0, len(s.fills))
	for _, fill := range s.fills {
		fills = append(fills, *fill)
	}
	sort.Slice(fills, func(i, j int) bool { return fills[i].ID < fills[j].ID })
	return fills
}

// ExportPlan serialises jobs, reservations and fills for recovery.
func (s *JobReservationGapScheduler) ExportPlan() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	document := planDocument{
		Version:      planVersion,
		Config:       s.cfg,
		Jobs:         make([]JobRecord, 0, len(s.jobs)),
		Reservations: make([]Reservation, 0, len(s.reservations)),
		Fills:        make([]FillRecord, 0, len(s.fills)),
	}
	for _, job := range s.jobs {
		document.Jobs = append(document.Jobs, *job)
	}
	for _, reservation := range s.reservations {
		document.Reservations = append(document.Reservations, *reservation)
	}
	for _, fill := range s.fills {
		document.Fills = append(document.Fills, *fill)
	}
	sort.Slice(document.Jobs, func(i, j int) bool { return document.Jobs[i].ID < document.Jobs[j].ID })
	sort.Slice(document.Reservations, func(i, j int) bool { return document.Reservations[i].ID < document.Reservations[j].ID })
	sort.Slice(document.Fills, func(i, j int) bool { return document.Fills[i].ID < document.Fills[j].ID })

	data, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadPlan, err)
	}
	return data, nil
}

// RestorePlan replaces the scheduler content with an exported plan. The
// payload is fully parsed and validated before the live state is touched, so
// a corrupt plan leaves the existing schedule intact.
func (s *JobReservationGapScheduler) RestorePlan(data []byte) error {
	var document planDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return fmt.Errorf("%w: %v", ErrBadPlan, err)
	}
	if err := validatePlanDocument(&document); err != nil {
		return err
	}

	jobs := make(map[string]*JobRecord, len(document.Jobs))
	for i := range document.Jobs {
		job := document.Jobs[i]
		jobs[job.ID] = &job
	}
	reservations := make(map[string]*Reservation, len(document.Reservations))
	for i := range document.Reservations {
		reservation := document.Reservations[i]
		reservations[reservation.ID] = &reservation
	}
	fills := make(map[string]*FillRecord, len(document.Fills))
	for i := range document.Fills {
		fill := document.Fills[i]
		fills[fill.ID] = &fill
	}

	s.mu.Lock()
	s.jobs = jobs
	s.reservations = reservations
	s.fills = fills
	s.mu.Unlock()
	return nil
}

func badPlan(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadPlan, fmt.Sprintf(format, args...))
}

func validatePlanDocument(document *planDocument) error {
	if document.Version != planVersion {
		return badPlan("unsupported plan version %d", document.Version)
	}

	jobByID := make(map[string]JobRecord, len(document.Jobs))
	for i := range document.Jobs {
		job := &document.Jobs[i]
		if strings.TrimSpace(job.ID) == "" {
			return badPlan("job with blank identifier")
		}
		if _, exists := jobByID[job.ID]; exists {
			return badPlan("duplicate job identifier %q", job.ID)
		}
		if job.Units <= 0 {
			return badPlan("job %q has non-positive units", job.ID)
		}
		if job.WorstCase <= 0 {
			return badPlan("job %q has non-positive worst case", job.ID)
		}
		if job.Estimate < 0 || job.Estimate > job.WorstCase {
			return badPlan("job %q has estimate outside its worst case", job.ID)
		}
		switch job.State {
		case JobStateQueued, JobStateReserved, JobStateFilling, JobStateRunning, JobStateCompleted, JobStateFailed:
		default:
			return badPlan("job %q has unknown state %q", job.ID, job.State)
		}
		jobByID[job.ID] = *job
	}

	reservationByID := make(map[string]Reservation, len(document.Reservations))
	for i := range document.Reservations {
		reservation := &document.Reservations[i]
		if strings.TrimSpace(reservation.ID) == "" {
			return badPlan("reservation with blank identifier")
		}
		if _, exists := reservationByID[reservation.ID]; exists {
			return badPlan("duplicate reservation identifier %q", reservation.ID)
		}
		job, ok := jobByID[reservation.JobID]
		if !ok {
			return badPlan("reservation %q references missing job %q", reservation.ID, reservation.JobID)
		}
		if reservation.Units <= 0 {
			return badPlan("reservation %q has non-positive units", reservation.ID)
		}
		if reservation.Start.IsZero() || reservation.End.IsZero() {
			return badPlan("reservation %q has a zero window", reservation.ID)
		}
		if !reservation.End.Equal(reservation.Start.Add(job.WorstCase)) {
			return badPlan("reservation %q window does not match the job worst case", reservation.ID)
		}
		switch reservation.State {
		case ReservationStatePending, ReservationStateActive, ReservationStateUsed, ReservationStateFailed:
		default:
			return badPlan("reservation %q has unknown state %q", reservation.ID, reservation.State)
		}
		reservationByID[reservation.ID] = *reservation
	}

	fillByID := make(map[string]FillRecord, len(document.Fills))
	for i := range document.Fills {
		fill := &document.Fills[i]
		if strings.TrimSpace(fill.ID) == "" {
			return badPlan("fill with blank identifier")
		}
		if _, exists := fillByID[fill.ID]; exists {
			return badPlan("duplicate fill identifier %q", fill.ID)
		}
		job, ok := jobByID[fill.JobID]
		if !ok {
			return badPlan("fill %q references missing job %q", fill.ID, fill.JobID)
		}
		if fill.Units <= 0 {
			return badPlan("fill %q has non-positive units", fill.ID)
		}
		if fill.Start.IsZero() || fill.WorstEnd.IsZero() {
			return badPlan("fill %q has a zero window", fill.ID)
		}
		if !fill.WorstEnd.Equal(fill.Start.Add(job.WorstCase)) {
			return badPlan("fill %q worst end does not match the job worst case", fill.ID)
		}
		switch fill.State {
		case FillStateActive:
		case FillStateReleased:
			if fill.ReleasedAt.IsZero() || fill.ReleasedAt.Before(fill.Start) {
				return badPlan("fill %q has an invalid release time", fill.ID)
			}
		default:
			return badPlan("fill %q has unknown state %q", fill.ID, fill.State)
		}
		fillByID[fill.ID] = *fill
	}

	for _, job := range document.Jobs {
		if job.ReservationID != "" {
			reservation, ok := reservationByID[job.ReservationID]
			if !ok || reservation.JobID != job.ID {
				return badPlan("job %q links to a missing reservation %q", job.ID, job.ReservationID)
			}
		}
		if job.FillID != "" {
			fill, ok := fillByID[job.FillID]
			if !ok || fill.JobID != job.ID {
				return badPlan("job %q links to a missing fill %q", job.ID, job.FillID)
			}
		}
	}

	return nil
}
