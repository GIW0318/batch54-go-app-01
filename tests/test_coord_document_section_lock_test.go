package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-coord-03"
)

var lockBase = time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)

func newLockCoord() *impl.CoordDocumentSectionLock {
	c := impl.NewCoordDocumentSectionLock(impl.LockConfig{
		LeaseTTL:    30 * time.Second,
		GraceWindow: 10 * time.Second,
		MaxSections: 4,
	})
	c.SetNow(lockBase)
	return c
}

func mustAcquireLock(t *testing.T, c *impl.CoordDocumentSectionLock, sectionID, holder, sessionID string) impl.LockGrant {
	t.Helper()
	grant, err := c.Acquire(sectionID, holder, sessionID)
	if err != nil {
		t.Fatalf("Acquire(%q, %q, %q) failed: %v", sectionID, holder, sessionID, err)
	}
	return grant
}

func lockBySection(t *testing.T, c *impl.CoordDocumentSectionLock, sectionID string) impl.SectionEditLock {
	t.Helper()
	lock, ok := c.LockState(sectionID)
	if !ok {
		t.Fatalf("LockState(%q) missing", sectionID)
	}
	return lock
}

func TestAcquireGrantsEpochAndRejectsSecondHolder(t *testing.T) {
	c := newLockCoord()
	grant := mustAcquireLock(t, c, "sec-1", "alice", "tab-a")
	if grant.Epoch != 1 || grant.State != impl.LockStateGranted {
		t.Fatalf("grant = %+v, want epoch 1 granted", grant)
	}
	if !grant.ExpiresAt.Equal(lockBase.Add(30 * time.Second)) {
		t.Fatalf("grant expiry = %v, want %v", grant.ExpiresAt, lockBase.Add(30*time.Second))
	}
	if grant.SessionID != "tab-a" {
		t.Fatalf("grant session = %q, want tab-a", grant.SessionID)
	}
	if _, err := c.Acquire("sec-1", "bob", "tab-b"); !errors.Is(err, impl.ErrLockHeld) {
		t.Fatalf("second Acquire error = %v, want ErrLockHeld", err)
	}
	lock := lockBySection(t, c, "sec-1")
	if lock.Holder != "alice" || lock.Epoch != 1 {
		t.Fatalf("lock after contention = %+v, want alice epoch 1", lock)
	}
}

func TestAcquireValidatesInputsAndSectionLimit(t *testing.T) {
	c := newLockCoord()
	if _, err := c.Acquire("   ", "alice", "tab-a"); !errors.Is(err, impl.ErrInvalidSection) {
		t.Fatalf("blank section error = %v, want ErrInvalidSection", err)
	}
	if _, err := c.Acquire("sec-1", "", "tab-a"); !errors.Is(err, impl.ErrInvalidHolder) {
		t.Fatalf("blank holder error = %v, want ErrInvalidHolder", err)
	}
	if _, err := c.Acquire("sec-1", "alice", ""); !errors.Is(err, impl.ErrInvalidHolder) {
		t.Fatalf("blank session error = %v, want ErrInvalidHolder", err)
	}
	for i := 0; i < 4; i++ {
		mustAcquireLock(t, c, sectionName(i), "alice", "tab-a")
	}
	if _, err := c.Acquire(sectionName(4), "alice", "tab-a"); !errors.Is(err, impl.ErrSectionLimit) {
		t.Fatalf("overflow Acquire error = %v, want ErrSectionLimit", err)
	}
	if got := len(c.Locks()); got != 4 {
		t.Fatalf("lock count = %d, want 4", got)
	}
}

func sectionName(i int) string {
	return "sec-" + string(rune('a'+i))
}

func TestHeartbeatRenewsLeaseAndChecksIdentity(t *testing.T) {
	c := newLockCoord()
	mustAcquireLock(t, c, "sec-1", "alice", "tab-a")
	c.SetNow(lockBase.Add(5 * time.Second))

	if _, err := c.Heartbeat("sec-1", "bob", 1); !errors.Is(err, impl.ErrNotHolder) {
		t.Fatalf("heartbeat by other holder error = %v, want ErrNotHolder", err)
	}
	if _, err := c.Heartbeat("sec-1", "alice", 0); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("heartbeat with stale epoch error = %v, want ErrStaleEpoch", err)
	}
	grant, err := c.Heartbeat("sec-1", "alice", 1)
	if err != nil {
		t.Fatalf("Heartbeat failed: %v", err)
	}
	if !grant.ExpiresAt.Equal(lockBase.Add(35 * time.Second)) {
		t.Fatalf("renewed expiry = %v, want %v", grant.ExpiresAt, lockBase.Add(35*time.Second))
	}
	if grant.Epoch != 1 {
		t.Fatalf("renewed epoch = %d, want 1", grant.Epoch)
	}
}

