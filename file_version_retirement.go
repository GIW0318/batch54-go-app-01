package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidVersionID    = errors.New("invalid version id")
	ErrVersionExists       = errors.New("version already registered")
	ErrVersionNotFound     = errors.New("version not found")
	ErrInvalidSensitivity  = errors.New("invalid sensitivity level")
	ErrInvalidRecipientID  = errors.New("invalid recipient id")
	ErrVersionRetired      = errors.New("version no longer accepts downloads")
	ErrSessionNotFound     = errors.New("download session not found")
	ErrSessionClosed       = errors.New("download session already closed")
	ErrSessionLimit        = errors.New("download session limit reached")
	ErrInvalidProgress     = errors.New("invalid download progress")
	ErrProgressRegression  = errors.New("download progress moved backwards")
	ErrSessionNotCompleted = errors.New("download session did not complete")
	ErrResidualNotFound    = errors.New("residual copy not found")
	ErrResidualState       = errors.New("residual copy state conflict")
	ErrBadSnapshot         = errors.New("malformed retirement snapshot")
)

// Version states.
const (
	VersionActive   = "active"
	VersionRetiring = "retiring"
	VersionRetired  = "retired"
)

// Sensitivity levels select the retirement policy.
const (
	SensitivityHigh   = "high"
	SensitivityNormal = "normal"
)

// Download session states.
const (
	SessionStateOpen      = "open"
	SessionStateCompleted = "completed"
	SessionStateCut       = "cut"
	SessionStateExpired   = "expired"
)

// Residual copy states.
const (
	ResidualStateRecorded     = "recorded"
	ResidualStateNotified     = "notified"
	ResidualStateAcknowledged = "acknowledged"
)

// RetirementConfig bounds one version catalogue.
type RetirementConfig struct {
	GracePeriod time.Duration
	MaxSessions int
}

// VersionRecord is the pre-retirement view of an object version.
type VersionRecord struct {
	VersionID    string
	State        string
	RegisteredAt time.Time
}

// RetirementCase is the irreversible retirement of one version.
type RetirementCase struct {
	VersionID     string
	Sensitivity   string
	State         string
	RequestedAt   time.Time
	GraceDeadline time.Time
	RetiredAt     time.Time
	CutSessions   int
}

// DownloadSession is one in-flight or finished download.
type DownloadSession struct {
	SessionID   string
	VersionID   string
	RecipientID string
	State       string
	Bytes       int64
	Partial     bool
	OpenedAt    time.Time
	ClosedAt    time.Time
	Reason      string
}

// ResidualCopy records a download that completed before retirement took it away.
type ResidualCopy struct {
	ResidualID  string
	SessionID   string
	VersionID   string
	RecipientID string
	Bytes       int64
	State       string
	RecordedAt  time.Time
	NotifiedAt  time.Time
}

// FileVersionRetirement manages version retirement and in-flight downloads.
type FileVersionRetirement struct {
	cfg RetirementConfig
}

// NewFileVersionRetirement builds an empty retirement registry.
func NewFileVersionRetirement(cfg RetirementConfig) *FileVersionRetirement {
	return &FileVersionRetirement{cfg: cfg}
}

// Config returns the budgets the registry was built with.
func (f *FileVersionRetirement) Config() RetirementConfig {
	return f.cfg
}

// SetNow moves the clock used for grace deadlines.
func (f *FileVersionRetirement) SetNow(now time.Time) {
}

// RegisterVersion opens a version in the active state.
func (f *FileVersionRetirement) RegisterVersion(versionID string) (VersionRecord, error) {
	return VersionRecord{}, errNotImplemented
}

// RetireVersion retires a version under the chosen sensitivity policy.
func (f *FileVersionRetirement) RetireVersion(versionID, sensitivity string) (RetirementCase, error) {
	return RetirementCase{}, errNotImplemented
}

// OpenSession opens a download session for an active version.
func (f *FileVersionRetirement) OpenSession(versionID, recipientID string) (DownloadSession, error) {
	return DownloadSession{}, errNotImplemented
}

// ReportProgress records bytes transferred for an open session.
func (f *FileVersionRetirement) ReportProgress(sessionID string, bytes int64) (DownloadSession, error) {
	return DownloadSession{}, errNotImplemented
}

// CompleteSession closes an open session as completed.
func (f *FileVersionRetirement) CompleteSession(sessionID string) (DownloadSession, error) {
	return DownloadSession{}, errNotImplemented
}

// CutSession closes an open session as cut while keeping its byte count.
func (f *FileVersionRetirement) CutSession(sessionID, reason string) (DownloadSession, error) {
	return DownloadSession{}, errNotImplemented
}

// SweepExpired retires versions whose grace period has elapsed.
func (f *FileVersionRetirement) SweepExpired(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// RetirementState returns the retirement case of a version.
func (f *FileVersionRetirement) RetirementState(versionID string) (RetirementCase, bool) {
	return RetirementCase{}, false
}

// Sessions lists the download sessions of a version in open order.
func (f *FileVersionRetirement) Sessions(versionID string) []DownloadSession {
	return nil
}

// RegisterResidual records a residual copy for a completed session.
func (f *FileVersionRetirement) RegisterResidual(sessionID string) (ResidualCopy, error) {
	return ResidualCopy{}, errNotImplemented
}

// MarkNotified records that the recipient was told about a residual copy.
func (f *FileVersionRetirement) MarkNotified(residualID string) (ResidualCopy, error) {
	return ResidualCopy{}, errNotImplemented
}

// MarkAcknowledged records that the recipient acknowledged a residual copy.
func (f *FileVersionRetirement) MarkAcknowledged(residualID string) (ResidualCopy, error) {
	return ResidualCopy{}, errNotImplemented
}

// Residuals lists the residual copies of a version in registration order.
func (f *FileVersionRetirement) Residuals(versionID string) []ResidualCopy {
	return nil
}

// Snapshot serializes versions, retirements, sessions and residuals.
func (f *FileVersionRetirement) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the registry with a snapshot.
func (f *FileVersionRetirement) Restore(data []byte) error {
	return errNotImplemented
}
