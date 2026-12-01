package task

import (
	"errors"
	"fmt"
	"testing"
	"time"

	impl "gsb/batch54-go-app-cache-01"
)

var cutoverTestNow = time.Date(2026, 5, 11, 10, 0, 0, 0, time.UTC)

func newCutoverModule() *impl.CacheNamespaceCutover {
	c := impl.NewCacheNamespaceCutover(impl.CutoverConfig{
		GraySteps:           []int{10, 50, 100},
		MaxTenants:          4,
		MaxKeysPerNamespace: 16,
		RollbackWindow:      24 * time.Hour,
	})
	c.SetNow(cutoverTestNow)
	return c
}

func createCutover(t *testing.T, c *impl.CacheNamespaceCutover, tenantID string) impl.CutoverState {
	t.Helper()
	state, err := c.CreateCutover(impl.CutoverSpec{TenantID: tenantID, OldNamespace: "ns-old", NewNamespace: "ns-new"})
	if err != nil {
		t.Fatalf("CreateCutover(%q) failed: %v", tenantID, err)
	}
	return state
}

func writeKey(t *testing.T, c *impl.CacheNamespaceCutover, tenantID, key, value string) impl.WriteResult {
	t.Helper()
	result, err := c.WriteKey(tenantID, key, value)
	if err != nil {
		t.Fatalf("WriteKey(%q, %q) failed: %v", tenantID, key, err)
	}
	return result
}

func readKey(t *testing.T, c *impl.CacheNamespaceCutover, tenantID, sessionID, key string) impl.ReadResult {
	t.Helper()
	result, err := c.ReadKey(tenantID, sessionID, key)
	if err != nil {
		t.Fatalf("ReadKey(%q, %q, %q) failed: %v", tenantID, sessionID, key, err)
	}
	return result
}

func phaseOf(t *testing.T, c *impl.CacheNamespaceCutover, tenantID string) impl.CutoverState {
	t.Helper()
	state, ok := c.QueryPhase(tenantID)
	if !ok {
		t.Fatalf("QueryPhase(%q) not found", tenantID)
	}
	return state
}

func advanceTo(t *testing.T, c *impl.CacheNamespaceCutover, tenantID, phase string) {
	t.Helper()
	for i := 0; i < 4; i++ {
		current := phaseOf(t, c, tenantID)
		if current.Phase == phase {
			return
		}
		if current.Phase == impl.PhaseGrayRead {
			if _, err := c.SetGrayPercent(tenantID, 100); err != nil {
				t.Fatalf("SetGrayPercent(100) failed: %v", err)
			}
		}
		if _, err := c.AdvancePhase(tenantID); err != nil {
			t.Fatalf("AdvancePhase(%q) from %q failed: %v", tenantID, current.Phase, err)
		}
	}
	t.Fatalf("tenant %q never reached phase %q", tenantID, phase)
}

func sessionWithBucket(t *testing.T, c *impl.CacheNamespaceCutover, tenantID string, atLeast int) string {
	t.Helper()
	for i := 0; i < 1000; i++ {
		session := fmt.Sprintf("session-%04d", i)
		if c.SessionBucket(tenantID, session) >= atLeast {
			return session
		}
	}
	t.Fatalf("no session of tenant %q reached bucket %d", tenantID, atLeast)
	return ""
}

func sessionBelowBucket(t *testing.T, c *impl.CacheNamespaceCutover, tenantID string, below int) string {
	t.Helper()
	for i := 0; i < 1000; i++ {
		session := fmt.Sprintf("session-%04d", i)
		if c.SessionBucket(tenantID, session) < below {
			return session
		}
	}
	t.Fatalf("no session of tenant %q stayed below bucket %d", tenantID, below)
	return ""
}