func TestHeartbeatAfterExpiryRejected(t *testing.T) {
	c := newLockCoord()
	mustAcquireLock(t, c, "sec-1", "alice", "tab-a")
	c.SetNow(lockBase.Add(31 * time.Second))

	if _, err := c.Heartbeat("sec-1", "alice", 1); !errors.Is(err, impl.ErrLockExpired) {
		t.Fatalf("heartbeat after expiry error = %v, want ErrLockExpired", err)
	}
	if lock := lockBySection(t, c, "sec-1"); lock.State != impl.LockStateExpired {
		t.Fatalf("state after missed heartbeat = %q, want %q", lock.State, impl.LockStateExpired)
	}
}

func TestSaveSectionRequiresCurrentEpoch(t *testing.T) {
	c := newLockCoord()
	mustAcquireLock(t, c, "sec-1", "alice", "tab-a")

	result, err := c.SaveSection("sec-1", "alice", 1, "first")
	if err != nil {
		t.Fatalf("SaveSection failed: %v", err)
	}
	if result.Version != 1 || result.Content != "first" {
		t.Fatalf("save result = %+v, want version 1 first", result)
	}
	if _, err := c.SaveSection("sec-1", "alice", 0, "stale"); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("stale save error = %v, want ErrStaleEpoch", err)
	}
	content, ok := c.Content("sec-1")
	if !ok || content.Version != 1 || content.Content != "first" {
		t.Fatalf("content after stale save = %+v (ok=%v), want version 1 first", content, ok)
	}
	if _, err := c.SaveSection("sec-1", "alice", 1, "second"); err != nil {
		t.Fatalf("second SaveSection failed: %v", err)
	}
	content, _ = c.Content("sec-1")
	if content.Version != 2 || content.Content != "second" {
		t.Fatalf("content after second save = %+v, want version 2 second", content)
	}
}

func TestExpiredLockReacquiredRejectsLateSave(t *testing.T) {
	c := newLockCoord()
	mustAcquireLock(t, c, "sec-1", "alice", "tab-a")
	c.SetNow(lockBase.Add(31 * time.Second))

	grant := mustAcquireLock(t, c, "sec-1", "bob", "tab-b")
	if grant.Epoch != 2 {
		t.Fatalf("new holder epoch = %d, want 2", grant.Epoch)
	}
	if _, err := c.SaveSection("sec-1", "alice", 1, "late-alice"); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("late save error = %v, want ErrStaleEpoch", err)
	}
	content, ok := c.Content("sec-1")
	if !ok || content.Version != 0 {
		t.Fatalf("content after late save = %+v (ok=%v), want version 0", content, ok)
	}
	if _, err := c.SaveSection("sec-1", "bob", 2, "from-bob"); err != nil {
		t.Fatalf("new holder SaveSection failed: %v", err)
	}
	content, _ = c.Content("sec-1")
	if content.Content != "from-bob" || content.UpdatedBy != "bob" {
		t.Fatalf("content after new holder save = %+v, want from-bob by bob", content)
	}
}

func TestSaveAfterReleaseRejected(t *testing.T) {
	c := newLockCoord()
	mustAcquireLock(t, c, "sec-1", "alice", "tab-a")
	if err := c.Release("sec-1", "alice", 1); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if _, err := c.SaveSection("sec-1", "alice", 1, "after-release"); !errors.Is(err, impl.ErrLockReleased) {
		t.Fatalf("save after release error = %v, want ErrLockReleased", err)
	}
	grant := mustAcquireLock(t, c, "sec-1", "alice", "tab-a")
	if grant.Epoch != 2 {
		t.Fatalf("reacquired epoch = %d, want 2", grant.Epoch)
	}
	if _, err := c.SaveSection("sec-1", "alice", 1, "old-epoch"); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("save with old epoch after reacquire error = %v, want ErrStaleEpoch", err)
	}
}

