package task

import (
	"errors"
	"strings"
	"testing"
	"time"

	impl "gsb/batch54-go-app-file-06"
)

var rightsBaseTime = time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)

func newRightsLedger() *impl.FileRightsWindow {
	return impl.NewFileRightsWindow(impl.RightsConfig{
		MaxWindowsPerAsset: 4,
		MaxWindowSpan:      48 * time.Hour,
		MaxReasonLength:    200,
		MaxDerivedPerAsset: 20,
	})
}

func createRightsWindow(t *testing.T, ledger *impl.FileRightsWindow, assetID string, start, end time.Time) impl.RightsWindow {
	t.Helper()
	window, err := ledger.CreateWindow(assetID, start, end)
	if err != nil {
		t.Fatalf("CreateWindow(%q) failed: %v", assetID, err)
	}
	return window
}

func rightsAt(t *testing.T, ledger *impl.FileRightsWindow, assetID string, at time.Time) impl.Distribution {
	t.Helper()
	distribution, err := ledger.Distributable(assetID, at)
	if err != nil {
		t.Fatalf("Distributable(%q,%v) failed: %v", assetID, at, err)
	}
	return distribution
}

func TestWindowStateAcrossTime(t *testing.T) {
	ledger := newRightsLedger()
	ledger.SetNow(rightsBaseTime)
	start := rightsBaseTime.Add(10 * time.Hour)
	end := rightsBaseTime.Add(14 * time.Hour)
	window := createRightsWindow(t, ledger, "asset-a", start, end)
	if window.Version != 1 {
		t.Fatalf("first window version = %d, want 1", window.Version)
	}
	if got := len(ledger.Versions("asset-a")); got != 1 {
		t.Fatalf("version count = %d, want 1", got)
	}

	before := rightsAt(t, ledger, "asset-a", rightsBaseTime.Add(9*time.Hour))
	if before.Distributable || before.State != impl.AssetScheduled || before.Reason != impl.ReasonNotStarted {
		t.Fatalf("before window = %+v, want scheduled not_started", before)
	}
	during := rightsAt(t, ledger, "asset-a", rightsBaseTime.Add(11*time.Hour))
	if !during.Distributable || during.State != impl.AssetLive || during.WindowVersion != 1 {
		t.Fatalf("during window = %+v, want live version 1", during)
	}
	after := rightsAt(t, ledger, "asset-a", rightsBaseTime.Add(15*time.Hour))
	if after.Distributable || after.State != impl.AssetExpired || after.Reason != impl.ReasonExpired {
		t.Fatalf("after window = %+v, want expired", after)
	}
}

func TestCreateWindowRejectsInvalidSpan(t *testing.T) {
	ledger := newRightsLedger()
	ledger.SetNow(rightsBaseTime)
	start := rightsBaseTime.Add(10 * time.Hour)
	if _, err := ledger.CreateWindow("asset-a", start, start); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("zero span error = %v, want ErrInvalidWindow", err)
	}
	if _, err := ledger.CreateWindow("asset-a", start, start.Add(49*time.Hour)); !errors.Is(err, impl.ErrWindowTooLong) {
		t.Fatalf("oversized span error = %v, want ErrWindowTooLong", err)
	}
	if _, err := ledger.CreateWindow("   ", start, start.Add(time.Hour)); !errors.Is(err, impl.ErrInvalidAssetID) {
		t.Fatalf("blank asset error = %v, want ErrInvalidAssetID", err)
	}
}

func TestOverlappingWindowRejected(t *testing.T) {
	ledger := newRightsLedger()
	ledger.SetNow(rightsBaseTime)
	start := rightsBaseTime.Add(10 * time.Hour)
	end := rightsBaseTime.Add(14 * time.Hour)
	createRightsWindow(t, ledger, "asset-a", start, end)

	if _, err := ledger.CreateWindow("asset-a", rightsBaseTime.Add(13*time.Hour), rightsBaseTime.Add(16*time.Hour)); !errors.Is(err, impl.ErrWindowOverlap) {
		t.Fatalf("overlapping window error = %v, want ErrWindowOverlap", err)
	}
	versions := ledger.Versions("asset-a")
	if len(versions) != 1 {
		t.Fatalf("version count after rejected overlap = %d, want 1", len(versions))
	}
	if !versions[0].End.Equal(end) {
		t.Fatalf("first window end = %v, want %v", versions[0].End, end)
	}
}

