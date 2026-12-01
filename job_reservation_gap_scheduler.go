package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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

// JobReservationGapScheduler owns queued jobs, future reservations and gap fills.
type JobReservationGapScheduler struct {
	mu  sync.Mutex
	cfg SchedulerConfig
	now time.Time
}

// NewJobReservationGapScheduler builds an empty scheduler with the given limits.
func NewJobReservationGapScheduler(cfg SchedulerConfig) *JobReservationGapScheduler {
	return &JobReservationGapScheduler{cfg: cfg}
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

// SubmitJob registers a queued job.
func (s *JobReservationGapScheduler) SubmitJob(spec JobSpec) (JobRecord, error) {
	return JobRecord{}, errNotImplemented
}

// CreateReservation promises a future capacity window to a queued job.
func (s *JobReservationGapScheduler) CreateReservation(jobID string, start time.Time) (Reservation, error) {
	return Reservation{}, errNotImplemented
}

// FindGaps lists free windows that can host the job without delaying a reservation.
func (s *JobReservationGapScheduler) FindGaps(jobID string) ([]GapCandidate, error) {
	return nil, errNotImplemented
}

// TryFillGap places the job into one gap candidate.
func (s *JobReservationGapScheduler) TryFillGap(jobID string, gap GapCandidate) (FillRecord, error) {
	return FillRecord{}, errNotImplemented
}

// StartByReservation starts a reserved job at or after its reserved start time.
func (s *JobReservationGapScheduler) StartByReservation(reservationID string) (JobRecord, error) {
	return JobRecord{}, errNotImplemented
}

// MarkReservationFailed records that a reservation could not start.
func (s *JobReservationGapScheduler) MarkReservationFailed(reservationID, blockingJobID, reason string) (Reservation, error) {
	return Reservation{}, errNotImplemented
}

// ReleaseFill finishes a running fill at the given actual end time.
func (s *JobReservationGapScheduler) ReleaseFill(jobID string, actualEnd time.Time) (FillRecord, error) {
	return FillRecord{}, errNotImplemented
}

// CompleteJob finishes a job started from a reservation.
func (s *JobReservationGapScheduler) CompleteJob(jobID string) (JobRecord, error) {
	return JobRecord{}, errNotImplemented
}

// CapacityAt reports how many units are occupied at one instant.
func (s *JobReservationGapScheduler) CapacityAt(at time.Time) (int, error) {
	return 0, errNotImplemented
}

// Jobs returns every registered job sorted by identifier.
func (s *JobReservationGapScheduler) Jobs() []JobRecord {
	return nil
}

// Reservations returns every reservation sorted by identifier.
func (s *JobReservationGapScheduler) Reservations() []Reservation {
	return nil
}

// Fills returns every fill sorted by identifier.
func (s *JobReservationGapScheduler) Fills() []FillRecord {
	return nil
}

// ExportPlan serialises jobs, reservations and fills for recovery.
func (s *JobReservationGapScheduler) ExportPlan() ([]byte, error) {
	return nil, errNotImplemented
}

// RestorePlan replaces the scheduler content with an exported plan.
func (s *JobReservationGapScheduler) RestorePlan(data []byte) error {
	return errNotImplemented
}
