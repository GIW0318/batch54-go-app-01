package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidVersion  = errors.New("invalid period version")
	ErrVersionExists   = errors.New("period version already submitted")
	ErrVersionNotFound = errors.New("period version not found")
	ErrVersionLimit    = errors.New("period version limit reached")
	ErrInvalidRange    = errors.New("invalid period range or rows")
	ErrRowLimit        = errors.New("row limit reached")
	ErrLateVersion     = errors.New("period version is late")
	ErrNoSegment       = errors.New("no effective period segment for the date")
	ErrSegmentLimit    = errors.New("period segment limit reached")
	ErrStateConflict   = errors.New("period version state conflict")
	ErrBadSnapshot     = errors.New("malformed period snapshot")
)

// Version states.
const (
	VersionStateReceived = "received"
	VersionStateSliced   = "sliced"
	VersionStateArchived = "archived"
)

// Segment states.
const (
	SegmentStateActive     = "active"
	SegmentStateSuperseded = "superseded"
)

// SupersessionConfig carries the hard limits of the import.
type SupersessionConfig struct {
	MaxVersions int
	MaxSegments int
	MaxRows     int
}

// PeriodRow is one dated row of an imported period version.
type PeriodRow struct {
	Date   time.Time
	Amount int64
	Memo   string
}

// VersionSpec is the payload of one imported period version.
type VersionSpec struct {
	VersionID string
	StartDate time.Time
	EndDate   time.Time
	Rows      []PeriodRow
	Backfill  bool
}

// PeriodVersion is the received, sliced or archived record of one import.
type PeriodVersion struct {
	VersionID  string
	StartDate  time.Time
	EndDate    time.Time
	State      string
	Backfill   bool
	ReceivedAt time.Time
	SegmentIDs []string
}

// PeriodSegment is one effective or superseded date range.
type PeriodSegment struct {
	SegmentID string
	VersionID string
	StartDate time.Time
	EndDate   time.Time
	State     string
	RowCount  int
}

// SegmentResolution is the single effective segment of one date.
type SegmentResolution struct {
	Segment   PeriodSegment
	Version   PeriodVersion
	QueryDate time.Time
}

// ImportExportPeriodSupersession owns period versions and coverage segments.
type ImportExportPeriodSupersession struct {
	cfg SupersessionConfig
}

// NewImportExportPeriodSupersession builds an empty import service with the given limits.
func NewImportExportPeriodSupersession(cfg SupersessionConfig) *ImportExportPeriodSupersession {
	return &ImportExportPeriodSupersession{cfg: cfg}
}

// Config returns the limits the service was built with.
func (s *ImportExportPeriodSupersession) Config() SupersessionConfig {
	return s.cfg
}

// SetNow sets the clock used for version reception and late checks.
func (s *ImportExportPeriodSupersession) SetNow(now time.Time) {
}

// SubmitVersion receives one period version without changing coverage.
func (s *ImportExportPeriodSupersession) SubmitVersion(spec VersionSpec) (PeriodVersion, error) {
	return PeriodVersion{}, errNotImplemented
}

// SliceSegments cuts a received version into date segments and replaces overlaps.
func (s *ImportExportPeriodSupersession) SliceSegments(versionID string) ([]PeriodSegment, error) {
	return nil, errNotImplemented
}

// CoverageCalendar returns every active segment ordered by start date.
func (s *ImportExportPeriodSupersession) CoverageCalendar() []PeriodSegment {
	return nil
}

// SegmentAt resolves the single effective segment of one date.
func (s *ImportExportPeriodSupersession) SegmentAt(date time.Time) (SegmentResolution, error) {
	return SegmentResolution{}, errNotImplemented
}

// Version returns one version record by identifier.
func (s *ImportExportPeriodSupersession) Version(versionID string) (PeriodVersion, bool) {
	return PeriodVersion{}, false
}

// ArchiveVersion archives a sliced version for audit.
func (s *ImportExportPeriodSupersession) ArchiveVersion(versionID string) (PeriodVersion, error) {
	return PeriodVersion{}, errNotImplemented
}

// SegmentsForVersion returns every segment ever produced by one version.
func (s *ImportExportPeriodSupersession) SegmentsForVersion(versionID string) []PeriodSegment {
	return nil
}

// Segments returns every segment, active or superseded, ordered by start date.
func (s *ImportExportPeriodSupersession) Segments() []PeriodSegment {
	return nil
}

// VersionCount returns the number of received versions.
func (s *ImportExportPeriodSupersession) VersionCount() int {
	return 0
}

// Snapshot serialises versions, segments and version states.
func (s *ImportExportPeriodSupersession) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the import content with a snapshot payload.
func (s *ImportExportPeriodSupersession) Restore(data []byte) error {
	return errNotImplemented
}
