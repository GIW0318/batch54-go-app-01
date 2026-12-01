package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-io-10"
)

var periodBase = time.Date(2026, 4, 1, 8, 0, 0, 0, time.UTC)

func jan(day int) time.Time {
	return time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC)
}

func feb(day int) time.Time {
	return time.Date(2026, 2, day, 0, 0, 0, 0, time.UTC)
}

func rowsBetween(start, end time.Time) []impl.PeriodRow {
	rows := make([]impl.PeriodRow, 0, 31)
	for cursor := start; !cursor.After(end); cursor = cursor.AddDate(0, 0, 1) {
		rows = append(rows, impl.PeriodRow{Date: cursor, Amount: int64(cursor.Day()), Memo: "row"})
	}
	return rows
}

func newPeriod(t *testing.T) *impl.ImportExportPeriodSupersession {
	t.Helper()
	s := impl.NewImportExportPeriodSupersession(impl.SupersessionConfig{
		MaxVersions: 16,
		MaxSegments: 16,
		MaxRows:     64,
	})
	s.SetNow(periodBase)
	return s
}

func submitVersion(t *testing.T, s *impl.ImportExportPeriodSupersession, spec impl.VersionSpec) impl.PeriodVersion {
	t.Helper()
	version, err := s.SubmitVersion(spec)
	if err != nil {
		t.Fatalf("SubmitVersion(%q) failed: %v", spec.VersionID, err)
	}
	return version
}

func sliceVersion(t *testing.T, s *impl.ImportExportPeriodSupersession, versionID string) []impl.PeriodSegment {
	t.Helper()
	segments, err := s.SliceSegments(versionID)
	if err != nil {
		t.Fatalf("SliceSegments(%q) failed: %v", versionID, err)
	}
	return segments
}

func TestSubmitVersionValidation(t *testing.T) {
	s := newPeriod(t)

	spec := impl.VersionSpec{
		VersionID: "v1",
		StartDate: jan(1),
		EndDate:   jan(3),
		Rows:      rowsBetween(jan(1), jan(3)),
	}
	bad := spec
	bad.VersionID = " "
	if _, err := s.SubmitVersion(bad); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("blank version id error = %v, want ErrInvalidVersion", err)
	}
	bad = spec
	bad.StartDate = jan(5)
	bad.EndDate = jan(1)
	if _, err := s.SubmitVersion(bad); !errors.Is(err, impl.ErrInvalidRange) {
		t.Fatalf("inverted range error = %v, want ErrInvalidRange", err)
	}
	bad = spec
	bad.Rows = []impl.PeriodRow{{Date: jan(1).AddDate(0, 0, -1), Amount: 1}}
	if _, err := s.SubmitVersion(bad); !errors.Is(err, impl.ErrInvalidRange) {
		t.Fatalf("row before start error = %v, want ErrInvalidRange", err)
	}
	bad = spec
	bad.Rows = []impl.PeriodRow{{Date: jan(3).AddDate(0, 0, 1), Amount: 1}}
	if _, err := s.SubmitVersion(bad); !errors.Is(err, impl.ErrInvalidRange) {
		t.Fatalf("row after end error = %v, want ErrInvalidRange", err)
	}

	version := submitVersion(t, s, spec)
	if version.State != impl.VersionStateReceived || version.Backfill {
		t.Fatalf("received version = %+v, want received without backfill", version)
	}
	if version.StartDate != jan(1) || version.EndDate != jan(3) {
		t.Fatalf("received range = %v..%v", version.StartDate, version.EndDate)
	}
	if !version.ReceivedAt.Equal(periodBase) {
		t.Fatalf("received at = %v, want %v", version.ReceivedAt, periodBase)
	}
	if len(version.SegmentIDs) != 0 {
		t.Fatalf("received segment ids = %v, want none before slicing", version.SegmentIDs)
	}
	if _, err := s.SubmitVersion(spec); !errors.Is(err, impl.ErrVersionExists) {
		t.Fatalf("duplicate version error = %v, want ErrVersionExists", err)
	}

	limited := impl.NewImportExportPeriodSupersession(impl.SupersessionConfig{MaxVersions: 4, MaxSegments: 8, MaxRows: 3})
	limited.SetNow(periodBase)
	if _, err := limited.SubmitVersion(impl.VersionSpec{
		VersionID: "big", StartDate: jan(1), EndDate: jan(10), Rows: rowsBetween(jan(1), jan(10)),
	}); !errors.Is(err, impl.ErrRowLimit) {
		t.Fatalf("over-row version error = %v, want ErrRowLimit", err)
	}
	if got := limited.VersionCount(); got != 0 {
		t.Fatalf("versions after rejected row limit = %d, want 0", got)
	}
}

