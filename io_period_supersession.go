package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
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

const (
	snapshotFormat = "gsb-batch54-go-app-io-10/period-supersession"
	snapshotSchema = 1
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

// storedVersion keeps the version record together with its dated rows, which
// are needed to count rows inside every clipped segment.
type storedVersion struct {
	record PeriodVersion
	rows   []PeriodRow
}

// snapshotPayload is the atomic on-disk representation of the whole service.
type snapshotPayload struct {
	Format     string          `json:"format"`
	Schema     int             `json:"schema"`
	SegmentSeq int             `json:"segmentSeq"`
	Versions   []snapshotVer   `json:"versions"`
	Segments   []PeriodSegment `json:"segments"`
}

type snapshotVer struct {
	VersionID  string      `json:"versionId"`
	StartDate  time.Time   `json:"startDate"`
	EndDate    time.Time   `json:"endDate"`
	State      string      `json:"state"`
	Backfill   bool        `json:"backfill"`
	ReceivedAt time.Time   `json:"receivedAt"`
	SegmentIDs []string    `json:"segmentIds"`
	Rows       []PeriodRow `json:"rows"`
}

// ImportExportPeriodSupersession owns period versions and coverage segments.
type ImportExportPeriodSupersession struct {
	cfg SupersessionConfig

	mu       sync.Mutex
	now      time.Time
	versions map[string]*storedVersion
	vorder   []string
	segments []*PeriodSegment
	segSeq   int
}

// NewImportExportPeriodSupersession builds an empty import service with the given limits.
func NewImportExportPeriodSupersession(cfg SupersessionConfig) *ImportExportPeriodSupersession {
	return &ImportExportPeriodSupersession{
		cfg:      cfg,
		now:      time.Now(),
		versions: make(map[string]*storedVersion),
	}
}

// Config returns the limits the service was built with.
func (s *ImportExportPeriodSupersession) Config() SupersessionConfig {
	return s.cfg
}

// SetNow sets the clock used for version reception.
func (s *ImportExportPeriodSupersession) SetNow(now time.Time) {
	s.mu.Lock()
	s.now = now
	s.mu.Unlock()
}

// SubmitVersion receives one period version without changing coverage.
func (s *ImportExportPeriodSupersession) SubmitVersion(spec VersionSpec) (PeriodVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(spec.VersionID) == "" {
		return PeriodVersion{}, ErrInvalidVersion
	}
	if spec.StartDate.After(spec.EndDate) {
		return PeriodVersion{}, ErrInvalidRange
	}
	for _, row := range spec.Rows {
		if row.Date.Before(spec.StartDate) || row.Date.After(spec.EndDate) {
			return PeriodVersion{}, ErrInvalidRange
		}
	}
	if s.cfg.MaxRows > 0 && len(spec.Rows) > s.cfg.MaxRows {
		return PeriodVersion{}, ErrRowLimit
	}
	if _, exists := s.versions[spec.VersionID]; exists {
		return PeriodVersion{}, ErrVersionExists
	}
	if s.cfg.MaxVersions > 0 && len(s.vorder) >= s.cfg.MaxVersions {
		return PeriodVersion{}, ErrVersionLimit
	}
	if !spec.Backfill {
		latestActiveStart, hasActive := s.latestActiveStartLocked()
		if hasActive && spec.EndDate.Before(latestActiveStart) {
			return PeriodVersion{}, ErrLateVersion
		}
	}

	record := PeriodVersion{
		VersionID:  spec.VersionID,
		StartDate:  spec.StartDate,
		EndDate:    spec.EndDate,
		State:      VersionStateReceived,
		Backfill:   spec.Backfill,
		ReceivedAt: s.now,
		SegmentIDs: []string{},
	}
	s.versions[spec.VersionID] = &storedVersion{
		record: record,
		rows:   append([]PeriodRow(nil), spec.Rows...),
	}
	s.vorder = append(s.vorder, spec.VersionID)
	return cloneVersion(record), nil
}

// SliceSegments cuts a received version into one new active segment and
// replaces the overlapping parts of existing effective segments.
//
// The ledger is reconciled deterministically in submission order over every
// version that has already been advanced together with the target. A single
// mutex guards the whole plan-and-commit critical section, so concurrent or
// out-of-order slice calls converge to the same non-overlapping coverage.
func (s *ImportExportPeriodSupersession) SliceSegments(versionID string) ([]PeriodSegment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	target, ok := s.versions[versionID]
	if !ok {
		return nil, ErrVersionNotFound
	}
	if target.record.State != VersionStateReceived {
		return nil, ErrStateConflict
	}

	ledger := s.reconcileLedgerLocked(versionID)

	activeCount := 0
	for _, segment := range ledger {
		if segment.State == SegmentStateActive {
			activeCount++
		}
	}
	if s.cfg.MaxSegments > 0 && activeCount > s.cfg.MaxSegments {
		return nil, ErrSegmentLimit
	}

	// Commit the replacement atomically. The planned ledger is built from
	// fresh records, so a rejected limit check never touches live state.
	target.record.State = VersionStateSliced
	s.segments = ledger
	s.segSeq = len(ledger)
	s.rebuildVersionSegmentIDsLocked()

	targetRangeStart := target.record.StartDate
	targetRangeEnd := target.record.EndDate
	for _, segment := range ledger {
		if segment.VersionID == versionID &&
			segment.StartDate.Equal(targetRangeStart) &&
			segment.EndDate.Equal(targetRangeEnd) {
			return []PeriodSegment{*segment}, nil
		}
	}
	return []PeriodSegment{}, nil
}

// CoverageCalendar returns every active segment ordered by start date.
func (s *ImportExportPeriodSupersession) CoverageCalendar() []PeriodSegment {
	s.mu.Lock()
	defer s.mu.Unlock()

	calendar := make([]PeriodSegment, 0, len(s.segments))
	for _, segment := range s.segments {
		if segment.State == SegmentStateActive {
			calendar = append(calendar, *segment)
		}
	}
	sortSegmentsByStart(calendar)
	return calendar
}

// SegmentAt resolves the single effective segment of one date.
func (s *ImportExportPeriodSupersession) SegmentAt(date time.Time) (SegmentResolution, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	active := make([]PeriodSegment, 0)
	for _, segment := range s.segments {
		if segment.State == SegmentStateActive {
			active = append(active, *segment)
		}
	}
	sortSegmentsByStart(active)
	for _, segment := range active {
		if !date.Before(segment.StartDate) && !date.After(segment.EndDate) {
			resolution := SegmentResolution{
				Segment:   segment,
				QueryDate: date,
			}
			if version, ok := s.versions[segment.VersionID]; ok {
				resolution.Version = cloneVersion(version.record)
			}
			return resolution, nil
		}
	}
	return SegmentResolution{}, ErrNoSegment
}

// Version returns one version record by identifier.
func (s *ImportExportPeriodSupersession) Version(versionID string) (PeriodVersion, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	version, ok := s.versions[versionID]
	if !ok {
		return PeriodVersion{}, false
	}
	return cloneVersion(version.record), true
}

// ArchiveVersion archives a sliced version for audit.
func (s *ImportExportPeriodSupersession) ArchiveVersion(versionID string) (PeriodVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	version, ok := s.versions[versionID]
	if !ok {
		return PeriodVersion{}, ErrVersionNotFound
	}
	if version.record.State != VersionStateSliced {
		return PeriodVersion{}, ErrStateConflict
	}
	version.record.State = VersionStateArchived
	return cloneVersion(version.record), nil
}

// SegmentsForVersion returns every segment ever produced by one version,
// in ledger order: the original segment plus every clipped remainder.
func (s *ImportExportPeriodSupersession) SegmentsForVersion(versionID string) []PeriodSegment {
	s.mu.Lock()
	defer s.mu.Unlock()

	segments := make([]PeriodSegment, 0)
	for _, segment := range s.segments {
		if segment.VersionID == versionID {
			segments = append(segments, *segment)
		}
	}
	return segments
}

// Segments returns every segment, active or superseded, ordered by start date.
func (s *ImportExportPeriodSupersession) Segments() []PeriodSegment {
	s.mu.Lock()
	defer s.mu.Unlock()

	segments := make([]PeriodSegment, 0, len(s.segments))
	for _, segment := range s.segments {
		segments = append(segments, *segment)
	}
	sortSegmentsByStart(segments)
	return segments
}

// VersionCount returns the number of submitted version records, including
// archived ones kept for audit.
func (s *ImportExportPeriodSupersession) VersionCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.vorder)
}

