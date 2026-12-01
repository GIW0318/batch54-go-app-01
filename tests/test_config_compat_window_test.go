package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-config-09"
)

var compatBaseTime = time.Date(2026, 9, 9, 8, 0, 0, 0, time.UTC)

func newCompatTestWindow(cfg impl.CompatConfig) *impl.ConfigCompatWindow {
	if cfg.MaxActiveVersions == 0 {
		cfg.MaxActiveVersions = 4
	}
	if cfg.MaxWindowDuration == 0 {
		cfg.MaxWindowDuration = 48 * time.Hour
	}
	if cfg.Cooldown == 0 {
		cfg.Cooldown = 5 * time.Minute
	}
	window := impl.NewConfigCompatWindow(cfg)
	window.SetNow(compatBaseTime)
	return window
}

func mustOpenCompatWindow(t *testing.T, window *impl.ConfigCompatWindow, changeID string) impl.CompatWindow {
	t.Helper()
	opened, err := window.OpenWindow(changeID)
	if err != nil {
		t.Fatalf("OpenWindow(%q) failed: %v", changeID, err)
	}
	return opened
}

func mustRegisterCompatVersion(t *testing.T, window *impl.ConfigCompatWindow, version string, keys []string, legacy bool) impl.VersionRecord {
	t.Helper()
	record, err := window.RegisterVersion(version, keys, legacy)
	if err != nil {
		t.Fatalf("RegisterVersion(%q) failed: %v", version, err)
	}
	return record
}

func mustReportCompatInstances(t *testing.T, window *impl.ConfigCompatWindow, version string, count int) {
	t.Helper()
	if _, err := window.ReportInstances(version, count); err != nil {
		t.Fatalf("ReportInstances(%q,%d) failed: %v", version, count, err)
	}
}

func mustApplyCompatTighten(t *testing.T, window *impl.ConfigCompatWindow) impl.TightenResult {
	t.Helper()
	result, err := window.ApplyTighten()
	if err != nil {
		t.Fatalf("ApplyTighten failed: %v", err)
	}
	return result
}

func mustCompatStatus(t *testing.T, window *impl.ConfigCompatWindow) impl.CompatWindow {
	t.Helper()
	status, err := window.Status()
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	return status
}

func TestOpenWindowStartsOpen(t *testing.T) {
	window := newCompatTestWindow(impl.CompatConfig{})

	if _, err := window.Status(); !errors.Is(err, impl.ErrNoWindow) {
		t.Fatalf("Status before open error = %v, want ErrNoWindow", err)
	}
	if _, err := window.CanTighten(); !errors.Is(err, impl.ErrNoWindow) {
		t.Fatalf("CanTighten before open error = %v, want ErrNoWindow", err)
	}
	if _, err := window.OpenWindow("   "); !errors.Is(err, impl.ErrInvalidChange) {
		t.Fatalf("blank change id error = %v, want ErrInvalidChange", err)
	}
	opened := mustOpenCompatWindow(t, window, "change-1")
	if opened.State != impl.WindowStateOpen || opened.ChangeID != "change-1" {
		t.Fatalf("opened window = %+v, want open change-1", opened)
	}
	if !opened.OpenedAt.Equal(compatBaseTime) || !opened.ClosedAt.IsZero() {
		t.Fatalf("opened window times = %v/%v, want opened at base time", opened.OpenedAt, opened.ClosedAt)
	}
	if _, err := window.OpenWindow("change-2"); !errors.Is(err, impl.ErrWindowState) {
		t.Fatalf("second open error = %v, want ErrWindowState", err)
	}
}