func TestVersionLimit(t *testing.T) {
	s := impl.NewImportExportPeriodSupersession(impl.SupersessionConfig{MaxVersions: 2, MaxSegments: 8, MaxRows: 64})
	s.SetNow(periodBase)
	submitVersion(t, s, impl.VersionSpec{VersionID: "v1", StartDate: jan(1), EndDate: jan(10), Rows: rowsBetween(jan(1), jan(10))})
	submitVersion(t, s, impl.VersionSpec{VersionID: "v2", StartDate: jan(11), EndDate: jan(20), Rows: rowsBetween(jan(11), jan(20))})
	if _, err := s.SubmitVersion(impl.VersionSpec{VersionID: "v3", StartDate: jan(21), EndDate: jan(31), Rows: rowsBetween(jan(21), jan(31))}); !errors.Is(err, impl.ErrVersionLimit) {
		t.Fatalf("third version error = %v, want ErrVersionLimit", err)
	}
	if got := s.VersionCount(); got != 2 {
		t.Fatalf("version count = %d, want 2", got)
	}
}

func TestSliceFirstVersionCreatesCoverage(t *testing.T) {
	s := newPeriod(t)
	submitVersion(t, s, impl.VersionSpec{VersionID: "v1", StartDate: jan(1), EndDate: jan(31), Rows: rowsBetween(jan(1), jan(31))})
	segments := sliceVersion(t, s, "v1")

	if len(segments) != 1 {
		t.Fatalf("sliced segments = %d, want 1", len(segments))
	}
	segment := segments[0]
	if segment.VersionID != "v1" || segment.State != impl.SegmentStateActive {
		t.Fatalf("segment = %+v, want active v1", segment)
	}
	if segment.StartDate != jan(1) || segment.EndDate != jan(31) || segment.RowCount != 31 {
		t.Fatalf("segment range/count = %v..%v/%d, want Jan 1..31/31", segment.StartDate, segment.EndDate, segment.RowCount)
	}
	resolution, err := s.SegmentAt(jan(15))
	if err != nil {
		t.Fatalf("SegmentAt failed: %v", err)
	}
	if resolution.Segment.SegmentID != segment.SegmentID || resolution.Version.VersionID != "v1" {
		t.Fatalf("resolution = %+v, want the v1 segment", resolution)
	}
	if !resolution.QueryDate.Equal(jan(15)) {
		t.Fatalf("resolution query date = %v, want Jan 15", resolution.QueryDate)
	}
	if got := len(s.CoverageCalendar()); got != 1 {
		t.Fatalf("calendar length = %d, want 1", got)
	}
}

func TestSegmentAtOutsideCoverage(t *testing.T) {
	s := newPeriod(t)
	submitVersion(t, s, impl.VersionSpec{VersionID: "v1", StartDate: jan(1), EndDate: jan(31), Rows: rowsBetween(jan(1), jan(31))})
	sliceVersion(t, s, "v1")

	if _, err := s.SegmentAt(jan(1).AddDate(0, 0, -1)); !errors.Is(err, impl.ErrNoSegment) {
		t.Fatalf("date before coverage error = %v, want ErrNoSegment", err)
	}
	if _, err := s.SegmentAt(jan(31).AddDate(0, 0, 1)); !errors.Is(err, impl.ErrNoSegment) {
		t.Fatalf("date after coverage error = %v, want ErrNoSegment", err)
	}
}