func TestReleaseChecksHolderAndEpoch(t *testing.T) {
	c := newLockCoord()
	mustAcquireLock(t, c, "sec-1", "alice", "tab-a")

	if err := c.Release("sec-1", "bob", 1); !errors.Is(err, impl.ErrNotHolder) {
		t.Fatalf("release by other holder error = %v, want ErrNotHolder", err)
	}
	if err := c.Release("sec-1", "alice", 0); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("release with stale epoch error = %v, want ErrStaleEpoch", err)
	}
	if err := c.Release("sec-1", "alice", 1); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	lock := lockBySection(t, c, "sec-1")
	if lock.State != impl.LockStateFree || lock.Holder != "" {
		t.Fatalf("lock after release = %+v, want free with empty holder", lock)
	}
	if err := c.Release("sec-1", "alice", 1); !errors.Is(err, impl.ErrLockReleased) {
		t.Fatalf("second Release error = %v, want ErrLockReleased", err)
	}
}

func TestForcedReleaseOpensSubmissionWindow(t *testing.T) {
	c := newLockCoord()
	mustAcquireLock(t, c, "sec-1", "alice", "tab-a")
	c.SetNow(lockBase.Add(2 * time.Second))

	notice, err := c.BeginForcedRelease("sec-1", "admin-1")
	if err != nil {
		t.Fatalf("BeginForcedRelease failed: %v", err)
	}
	if notice.Holder != "alice" || notice.Epoch != 1 {
		t.Fatalf("notice = %+v, want holder alice epoch 1", notice)
	}
	if !notice.SubmitUntil.Equal(lockBase.Add(12 * time.Second)) {
		t.Fatalf("submit until = %v, want %v", notice.SubmitUntil, lockBase.Add(12*time.Second))
	}
	lock := lockBySection(t, c, "sec-1")
	if lock.State != impl.LockStateNotice {
		t.Fatalf("state during window = %q, want %q", lock.State, impl.LockStateNotice)
	}
	if _, err := c.SaveSection("sec-1", "alice", 1, "saved-in-window"); err != nil {
		t.Fatalf("SaveSection during window failed: %v", err)
	}
	if _, err := c.Acquire("sec-1", "bob", "tab-b"); !errors.Is(err, impl.ErrLockHeld) {
		t.Fatalf("Acquire during window error = %v, want ErrLockHeld", err)
	}
}

func TestForcedReleaseCompletionFencesOldEpoch(t *testing.T) {
	c := newLockCoord()
	mustAcquireLock(t, c, "sec-1", "alice", "tab-a")
	if _, err := c.BeginForcedRelease("sec-1", "admin-1"); err != nil {
		t.Fatalf("BeginForcedRelease failed: %v", err)
	}

	c.SetNow(lockBase.Add(5 * time.Second))
	if _, err := c.CompleteForcedRelease("sec-1", "admin-1"); !errors.Is(err, impl.ErrGraceActive) {
		t.Fatalf("early CompleteForcedRelease error = %v, want ErrGraceActive", err)
	}
	c.SetNow(lockBase.Add(10 * time.Second))
	lock, err := c.CompleteForcedRelease("sec-1", "admin-1")
	if err != nil {
		t.Fatalf("CompleteForcedRelease failed: %v", err)
	}
	if lock.State != impl.LockStateReclaimed || lock.Epoch != 2 || lock.Holder != "" {
		t.Fatalf("reclaimed lock = %+v, want reclaimed epoch 2 empty holder", lock)
	}
	if _, err := c.SaveSection("sec-1", "alice", 1, "after-reclaim"); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("late save after reclaim error = %v, want ErrStaleEpoch", err)
	}
	grant := mustAcquireLock(t, c, "sec-1", "bob", "tab-b")
	if grant.Epoch != 3 {
		t.Fatalf("grant epoch after reclaim = %d, want 3", grant.Epoch)
	}
}