func sessionBelowBucketExcept(t *testing.T, c *impl.CacheNamespaceCutover, tenantID string, below int, skip string) string {
	t.Helper()
	for i := 0; i < 1000; i++ {
		session := fmt.Sprintf("session-%04d", i)
		if session == skip {
			continue
		}
		if c.SessionBucket(tenantID, session) < below {
			return session
		}
	}
	t.Fatalf("no second session of tenant %q stayed below bucket %d", tenantID, below)
	return ""
}

func TestCreateCutoverValidation(t *testing.T) {
	c := newCutoverModule()

	state := createCutover(t, c, "tenant-a")
	if state.CutoverID == "" {
		t.Fatal("created cutover has empty identifier")
	}
	if state.Phase != impl.PhaseShadowRead {
		t.Fatalf("created phase = %q, want %q", state.Phase, impl.PhaseShadowRead)
	}
	if state.WriteMode != impl.WriteModeDual {
		t.Fatalf("created write mode = %q, want %q", state.WriteMode, impl.WriteModeDual)
	}
	if state.GrayPercent != 10 {
		t.Fatalf("created gray percent = %d, want 10", state.GrayPercent)
	}
	if want := cutoverTestNow.Add(24 * time.Hour); !state.RollbackDeadline.Equal(want) {
		t.Fatalf("rollback deadline = %v, want %v", state.RollbackDeadline, want)
	}
	if state.RolledBack {
		t.Fatal("created cutover already rolled back")
	}

	if _, err := c.CreateCutover(impl.CutoverSpec{TenantID: "  ", OldNamespace: "a", NewNamespace: "b"}); !errors.Is(err, impl.ErrInvalidCutover) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidCutover", err)
	}
	if _, err := c.CreateCutover(impl.CutoverSpec{TenantID: "tenant-x", OldNamespace: "  ", NewNamespace: "b"}); !errors.Is(err, impl.ErrInvalidNamespace) {
		t.Fatalf("blank namespace error = %v, want ErrInvalidNamespace", err)
	}
	if _, err := c.CreateCutover(impl.CutoverSpec{TenantID: "tenant-x", OldNamespace: "same", NewNamespace: "same"}); !errors.Is(err, impl.ErrNamespaceConflict) {
		t.Fatalf("identical namespaces error = %v, want ErrNamespaceConflict", err)
	}
}

func TestCreateCutoverDuplicateAndLimit(t *testing.T) {
	c := newCutoverModule()
	createCutover(t, c, "tenant-a")
	if _, err := c.CreateCutover(impl.CutoverSpec{TenantID: "tenant-a", OldNamespace: "old-2", NewNamespace: "new-2"}); !errors.Is(err, impl.ErrCutoverExists) {
		t.Fatalf("duplicate cutover error = %v, want ErrCutoverExists", err)
	}

	one := impl.NewCacheNamespaceCutover(impl.CutoverConfig{
		GraySteps:           []int{10, 50, 100},
		MaxTenants:          1,
		MaxKeysPerNamespace: 8,
		RollbackWindow:      time.Hour,
	})
	one.SetNow(cutoverTestNow)
	createCutover(t, one, "tenant-a")
	if _, err := one.CreateCutover(impl.CutoverSpec{TenantID: "tenant-b", OldNamespace: "ns-old", NewNamespace: "ns-new"}); !errors.Is(err, impl.ErrTenantLimit) {
		t.Fatalf("tenant over limit error = %v, want ErrTenantLimit", err)
	}
}