func TestPartialOverlapReplacesOverlap(t *testing.T) {
	s := newPeriod(t)
	submitVersion(t, s, impl.VersionSpec{VersionID: "v1", StartDate: jan(1), EndDate: jan(31), Rows: rowsBetween(jan(1), jan(31))})
	sliceVersion(t, s, "v1")
	submitVersion(t, s, impl.VersionSpec{VersionID: "v2", StartDate: jan(10), EndDate: jan(20), Rows: rowsBetween(jan(10), jan(20))})
	sliceVersion(t, s, "v2")

	resolution, err := s.SegmentAt(jan(15))
	if err != nil {
		t.Fatalf("SegmentAt inside corrected range failed: %v", err)
	}
	if resolution.Segment.VersionID != "v2" || resolution.Segment.RowCount != 11 {
		t.Fatalf("corrected resolution = %+v, want v2 with 11 rows", resolution.Segment)
	}
	calendar := s.CoverageCalendar()
	if len(calendar) != 3 {
		t.Fatalf("calendar length = %d, want 3", len(calendar))
	}
	wantStarts := []time.Time{jan(1), jan(10), jan(21)}
	wantEnds := []time.Time{jan(9), jan(20), jan(31)}
	for i := range calendar {
		if !calendar[i].StartDate.Equal(wantStarts[i]) || !calendar[i].EndDate.Equal(wantEnds[i]) {
			t.Fatalf("calendar[%d] = %v..%v, want %v..%v", i, calendar[i].StartDate, calendar[i].EndDate, wantStarts[i], wantEnds[i])
		}
		if calendar[i].State != impl.SegmentStateActive {
			t.Fatalf("calendar[%d] state = %q, want active", i, calendar[i].State)
		}
	}
}

func TestOverlapAtLeadingEdge(t *testing.T) {
	s := newPeriod(t)
	submitVersion(t, s, impl.VersionSpec{VersionID: "v1", StartDate: jan(1), EndDate: jan(31), Rows: rowsBetween(jan(1), jan(31))})
	sliceVersion(t, s, "v1")
	submitVersion(t, s, impl.VersionSpec{VersionID: "v2", StartDate: jan(1), EndDate: jan(10), Rows: rowsBetween(jan(1), jan(10))})
	sliceVersion(t, s, "v2")

	resolution, err := s.SegmentAt(jan(5))
	if err != nil {
		t.Fatalf("SegmentAt leading edge failed: %v", err)
	}
	if resolution.Segment.VersionID != "v2" || resolution.Segment.RowCount != 10 {
		t.Fatalf("leading edge resolution = %+v, want v2 with 10 rows", resolution.Segment)
	}
	calendar := s.CoverageCalendar()
	if len(calendar) != 2 {
		t.Fatalf("calendar length = %d, want 2", len(calendar))
	}
	if !calendar[0].StartDate.Equal(jan(1)) || !calendar[0].EndDate.Equal(jan(10)) || calendar[0].VersionID != "v2" {
		t.Fatalf("calendar[0] = %+v, want Jan 1..10 v2", calendar[0])
	}
	if !calendar[1].StartDate.Equal(jan(11)) || !calendar[1].EndDate.Equal(jan(31)) || calendar[1].VersionID != "v1" {
		t.Fatalf("calendar[1] = %+v, want Jan 11..31 v1", calendar[1])
	}
}

