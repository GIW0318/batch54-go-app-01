package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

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

const snapshotVersion = 1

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

type runState struct {
	gens       map[int64]Generation
	order      []int64
	maxGen     int64
	currentGen int64
	log        []PublishEvent
}

// JobOutputGenerationPublisher records, validates and publishes output generations.
type JobOutputGenerationPublisher struct {
	mu   sync.RWMutex
	cfg  GenerationConfig
	now  time.Time
	runs map[string]*runState
}

// NewJobOutputGenerationPublisher builds an empty publisher with the given limits.
func NewJobOutputGenerationPublisher(cfg GenerationConfig) *JobOutputGenerationPublisher {
	return &JobOutputGenerationPublisher{
		cfg:  cfg,
		now:  time.Now(),
		runs: make(map[string]*runState),
	}
}

// Config returns the limits the publisher was built with.
func (p *JobOutputGenerationPublisher) Config() GenerationConfig {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.cfg
}

// SetNow moves the clock used for generation timestamps.
func (p *JobOutputGenerationPublisher) SetNow(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.now = now
}

// OpenGeneration records a new output generation for one run.
func (p *JobOutputGenerationPublisher) OpenGeneration(runID string, gen int64, digest string, size int64) (Generation, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := validateOpenArguments(runID, gen, digest, size); err != nil {
		return Generation{}, err
	}

	run, exists := p.runs[runID]
	if !exists {
		if len(p.runs) >= effectiveMaxRuns(p.cfg) {
			return Generation{}, ErrRunLimit
		}
		run = &runState{gens: make(map[int64]Generation)}
	} else {
		if _, duplicate := run.gens[gen]; duplicate {
			return Generation{}, ErrGenerationExists
		}
		if gen < run.maxGen {
			return Generation{}, ErrGenerationRegression
		}
	}
	if len(run.gens) >= effectiveMaxGenerations(p.cfg) {
		return Generation{}, ErrGenerationLimit
	}

	generation := Generation{
		RunID:     runID,
		Gen:       gen,
		Digest:    digest,
		Size:      size,
		State:     GenerationRecorded,
		CreatedAt: p.now,
	}
	run.gens[gen] = generation
	run.order = append(run.order, gen)
	run.maxGen = gen
	if !exists {
		p.runs[runID] = run
	}
	return generationView(run, generation), nil
}

// ValidateGeneration compares the observed digest with the declared one.
func (p *JobOutputGenerationPublisher) ValidateGeneration(runID string, gen int64, observedDigest string) (Generation, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := validateRunAndGeneration(runID, gen); err != nil {
		return Generation{}, err
	}
	run, generation, err := p.lookupLocked(runID, gen)
	if err != nil {
		return Generation{}, err
	}
	switch generation.State {
	case GenerationValidationFailed:
		return Generation{}, ErrValidationClosed
	case GenerationValidated:
		if observedDigest != generation.Digest {
			return Generation{}, ErrValidationClosed
		}
		return generationView(run, generation), nil
	case GenerationRecorded:
		if observedDigest != generation.Digest {
			generation.State = GenerationValidationFailed
			generation.ValidatedAt = time.Time{}
			run.gens[gen] = generation
			return Generation{}, ErrValidationFailed
		}
		generation.State = GenerationValidated
		generation.ValidatedAt = p.now
		run.gens[gen] = generation
		return generationView(run, generation), nil
	default:
		return Generation{}, ErrBadSnapshot
	}
}

// Publish makes a validated generation the downstream visible one.
func (p *JobOutputGenerationPublisher) Publish(runID string, gen int64) (PublishResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := validateRunAndGeneration(runID, gen); err != nil {
		return PublishResult{}, err
	}
	run, generation, err := p.lookupLocked(runID, gen)
	if err != nil {
		return PublishResult{}, err
	}
	if generation.State != GenerationValidated {
		return PublishResult{}, ErrNotValidated
	}

	previousGen := run.currentGen
	if gen == previousGen {
		return PublishResult{
			RunID:            runID,
			Gen:              gen,
			PreviousGen:      previousGen,
			Published:        true,
			AlreadyPublished: true,
			PublishedAt:      generation.PublishedAt,
		}, nil
	}
	if gen < previousGen {
		return PublishResult{}, ErrGenerationSuperseded
	}

	if generation.PublishCount > 0 {
		run.currentGen = gen
		return PublishResult{
			RunID:            runID,
			Gen:              gen,
			PreviousGen:      previousGen,
			Published:        true,
			AlreadyPublished: true,
			PublishedAt:      generation.PublishedAt,
		}, nil
	}

	generation.PublishedAt = p.now
	generation.PublishCount = 1
	run.gens[gen] = generation
	run.currentGen = gen
	run.log = append(run.log, PublishEvent{
		RunID:       runID,
		Gen:         gen,
		PublishedAt: generation.PublishedAt,
	})
	return PublishResult{
		RunID:       runID,
		Gen:         gen,
		PreviousGen: previousGen,
		Published:   true,
		PublishedAt: generation.PublishedAt,
	}, nil
}