// Snapshot serialises versions, segments, segment states and the segment id
// counter as one consistent payload.
func (s *ImportExportPeriodSupersession) Snapshot() ([]byte, error) {
	s.mu.Lock()
	payload := snapshotPayload{
		Format:     snapshotFormat,
		Schema:     snapshotSchema,
		SegmentSeq: s.segSeq,
		Versions:   make([]snapshotVer, 0, len(s.vorder)),
		Segments:   make([]PeriodSegment, 0, len(s.segments)),
	}
	for _, versionID := range s.vorder {
		version := s.versions[versionID]
		payload.Versions = append(payload.Versions, snapshotVer{
			VersionID:  version.record.VersionID,
			StartDate:  version.record.StartDate,
			EndDate:    version.record.EndDate,
			State:      version.record.State,
			Backfill:   version.record.Backfill,
			ReceivedAt: version.record.ReceivedAt,
			SegmentIDs: append([]string(nil), version.record.SegmentIDs...),
			Rows:       append([]PeriodRow(nil), version.rows...),
		})
	}
	for _, segment := range s.segments {
		payload.Segments = append(payload.Segments, *segment)
	}
	s.mu.Unlock()

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode period snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the import content with a snapshot payload. Any malformed
// or inconsistent payload is rejected before the live tables are touched.
func (s *ImportExportPeriodSupersession) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&payload); err != nil {
		return ErrBadSnapshot
	}

	nextVersions := make(map[string]*storedVersion, len(payload.Versions))
	nextOrder := make([]string, 0, len(payload.Versions))
	for _, versionData := range payload.Versions {
		record := PeriodVersion{
			VersionID:  versionData.VersionID,
			StartDate:  versionData.StartDate,
			EndDate:    versionData.EndDate,
			State:      versionData.State,
			Backfill:   versionData.Backfill,
			ReceivedAt: versionData.ReceivedAt,
			SegmentIDs: append([]string(nil), versionData.SegmentIDs...),
		}
		nextVersions[versionData.VersionID] = &storedVersion{
			record: record,
			rows:   append([]PeriodRow(nil), versionData.Rows...),
		}
		nextOrder = append(nextOrder, versionData.VersionID)
	}
	nextSegments := make([]*PeriodSegment, 0, len(payload.Segments))
	for index := range payload.Segments {
		segmentCopy := payload.Segments[index]
		nextSegments = append(nextSegments, &segmentCopy)
	}

	s.mu.Lock()
	s.versions = nextVersions
	s.vorder = nextOrder
	s.segments = nextSegments
	s.segSeq = payload.SegmentSeq
	s.mu.Unlock()
	return nil
}