func TestCalendarUniqueAndOrdered(t *testing.T) {
	s := newPeriod(t)
	submitVersion(t, s, impl.VersionSpec{VersionID: "v1", StartDate: jan(1), EndDate: jan(31), Rows: rowsBetween(jan(1), jan(31))})
	sliceVersion(t, s, "v1")
	submitVersion(t, s, impl.VersionSpec{VersionID: "v2", StartDate: jan(10), EndDate: jan(20), Rows: rowsBetween(jan(10), jan(20))})
	sliceVersion(t, s, "v2")
	submitVersion(t, s, impl.VersionSpec{VersionID: "v3", StartDate: feb(1), EndDate: feb(3), Rows: rowsBetween(feb(1), feb(3))})
	sliceVersion(t, s, "v3")

	calendar := s.CoverageCalendar()
	if len(calendar) != 4 {
		t.Fatalf("calendar length = %d, want 4", len(calendar))
	}
	wantVersions := []string{"v1", "v2", "v1", "v3"}
	wantStarts := []time.Time{jan(1), jan(10), jan(21), feb(1)}
	wantEnds := []time.Time{jan(9), jan(20), jan(31), feb(3)}
	for i := range calendar {
		if calendar[i].VersionID != wantVersions[i] {
			t.Fatalf("calendar[%d] version = %q, want %q", i, calendar[i].VersionID, wantVersions[i])
		}
		if !calendar[i].StartDate.Equal(wantStarts[i]) || !calendar[i].EndDate.Equal(wantEnds[i]) {
			t.Fatalf("calendar[%d] = %v..%v, want %v..%v", i, calendar[i].StartDate, calendar[i].EndDate, wantStarts[i], wantEnds[i])
		}
		if i > 0 {
			nextStart := calendar[i].StartDate
			previousEnd := calendar[i-1].EndDate
			if !nextStart.Equal(previousEnd.AddDate(0, 0, 1)) {
				t.Fatalf("calendar gap between %v and %v, want contiguous segments", previousEnd, nextStart)
			}
		}
	}
}

func TestSliceRequiresReceivedVersion(t *testing.T) {
	s := newPeriod(t)
	submitVersion(t, s, impl.VersionSpec{VersionID: "v1", StartDate: jan(1), EndDate: jan(10), Rows: rowsBetween(jan(1), jan(10))})
	sliceVersion(t, s, "v1")

	if _, err := s.SliceSegments("v1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("repeat SliceSegments error = %v, want ErrStateConflict", err)
	}
	if _, err := s.SliceSegments("v-missing"); !errors.Is(err, impl.ErrVersionNotFound) {
		t.Fatalf("unknown SliceSegments error = %v, want ErrVersionNotFound", err)
	}
	if got := len(s.CoverageCalendar()); got != 1 {
		t.Fatalf("calendar after rejected slices = %d, want 1", got)
	}
}

func TestLateVersionRejected(t *testing.T) {
	s := newPeriod(t)
	submitVersion(t, s, impl.VersionSpec{VersionID: "feb", StartDate: feb(1), EndDate: feb(28), Rows: rowsBetween(feb(1), feb(28))})
	sliceVersion(t, s, "feb")

	late := impl.VersionSpec{VersionID: "jan", StartDate: jan(1), EndDate: jan(31), Rows: rowsBetween(jan(1), jan(31))}
	if _, err := s.SubmitVersion(late); !errors.Is(err, impl.ErrLateVersion) {
		t.Fatalf("late version error = %v, want ErrLateVersion", err)
	}
	if got := s.VersionCount(); got != 1 {
		t.Fatalf("version count after late rejection = %d, want 1", got)
	}
	if _, err := s.SegmentAt(jan(15)); !errors.Is(err, impl.ErrNoSegment) {
		t.Fatalf("late range resolved: %v, want ErrNoSegment", err)
	}
	if _, err := s.SliceSegments("jan"); !errors.Is(err, impl.ErrVersionNotFound) {
		t.Fatalf("late version slice error = %v, want ErrVersionNotFound", err)
	}
}