func TestShadowReadOldAndDualWrite(t *testing.T) {
	c := newCutoverModule()
	createCutover(t, c, "tenant-a")

	result := writeKey(t, c, "tenant-a", "sku-1", "price-100")
	if result.Mode != impl.WriteModeDual {
		t.Fatalf("shadow write mode = %q, want dual", result.Mode)
	}
	if !result.OldWritten || !result.NewWritten {
		t.Fatalf("shadow write result = %+v, want both sides written", result)
	}
	writeKey(t, c, "tenant-a", "sku-2", "price-200")

	if keys := c.NamespaceKeys("ns-old"); len(keys) != 2 || keys[0] != "sku-1" || keys[1] != "sku-2" {
		t.Fatalf("old namespace keys = %v, want [sku-1 sku-2]", keys)
	}
	if keys := c.NamespaceKeys("ns-new"); len(keys) != 2 || keys[0] != "sku-1" || keys[1] != "sku-2" {
		t.Fatalf("new namespace keys = %v, want [sku-1 sku-2]", keys)
	}

	read := readKey(t, c, "tenant-a", "session-1", "sku-1")
	if !read.Hit || read.Namespace != "ns-old" || read.Value != "price-100" {
		t.Fatalf("shadow read = %+v, want hit in ns-old with price-100", read)
	}
	if read.Phase != impl.PhaseShadowRead {
		t.Fatalf("shadow read phase = %q, want %q", read.Phase, impl.PhaseShadowRead)
	}
}

func TestMissingKeyDoesNotCrossNamespace(t *testing.T) {
	c := newCutoverModule()
	createCutover(t, c, "tenant-a")
	writeKey(t, c, "tenant-a", "shared", "v1")
	if _, err := c.SeedNamespace("ns-new", "only-new", "new-value"); err != nil {
		t.Fatalf("SeedNamespace failed: %v", err)
	}

	shadow := readKey(t, c, "tenant-a", "session-1", "only-new")
	if shadow.Hit {
		t.Fatalf("shadow read of new-only key = %+v, want miss", shadow)
	}
	if shadow.Namespace != "ns-old" {
		t.Fatalf("shadow miss namespace = %q, want ns-old", shadow.Namespace)
	}

	advanceTo(t, c, "tenant-a", impl.PhaseGrayRead)
	if _, err := c.SetGrayPercent("tenant-a", 100); err != nil {
		t.Fatalf("SetGrayPercent(100) failed: %v", err)
	}
	if _, err := c.SeedNamespace("ns-old", "only-old", "old-value"); err != nil {
		t.Fatalf("SeedNamespace failed: %v", err)
	}
	gray := readKey(t, c, "tenant-a", "session-1", "only-old")
	if gray.Hit {
		t.Fatalf("gray read of old-only key = %+v, want miss", gray)
	}
	if gray.Namespace != "ns-new" {
		t.Fatalf("gray miss namespace = %q, want ns-new", gray.Namespace)
	}
}

func TestSetGrayPercentOnlyThreeSteps(t *testing.T) {
	c := newCutoverModule()
	createCutover(t, c, "tenant-a")
	if _, err := c.SetGrayPercent("tenant-a", 10); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("gray percent in shadow error = %v, want ErrStateConflict", err)
	}
	writeKey(t, c, "tenant-a", "k", "v")
	advanceTo(t, c, "tenant-a", impl.PhaseGrayRead)

	if state, err := c.SetGrayPercent("tenant-a", 10); err != nil || state.GrayPercent != 10 {
		t.Fatalf("SetGrayPercent(10) = %+v, %v; want percent 10", state, err)
	}
	if state, err := c.SetGrayPercent("tenant-a", 50); err != nil || state.GrayPercent != 50 {
		t.Fatalf("SetGrayPercent(50) = %+v, %v; want percent 50", state, err)
	}
	if _, err := c.SetGrayPercent("tenant-a", 20); !errors.Is(err, impl.ErrInvalidPercent) {
		t.Fatalf("SetGrayPercent(20) error = %v, want ErrInvalidPercent", err)
	}
	if state, err := c.SetGrayPercent("tenant-a", 100); err != nil || state.GrayPercent != 100 {
		t.Fatalf("SetGrayPercent(100) = %+v, %v; want percent 100", state, err)
	}
	if _, err := c.SetGrayPercent("tenant-missing", 50); !errors.Is(err, impl.ErrCutoverNotFound) {
		t.Fatalf("unknown tenant error = %v, want ErrCutoverNotFound", err)
	}
}

