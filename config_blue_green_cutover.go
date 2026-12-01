package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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

// ConfigBlueGreenCutover owns cutover cases, routes and the stable version stack.
type ConfigBlueGreenCutover struct {
	cfg CutoverConfig
	now time.Time
}

// NewConfigBlueGreenCutover builds an empty cutover service.
func NewConfigBlueGreenCutover(cfg CutoverConfig) *ConfigBlueGreenCutover {
	if cfg.ObservationPeriod == 0 {
		cfg.ObservationPeriod = 5 * time.Minute
	}
	if cfg.MaxStackDepth == 0 || cfg.MaxStackDepth > 2 {
		cfg.MaxStackDepth = 2
	}
	return &ConfigBlueGreenCutover{cfg: cfg}
}

// Config returns the effective observation window and stack bound.
func (c *ConfigBlueGreenCutover) Config() CutoverConfig {
	return c.cfg
}

// SetNow moves the clock used for observation deadlines.
func (c *ConfigBlueGreenCutover) SetNow(now time.Time) {
	c.now = now
}

// CreateCase opens one idle cutover case for a resource.
func (c *ConfigBlueGreenCutover) CreateCase(caseID, resourceID, baseVersion string) (CutoverCase, error) {
	return CutoverCase{}, errNotImplemented
}

// BindCandidate binds a candidate version and digest to a case.
func (c *ConfigBlueGreenCutover) BindCandidate(caseID, version, digest string) (CutoverCase, error) {
	return CutoverCase{}, errNotImplemented
}

// ReportCheck records one prewarm check result.
func (c *ConfigBlueGreenCutover) ReportCheck(caseID, name string, required, passed bool, digest string) (CheckResult, error) {
	return CheckResult{}, errNotImplemented
}

// AdvanceCheckVersion invalidates every previously reported check.
func (c *ConfigBlueGreenCutover) AdvanceCheckVersion(caseID string) (CutoverCase, error) {
	return CutoverCase{}, errNotImplemented
}

// Gate returns the prewarm gate verdict of a case.
func (c *ConfigBlueGreenCutover) Gate(caseID string) (GateReport, error) {
	return GateReport{}, errNotImplemented
}

// SubmitCutover replaces the single route pointer and starts observation.
func (c *ConfigBlueGreenCutover) SubmitCutover(caseID, digest string) (CutoverResult, error) {
	return CutoverResult{}, errNotImplemented
}

// Observation reports the observation window of a case.
func (c *ConfigBlueGreenCutover) Observation(caseID string) (Observation, error) {
	return Observation{}, errNotImplemented
}

// ReportObservation records a health signal during observation.
func (c *ConfigBlueGreenCutover) ReportObservation(caseID string, healthy bool) (CutoverCase, error) {
	return CutoverCase{}, errNotImplemented
}

// ConfirmStable pushes the candidate onto the stable version stack.
func (c *ConfigBlueGreenCutover) ConfirmStable(caseID string) (CutoverResult, error) {
	return CutoverResult{}, errNotImplemented
}

// Rollback pops the current stable version and routes to the previous one.
func (c *ConfigBlueGreenCutover) Rollback(resourceID string) (CutoverResult, error) {
	return CutoverResult{}, errNotImplemented
}

// Route returns the version currently receiving traffic for a resource.
func (c *ConfigBlueGreenCutover) Route(resourceID string) (string, error) {
	return "", errNotImplemented
}

// Stack returns the stable version stack from oldest to newest.
func (c *ConfigBlueGreenCutover) Stack(resourceID string) ([]string, error) {
	return nil, errNotImplemented
}

// CaseState returns a copy of a cutover case record.
func (c *ConfigBlueGreenCutover) CaseState(caseID string) (CutoverCase, bool) {
	return CutoverCase{}, false
}

// Snapshot serialises cases, routes and stacks.
func (c *ConfigBlueGreenCutover) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the service content with a snapshot payload.
func (c *ConfigBlueGreenCutover) Restore(data []byte) error {
	return errNotImplemented
}