func TestBackfillAccepted(t *testing.T) {
	s := newPeriod(t)
	submitVersion(t, s, impl.VersionSpec{VersionID: "feb", StartDate: feb(1), EndDate: feb(28), Rows: rowsBetween(feb(1), feb(28))})
	sliceVersion(t, s, "feb")

	backfill := submitVersion(t, s, impl.VersionSpec{
		VersionID: "jan", StartDate: jan(1), EndDate: jan(31), Rows: rowsBetween(jan(1), jan(31)), Backfill: true,
	})
	if !backfill.Backfill || backfill.State != impl.VersionStateReceived {
		t.Fatalf("backfill version = %+v, want received backfill", backfill)
	}
	sliceVersion(t, s, "jan")
	resolution, err := s.SegmentAt(jan(15))
	if err != nil {
		t.Fatalf("SegmentAt backfilled date failed: %v", err)
	}
	if resolution.Segment.VersionID != "jan" {
		t.Fatalf("backfilled resolution version = %q, want jan", resolution.Segment.VersionID)
	}
	calendar := s.CoverageCalendar()
	if len(calendar) != 2 || !calendar[0].StartDate.Equal(jan(1)) || !calendar[1].StartDate.Equal(feb(1)) {
		t.Fatalf("backfill calendar = %+v, want Jan then Feb", calendar)
	}
}

func TestSliceAcrossDisjointCoverage(t *testing.T) {
	s := newPeriod(t)
	submitVersion(t, s, impl.VersionSpec{VersionID: "v1", StartDate: jan(1), EndDate: jan(10), Rows: rowsBetween(jan(1), jan(10))})
	sliceVersion(t, s, "v1")
	submitVersion(t, s, impl.VersionSpec{VersionID: "v2", StartDate: jan(21), EndDate: jan(31), Rows: rowsBetween(jan(21), jan(31))})
	sliceVersion(t, s, "v2")
	submitVersion(t, s, impl.VersionSpec{VersionID: "v3", StartDate: jan(5), EndDate: jan(25), Rows: rowsBetween(jan(5), jan(25))})
	sliceVersion(t, s, "v3")

	calendar := s.CoverageCalendar()
	if len(calendar) != 3 {
		t.Fatalf("calendar length = %d, want 3", len(calendar))
	}
	if calendar[0].VersionID != "v1" || !calendar[0].EndDate.Equal(jan(4)) {
		t.Fatalf("calendar[0] = %+v, want v1 ending Jan 4", calendar[0])
	}
	if calendar[1].VersionID != "v3" || !calendar[1].StartDate.Equal(jan(5)) || !calendar[1].EndDate.Equal(jan(25)) {
		t.Fatalf("calendar[1] = %+v, want v3 Jan 5..25", calendar[1])
	}
	if calendar[2].VersionID != "v2" || !calendar[2].StartDate.Equal(jan(26)) {
		t.Fatalf("calendar[2] = %+v, want v2 starting Jan 26", calendar[2])
	}
	resolution, err := s.SegmentAt(jan(15))
	if err != nil {
		t.Fatalf("SegmentAt middle failed: %v", err)
	}
	if resolution.Segment.VersionID != "v3" || resolution.Segment.RowCount != 21 {
		t.Fatalf("middle resolution = %+v, want v3 with 21 rows", resolution.Segment)
	}
}

