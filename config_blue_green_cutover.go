package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidCaseID      = errors.New("invalid case id")
	ErrInvalidResourceID  = errors.New("invalid resource id")
	ErrInvalidVersion     = errors.New("invalid version")
	ErrInvalidCheckName   = errors.New("invalid check name")
	ErrCaseExists         = errors.New("cutover case already exists")
	ErrCaseNotFound       = errors.New("cutover case not found")
	ErrResourceNotFound   = errors.New("resource not found")
	ErrCaseInProgress     = errors.New("another cutover case is in progress")
	ErrCaseState          = errors.New("cutover case state conflict")
	ErrDigestMismatch     = errors.New("candidate digest mismatch")
	ErrGateNotReady       = errors.New("prewarm gate is not ready")
	ErrObservationPending = errors.New("observation period has not finished")
	ErrNoRollbackTarget   = errors.New("no previous stable version to roll back to")
	ErrBadSnapshot        = errors.New("malformed cutover snapshot")
)

// Cutover case stages.
const (
	CaseStateIdle       = "idle"
	CaseStateWarming    = "warming"
	CaseStateReady      = "ready"
	CaseStateCutover    = "cutover"
	CaseStateObserving  = "observing"
	CaseStateStable     = "stable"
	CaseStateRolledBack = "rolled_back"
	CaseStateAborted    = "aborted"
)

// CutoverConfig carries the observation window and stack bound.
type CutoverConfig struct {
	ObservationPeriod time.Duration
	MaxStackDepth     int
}

// CutoverCase is one blue-green cutover ticket for one resource.
type CutoverCase struct {
	ID                  string
	ResourceID          string
	BaseVersion         string
	CandidateVersion    string
	CandidateDigest     string
	State               string
	CheckVersion        int
	CreatedAt           time.Time
	CutoverAt           time.Time
	ObservationDeadline time.Time
	Unstable            bool
}

// CheckResult is one prewarm check reported for a candidate digest.
type CheckResult struct {
	Name         string
	Required     bool
	Passed       bool
	Digest       string
	CheckVersion int
	Stale        bool
}

// GateReport is the prewarm gate verdict of one case.
type GateReport struct {
	CaseID   string
	Ready    bool
	Required int
	Passed   int
	Failed   int
	Missing  int
	Stale    int
}

// CutoverResult summarises one routed switch or rollback.
type CutoverResult struct {
	CaseID              string
	ResourceID          string
	Version             string
	Applied             bool
	AlreadySubmitted    bool
	ObservationDeadline time.Time
	Stack               []string
}

// Observation reports the observation window of one case.
type Observation struct {
	CaseID    string
	State     string
	Unstable  bool
	Deadline  time.Time
	Remaining time.Duration
}

const snapshotSchemaV1 = 1

// ConfigBlueGreenCutover owns cutover cases, routes and the stable version stack.
type ConfigBlueGreenCutover struct {
	mu     sync.Mutex
	cfg    CutoverConfig
	now    time.Time
	cases  map[string]CutoverCase
	checks map[string]map[string]CheckResult
	routes map[string]string
	stacks map[string][]string
}

// NewConfigBlueGreenCutover builds an empty cutover service.
func NewConfigBlueGreenCutover(cfg CutoverConfig) *ConfigBlueGreenCutover {
	return &ConfigBlueGreenCutover{
		cfg:    normalizeCutoverConfig(cfg),
		cases:  make(map[string]CutoverCase),
		checks: make(map[string]map[string]CheckResult),
		routes: make(map[string]string),
		stacks: make(map[string][]string),
	}
}

func normalizeCutoverConfig(cfg CutoverConfig) CutoverConfig {
	if cfg.ObservationPeriod <= 0 {
		cfg.ObservationPeriod = 5 * time.Minute
	}
	if cfg.MaxStackDepth <= 0 || cfg.MaxStackDepth > 2 {
		cfg.MaxStackDepth = 2
	}
	return cfg
}

// Config returns the effective observation window and stack bound.
func (c *ConfigBlueGreenCutover) Config() CutoverConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// SetNow moves the clock used for observation deadlines.
func (c *ConfigBlueGreenCutover) SetNow(now time.Time) {
	c.mu.Lock()
	c.now = now
	c.mu.Unlock()
}