func TestExtendWindowCreatesVersion(t *testing.T) {
	ledger := newRightsLedger()
	ledger.SetNow(rightsBaseTime)
	start := rightsBaseTime.Add(10 * time.Hour)
	createRightsWindow(t, ledger, "asset-a", start, rightsBaseTime.Add(12*time.Hour))

	extended, err := ledger.ExtendWindow("asset-a", rightsBaseTime.Add(16*time.Hour))
	if err != nil {
		t.Fatalf("ExtendWindow failed: %v", err)
	}
	if extended.Version != 2 {
		t.Fatalf("extended version = %d, want 2", extended.Version)
	}
	if got := len(ledger.Versions("asset-a")); got != 2 {
		t.Fatalf("version count = %d, want 2", got)
	}
	during := rightsAt(t, ledger, "asset-a", rightsBaseTime.Add(13*time.Hour))
	if !during.Distributable || during.WindowVersion != 2 {
		t.Fatalf("distribution inside extended window = %+v, want live version 2", during)
	}
	after := rightsAt(t, ledger, "asset-a", rightsBaseTime.Add(17*time.Hour))
	if after.Distributable || after.State != impl.AssetExpired {
		t.Fatalf("distribution after extended window = %+v, want expired", after)
	}
}

func TestExtendExpiredWindowRevives(t *testing.T) {
	ledger := newRightsLedger()
	ledger.SetNow(rightsBaseTime)
	createRightsWindow(t, ledger, "asset-a", rightsBaseTime.Add(-10*time.Hour), rightsBaseTime.Add(-2*time.Hour))

	expired := rightsAt(t, ledger, "asset-a", rightsBaseTime)
	if expired.Distributable || expired.State != impl.AssetExpired {
		t.Fatalf("initial distribution = %+v, want expired", expired)
	}
	if _, err := ledger.ExtendWindow("asset-a", rightsBaseTime.Add(2*time.Hour)); err != nil {
		t.Fatalf("ExtendWindow(expired) failed: %v", err)
	}
	live := rightsAt(t, ledger, "asset-a", rightsBaseTime.Add(time.Hour))
	if !live.Distributable || live.State != impl.AssetLive || live.WindowVersion != 2 {
		t.Fatalf("distribution after revival = %+v, want live version 2", live)
	}
}

func TestExtendTakenDownRejected(t *testing.T) {
	ledger := newRightsLedger()
	ledger.SetNow(rightsBaseTime)
	createRightsWindow(t, ledger, "asset-a", rightsBaseTime.Add(-time.Hour), rightsBaseTime.Add(time.Hour))
	if _, err := ledger.Takedown("asset-a", "contract_ended"); err != nil {
		t.Fatalf("Takedown failed: %v", err)
	}
	if _, err := ledger.ExtendWindow("asset-a", rightsBaseTime.Add(3*time.Hour)); !errors.Is(err, impl.ErrAssetTakenDown) {
		t.Fatalf("ExtendWindow(taken down) error = %v, want ErrAssetTakenDown", err)
	}
	if got := len(ledger.Versions("asset-a")); got != 1 {
		t.Fatalf("version count after rejected extension = %d, want 1", got)
	}
}

func TestTakedownIsIrreversible(t *testing.T) {
	ledger := newRightsLedger()
	ledger.SetNow(rightsBaseTime)
	createRightsWindow(t, ledger, "asset-a", rightsBaseTime.Add(-time.Hour), rightsBaseTime.Add(5*time.Hour))
	asset, err := ledger.Takedown("asset-a", "rights_holder_request")
	if err != nil {
		t.Fatalf("Takedown failed: %v", err)
	}
	if asset.State != impl.AssetTakenDown || asset.TakedownReason != "rights_holder_request" {
		t.Fatalf("asset after takedown = %+v", asset)
	}
	distribution := rightsAt(t, ledger, "asset-a", rightsBaseTime.Add(time.Hour))
	if distribution.Distributable || distribution.State != impl.AssetTakenDown || distribution.Reason != impl.ReasonTakenDown {
		t.Fatalf("distribution after takedown = %+v, want taken_down", distribution)
	}
	if _, err := ledger.CreateWindow("asset-a", rightsBaseTime.Add(24*time.Hour), rightsBaseTime.Add(26*time.Hour)); !errors.Is(err, impl.ErrAssetTakenDown) {
		t.Fatalf("CreateWindow on taken down asset error = %v, want ErrAssetTakenDown", err)
	}
	state, ok := ledger.AssetState("asset-a")
	if !ok || state.State != impl.AssetTakenDown {
		t.Fatalf("AssetState = %+v, want taken_down", state)
	}
}