func TestRegisterVersionLimitsAndDuplicates(t *testing.T) {
	window := newCompatTestWindow(impl.CompatConfig{MaxActiveVersions: 2})
	mustOpenCompatWindow(t, window, "change-1")

	if _, err := window.RegisterVersion("  ", []string{"a"}, false); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("blank version error = %v, want ErrInvalidVersion", err)
	}
	if _, err := window.RegisterVersion("n0", []string{"a", "   "}, false); !errors.Is(err, impl.ErrInvalidKeys) {
		t.Fatalf("blank key error = %v, want ErrInvalidKeys", err)
	}
	legacy := mustRegisterCompatVersion(t, window, "v1", []string{"a"}, true)
	if !legacy.Legacy || len(legacy.ReadableKeys) != 1 || legacy.Instances != 0 {
		t.Fatalf("legacy record = %+v, want legacy with key a and zero instances", legacy)
	}
	if _, err := window.RegisterVersion("v1", []string{"a"}, true); !errors.Is(err, impl.ErrVersionExists) {
		t.Fatalf("duplicate version error = %v, want ErrVersionExists", err)
	}
	newRecord := mustRegisterCompatVersion(t, window, "n1", []string{"z", "a", "a"}, false)
	if len(newRecord.ReadableKeys) != 2 || newRecord.ReadableKeys[0] != "a" || newRecord.ReadableKeys[1] != "z" {
		t.Fatalf("new record keys = %v, want sorted unique [a z]", newRecord.ReadableKeys)
	}
	if _, err := window.RegisterVersion("n2", []string{"a"}, false); !errors.Is(err, impl.ErrVersionLimit) {
		t.Fatalf("third version error = %v, want ErrVersionLimit", err)
	}
	if _, err := window.RegisterVersion("n3", []string{"a", " "}, false); !errors.Is(err, impl.ErrVersionLimit) {
		t.Fatalf("version beyond active limit error = %v, want ErrVersionLimit", err)
	}
}

func TestLegacyInstancesBlockTighten(t *testing.T) {
	window := newCompatTestWindow(impl.CompatConfig{})
	mustOpenCompatWindow(t, window, "change-1")
	mustRegisterCompatVersion(t, window, "legacy-1", []string{"a", "b"}, true)
	mustRegisterCompatVersion(t, window, "new-1", []string{"a"}, false)
	mustReportCompatInstances(t, window, "legacy-1", 1)

	can, err := window.CanTighten()
	if err != nil {
		t.Fatalf("CanTighten failed: %v", err)
	}
	if can {
		t.Fatal("CanTighten with live legacy instance = true, want false")
	}
	if _, err := window.ApplyTighten(); !errors.Is(err, impl.ErrLegacyInstances) {
		t.Fatalf("tighten with live legacy instance error = %v, want ErrLegacyInstances", err)
	}
	if status := mustCompatStatus(t, window); status.LegacyLive != 1 || status.State != impl.WindowStateOpen {
		t.Fatalf("status = %+v, want legacy live 1 in open state", status)
	}
}

func TestCooldownBlocksTighten(t *testing.T) {
	window := newCompatTestWindow(impl.CompatConfig{Cooldown: 5 * time.Minute})
	mustOpenCompatWindow(t, window, "change-1")
	mustRegisterCompatVersion(t, window, "legacy-1", []string{"a"}, true)
	mustRegisterCompatVersion(t, window, "new-1", []string{"a"}, false)
	mustReportCompatInstances(t, window, "legacy-1", 1)
	mustReportCompatInstances(t, window, "legacy-1", 0)

	if can, err := window.CanTighten(); err != nil || can {
		t.Fatalf("CanTighten at cooldown start = %v,%v want false", can, err)
	}
	window.SetNow(compatBaseTime.Add(5*time.Minute - time.Second))
	if can, err := window.CanTighten(); err != nil || can {
		t.Fatalf("CanTighten before cooldown ends = %v,%v want false", can, err)
	}
	if _, err := window.ApplyTighten(); !errors.Is(err, impl.ErrCooldownActive) {
		t.Fatalf("tighten before cooldown ends error = %v, want ErrCooldownActive", err)
	}
	window.SetNow(compatBaseTime.Add(5 * time.Minute))
	if can, err := window.CanTighten(); err != nil || !can {
		t.Fatalf("CanTighten at cooldown end = %v,%v want true", can, err)
	}
}

