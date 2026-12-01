package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidVersion   = errors.New("invalid version arguments")
	ErrInvalidComplaint = errors.New("invalid complaint arguments")
	ErrInvalidReason    = errors.New("invalid reason")
	ErrInvalidChannel   = errors.New("invalid notice channel")
	ErrVersionExists    = errors.New("version already exists")
	ErrVersionNotFound  = errors.New("version not found")
	ErrFileNotFound     = errors.New("file not found")
	ErrVersionState     = errors.New("version state conflict")
	ErrVersionLimit     = errors.New("version limit reached")
	ErrComplaintExists  = errors.New("complaint already recorded")
	ErrDerivedExists    = errors.New("derived version already pending")
	ErrDerivedSource    = errors.New("derived source must be isolated")
	ErrNoticeRequired   = errors.New("stakeholder notice required")
	ErrNoticeExists     = errors.New("notice already sent on channel")
	ErrInvalidReviewer  = errors.New("invalid reviewer")
	ErrReviewLimit      = errors.New("pending review limit reached")
	ErrNoVisibleVersion = errors.New("no visible version")
	ErrBadSnapshot      = errors.New("malformed version snapshot")
)

// Version visibility states.
const (
	VersionStateVisible   = "visible"
	VersionStateIsolated  = "isolated"
	VersionStateDerived   = "derived"
	VersionStateInReview  = "in_review"
	VersionStateTakenDown = "taken_down"
)

// Isolation sources recorded on a version.
const (
	IsolationScrub     = "scrub"
	IsolationComplaint = "complaint"
	IsolationOperator  = "operator"
)

// TakedownConfig carries the hard tops of the version guard.
type TakedownConfig struct {
	MaxVersionsPerFile int
	MaxPendingReviews  int
}

// FileVersion is one registered version of a file with its visibility state.
type FileVersion struct {
	FileID       string
	VersionID    string
	Digest       string
	State        string
	Reason       string
	IsolatedBy   string
	DerivedFrom  string
	Transform    string
	Reviewer     string
	NoticeCount  int
	RegisteredAt time.Time
	DecidedAt    time.Time
	Order        int
}

// InspectionResult is the outcome of one digest inspection.
type InspectionResult struct {
	FileID    string
	VersionID string
	Matched   bool
	Isolated  bool
	Version   FileVersion
}

// Notice is one stakeholder notification for a version case.
type Notice struct {
	FileID    string
	VersionID string
	Channel   string
	Count     int
	SentAt    time.Time
}

// FileVersionTakedownGuard isolates tampered or complained versions and gates derived ones.
type FileVersionTakedownGuard struct {
	cfg TakedownConfig
}

// NewFileVersionTakedownGuard builds an empty guard with the given budgets.
func NewFileVersionTakedownGuard(cfg TakedownConfig) *FileVersionTakedownGuard {
	return &FileVersionTakedownGuard{cfg: cfg}
}

// Config returns the effective guard budgets.
func (g *FileVersionTakedownGuard) Config() TakedownConfig {
	return g.cfg
}

// SetNow moves the guard clock used for version timestamps.
func (g *FileVersionTakedownGuard) SetNow(now time.Time) {
}

// RegisterVersion adds a publicly visible version to a file.
func (g *FileVersionTakedownGuard) RegisterVersion(fileID, versionID, digest string) (FileVersion, error) {
	return FileVersion{}, errNotImplemented
}

// InspectVersion compares an observed digest with the registered digest.
func (g *FileVersionTakedownGuard) InspectVersion(fileID, versionID, observedDigest string) (InspectionResult, error) {
	return InspectionResult{}, errNotImplemented
}

// FileComplaint isolates a visible version after a compliance complaint.
func (g *FileVersionTakedownGuard) FileComplaint(fileID, versionID, complaintID, reason string) (FileVersion, error) {
	return FileVersion{}, errNotImplemented
}

// CreateDerivedVersion builds a redacted or corrected candidate from an isolated version.
func (g *FileVersionTakedownGuard) CreateDerivedVersion(fileID, sourceVersion, derivedVersion, transform, digest string) (FileVersion, error) {
	return FileVersion{}, errNotImplemented
}

// StartReview moves a derived candidate into review after the source was noticed.
func (g *FileVersionTakedownGuard) StartReview(fileID, versionID, reviewer string) (FileVersion, error) {
	return FileVersion{}, errNotImplemented
}

// ApproveReview publishes a reviewed derived version as visible.
func (g *FileVersionTakedownGuard) ApproveReview(fileID, versionID string) (FileVersion, error) {
	return FileVersion{}, errNotImplemented
}

// RejectReview takes a reviewed derived version down for good.
func (g *FileVersionTakedownGuard) RejectReview(fileID, versionID, reason string) (FileVersion, error) {
	return FileVersion{}, errNotImplemented
}

// TakeDownVersion permanently removes a version and voids derived candidates.
func (g *FileVersionTakedownGuard) TakeDownVersion(fileID, versionID, reason string) (FileVersion, error) {
	return FileVersion{}, errNotImplemented
}

// NotifyStakeholder records one notification channel for a version case.
func (g *FileVersionTakedownGuard) NotifyStakeholder(fileID, versionID, channel string) (Notice, error) {
	return Notice{}, errNotImplemented
}

// Downloadable reports whether a version may currently be served.
func (g *FileVersionTakedownGuard) Downloadable(fileID, versionID string) (bool, error) {
	return false, errNotImplemented
}

// CurrentVersion returns the newest visible version of a file.
func (g *FileVersionTakedownGuard) CurrentVersion(fileID string) (string, error) {
	return "", errNotImplemented
}

// VersionState returns a copy of one version record.
func (g *FileVersionTakedownGuard) VersionState(fileID, versionID string) (FileVersion, bool) {
	return FileVersion{}, false
}

// Snapshot serialises files, versions, complaints and notice channels.
func (g *FileVersionTakedownGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the guard content with a snapshot payload.
func (g *FileVersionTakedownGuard) Restore(data []byte) error {
	return errNotImplemented
}