// reconcileLedgerLocked rebuilds the canonical segment ledger by cutting every
// advanced version in submission order. The target is included even though it
// is still in the received state. Caller holds s.mu.
func (s *ImportExportPeriodSupersession) reconcileLedgerLocked(targetID string) []*PeriodSegment {
	ledger := make([]*PeriodSegment, 0)
	segmentSeq := 0
	for _, versionID := range s.vorder {
		version := s.versions[versionID]
		advanced := version.record.State == VersionStateSliced ||
			version.record.State == VersionStateArchived
		if !advanced && versionID != targetID {
			continue
		}
		s.cutVersionIntoLedgerLocked(&ledger, &segmentSeq, versionID,
			version.record.StartDate, version.record.EndDate)
	}
	return ledger
}

// cutVersionIntoLedgerLocked applies one version interval to a scratch ledger:
// overlapping active segments are marked superseded and split into the
// non-overlapping remainders they keep, while the version interval itself is
// appended as one new active segment.
func (s *ImportExportPeriodSupersession) cutVersionIntoLedgerLocked(
	ledger *[]*PeriodSegment,
	segmentSeq *int,
	versionID string,
	newStart time.Time,
	newEnd time.Time,
) {
	for _, segment := range *ledger {
		if segment.State != SegmentStateActive {
			continue
		}
		if !rangesOverlap(segment.StartDate, segment.EndDate, newStart, newEnd) {
			continue
		}

		segment.State = SegmentStateSuperseded
		if segment.StartDate.Before(newStart) {
			clipEnd := newStart.AddDate(0, 0, -1)
			*segmentSeq++
			*ledger = append(*ledger, &PeriodSegment{
				SegmentID: fmt.Sprintf("seg-%d", *segmentSeq),
				VersionID: segment.VersionID,
				StartDate: segment.StartDate,
				EndDate:   clipEnd,
				State:     SegmentStateActive,
				RowCount:  s.countRowsLocked(segment.VersionID, segment.StartDate, clipEnd),
			})
		}
		if segment.EndDate.After(newEnd) {
			clipStart := newEnd.AddDate(0, 0, 1)
			*segmentSeq++
			*ledger = append(*ledger, &PeriodSegment{
				SegmentID: fmt.Sprintf("seg-%d", *segmentSeq),
				VersionID: segment.VersionID,
				StartDate: clipStart,
				EndDate:   segment.EndDate,
				State:     SegmentStateActive,
				RowCount:  s.countRowsLocked(segment.VersionID, clipStart, segment.EndDate),
			})
		}
	}

	*segmentSeq++
	*ledger = append(*ledger, &PeriodSegment{
		SegmentID: fmt.Sprintf("seg-%d", *segmentSeq),
		VersionID: versionID,
		StartDate: newStart,
		EndDate:   newEnd,
		State:     SegmentStateActive,
		RowCount:  s.countRowsLocked(versionID, newStart, newEnd),
	})
}