func TestForcedReleaseRequiresActiveLock(t *testing.T) {
	c := newLockCoord()
	mustAcquireLock(t, c, "sec-1", "alice", "tab-a")
	if err := c.Release("sec-1", "alice", 1); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if _, err := c.BeginForcedRelease("sec-1", "admin-1"); !errors.Is(err, impl.ErrLockReleased) {
		t.Fatalf("forced release of free lock error = %v, want ErrLockReleased", err)
	}
	mustAcquireLock(t, c, "sec-1", "alice", "tab-a")
	if _, err := c.BeginForcedRelease("sec-1", "admin-1"); err != nil {
		t.Fatalf("first BeginForcedRelease failed: %v", err)
	}
	if _, err := c.BeginForcedRelease("sec-1", "admin-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second BeginForcedRelease error = %v, want ErrStateConflict", err)
	}
}

func TestSectionLimitDoesNotDisturbExistingLock(t *testing.T) {
	c := impl.NewCoordDocumentSectionLock(impl.LockConfig{
		LeaseTTL:    30 * time.Second,
		GraceWindow: 10 * time.Second,
		MaxSections: 2,
	})
	c.SetNow(lockBase)
	mustAcquireLock(t, c, "sec-a", "alice", "tab-a")
	mustAcquireLock(t, c, "sec-b", "bob", "tab-b")
	if _, err := c.Acquire("sec-c", "carol", "tab-c"); !errors.Is(err, impl.ErrSectionLimit) {
		t.Fatalf("overflow Acquire error = %v, want ErrSectionLimit", err)
	}
	lock := lockBySection(t, c, "sec-a")
	if lock.Holder != "alice" || lock.State != impl.LockStateGranted {
		t.Fatalf("existing lock after reject = %+v, want alice granted", lock)
	}
}

func TestSnapshotRestoreKeepsLockAndContent(t *testing.T) {
	c := newLockCoord()
	mustAcquireLock(t, c, "sec-1", "alice", "tab-a")
	if _, err := c.SaveSection("sec-1", "alice", 1, "version-one"); err != nil {
		t.Fatalf("SaveSection failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newLockCoord()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	lock := lockBySection(t, restored, "sec-1")
	if lock.Holder != "alice" || lock.Epoch != 1 || lock.State != impl.LockStateGranted {
		t.Fatalf("restored lock = %+v, want alice epoch 1 granted", lock)
	}
	content, ok := restored.Content("sec-1")
	if !ok || content.Version != 1 || content.Content != "version-one" {
		t.Fatalf("restored content = %+v (ok=%v), want version 1", content, ok)
	}
	result, err := restored.SaveSection("sec-1", "alice", 1, "version-two")
	if err != nil {
		t.Fatalf("SaveSection after restore failed: %v", err)
	}
	if result.Version != 2 {
		t.Fatalf("version after restore save = %d, want 2", result.Version)
	}
}

func TestMalformedSnapshotLeavesLocksIntact(t *testing.T) {
	c := newLockCoord()
	mustAcquireLock(t, c, "sec-1", "alice", "tab-a")
	if _, err := c.SaveSection("sec-1", "alice", 1, "keep-me"); err != nil {
		t.Fatalf("SaveSection failed: %v", err)
	}
	if err := c.Restore([]byte(`{"locks":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	lock := lockBySection(t, c, "sec-1")
	if lock.Holder != "alice" || lock.State != impl.LockStateGranted {
		t.Fatalf("lock after malformed restore = %+v, want alice granted", lock)
	}
	content, ok := c.Content("sec-1")
	if !ok || content.Content != "keep-me" {
		t.Fatalf("content after malformed restore = %+v (ok=%v), want keep-me", content, ok)
	}
}

func TestConcurrentAcquireOnlyOneWinner(t *testing.T) {
	c := newLockCoord()
	const contenders = 12
	var wg sync.WaitGroup
	results := make(chan error, contenders)
	for i := 0; i < contenders; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := c.Acquire("sec-1", "user-"+string(rune('a'+i)), "tab-"+string(rune('a'+i)))
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)

	success := 0
	held := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrLockHeld):
			held++
		default:
			t.Fatalf("unexpected Acquire error: %v", err)
		}
	}
	if success != 1 || held != contenders-1 {
		t.Fatalf("acquire outcome success=%d held=%d, want 1 and %d", success, held, contenders-1)
	}
	if lock := lockBySection(t, c, "sec-1"); lock.Epoch != 1 {
		t.Fatalf("winner epoch = %d, want 1", lock.Epoch)
	}
}