func TestAdvanceRequiresConfirmedDualWrite(t *testing.T) {
	c := newCutoverModule()
	createCutover(t, c, "tenant-a")

	if _, err := c.AdvancePhase("tenant-a"); !errors.Is(err, impl.ErrDualWritePending) {
		t.Fatalf("advance without write error = %v, want ErrDualWritePending", err)
	}
	if phase := phaseOf(t, c, "tenant-a").Phase; phase != impl.PhaseShadowRead {
		t.Fatalf("phase after rejected advance = %q, want shadow read", phase)
	}

	writeKey(t, c, "tenant-a", "k", "v")
	if state, err := c.AdvancePhase("tenant-a"); err != nil || state.Phase != impl.PhaseGrayRead {
		t.Fatalf("advance to gray = %+v, %v", state, err)
	}
	if _, err := c.AdvancePhase("tenant-a"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("advance with gray 10 error = %v, want ErrStateConflict", err)
	}
	if _, err := c.SetGrayPercent("tenant-a", 100); err != nil {
		t.Fatalf("SetGrayPercent(100) failed: %v", err)
	}
	if state, err := c.AdvancePhase("tenant-a"); err != nil || state.Phase != impl.PhaseFullRead {
		t.Fatalf("advance to full = %+v, %v", state, err)
	}
}

func TestDualWriteFailureBlocksPhase(t *testing.T) {
	c := newCutoverModule()
	createCutover(t, c, "tenant-a")
	if err := c.SetNamespaceStatus("ns-new", false); err != nil {
		t.Fatalf("SetNamespaceStatus failed: %v", err)
	}

	result := writeKey(t, c, "tenant-a", "k", "v")
	if !result.OldWritten || result.NewWritten {
		t.Fatalf("write with broken new namespace = %+v, want old only", result)
	}
	status, ok := c.QueryDualWrite("tenant-a")
	if !ok {
		t.Fatal("QueryDualWrite not found")
	}
	if status.Confirmed || status.FailedSide != "new" || status.DualWrites != 1 {
		t.Fatalf("dual write status = %+v, want confirmed false failed new", status)
	}
	if _, err := c.AdvancePhase("tenant-a"); !errors.Is(err, impl.ErrDualWriteFailed) {
		t.Fatalf("advance after failed dual write error = %v, want ErrDualWriteFailed", err)
	}
	if phase := phaseOf(t, c, "tenant-a").Phase; phase != impl.PhaseShadowRead {
		t.Fatalf("phase after failed dual write = %q, want shadow read", phase)
	}
	if keys := c.NamespaceKeys("ns-new"); len(keys) != 0 {
		t.Fatalf("new namespace keys = %v, want empty", keys)
	}
}

func TestRepairedDualWriteAllowsAdvance(t *testing.T) {
	c := newCutoverModule()
	createCutover(t, c, "tenant-a")
	if err := c.SetNamespaceStatus("ns-new", false); err != nil {
		t.Fatalf("SetNamespaceStatus failed: %v", err)
	}
	writeKey(t, c, "tenant-a", "k", "v")
	if err := c.SetNamespaceStatus("ns-new", true); err != nil {
		t.Fatalf("SetNamespaceStatus(repair) failed: %v", err)
	}

	status, err := c.ConfirmDualWrite("tenant-a", true, false)
	if !errors.Is(err, impl.ErrDualWriteFailed) {
		t.Fatalf("partial confirmation error = %v, want ErrDualWriteFailed", err)
	}
	if status.FailedSide != "new" || status.Confirmed {
		t.Fatalf("partial confirmation status = %+v, want failed new", status)
	}
	status, err = c.ConfirmDualWrite("tenant-a", true, true)
	if err != nil {
		t.Fatalf("full confirmation failed: %v", err)
	}
	if !status.Confirmed || status.FailedSide != "" {
		t.Fatalf("confirmed status = %+v, want confirmed without failed side", status)
	}
	if state, err := c.AdvancePhase("tenant-a"); err != nil || state.Phase != impl.PhaseGrayRead {
		t.Fatalf("advance after confirmation = %+v, %v", state, err)
	}
}