func TestTakedownReasonValidation(t *testing.T) {
	ledger := newRightsLedger()
	ledger.SetNow(rightsBaseTime)
	createRightsWindow(t, ledger, "asset-a", rightsBaseTime.Add(-time.Hour), rightsBaseTime.Add(5*time.Hour))

	if _, err := ledger.Takedown("asset-a", "   "); !errors.Is(err, impl.ErrInvalidTakedownReason) {
		t.Fatalf("blank reason error = %v, want ErrInvalidTakedownReason", err)
	}
	if _, err := ledger.Takedown("asset-a", strings.Repeat("x", 201)); !errors.Is(err, impl.ErrReasonTooLong) {
		t.Fatalf("long reason error = %v, want ErrReasonTooLong", err)
	}
	if _, err := ledger.Takedown("asset-a", "legal_notice"); err != nil {
		t.Fatalf("valid Takedown failed: %v", err)
	}
	if _, err := ledger.Takedown("asset-a", "legal_notice"); !errors.Is(err, impl.ErrAlreadyTakenDown) {
		t.Fatalf("second Takedown error = %v, want ErrAlreadyTakenDown", err)
	}
}

func TestBatchTakedownAppliesAll(t *testing.T) {
	ledger := newRightsLedger()
	ledger.SetNow(rightsBaseTime)
	createRightsWindow(t, ledger, "asset-a", rightsBaseTime.Add(-time.Hour), rightsBaseTime.Add(5*time.Hour))
	createRightsWindow(t, ledger, "asset-b", rightsBaseTime.Add(-time.Hour), rightsBaseTime.Add(5*time.Hour))

	result, err := ledger.BatchTakedown([]string{"asset-a", "asset-b"}, "batch_notice")
	if err != nil {
		t.Fatalf("BatchTakedown failed: %v", err)
	}
	if result.Applied != 2 {
		t.Fatalf("applied = %d, want 2", result.Applied)
	}
	seen := map[string]bool{}
	for _, id := range result.TakenDown {
		seen[id] = true
	}
	if !seen["asset-a"] || !seen["asset-b"] {
		t.Fatalf("taken down list = %v, want both assets", result.TakenDown)
	}
	for _, id := range []string{"asset-a", "asset-b"} {
		distribution := rightsAt(t, ledger, id, rightsBaseTime.Add(time.Hour))
		if distribution.Distributable {
			t.Fatalf("%s still distributable after batch takedown", id)
		}
	}
}

func TestDerivedInheritsSourceWindow(t *testing.T) {
	ledger := newRightsLedger()
	ledger.SetNow(rightsBaseTime)
	start := rightsBaseTime.Add(-time.Hour)
	end := rightsBaseTime.Add(5 * time.Hour)
	createRightsWindow(t, ledger, "asset-a", start, end)
	derived, err := ledger.RegisterDerived("poster-a", "asset-a")
	if err != nil {
		t.Fatalf("RegisterDerived failed: %v", err)
	}
	if derived.SourceAssetID != "asset-a" {
		t.Fatalf("derived source = %q, want asset-a", derived.SourceAssetID)
	}

	inside, err := ledger.DerivedDistributable("poster-a", rightsBaseTime.Add(time.Hour))
	if err != nil {
		t.Fatalf("DerivedDistributable failed: %v", err)
	}
	if !inside.Distributable || inside.AssetID != "asset-a" || inside.DerivedID != "poster-a" || inside.WindowVersion != 1 {
		t.Fatalf("derived inside window = %+v", inside)
	}
	after, err := ledger.DerivedDistributable("poster-a", rightsBaseTime.Add(6*time.Hour))
	if err != nil {
		t.Fatalf("DerivedDistributable after end failed: %v", err)
	}
	if after.Distributable || after.State != impl.AssetExpired {
		t.Fatalf("derived after end = %+v, want expired", after)
	}
}

func TestDerivedAfterTakedownBlocked(t *testing.T) {
	ledger := newRightsLedger()
	ledger.SetNow(rightsBaseTime)
	createRightsWindow(t, ledger, "asset-a", rightsBaseTime.Add(-time.Hour), rightsBaseTime.Add(5*time.Hour))
	if _, err := ledger.RegisterDerived("poster-a", "asset-a"); err != nil {
		t.Fatalf("RegisterDerived failed: %v", err)
	}
	if _, err := ledger.Takedown("asset-a", "legal_notice"); err != nil {
		t.Fatalf("Takedown failed: %v", err)
	}
	distribution, err := ledger.DerivedDistributable("poster-a", rightsBaseTime.Add(time.Hour))
	if err != nil {
		t.Fatalf("DerivedDistributable failed: %v", err)
	}
	if distribution.Distributable || distribution.State != impl.AssetTakenDown || distribution.Reason != impl.ReasonTakenDown {
		t.Fatalf("derived after takedown = %+v, want taken_down", distribution)
	}
}