// Rollback moves downstream visibility back to a previously published generation.
func (p *JobOutputGenerationPublisher) Rollback(runID string, gen int64) (RollbackResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := validateRunAndGeneration(runID, gen); err != nil {
		return RollbackResult{}, err
	}
	run, generation, err := p.lookupLocked(runID, gen)
	if err != nil {
		return RollbackResult{}, err
	}
	if generation.PublishCount == 0 {
		return RollbackResult{}, ErrNotPublished
	}

	fromGen := run.currentGen
	if fromGen == gen {
		return RollbackResult{
			RunID:          runID,
			FromGen:        fromGen,
			ToGen:          gen,
			AlreadyCurrent: true,
		}, nil
	}
	run.currentGen = gen
	return RollbackResult{
		RunID:        runID,
		FromGen:      fromGen,
		ToGen:        gen,
		RolledBack:   true,
		RolledBackAt: p.now,
	}, nil
}

// Downstream returns the generation downstream consumers currently observe.
func (p *JobOutputGenerationPublisher) Downstream(runID string) (DownstreamView, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if err := validateRunID(runID); err != nil {
		return DownstreamView{}, err
	}
	run, exists := p.runs[runID]
	if !exists {
		return DownstreamView{}, ErrRunNotFound
	}
	if run.currentGen == 0 {
		return DownstreamView{}, ErrNoPublishedGeneration
	}
	generation, exists := run.gens[run.currentGen]
	if !exists {
		return DownstreamView{}, ErrBadSnapshot
	}
	return DownstreamView{
		RunID:       runID,
		Gen:         generation.Gen,
		Digest:      generation.Digest,
		Size:        generation.Size,
		PublishedAt: generation.PublishedAt,
	}, nil
}

// ReadPublished returns one generation that has been published at least once.
func (p *JobOutputGenerationPublisher) ReadPublished(runID string, gen int64) (Generation, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if err := validateRunAndGeneration(runID, gen); err != nil {
		return Generation{}, err
	}
	run, generation, err := p.lookupLocked(runID, gen)
	if err != nil {
		return Generation{}, err
	}
	if generation.PublishCount == 0 {
		return Generation{}, ErrNotPublished
	}
	return generationView(run, generation), nil
}

// CurrentGeneration returns the generation number downstream readers see.
func (p *JobOutputGenerationPublisher) CurrentGeneration(runID string) (int64, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if err := validateRunID(runID); err != nil {
		return 0, err
	}
	run, exists := p.runs[runID]
	if !exists {
		return 0, ErrRunNotFound
	}
	if run.currentGen == 0 {
		return 0, ErrNoPublishedGeneration
	}
	return run.currentGen, nil
}

// GenerationState returns a copy of one generation record.
func (p *JobOutputGenerationPublisher) GenerationState(runID string, gen int64) (Generation, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if strings.TrimSpace(runID) == "" || gen <= 0 {
		return Generation{}, false
	}
	run, exists := p.runs[runID]
	if !exists {
		return Generation{}, false
	}
	generation, exists := run.gens[gen]
	if !exists {
		return Generation{}, false
	}
	return generationView(run, generation), true
}

// Generations lists the generations of one run in ascending order.
func (p *JobOutputGenerationPublisher) Generations(runID string) ([]Generation, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if err := validateRunID(runID); err != nil {
		return nil, err
	}
	run, exists := p.runs[runID]
	if !exists {
		return nil, ErrRunNotFound
	}
	generations := make([]Generation, 0, len(run.order))
	for _, gen := range run.order {
		generation, exists := run.gens[gen]
		if !exists {
			return nil, ErrBadSnapshot
		}
		generations = append(generations, generationView(run, generation))
	}
	return generations, nil
}