func (c *ConfigBlueGreenCutover) currentTimeLocked() time.Time {
	if c.now.IsZero() {
		return time.Now()
	}
	return c.now
}

func (c *ConfigBlueGreenCutover) initMapsLocked() {
	if c.cases == nil {
		c.cases = make(map[string]CutoverCase)
	}
	if c.checks == nil {
		c.checks = make(map[string]map[string]CheckResult)
	}
	if c.routes == nil {
		c.routes = make(map[string]string)
	}
	if c.stacks == nil {
		c.stacks = make(map[string][]string)
	}
}

// cutoverActive reports whether a ticket still occupies its resource.
func cutoverActive(state string) bool {
	switch state {
	case CaseStateIdle, CaseStateWarming, CaseStateReady, CaseStateCutover, CaseStateObserving:
		return true
	default:
		return false
	}
}

// cutoverSubmitted reports whether the single pointer has already been switched.
func cutoverSubmitted(state string) bool {
	switch state {
	case CaseStateCutover, CaseStateObserving, CaseStateStable, CaseStateRolledBack, CaseStateAborted:
		return true
	default:
		return false
	}
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

// evaluateGate computes the latch verdict from the current check generation.
// Only checks bound to the current candidate digest and check-item version
// count; stale records are reported but never satisfy the latch.
func evaluateGate(record CutoverCase, items map[string]CheckResult) GateReport {
	report := GateReport{CaseID: record.ID}
	for _, check := range items {
		current := check.CheckVersion == record.CheckVersion && check.Digest == record.CandidateDigest
		if !current {
			report.Stale++
			if check.Required {
				report.Missing++
			}
			continue
		}
		if !check.Required {
			continue
		}
		report.Required++
		if check.Passed {
			report.Passed++
		} else {
			report.Failed++
		}
	}
	if report.Required == 0 && report.Missing == 0 {
		// No required check item was ever reported for this generation.
		report.Missing = 1
	}
	report.Ready = report.Required > 0 && report.Failed == 0 && report.Missing == 0
	return report
}

func (c *ConfigBlueGreenCutover) stackCopyLocked(resourceID string) []string {
	return append([]string(nil), c.stacks[resourceID]...)
}

func (c *ConfigBlueGreenCutover) buildResultLocked(record CutoverCase, applied, alreadySubmitted bool) CutoverResult {
	return CutoverResult{
		CaseID:              record.ID,
		ResourceID:          record.ResourceID,
		Version:             record.CandidateVersion,
		Applied:             applied,
		AlreadySubmitted:    alreadySubmitted,
		ObservationDeadline: record.ObservationDeadline,
		Stack:               c.stackCopyLocked(record.ResourceID),
	}
}

// CreateCase opens one idle cutover case for a resource.
func (c *ConfigBlueGreenCutover) CreateCase(caseID, resourceID, baseVersion string) (CutoverCase, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initMapsLocked()

	caseID = strings.TrimSpace(caseID)
	resourceID = strings.TrimSpace(resourceID)
	baseVersion = strings.TrimSpace(baseVersion)
	if isBlank(caseID) {
		return CutoverCase{}, ErrInvalidCaseID
	}
	if isBlank(resourceID) {
		return CutoverCase{}, ErrInvalidResourceID
	}
	if isBlank(baseVersion) {
		return CutoverCase{}, ErrInvalidVersion
	}
	if _, exists := c.cases[caseID]; exists {
		return CutoverCase{}, ErrCaseExists
	}
	for _, existing := range c.cases {
		if existing.ResourceID == resourceID && cutoverActive(existing.State) {
			return CutoverCase{}, ErrCaseInProgress
		}
	}

	record := CutoverCase{
		ID:           caseID,
		ResourceID:   resourceID,
		BaseVersion:  baseVersion,
		State:        CaseStateIdle,
		CheckVersion: 1,
		CreatedAt:    c.currentTimeLocked(),
	}
	c.cases[caseID] = record

	// A fresh resource starts with the baseline as its single route pointer
	// and the baseline as the only stable stack generation. Existing resources
	// keep their route and stack; finished tickets never reset them.
	if _, exists := c.routes[resourceID]; !exists {
		c.routes[resourceID] = baseVersion
		c.stacks[resourceID] = []string{baseVersion}
	}
	return record, nil
}

// BindCandidate binds a candidate version and digest to a case.
func (c *ConfigBlueGreenCutover) BindCandidate(caseID, version, digest string) (CutoverCase, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initMapsLocked()

	record, ok := c.cases[caseID]
	if !ok {
		return CutoverCase{}, ErrCaseNotFound
	}
	version = strings.TrimSpace(version)
	digest = strings.TrimSpace(digest)
	if isBlank(version) {
		return CutoverCase{}, ErrInvalidVersion
	}
	if cutoverSubmitted(record.State) {
		return CutoverCase{}, ErrCaseState
	}

	digestChanged := record.CandidateDigest != "" && record.CandidateDigest != digest
	record.CandidateVersion = version
	record.CandidateDigest = digest
	record.State = CaseStateWarming
	c.cases[caseID] = record

	// Prewarm results are bound to the candidate digest; a digest change
	// voids every result recorded against the previous candidate.
	if digestChanged {
		c.checks[caseID] = make(map[string]CheckResult)
	}
	return record, nil
}

// ReportCheck records one prewarm check result.
func (c *ConfigBlueGreenCutover) ReportCheck(caseID, name string, required, passed bool, digest string) (CheckResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initMapsLocked()

	record, ok := c.cases[caseID]
	if !ok {
		return CheckResult{}, ErrCaseNotFound
	}
	name = strings.TrimSpace(name)
	digest = strings.TrimSpace(digest)
	if isBlank(name) || isBlank(digest) {
		return CheckResult{}, ErrInvalidCheckName
	}

	result := CheckResult{
		Name:         name,
		Required:     required,
		Passed:       passed,
		Digest:       digest,
		CheckVersion: record.CheckVersion,
		Stale:        digest != record.CandidateDigest,
	}
	if c.checks[caseID] == nil {
		c.checks[caseID] = make(map[string]CheckResult)
	}
	// The newest report for a named item is the operative result.
	c.checks[caseID][name] = result
	return result, nil
}

// AdvanceCheckVersion invalidates every previously reported check.
func (c *ConfigBlueGreenCutover) AdvanceCheckVersion(caseID string) (CutoverCase, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.cases[caseID]
	if !ok {
		return CutoverCase{}, ErrCaseNotFound
	}
	if cutoverSubmitted(record.State) {
		return CutoverCase{}, ErrCaseState
	}

	record.CheckVersion++
	record.State = CaseStateWarming
	c.cases[caseID] = record
	c.checks[caseID] = make(map[string]CheckResult)
	return record, nil
}

// Gate returns the prewarm gate verdict of a case.
func (c *ConfigBlueGreenCutover) Gate(caseID string) (GateReport, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.cases[caseID]
	if !ok {
		return GateReport{}, ErrCaseNotFound
	}
	report := evaluateGate(record, c.checks[caseID])

	// The latch verdict advances the ticket phase before cutover; once the
	// pointer has moved the phase is owned by the observation lifecycle.
	if !cutoverSubmitted(record.State) {
		if report.Ready {
			record.State = CaseStateReady
		} else {
			record.State = CaseStateWarming
		}
		c.cases[caseID] = record
	}
	return report, nil
}

// SubmitCutover replaces the single route pointer and starts observation.
func (c *ConfigBlueGreenCutover) SubmitCutover(caseID, digest string) (CutoverResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initMapsLocked()

	record, ok := c.cases[caseID]
	if !ok {
		return CutoverResult{}, ErrCaseNotFound
	}

	// Idempotent replay inside the observation window: return the first
	// result and its original deadline without touching the pointer.
	if record.State == CaseStateObserving {
		return c.buildResultLocked(record, false, true), nil
	}
	if record.State == CaseStateStable || record.State == CaseStateRolledBack || record.State == CaseStateAborted {
		return CutoverResult{}, ErrCaseState
	}

	report := evaluateGate(record, c.checks[caseID])
	if !report.Ready {
		record.State = CaseStateWarming
		c.cases[caseID] = record
		return CutoverResult{}, ErrGateNotReady
	}
	if digest != record.CandidateDigest {
		return CutoverResult{}, ErrDigestMismatch
	}

	now := c.currentTimeLocked()
	record.State = CaseStateObserving
	record.CutoverAt = now
	record.ObservationDeadline = now.Add(c.cfg.ObservationPeriod)
	record.Unstable = false
	c.cases[caseID] = record

	// The one and only route pointer replacement for this resource.
	c.routes[record.ResourceID] = record.CandidateVersion
	return c.buildResultLocked(record, true, false), nil
}

// Observation reports the observation window of one case.
func (c *ConfigBlueGreenCutover) Observation(caseID string) (Observation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.cases[caseID]
	if !ok {
		return Observation{}, ErrCaseNotFound
	}
	remaining := record.ObservationDeadline.Sub(c.currentTimeLocked())
	if remaining < 0 {
		remaining = 0
	}
	return Observation{
		CaseID:    caseID,
		State:     record.State,
		Unstable:  record.Unstable,
		Deadline:  record.ObservationDeadline,
		Remaining: remaining,
	}, nil
}

// ReportObservation records a health signal during observation. A failed
// signal only flags the ticket as unstable and waits for a human decision;
// it never rolls the route back and never clears the deadline.
func (c *ConfigBlueGreenCutover) ReportObservation(caseID string, healthy bool) (CutoverCase, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.cases[caseID]
	if !ok {
		return CutoverCase{}, ErrCaseNotFound
	}
	if record.State != CaseStateObserving {
		return CutoverCase{}, ErrCaseState
	}
	record.Unstable = !healthy
	c.cases[caseID] = record
	return record, nil
}

// ConfirmStable pushes the candidate onto the stable version stack.
func (c *ConfigBlueGreenCutover) ConfirmStable(caseID string) (CutoverResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.cases[caseID]
	if !ok {
		return CutoverResult{}, ErrCaseNotFound
	}
	if record.State != CaseStateObserving {
		return CutoverResult{}, ErrCaseState
	}
	if c.currentTimeLocked().Before(record.ObservationDeadline) {
		return CutoverResult{}, ErrObservationPending
	}

	stack := c.stackCopyLocked(record.ResourceID)
	if len(stack) == 0 {
		stack = []string{record.BaseVersion}
	}
	stack = append(stack, record.CandidateVersion)
	if depth := c.cfg.MaxStackDepth; depth > 0 && len(stack) > depth {
		// Keep the newest generations; the oldest is pushed out.
		stack = stack[len(stack)-depth:]
	}
	c.stacks[record.ResourceID] = stack

	record.State = CaseStateStable
	record.Unstable = false
	c.cases[caseID] = record
	return c.buildResultLocked(record, true, false), nil
}

// Rollback pops the current stable generation and routes to its predecessor.
func (c *ConfigBlueGreenCutover) Rollback(resourceID string) (CutoverResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initMapsLocked()

	stack, exists := c.stacks[resourceID]
	if !exists {
		if _, routed := c.routes[resourceID]; !routed {
			return CutoverResult{}, ErrResourceNotFound
		}
		stack = []string{c.routes[resourceID]}
	}
	if len(stack) < 2 {
		return CutoverResult{}, ErrNoRollbackTarget
	}

	popped := stack[len(stack)-1]
	target := stack[len(stack)-2]
	nextStack := append([]string(nil), stack[:len(stack)-1]...)
	c.stacks[resourceID] = nextStack

	// Move the single route pointer back to the previous generation, which
	// remains in the stack as the newest stable entry.
	c.routes[resourceID] = target

	caseID := c.markRolledBackLocked(resourceID, popped)
	var deadline time.Time
	if caseID != "" {
		if record, ok := c.cases[caseID]; ok {
			deadline = record.ObservationDeadline
		}
	}
	return CutoverResult{
		CaseID:              caseID,
		ResourceID:          resourceID,
		Version:             popped,
		Applied:             true,
		ObservationDeadline: deadline,
		Stack:               append([]string(nil), nextStack...),
	}, nil
}

// markRolledBackLocked closes the ticket that produced the popped generation.
func (c *ConfigBlueGreenCutover) markRolledBackLocked(resourceID, poppedVersion string) string {
	chosen := ""
	var chosenAt time.Time
	for id, record := range c.cases {
		if record.ResourceID != resourceID || record.CandidateVersion != poppedVersion {
			continue
		}
		if record.State != CaseStateStable {
			continue
		}
		if chosen == "" || record.CutoverAt.After(chosenAt) ||
			(record.CutoverAt.Equal(chosenAt) && id > chosen) {
			chosen = id
			chosenAt = record.CutoverAt
		}
	}
	if chosen == "" {
		return ""
	}
	record := c.cases[chosen]
	record.State = CaseStateRolledBack
	c.cases[chosen] = record
	return chosen
}

// Route returns the version currently receiving traffic for a resource.
func (c *ConfigBlueGreenCutover) Route(resourceID string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	route, ok := c.routes[resourceID]
	if !ok {
		return "", ErrResourceNotFound
	}
	return route, nil
}

// Stack returns the stable version stack from oldest to newest as a copy.
func (c *ConfigBlueGreenCutover) Stack(resourceID string) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	stack, ok := c.stacks[resourceID]
	if !ok {
		return nil, ErrResourceNotFound
	}
	return append([]string(nil), stack...), nil
}