func TestApplyTightenComputesRemovableKeys(t *testing.T) {
	window := newCompatTestWindow(impl.CompatConfig{})
	mustOpenCompatWindow(t, window, "change-1")
	mustRegisterCompatVersion(t, window, "legacy-1", []string{"a", "b", "c"}, true)
	mustRegisterCompatVersion(t, window, "new-1", []string{"a", "b"}, false)
	mustRegisterCompatVersion(t, window, "new-2", []string{"b", "c"}, false)
	mustReportCompatInstances(t, window, "legacy-1", 0)
	window.SetNow(compatBaseTime.Add(5 * time.Minute))

	result := mustApplyCompatTighten(t, window)
	if len(result.RemovableKeys) != 2 || result.RemovableKeys[0] != "a" || result.RemovableKeys[1] != "c" {
		t.Fatalf("removable keys = %v, want [a c]", result.RemovableKeys)
	}
	if len(result.RetainedKeys) != 1 || result.RetainedKeys[0] != "b" {
		t.Fatalf("retained keys = %v, want [b]", result.RetainedKeys)
	}
	if result.State != impl.WindowStateTightenable {
		t.Fatalf("tighten state = %q, want %q", result.State, impl.WindowStateTightenable)
	}
	status := mustCompatStatus(t, window)
	if status.State != impl.WindowStateTightenable || len(status.RemovableKeys) != 2 || status.RemovableKeys[0] != "a" {
		t.Fatalf("status after tighten = %+v, want tightenable with [a c]", status)
	}
	if can, err := window.CanTighten(); err != nil || !can {
		t.Fatalf("CanTighten after tighten = %v,%v want true", can, err)
	}
}

func TestTightenRequiresNewVersion(t *testing.T) {
	window := newCompatTestWindow(impl.CompatConfig{})
	mustOpenCompatWindow(t, window, "change-1")
	mustRegisterCompatVersion(t, window, "legacy-1", []string{"a"}, true)
	mustReportCompatInstances(t, window, "legacy-1", 0)
	window.SetNow(compatBaseTime.Add(5 * time.Minute))

	if can, err := window.CanTighten(); err != nil || can {
		t.Fatalf("CanTighten without new version = %v,%v want false", can, err)
	}
	if _, err := window.ApplyTighten(); !errors.Is(err, impl.ErrNoNewVersion) {
		t.Fatalf("tighten without new version error = %v, want ErrNoNewVersion", err)
	}
}

func TestTightenableRevertsOnLegacyInstance(t *testing.T) {
	window := newCompatTestWindow(impl.CompatConfig{})
	mustOpenCompatWindow(t, window, "change-1")
	mustRegisterCompatVersion(t, window, "legacy-1", []string{"a"}, true)
	mustRegisterCompatVersion(t, window, "new-1", []string{"a"}, false)
	mustReportCompatInstances(t, window, "legacy-1", 0)
	window.SetNow(compatBaseTime.Add(5 * time.Minute))
	mustApplyCompatTighten(t, window)
	if status := mustCompatStatus(t, window); status.State != impl.WindowStateTightenable {
		t.Fatalf("state before legacy restart = %q, want tightenable", status.State)
	}

	mustReportCompatInstances(t, window, "legacy-1", 2)
	status := mustCompatStatus(t, window)
	if status.State != impl.WindowStateOpen {
		t.Fatalf("state after legacy restart = %q, want open", status.State)
	}
	if status.LegacyLive != 2 {
		t.Fatalf("legacy live after restart = %d, want 2", status.LegacyLive)
	}
	if can, err := window.CanTighten(); err != nil || can {
		t.Fatalf("CanTighten after legacy restart = %v,%v want false", can, err)
	}
}

func TestCloseRequiresTightenable(t *testing.T) {
	window := newCompatTestWindow(impl.CompatConfig{})
	mustOpenCompatWindow(t, window, "change-1")
	mustRegisterCompatVersion(t, window, "legacy-1", []string{"a"}, true)
	mustRegisterCompatVersion(t, window, "new-1", []string{"a"}, false)

	if _, err := window.CloseWindow(); !errors.Is(err, impl.ErrWindowState) {
		t.Fatalf("close while open error = %v, want ErrWindowState", err)
	}
	mustReportCompatInstances(t, window, "legacy-1", 0)
	window.SetNow(compatBaseTime.Add(5 * time.Minute))
	mustApplyCompatTighten(t, window)
	window.SetNow(compatBaseTime.Add(6 * time.Minute))
	closed, err := window.CloseWindow()
	if err != nil {
		t.Fatalf("CloseWindow failed: %v", err)
	}
	if closed.State != impl.WindowStateClosed || !closed.ClosedAt.Equal(compatBaseTime.Add(6*time.Minute)) {
		t.Fatalf("closed window = %+v, want closed at +6m", closed)
	}
	if _, err := window.CloseWindow(); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("second close error = %v, want ErrWindowClosed", err)
	}
}