// PublishLog lists the publication events of one run in append order.
func (p *JobOutputGenerationPublisher) PublishLog(runID string) ([]PublishEvent, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if err := validateRunID(runID); err != nil {
		return nil, err
	}
	run, exists := p.runs[runID]
	if !exists {
		return nil, ErrRunNotFound
	}
	events := make([]PublishEvent, len(run.log))
	copy(events, run.log)
	return events, nil
}

// RunCount returns the number of runs that have at least one generation.
func (p *JobOutputGenerationPublisher) RunCount() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.runs)
}

type snapshotPayload struct {
	Version  int           `json:"version"`
	Runs     []snapshotRun `json:"runs"`
	Checksum string        `json:"checksum"`
}

type snapshotContent struct {
	Version int           `json:"version"`
	Runs    []snapshotRun `json:"runs"`
}

type snapshotRun struct {
	RunID             string         `json:"run_id"`
	CurrentGeneration int64          `json:"current_generation"`
	Generations       []Generation   `json:"generations"`
	PublishEvents     []PublishEvent `json:"publish_events"`
}

// Snapshot serialises runs, generations and publication events for recovery.
func (p *JobOutputGenerationPublisher) Snapshot() ([]byte, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	runIDs := make([]string, 0, len(p.runs))
	for runID := range p.runs {
		runIDs = append(runIDs, runID)
	}
	sort.Strings(runIDs)

	payload := snapshotPayload{
		Version: snapshotVersion,
		Runs:    make([]snapshotRun, 0, len(runIDs)),
	}
	for _, runID := range runIDs {
		run := p.runs[runID]
		generations := make([]Generation, 0, len(run.order))
		for _, gen := range run.order {
			generation, exists := run.gens[gen]
			if !exists {
				return nil, ErrBadSnapshot
			}
			generations = append(generations, generationView(run, generation))
		}
		events := make([]PublishEvent, len(run.log))
		copy(events, run.log)
		payload.Runs = append(payload.Runs, snapshotRun{
			RunID:             runID,
			CurrentGeneration: run.currentGen,
			Generations:       generations,
			PublishEvents:     events,
		})
	}
	checksum, err := checksumSnapshot(snapshotContent{
		Version: payload.Version,
		Runs:    payload.Runs,
	})
	if err != nil {
		return nil, err
	}
	payload.Checksum = checksum
	return json.Marshal(payload)
}

// Restore replaces the publisher contents with a snapshot payload.
func (p *JobOutputGenerationPublisher) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	runs, err := decodeSnapshot(data, p.cfg)
	if err != nil {
		return ErrBadSnapshot
	}
	p.runs = runs
	return nil
}

func decodeSnapshot(data []byte, cfg GenerationConfig) (map[string]*runState, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var payload snapshotPayload
	if err := decoder.Decode(&payload); err != nil {
		return nil, ErrBadSnapshot
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, ErrBadSnapshot
	}
	if payload.Version != snapshotVersion || payload.Runs == nil || payload.Checksum == "" {
		return nil, ErrBadSnapshot
	}
	expectedChecksum, err := checksumSnapshot(snapshotContent{
		Version: payload.Version,
		Runs:    payload.Runs,
	})
	if err != nil || payload.Checksum != expectedChecksum {
		return nil, ErrBadSnapshot
	}
	if len(payload.Runs) > effectiveMaxRuns(cfg) {
		return nil, ErrBadSnapshot
	}

	runs := make(map[string]*runState, len(payload.Runs))
	for _, storedRun := range payload.Runs {
		if strings.TrimSpace(storedRun.RunID) == "" {
			return nil, ErrBadSnapshot
		}
		if _, duplicate := runs[storedRun.RunID]; duplicate {
			return nil, ErrBadSnapshot
		}
		if len(storedRun.Generations) == 0 ||
			len(storedRun.Generations) > effectiveMaxGenerations(cfg) {
			return nil, ErrBadSnapshot
		}

		run := &runState{
			gens:       make(map[int64]Generation, len(storedRun.Generations)),
			order:      make([]int64, 0, len(storedRun.Generations)),
			currentGen: storedRun.CurrentGeneration,
			log:        make([]PublishEvent, len(storedRun.PublishEvents)),
		}
		copy(run.log, storedRun.PublishEvents)

		var previousGen int64
		for _, generation := range storedRun.Generations {
			if generation.RunID != storedRun.RunID ||
				generation.Gen <= 0 ||
				generation.Gen <= previousGen ||
				strings.TrimSpace(generation.Digest) == "" ||
				generation.Size < 0 ||
				generation.PublishCount < 0 ||
				generation.PublishCount > 1 {
				return nil, ErrBadSnapshot
			}
			if err := validateSnapshotGeneration(generation); err != nil {
				return nil, ErrBadSnapshot
			}
			run.gens[generation.Gen] = generation
			run.order = append(run.order, generation.Gen)
			run.maxGen = generation.Gen
			previousGen = generation.Gen
		}

		if run.currentGen == 0 {
			for _, generation := range run.gens {
				if generation.PublishCount > 0 {
					return nil, ErrBadSnapshot
				}
			}
		} else {
			current, exists := run.gens[run.currentGen]
			if !exists || current.PublishCount == 0 {
				return nil, ErrBadSnapshot
			}
		}
		for _, generation := range storedRun.Generations {
			expectedReadOnly := generation.PublishCount > 0 && generation.Gen != run.currentGen
			if generation.ReadOnly != expectedReadOnly {
				return nil, ErrBadSnapshot
			}
		}
		if err := validateSnapshotEvents(storedRun.RunID, run); err != nil {
			return nil, ErrBadSnapshot
		}
		runs[storedRun.RunID] = run
	}
	return runs, nil
}