func TestSegmentLimitAtomic(t *testing.T) {
	s := impl.NewImportExportPeriodSupersession(impl.SupersessionConfig{MaxVersions: 8, MaxSegments: 3, MaxRows: 64})
	s.SetNow(periodBase)
	submitVersion(t, s, impl.VersionSpec{VersionID: "v1", StartDate: jan(1), EndDate: jan(31), Rows: rowsBetween(jan(1), jan(31))})
	sliceVersion(t, s, "v1")
	submitVersion(t, s, impl.VersionSpec{VersionID: "v2", StartDate: jan(10), EndDate: jan(20), Rows: rowsBetween(jan(10), jan(20))})
	sliceVersion(t, s, "v2")
	submitVersion(t, s, impl.VersionSpec{VersionID: "v3", StartDate: feb(1), EndDate: feb(2), Rows: rowsBetween(feb(1), feb(2))})

	if _, err := s.SliceSegments("v3"); !errors.Is(err, impl.ErrSegmentLimit) {
		t.Fatalf("segment limit slice error = %v, want ErrSegmentLimit", err)
	}
	calendar := s.CoverageCalendar()
	if len(calendar) != 3 {
		t.Fatalf("calendar after rejected slice = %d, want 3", len(calendar))
	}
	wantStarts := []time.Time{jan(1), jan(10), jan(21)}
	for i := range calendar {
		if !calendar[i].StartDate.Equal(wantStarts[i]) {
			t.Fatalf("calendar[%d] start = %v, want %v kept unchanged", i, calendar[i].StartDate, wantStarts[i])
		}
	}
	resolution, err := s.SegmentAt(jan(15))
	if err != nil {
		t.Fatalf("SegmentAt after rejected slice failed: %v", err)
	}
	if resolution.Segment.VersionID != "v2" {
		t.Fatalf("mid-range version after rejected slice = %q, want v2", resolution.Segment.VersionID)
	}
}

func TestSegmentsIncludeSupersededCalendarDoesNot(t *testing.T) {
	s := newPeriod(t)
	submitVersion(t, s, impl.VersionSpec{VersionID: "v1", StartDate: jan(1), EndDate: jan(31), Rows: rowsBetween(jan(1), jan(31))})
	sliceVersion(t, s, "v1")
	submitVersion(t, s, impl.VersionSpec{VersionID: "v2", StartDate: jan(10), EndDate: jan(20), Rows: rowsBetween(jan(10), jan(20))})
	sliceVersion(t, s, "v2")

	all := s.Segments()
	if len(all) != 4 {
		t.Fatalf("all segments = %d, want 4 including the superseded one", len(all))
	}
	active := 0
	superseded := 0
	for _, segment := range all {
		switch segment.State {
		case impl.SegmentStateActive:
			active++
		case impl.SegmentStateSuperseded:
			superseded++
			if segment.VersionID != "v1" || !segment.StartDate.Equal(jan(1)) || !segment.EndDate.Equal(jan(31)) {
				t.Fatalf("superseded segment = %+v, want original v1 range", segment)
			}
		default:
			t.Fatalf("segment state = %q, want active or superseded", segment.State)
		}
	}
	if active != 3 || superseded != 1 {
		t.Fatalf("segment states = %d active/%d superseded, want 3/1", active, superseded)
	}
	calendar := s.CoverageCalendar()
	if len(calendar) != 3 {
		t.Fatalf("calendar length = %d, want 3", len(calendar))
	}
	for _, segment := range calendar {
		if segment.State != impl.SegmentStateActive {
			t.Fatalf("calendar segment state = %q, want active only", segment.State)
		}
	}
	resolution, err := s.SegmentAt(jan(15))
	if err != nil {
		t.Fatalf("SegmentAt failed: %v", err)
	}
	if resolution.Segment.VersionID != "v2" || resolution.Segment.State != impl.SegmentStateActive {
		t.Fatalf("resolution = %+v, want active v2", resolution.Segment)
	}
}