func TestClosedRejectsRegistrationAndReopen(t *testing.T) {
	window := newCompatTestWindow(impl.CompatConfig{})
	mustOpenCompatWindow(t, window, "change-1")
	mustRegisterCompatVersion(t, window, "legacy-1", []string{"a"}, true)
	mustRegisterCompatVersion(t, window, "new-1", []string{"a"}, false)
	mustReportCompatInstances(t, window, "legacy-1", 0)
	window.SetNow(compatBaseTime.Add(5 * time.Minute))
	mustApplyCompatTighten(t, window)
	if _, err := window.CloseWindow(); err != nil {
		t.Fatalf("CloseWindow failed: %v", err)
	}

	if _, err := window.RegisterVersion("legacy-2", []string{"a"}, true); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("legacy registration after close error = %v, want ErrWindowClosed", err)
	}
	if _, err := window.RegisterVersion("new-2", []string{"a"}, false); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("new version registration after close error = %v, want ErrWindowClosed", err)
	}
	if _, err := window.OpenWindow("change-2"); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("reopen after close error = %v, want ErrWindowClosed", err)
	}
	if status := mustCompatStatus(t, window); status.State != impl.WindowStateClosed {
		t.Fatalf("state after refused reopen = %q, want closed", status.State)
	}
}

func TestClosedRejectsLegacyRead(t *testing.T) {
	window := newCompatTestWindow(impl.CompatConfig{})
	mustOpenCompatWindow(t, window, "change-1")
	mustRegisterCompatVersion(t, window, "legacy-1", []string{"a"}, true)
	mustRegisterCompatVersion(t, window, "new-1", []string{"a", "b"}, false)
	mustReportCompatInstances(t, window, "legacy-1", 0)
	window.SetNow(compatBaseTime.Add(5 * time.Minute))
	mustApplyCompatTighten(t, window)
	if _, err := window.CloseWindow(); err != nil {
		t.Fatalf("CloseWindow failed: %v", err)
	}

	if _, err := window.CheckRead("legacy-1", "a"); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("legacy read after close error = %v, want ErrWindowClosed", err)
	}
	readable, err := window.CheckRead("new-1", "a")
	if err != nil || !readable {
		t.Fatalf("new version read a = %v,%v want true", readable, err)
	}
	readable, err = window.CheckRead("new-1", "zz")
	if err != nil || readable {
		t.Fatalf("new version read zz = %v,%v want false", readable, err)
	}
	if _, err := window.CheckRead("missing", "a"); !errors.Is(err, impl.ErrVersionNotFound) {
		t.Fatalf("unknown version read error = %v, want ErrVersionNotFound", err)
	}
}

func TestKeysIntersection(t *testing.T) {
	window := newCompatTestWindow(impl.CompatConfig{})
	if _, err := window.Keys(); !errors.Is(err, impl.ErrNoWindow) {
		t.Fatalf("Keys before open error = %v, want ErrNoWindow", err)
	}
	mustOpenCompatWindow(t, window, "change-1")
	mustRegisterCompatVersion(t, window, "legacy-1", []string{"a", "b", "c"}, true)
	mustRegisterCompatVersion(t, window, "new-1", []string{"a", "c"}, false)
	mustRegisterCompatVersion(t, window, "new-2", []string{"b", "c"}, false)

	keys, err := window.Keys()
	if err != nil {
		t.Fatalf("Keys failed: %v", err)
	}
	if len(keys) != 1 || keys[0] != "c" {
		t.Fatalf("keys = %v, want [c]", keys)
	}
}