func TestGrayReadRoutesBySessionBucket(t *testing.T) {
	c := newCutoverModule()
	createCutover(t, c, "tenant-a")
	writeKey(t, c, "tenant-a", "shared", "v1")
	advanceTo(t, c, "tenant-a", impl.PhaseGrayRead)
	if _, err := c.SetGrayPercent("tenant-a", 10); err != nil {
		t.Fatalf("SetGrayPercent(10) failed: %v", err)
	}
	if _, err := c.SeedNamespace("ns-old", "old-only", "old-value"); err != nil {
		t.Fatalf("SeedNamespace failed: %v", err)
	}
	if _, err := c.SeedNamespace("ns-new", "new-only", "new-value"); err != nil {
		t.Fatalf("SeedNamespace failed: %v", err)
	}

	low := sessionBelowBucket(t, c, "tenant-a", 10)
	lowOther := sessionBelowBucketExcept(t, c, "tenant-a", 10, low)
	high := sessionWithBucket(t, c, "tenant-a", 10)
	if low == high || lowOther == low || lowOther == high {
		t.Fatalf("session selection returned duplicated values %q %q %q", low, lowOther, high)
	}

	lowRead := readKey(t, c, "tenant-a", low, "new-only")
	if !lowRead.Hit || lowRead.Namespace != "ns-new" || lowRead.Value != "new-value" {
		t.Fatalf("low bucket read = %+v, want hit in ns-new", lowRead)
	}
	lowMissing := readKey(t, c, "tenant-a", lowOther, "old-only")
	if lowMissing.Hit || lowMissing.Namespace != "ns-new" {
		t.Fatalf("low bucket missing read = %+v, want miss in ns-new", lowMissing)
	}
	highRead := readKey(t, c, "tenant-a", high, "old-only")
	if !highRead.Hit || highRead.Namespace != "ns-old" || highRead.Value != "old-value" {
		t.Fatalf("high bucket read = %+v, want hit in ns-old", highRead)
	}
}

func TestGrayReadMissingKeyStaysInNewNamespace(t *testing.T) {
	c := newCutoverModule()
	createCutover(t, c, "tenant-a")
	writeKey(t, c, "tenant-a", "shared", "v1")
	advanceTo(t, c, "tenant-a", impl.PhaseGrayRead)
	if _, err := c.SetGrayPercent("tenant-a", 100); err != nil {
		t.Fatalf("SetGrayPercent(100) failed: %v", err)
	}
	if _, err := c.SeedNamespace("ns-old", "old-only", "old-value"); err != nil {
		t.Fatalf("SeedNamespace failed: %v", err)
	}

	result := readKey(t, c, "tenant-a", "session-1", "old-only")
	if result.Hit {
		t.Fatalf("gray 100 read of old-only key = %+v, want miss", result)
	}
	if result.Namespace != "ns-new" {
		t.Fatalf("gray 100 miss namespace = %q, want ns-new", result.Namespace)
	}
}