func TestDerivedIdentifierRules(t *testing.T) {
	ledger := newRightsLedger()
	ledger.SetNow(rightsBaseTime)
	createRightsWindow(t, ledger, "asset-a", rightsBaseTime.Add(-time.Hour), rightsBaseTime.Add(5*time.Hour))
	if _, err := ledger.DerivedDistributable("ghost", rightsBaseTime); !errors.Is(err, impl.ErrDerivedNotFound) {
		t.Fatalf("unknown derived error = %v, want ErrDerivedNotFound", err)
	}
	if _, err := ledger.RegisterDerived("poster-a", "asset-a"); err != nil {
		t.Fatalf("first RegisterDerived failed: %v", err)
	}
	if _, err := ledger.RegisterDerived("poster-a", "asset-a"); !errors.Is(err, impl.ErrDerivedExists) {
		t.Fatalf("duplicate RegisterDerived error = %v, want ErrDerivedExists", err)
	}
	if _, err := ledger.RegisterDerived("  ", "asset-a"); !errors.Is(err, impl.ErrInvalidDerivedID) {
		t.Fatalf("blank derived error = %v, want ErrInvalidDerivedID", err)
	}
	if _, err := ledger.RegisterDerived("poster-b", "ghost"); !errors.Is(err, impl.ErrAssetNotFound) {
		t.Fatalf("derived of unknown source error = %v, want ErrAssetNotFound", err)
	}
}

func TestWindowLimitPerAsset(t *testing.T) {
	ledger := impl.NewFileRightsWindow(impl.RightsConfig{
		MaxWindowsPerAsset: 2,
		MaxWindowSpan:      48 * time.Hour,
		MaxReasonLength:    100,
		MaxDerivedPerAsset: 5,
	})
	ledger.SetNow(rightsBaseTime)
	createRightsWindow(t, ledger, "asset-a", rightsBaseTime.Add(10*time.Hour), rightsBaseTime.Add(12*time.Hour))
	createRightsWindow(t, ledger, "asset-a", rightsBaseTime.Add(20*time.Hour), rightsBaseTime.Add(22*time.Hour))
	if _, err := ledger.CreateWindow("asset-a", rightsBaseTime.Add(30*time.Hour), rightsBaseTime.Add(32*time.Hour)); !errors.Is(err, impl.ErrWindowLimit) {
		t.Fatalf("third window error = %v, want ErrWindowLimit", err)
	}
	if got := len(ledger.Versions("asset-a")); got != 2 {
		t.Fatalf("version count = %d, want 2", got)
	}
}

func TestSnapshotRestorePreservesRights(t *testing.T) {
	ledger := newRightsLedger()
	ledger.SetNow(rightsBaseTime)
	createRightsWindow(t, ledger, "asset-a", rightsBaseTime.Add(-time.Hour), rightsBaseTime.Add(2*time.Hour))
	if _, err := ledger.ExtendWindow("asset-a", rightsBaseTime.Add(6*time.Hour)); err != nil {
		t.Fatalf("ExtendWindow failed: %v", err)
	}
	if _, err := ledger.RegisterDerived("poster-a", "asset-a"); err != nil {
		t.Fatalf("RegisterDerived failed: %v", err)
	}
	createRightsWindow(t, ledger, "asset-b", rightsBaseTime.Add(-time.Hour), rightsBaseTime.Add(5*time.Hour))
	if _, err := ledger.Takedown("asset-b", "legal_notice"); err != nil {
		t.Fatalf("Takedown failed: %v", err)
	}
	data, err := ledger.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newRightsLedger()
	restored.SetNow(rightsBaseTime)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	versions := restored.Versions("asset-a")
	if len(versions) != 2 || versions[1].Version != 2 || !versions[1].End.Equal(rightsBaseTime.Add(6*time.Hour)) {
		t.Fatalf("restored versions = %+v, want extended version 2", versions)
	}
	state, ok := restored.AssetState("asset-b")
	if !ok || state.State != impl.AssetTakenDown || state.TakedownReason != "legal_notice" {
		t.Fatalf("restored asset-b = %+v, want taken_down", state)
	}
	derived, err := restored.DerivedDistributable("poster-a", rightsBaseTime.Add(time.Hour))
	if err != nil {
		t.Fatalf("restored DerivedDistributable failed: %v", err)
	}
	if !derived.Distributable || derived.WindowVersion != 2 {
		t.Fatalf("restored derived = %+v, want live version 2", derived)
	}
	if got := len(restored.History("asset-a")); got != 2 {
		t.Fatalf("restored history length = %d, want 2", got)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	ledger := newRightsLedger()
	ledger.SetNow(rightsBaseTime)
	createRightsWindow(t, ledger, "asset-a", rightsBaseTime.Add(-time.Hour), rightsBaseTime.Add(5*time.Hour))
	if err := ledger.Restore([]byte(`{"assets":[`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	distribution := rightsAt(t, ledger, "asset-a", rightsBaseTime.Add(time.Hour))
	if !distribution.Distributable || distribution.State != impl.AssetLive {
		t.Fatalf("distribution after malformed restore = %+v, want live", distribution)
	}
}