// rebuildVersionSegmentIDsLocked refreshes every version's produced-segment
// list from the committed ledger in ledger order. Caller holds s.mu.
func (s *ImportExportPeriodSupersession) rebuildVersionSegmentIDsLocked() {
	idsByVersion := make(map[string][]string)
	for _, segment := range s.segments {
		idsByVersion[segment.VersionID] = append(idsByVersion[segment.VersionID], segment.SegmentID)
	}
	for versionID, version := range s.versions {
		if version.record.State == VersionStateReceived {
			version.record.SegmentIDs = []string{}
			continue
		}
		version.record.SegmentIDs = append([]string(nil), idsByVersion[versionID]...)
	}
}

func (s *ImportExportPeriodSupersession) latestActiveStartLocked() (time.Time, bool) {
	var latest time.Time
	found := false
	for _, segment := range s.segments {
		if segment.State != SegmentStateActive {
			continue
		}
		if !found || segment.StartDate.After(latest) {
			latest = segment.StartDate
			found = true
		}
	}
	return latest, found
}

func (s *ImportExportPeriodSupersession) countRowsLocked(versionID string, start, end time.Time) int {
	version, ok := s.versions[versionID]
	if !ok {
		return 0
	}
	count := 0
	for _, row := range version.rows {
		if !row.Date.Before(start) && !row.Date.After(end) {
			count++
		}
	}
	return count
}

func cloneVersion(version PeriodVersion) PeriodVersion {
	version.SegmentIDs = append([]string(nil), version.SegmentIDs...)
	return version
}

func rangesOverlap(startA, endA, startB, endB time.Time) bool {
	return !endA.Before(startB) && !startA.After(endB)
}

func sortSegmentsByStart(segments []PeriodSegment) {
	sort.SliceStable(segments, func(i, j int) bool {
		if segments[i].StartDate.Equal(segments[j].StartDate) {
			return segments[i].SegmentID < segments[j].SegmentID
		}
		return segments[i].StartDate.Before(segments[j].StartDate)
	})
}

func validateSnapshot(payload *snapshotPayload) error {
	if payload.Format != snapshotFormat || payload.Schema != snapshotSchema {
		return errors.New("unrecognized period snapshot format")
	}
	if payload.SegmentSeq < 0 {
		return errors.New("negative segment sequence")
	}

	versionIDs := make(map[string]struct{}, len(payload.Versions))
	for _, version := range payload.Versions {
		if strings.TrimSpace(version.VersionID) == "" {
			return errors.New("snapshot version with blank identifier")
		}
		if _, duplicate := versionIDs[version.VersionID]; duplicate {
			return errors.New("duplicate snapshot version identifier")
		}
		versionIDs[version.VersionID] = struct{}{}
		if version.StartDate.After(version.EndDate) {
			return errors.New("snapshot version with inverted range")
		}
		switch version.State {
		case VersionStateReceived, VersionStateSliced, VersionStateArchived:
		default:
			return errors.New("unknown snapshot version state")
		}
	}

	segmentIDs := make(map[string]struct{}, len(payload.Segments))
	for _, segment := range payload.Segments {
		if strings.TrimSpace(segment.SegmentID) == "" {
			return errors.New("snapshot segment with blank identifier")
		}
		if _, duplicate := segmentIDs[segment.SegmentID]; duplicate {
			return errors.New("duplicate snapshot segment identifier")
		}
		segmentIDs[segment.SegmentID] = struct{}{}
		if _, ok := versionIDs[segment.VersionID]; !ok {
			return errors.New("snapshot segment references unknown version")
		}
		if segment.StartDate.After(segment.EndDate) {
			return errors.New("snapshot segment with inverted range")
		}
		switch segment.State {
		case SegmentStateActive, SegmentStateSuperseded:
		default:
			return errors.New("unknown snapshot segment state")
		}
	}
	return nil
}