func TestFullReadAndCompleteCutover(t *testing.T) {
	c := newCutoverModule()
	createCutover(t, c, "tenant-a")
	writeKey(t, c, "tenant-a", "k1", "v1")
	advanceTo(t, c, "tenant-a", impl.PhaseFullRead)

	full := readKey(t, c, "tenant-a", "session-1", "k1")
	if !full.Hit || full.Namespace != "ns-new" || full.Value != "v1" {
		t.Fatalf("full read = %+v, want hit in ns-new", full)
	}
	dual := writeKey(t, c, "tenant-a", "k2", "v2")
	if !dual.OldWritten || !dual.NewWritten || dual.Mode != impl.WriteModeDual {
		t.Fatalf("full read write = %+v, want dual write on both sides", dual)
	}

	done, err := c.CompleteCutover("tenant-a")
	if err != nil {
		t.Fatalf("CompleteCutover failed: %v", err)
	}
	if done.Phase != impl.PhaseCutOver || done.WriteMode != impl.WriteModeSingleNew {
		t.Fatalf("completed cutover = %+v, want cut_over with single new writes", done)
	}
	final := writeKey(t, c, "tenant-a", "k3", "v3")
	if final.OldWritten || !final.NewWritten || final.Mode != impl.WriteModeSingleNew {
		t.Fatalf("cut over write = %+v, want new only", final)
	}
	if keys := c.NamespaceKeys("ns-old"); len(keys) != 2 {
		t.Fatalf("old namespace keys = %v, want k1 and k2 only", keys)
	}
	read := readKey(t, c, "tenant-a", "session-1", "k3")
	if !read.Hit || read.Namespace != "ns-new" {
		t.Fatalf("cut over read = %+v, want hit in ns-new", read)
	}
	if _, err := c.CompleteCutover("tenant-a"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second CompleteCutover error = %v, want ErrStateConflict", err)
	}
}

func TestRollbackRestoresOldReads(t *testing.T) {
	c := newCutoverModule()
	first := createCutover(t, c, "tenant-a")
	writeKey(t, c, "tenant-a", "k", "v1")
	advanceTo(t, c, "tenant-a", impl.PhaseGrayRead)
	if _, err := c.SeedNamespace("ns-new", "new-only", "new-value"); err != nil {
		t.Fatalf("SeedNamespace failed: %v", err)
	}

	rolled, err := c.Rollback("tenant-a", "downstream latency")
	if err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if rolled.Phase != impl.PhaseRolledBack || !rolled.RolledBack {
		t.Fatalf("rolled state = %+v, want rolled_back", rolled)
	}
	if rolled.WriteMode != impl.WriteModeSingleOld || rolled.Reason != "downstream latency" {
		t.Fatalf("rolled write mode = %q reason = %q, want single_old with reason", rolled.WriteMode, rolled.Reason)
	}
	read := readKey(t, c, "tenant-a", "session-1", "new-only")
	if read.Hit || read.Namespace != "ns-old" {
		t.Fatalf("read after rollback = %+v, want miss in ns-old", read)
	}
	write := writeKey(t, c, "tenant-a", "k2", "v2")
	if !write.OldWritten || write.NewWritten {
		t.Fatalf("write after rollback = %+v, want old only", write)
	}
	if keys := c.NamespaceKeys("ns-new"); len(keys) != 2 {
		t.Fatalf("new namespace keys after rollback = %v, want retained keys", keys)
	}
	if _, err := c.Rollback("tenant-a", "again"); !errors.Is(err, impl.ErrRollbackUsed) {
		t.Fatalf("second rollback error = %v, want ErrRollbackUsed", err)
	}
	if _, err := c.AdvancePhase("tenant-a"); !errors.Is(err, impl.ErrCutoverRolledBack) {
		t.Fatalf("advance after rollback error = %v, want ErrCutoverRolledBack", err)
	}

	rebuilt := createCutover(t, c, "tenant-a")
	if rebuilt.CutoverID == first.CutoverID {
		t.Fatalf("rebuilt cutover reused identifier %q", rebuilt.CutoverID)
	}
	if rebuilt.Phase != impl.PhaseShadowRead {
		t.Fatalf("rebuilt phase = %q, want shadow read", rebuilt.Phase)
	}
}