// CaseState returns a copy of a cutover case record.
func (c *ConfigBlueGreenCutover) CaseState(caseID string) (CutoverCase, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	record, ok := c.cases[caseID]
	if !ok {
		return CutoverCase{}, false
	}
	return record, true
}

// snapshotPayload is the on-disk shape of a full service snapshot.
type snapshotPayload struct {
	Schema int                               `json:"schema"`
	Config CutoverConfig                     `json:"config"`
	Cases  []CutoverCase                     `json:"cases"`
	Checks map[string]map[string]CheckResult `json:"checks"`
	Routes map[string]string                 `json:"routes"`
	Stacks map[string][]string               `json:"stacks"`
}

// Snapshot serialises cases, candidate digests, checks, routes, stacks and
// observation deadlines from one consistent critical section.
func (c *ConfigBlueGreenCutover) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	payload := snapshotPayload{
		Schema: snapshotSchemaV1,
		Config: c.cfg,
		Cases:  make([]CutoverCase, 0, len(c.cases)),
		Checks: make(map[string]map[string]CheckResult, len(c.checks)),
		Routes: c.routes,
		Stacks: c.stacks,
	}
	for _, record := range c.cases {
		payload.Cases = append(payload.Cases, record)
	}
	for caseID, items := range c.checks {
		payload.Checks[caseID] = items
	}
	return json.Marshal(payload)
}