func checksumSnapshot(content snapshotContent) (string, error) {
	encoded, err := json.Marshal(content)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func validateSnapshotGeneration(generation Generation) error {
	switch generation.State {
	case GenerationRecorded, GenerationValidationFailed:
		if !generation.ValidatedAt.IsZero() ||
			!generation.PublishedAt.IsZero() ||
			generation.PublishCount != 0 {
			return ErrBadSnapshot
		}
	case GenerationValidated:
		if generation.PublishCount == 0 && !generation.PublishedAt.IsZero() {
			return ErrBadSnapshot
		}
	default:
		return ErrBadSnapshot
	}
	return nil
}

func validateSnapshotEvents(runID string, run *runState) error {
	if len(run.log) > len(run.gens) {
		return ErrBadSnapshot
	}
	seen := make(map[int64]struct{}, len(run.log))
	for _, event := range run.log {
		if event.RunID != runID || event.Gen <= 0 {
			return ErrBadSnapshot
		}
		generation, exists := run.gens[event.Gen]
		if !exists || generation.PublishCount != 1 ||
			!event.PublishedAt.Equal(generation.PublishedAt) {
			return ErrBadSnapshot
		}
		if _, duplicate := seen[event.Gen]; duplicate {
			return ErrBadSnapshot
		}
		seen[event.Gen] = struct{}{}
	}
	for _, generation := range run.gens {
		if generation.PublishCount == 1 {
			if _, exists := seen[generation.Gen]; !exists {
				return ErrBadSnapshot
			}
		}
	}
	return nil
}

func (p *JobOutputGenerationPublisher) lookupLocked(runID string, gen int64) (*runState, Generation, error) {
	run, exists := p.runs[runID]
	if !exists {
		return nil, Generation{}, ErrRunNotFound
	}
	generation, exists := run.gens[gen]
	if !exists {
		return nil, Generation{}, ErrGenerationNotFound
	}
	return run, generation, nil
}

func generationView(run *runState, generation Generation) Generation {
	generation.ReadOnly = generation.PublishCount > 0 && generation.Gen != run.currentGen
	return generation
}

func validateOpenArguments(runID string, gen int64, digest string, size int64) error {
	if strings.TrimSpace(runID) == "" {
		return ErrInvalidRunID
	}
	if gen <= 0 {
		return ErrInvalidGeneration
	}
	if strings.TrimSpace(digest) == "" {
		return ErrInvalidDigest
	}
	if size < 0 {
		return ErrInvalidSize
	}
	return nil
}

func validateRunAndGeneration(runID string, gen int64) error {
	if err := validateRunID(runID); err != nil {
		return err
	}
	if gen <= 0 {
		return ErrInvalidGeneration
	}
	return nil
}

func validateRunID(runID string) error {
	if strings.TrimSpace(runID) == "" {
		return ErrInvalidRunID
	}
	return nil
}

func effectiveMaxGenerations(cfg GenerationConfig) int {
	if cfg.MaxGenerations <= 0 {
		return 0
	}
	return cfg.MaxGenerations
}

func effectiveMaxRuns(cfg GenerationConfig) int {
	if cfg.MaxRuns <= 0 {
		return 0
	}
	return cfg.MaxRuns
}