func TestSnapshotRestoreCoverage(t *testing.T) {
	s := newPeriod(t)
	submitVersion(t, s, impl.VersionSpec{VersionID: "v1", StartDate: jan(1), EndDate: jan(31), Rows: rowsBetween(jan(1), jan(31))})
	sliceVersion(t, s, "v1")
	submitVersion(t, s, impl.VersionSpec{VersionID: "v2", StartDate: jan(10), EndDate: jan(20), Rows: rowsBetween(jan(10), jan(20))})
	sliceVersion(t, s, "v2")

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned empty payload")
	}

	restored := newPeriod(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	resolution, err := restored.SegmentAt(jan(15))
	if err != nil {
		t.Fatalf("restored SegmentAt failed: %v", err)
	}
	if resolution.Segment.VersionID != "v2" {
		t.Fatalf("restored mid-range version = %q, want v2", resolution.Segment.VersionID)
	}
	if got := len(restored.CoverageCalendar()); got != 3 {
		t.Fatalf("restored calendar length = %d, want 3", got)
	}
	submitVersion(t, restored, impl.VersionSpec{VersionID: "v3", StartDate: feb(1), EndDate: feb(3), Rows: rowsBetween(feb(1), feb(3))})
	sliceVersion(t, restored, "v3")
	resolution, err = restored.SegmentAt(feb(2))
	if err != nil {
		t.Fatalf("restored SegmentAt after new import failed: %v", err)
	}
	if resolution.Segment.VersionID != "v3" {
		t.Fatalf("new import version = %q, want v3", resolution.Segment.VersionID)
	}
	if got := len(restored.CoverageCalendar()); got != 4 {
		t.Fatalf("calendar after new import = %d, want 4", got)
	}

	if err := restored.Restore([]byte(`{"versions":[`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	resolution, err = restored.SegmentAt(feb(2))
	if err != nil {
		t.Fatalf("SegmentAt after malformed restore failed: %v", err)
	}
	if resolution.Segment.VersionID != "v3" {
		t.Fatalf("version after malformed restore = %q, want v3 kept", resolution.Segment.VersionID)
	}
	if got := len(restored.CoverageCalendar()); got != 4 {
		t.Fatalf("calendar after malformed restore = %d, want 4 kept", got)
	}
}

func TestConcurrentOverlappingSlices(t *testing.T) {
	s := newPeriod(t)
	submitVersion(t, s, impl.VersionSpec{VersionID: "v1", StartDate: jan(1), EndDate: jan(20), Rows: rowsBetween(jan(1), jan(20))})
	submitVersion(t, s, impl.VersionSpec{VersionID: "v2", StartDate: jan(10), EndDate: jan(20), Rows: rowsBetween(jan(10), jan(20))})

	errs := make([]error, 2)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i, versionID := range []string{"v1", "v2"} {
		wg.Add(1)
		go func(i int, versionID string) {
			defer wg.Done()
			<-start
			_, errs[i] = s.SliceSegments(versionID)
		}(i, versionID)
	}
	close(start)
	wg.Wait()
	for i := range errs {
		if errs[i] != nil {
			t.Fatalf("concurrent SliceSegments[%d] error = %v", i, errs[i])
		}
	}

	calendar := s.CoverageCalendar()
	if len(calendar) != 2 {
		t.Fatalf("calendar length = %d, want 2", len(calendar))
	}
	wantStarts := []time.Time{jan(1), jan(10)}
	wantEnds := []time.Time{jan(9), jan(20)}
	for i := range calendar {
		if !calendar[i].StartDate.Equal(wantStarts[i]) || !calendar[i].EndDate.Equal(wantEnds[i]) {
			t.Fatalf("calendar[%d] = %v..%v, want %v..%v", i, calendar[i].StartDate, calendar[i].EndDate, wantStarts[i], wantEnds[i])
		}
		if calendar[i].State != impl.SegmentStateActive {
			t.Fatalf("calendar[%d] state = %q, want active", i, calendar[i].State)
		}
	}
	head, err := s.SegmentAt(jan(5))
	if err != nil {
		t.Fatalf("SegmentAt head failed: %v", err)
	}
	if head.Segment.VersionID != "v1" {
		t.Fatalf("head version = %q, want v1", head.Segment.VersionID)
	}
	if got := len(s.Segments()); got != 3 {
		t.Fatalf("all segments = %d, want 3 including the superseded segment", got)
	}
}