func TestReportInstancesValidation(t *testing.T) {
	window := newCompatTestWindow(impl.CompatConfig{})
	mustOpenCompatWindow(t, window, "change-1")
	mustRegisterCompatVersion(t, window, "legacy-1", []string{"a"}, true)
	mustRegisterCompatVersion(t, window, "legacy-2", []string{"b"}, true)

	if _, err := window.ReportInstances("legacy-1", -1); !errors.Is(err, impl.ErrInvalidCount) {
		t.Fatalf("negative instance count error = %v, want ErrInvalidCount", err)
	}
	if _, err := window.ReportInstances("missing", 1); !errors.Is(err, impl.ErrVersionNotFound) {
		t.Fatalf("unknown version report error = %v, want ErrVersionNotFound", err)
	}
	mustReportCompatInstances(t, window, "legacy-1", 3)
	mustReportCompatInstances(t, window, "legacy-2", 2)
	status := mustCompatStatus(t, window)
	if status.LegacyLive != 5 {
		t.Fatalf("legacy live = %d, want 5", status.LegacyLive)
	}
	if len(status.Versions) != 2 || status.Versions[0].Version != "legacy-1" || status.Versions[0].Instances != 3 {
		t.Fatalf("status versions = %+v, want legacy-1 with 3 instances first", status.Versions)
	}
}

func TestCanTightenRequiresAllLegacyZero(t *testing.T) {
	window := newCompatTestWindow(impl.CompatConfig{Cooldown: 2 * time.Minute})
	mustOpenCompatWindow(t, window, "change-1")
	mustRegisterCompatVersion(t, window, "legacy-1", []string{"a"}, true)
	mustRegisterCompatVersion(t, window, "legacy-2", []string{"b"}, true)
	mustRegisterCompatVersion(t, window, "new-1", []string{"a", "b"}, false)

	mustReportCompatInstances(t, window, "legacy-1", 1)
	mustReportCompatInstances(t, window, "legacy-2", 0)
	if can, err := window.CanTighten(); err != nil || can {
		t.Fatalf("CanTighten with one legacy alive = %v,%v want false", can, err)
	}
	mustReportCompatInstances(t, window, "legacy-1", 0)
	if can, err := window.CanTighten(); err != nil || can {
		t.Fatalf("CanTighten at cooldown start = %v,%v want false", can, err)
	}
	window.SetNow(compatBaseTime.Add(2 * time.Minute))
	if can, err := window.CanTighten(); err != nil || !can {
		t.Fatalf("CanTighten after cooldown = %v,%v want true", can, err)
	}
}

func TestSnapshotRestoreKeepsWindowState(t *testing.T) {
	window := newCompatTestWindow(impl.CompatConfig{})
	mustOpenCompatWindow(t, window, "change-1")
	mustRegisterCompatVersion(t, window, "legacy-1", []string{"a", "b"}, true)
	mustRegisterCompatVersion(t, window, "new-1", []string{"b"}, false)
	mustReportCompatInstances(t, window, "legacy-1", 0)
	window.SetNow(compatBaseTime.Add(5 * time.Minute))
	mustApplyCompatTighten(t, window)

	data, err := window.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCompatTestWindow(impl.CompatConfig{})
	restored.SetNow(compatBaseTime.Add(10 * time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	status := mustCompatStatus(t, restored)
	if status.State != impl.WindowStateTightenable || status.ChangeID != "change-1" {
		t.Fatalf("restored status = %+v, want tightenable change-1", status)
	}
	if len(status.RemovableKeys) != 1 || status.RemovableKeys[0] != "a" {
		t.Fatalf("restored removable keys = %v, want [a]", status.RemovableKeys)
	}
	if len(status.Versions) != 2 || status.LegacyLive != 0 {
		t.Fatalf("restored versions = %+v, want two versions with no legacy live", status.Versions)
	}
	closed, err := restored.CloseWindow()
	if err != nil {
		t.Fatalf("restored CloseWindow failed: %v", err)
	}
	if closed.State != impl.WindowStateClosed {
		t.Fatalf("restored close state = %q, want closed", closed.State)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	window := newCompatTestWindow(impl.CompatConfig{})
	mustOpenCompatWindow(t, window, "change-1")
	mustRegisterCompatVersion(t, window, "legacy-1", []string{"a"}, true)

	if err := window.Restore([]byte(`{"window":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("restore malformed error = %v, want ErrBadSnapshot", err)
	}
	status := mustCompatStatus(t, window)
	if status.State != impl.WindowStateOpen || status.ChangeID != "change-1" {
		t.Fatalf("status after malformed restore = %+v, want open change-1", status)
	}
	if len(status.Versions) != 1 || status.Versions[0].Version != "legacy-1" {
		t.Fatalf("versions after malformed restore = %+v, want legacy-1", status.Versions)
	}
}