// Restore replaces the service content with a snapshot payload. All parsing
// and validation happens before the live state is touched, so a corrupt
// payload returns ErrBadSnapshot and leaves the existing content intact.
func (c *ConfigBlueGreenCutover) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Schema != 0 && payload.Schema != snapshotSchemaV1 {
		return ErrBadSnapshot
	}

	newCases := make(map[string]CutoverCase, len(payload.Cases))
	for _, record := range payload.Cases {
		if isBlank(record.ID) {
			return ErrBadSnapshot
		}
		newCases[record.ID] = record
	}
	newChecks := make(map[string]map[string]CheckResult, len(payload.Checks))
	for caseID, items := range payload.Checks {
		copied := make(map[string]CheckResult, len(items))
		for name, item := range items {
			copied[name] = item
		}
		newChecks[caseID] = copied
	}
	newRoutes := make(map[string]string, len(payload.Routes))
	for resourceID, route := range payload.Routes {
		newRoutes[resourceID] = route
	}
	newStacks := make(map[string][]string, len(payload.Stacks))
	for resourceID, stack := range payload.Stacks {
		newStacks[resourceID] = append([]string(nil), stack...)
	}
	newConfig := normalizeCutoverConfig(payload.Config)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = newConfig
	c.cases = newCases
	c.checks = newChecks
	c.routes = newRoutes
	c.stacks = newStacks
	return nil
}