func TestNamespaceKeyLimit(t *testing.T) {
	c := impl.NewCacheNamespaceCutover(impl.CutoverConfig{
		GraySteps:           []int{10, 100},
		MaxTenants:          2,
		MaxKeysPerNamespace: 2,
		RollbackWindow:      time.Hour,
	})
	c.SetNow(cutoverTestNow)
	createCutover(t, c, "tenant-a")
	writeKey(t, c, "tenant-a", "k1", "v1")
	writeKey(t, c, "tenant-a", "k2", "v2")

	if _, err := c.WriteKey("tenant-a", "k3", "v3"); !errors.Is(err, impl.ErrNamespaceFull) {
		t.Fatalf("write over key limit error = %v, want ErrNamespaceFull", err)
	}
	if keys := c.NamespaceKeys("ns-old"); len(keys) != 2 {
		t.Fatalf("old keys after rejected write = %v, want 2 entries", keys)
	}
	if keys := c.NamespaceKeys("ns-new"); len(keys) != 2 {
		t.Fatalf("new keys after rejected write = %v, want 2 entries", keys)
	}
	update := writeKey(t, c, "tenant-a", "k1", "v1-updated")
	if !update.OldWritten || !update.NewWritten {
		t.Fatalf("update of existing key = %+v, want both sides written", update)
	}
}

func TestSnapshotRestoreKeepsPhaseAndWindow(t *testing.T) {
	c := newCutoverModule()
	createCutover(t, c, "tenant-a")
	writeKey(t, c, "tenant-a", "k", "v1")
	advanceTo(t, c, "tenant-a", impl.PhaseGrayRead)
	if _, err := c.SetGrayPercent("tenant-a", 50); err != nil {
		t.Fatalf("SetGrayPercent(50) failed: %v", err)
	}

	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewCacheNamespaceCutover(impl.CutoverConfig{
		GraySteps:           []int{10, 50, 100},
		MaxTenants:          4,
		MaxKeysPerNamespace: 16,
		RollbackWindow:      24 * time.Hour,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	state := phaseOf(t, restored, "tenant-a")
	if state.Phase != impl.PhaseGrayRead || state.GrayPercent != 50 {
		t.Fatalf("restored state = %+v, want gray read at 50", state)
	}
	if want := cutoverTestNow.Add(24 * time.Hour); !state.RollbackDeadline.Equal(want) {
		t.Fatalf("restored rollback deadline = %v, want %v", state.RollbackDeadline, want)
	}
	status, ok := restored.QueryDualWrite("tenant-a")
	if !ok || !status.Confirmed || status.DualWrites != 1 {
		t.Fatalf("restored dual write = %+v ok=%v, want one confirmed write", status, ok)
	}
	if keys := restored.NamespaceKeys("ns-old"); len(keys) != 1 || keys[0] != "k" {
		t.Fatalf("restored old keys = %v, want [k]", keys)
	}

	read := readKey(t, restored, "tenant-a", "session-1", "k")
	if !read.Hit || read.Value != "v1" {
		t.Fatalf("restored read = %+v, want v1", read)
	}
	write := writeKey(t, restored, "tenant-a", "k2", "v2")
	if !write.OldWritten || !write.NewWritten {
		t.Fatalf("restored write = %+v, want dual write", write)
	}
	restored.SetNow(cutoverTestNow.Add(23 * time.Hour))
	if _, err := restored.Rollback("tenant-a", "restore check"); err != nil {
		t.Fatalf("Rollback near window end failed: %v", err)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	c := newCutoverModule()
	createCutover(t, c, "tenant-a")

	if err := c.Restore([]byte(`{"cutovers":[{"tenant_id":"tenant-a"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	state := phaseOf(t, c, "tenant-a")
	if state.Phase != impl.PhaseShadowRead {
		t.Fatalf("phase after malformed restore = %q, want shadow read", state.Phase)
	}
	if keys := c.NamespaceKeys("ns-old"); len(keys) != 0 {
		t.Fatalf("old keys after malformed restore = %v, want empty", keys)
	}
}
