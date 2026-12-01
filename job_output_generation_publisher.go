package task

import (
	"errors"
	"time"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidRunID          = errors.New("invalid run id")
	ErrInvalidGeneration     = errors.New("invalid generation number")
	ErrInvalidDigest         = errors.New("invalid output digest")
	ErrInvalidSize           = errors.New("invalid output size")
	ErrRunNotFound           = errors.New("run not found")
	ErrRunLimit              = errors.New("run limit reached")
	ErrGenerationExists      = errors.New("generation already recorded")
	ErrGenerationRegression  = errors.New("generation number must increase")
	ErrGenerationNotFound    = errors.New("generation not found")
	ErrGenerationLimit       = errors.New("generation limit reached")
	ErrValidationFailed      = errors.New("generation validation failed")
	ErrValidationClosed      = errors.New("generation validation already settled")
	ErrNotValidated          = errors.New("generation is not validated")
	ErrGenerationSuperseded  = errors.New("generation superseded by a newer one")
	ErrNotPublished          = errors.New("generation was never published")
	ErrNoPublishedGeneration = errors.New("run has no published generation")
	ErrBadSnapshot           = errors.New("malformed generation publisher snapshot")
)

// Generation lifecycle states.
const (
	GenerationRecorded         = "recorded"
	GenerationValidated        = "validated"
	GenerationValidationFailed = "validation_failed"
)

// GenerationConfig carries the hard limits of the publisher.
type GenerationConfig struct {
	MaxGenerations int
	MaxRuns        int
}

// Generation is one output generation produced by a run.
type Generation struct {
	RunID        string
	Gen          int64
	Digest       string
	Size         int64
	State        string
	ReadOnly     bool
	CreatedAt    time.Time
	ValidatedAt  time.Time
	PublishedAt  time.Time
	PublishCount int
}

// PublishEvent is one appended publication of a generation.
type PublishEvent struct {
	RunID       string
	Gen         int64
	PublishedAt time.Time
}

// PublishResult reports the outcome of one publish attempt.
type PublishResult struct {
	RunID            string
	Gen              int64
	PreviousGen      int64
	Published        bool
	AlreadyPublished bool
	PublishedAt      time.Time
}

// RollbackResult reports the outcome of one rollback attempt.
type RollbackResult struct {
	RunID          string
	FromGen        int64
	ToGen          int64
	RolledBack     bool
	AlreadyCurrent bool
	RolledBackAt   time.Time
}

// DownstreamView is the generation downstream consumers currently observe.
type DownstreamView struct {
	RunID       string
	Gen         int64
	Digest      string
	Size        int64
	PublishedAt time.Time
}

// JobOutputGenerationPublisher records, validates and publishes output generations.
type JobOutputGenerationPublisher struct {
	cfg GenerationConfig
}

// NewJobOutputGenerationPublisher builds an empty publisher with the given limits.
func NewJobOutputGenerationPublisher(cfg GenerationConfig) *JobOutputGenerationPublisher {
	return &JobOutputGenerationPublisher{cfg: cfg}
}

// Config returns the limits the publisher was built with.
func (p *JobOutputGenerationPublisher) Config() GenerationConfig {
	return p.cfg
}

// SetNow moves the clock used for generation timestamps.
func (p *JobOutputGenerationPublisher) SetNow(now time.Time) {
}

// OpenGeneration records a new output generation for one run.
func (p *JobOutputGenerationPublisher) OpenGeneration(runID string, gen int64, digest string, size int64) (Generation, error) {
	return Generation{}, errNotImplemented
}

// ValidateGeneration compares the observed digest with the declared one.
func (p *JobOutputGenerationPublisher) ValidateGeneration(runID string, gen int64, observedDigest string) (Generation, error) {
	return Generation{}, errNotImplemented
}

// Publish makes a validated generation the downstream visible one.
func (p *JobOutputGenerationPublisher) Publish(runID string, gen int64) (PublishResult, error) {
	return PublishResult{}, errNotImplemented
}

// Rollback moves downstream visibility back to a previously published generation.
func (p *JobOutputGenerationPublisher) Rollback(runID string, gen int64) (RollbackResult, error) {
	return RollbackResult{}, errNotImplemented
}

// Downstream returns the generation downstream consumers currently observe.
func (p *JobOutputGenerationPublisher) Downstream(runID string) (DownstreamView, error) {
	return DownstreamView{}, errNotImplemented
}

// ReadPublished returns one generation that has been published at least once.
func (p *JobOutputGenerationPublisher) ReadPublished(runID string, gen int64) (Generation, error) {
	return Generation{}, errNotImplemented
}

// CurrentGeneration returns the generation number downstream readers see.
func (p *JobOutputGenerationPublisher) CurrentGeneration(runID string) (int64, error) {
	return 0, errNotImplemented
}

// GenerationState returns a copy of one generation record.
func (p *JobOutputGenerationPublisher) GenerationState(runID string, gen int64) (Generation, bool) {
	return Generation{}, false
}

// Generations lists the generations of one run in ascending order.
func (p *JobOutputGenerationPublisher) Generations(runID string) ([]Generation, error) {
	return nil, errNotImplemented
}

// PublishLog lists the publication events of one run in append order.
func (p *JobOutputGenerationPublisher) PublishLog(runID string) ([]PublishEvent, error) {
	return nil, errNotImplemented
}

// RunCount returns the number of runs that have at least one generation.
func (p *JobOutputGenerationPublisher) RunCount() int {
	return 0
}

// Snapshot serialises runs, generations and publication events for recovery.
func (p *JobOutputGenerationPublisher) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the publisher contents with a snapshot payload.
func (p *JobOutputGenerationPublisher) Restore(data []byte) error {
	return errNotImplemented
}
