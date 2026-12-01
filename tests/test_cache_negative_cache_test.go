package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-cache-06"
)

var negativeBaseTime = time.Date(2026, 5, 11, 10, 0, 0, 0, time.UTC)

func newNegativeCache() *impl.CacheNegativeCache {
	return impl.NewCacheNegativeCache(impl.NegativeCacheConfig{
		Confirmations:    2,
		NegativeTTL:      30 * time.Second,
		MaxNegative:      10,
		MaxKeys:          10,
		ConfirmRetention: 10 * time.Minute,
	})
}

func makeNegative(t *testing.T, c *impl.CacheNegativeCache, key string, at time.Time) {
	t.Helper()
	c.SetNow(at)
	if _, err := c.RecordOriginMiss(key); err != nil {
		t.Fatalf("first RecordOriginMiss(%q) failed: %v", key, err)
	}
	if _, err := c.RecordOriginMiss(key); err != nil {
		t.Fatalf("second RecordOriginMiss(%q) failed: %v", key, err)
	}
}

func TestReadUnknownKeyRequiresOrigin(t *testing.T) {
	c := newNegativeCache()
	c.SetNow(negativeBaseTime)

	result, err := c.Read("user:404")
	if err != nil {
		t.Fatalf("Read(unknown) failed: %v", err)
	}
	if result.State != impl.KeyStateUnknown {
		t.Fatalf("Read(unknown).State = %q, want %q", result.State, impl.KeyStateUnknown)
	}
	if !result.SourceRequired {
		t.Fatal("Read(unknown).SourceRequired = false, want true")
	}
	if result.Hit || result.ConfirmedAbsent {
		t.Fatalf("Read(unknown) = %+v, want neither hit nor confirmed absent", result)
	}
	if _, ok := c.KeyStatus("user:404"); ok {
		t.Fatal("KeyStatus(unknown) recorded a key that was never observed")
	}
	if got := c.ConfirmCount("user:404"); got != 0 {
		t.Fatalf("ConfirmCount(unknown) = %d, want 0", got)
	}
	if _, err := c.Read("   "); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("Read(blank key) error = %v, want ErrInvalidKey", err)
	}
	if _, err := c.RecordOriginMiss("   "); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("RecordOriginMiss(blank key) error = %v, want ErrInvalidKey", err)
	}
}

func TestFirstMissMarksPendingOnly(t *testing.T) {
	c := newNegativeCache()
	c.SetNow(negativeBaseTime)

	record, err := c.RecordOriginMiss("user:404")
	if err != nil {
		t.Fatalf("RecordOriginMiss failed: %v", err)
	}
	if record.State != impl.KeyStatePending {
		t.Fatalf("state after one miss = %q, want %q", record.State, impl.KeyStatePending)
	}
	if record.Confirmations != 1 {
		t.Fatalf("confirmations after one miss = %d, want 1", record.Confirmations)
	}
	if !record.PendingSince.Equal(negativeBaseTime) {
		t.Fatalf("pending since = %v, want %v", record.PendingSince, negativeBaseTime)
	}
	if !record.NegativeUntil.IsZero() {
		t.Fatalf("negative until after one miss = %v, want zero", record.NegativeUntil)
	}
	result, err := c.Read("user:404")
	if err != nil {
		t.Fatalf("Read(pending) failed: %v", err)
	}
	if !result.SourceRequired || result.ConfirmedAbsent {
		t.Fatalf("Read(pending) = %+v, want source required without confirmation", result)
	}
}

func TestSecondConsecutiveMissEstablishesNegative(t *testing.T) {
	c := newNegativeCache()
	c.SetNow(negativeBaseTime)
	if _, err := c.RecordOriginMiss("user:404"); err != nil {
		t.Fatalf("first RecordOriginMiss failed: %v", err)
	}
	c.SetNow(negativeBaseTime.Add(time.Second))
	record, err := c.RecordOriginMiss("user:404")
	if err != nil {
		t.Fatalf("second RecordOriginMiss failed: %v", err)
	}
	if record.State != impl.KeyStateNegative {
		t.Fatalf("state after two misses = %q, want %q", record.State, impl.KeyStateNegative)
	}
	if record.Confirmations != 2 {
		t.Fatalf("confirmations after two misses = %d, want 2", record.Confirmations)
	}
	wantUntil := negativeBaseTime.Add(time.Second).Add(30 * time.Second)
	if !record.NegativeUntil.Equal(wantUntil) {
		t.Fatalf("negative until = %v, want %v", record.NegativeUntil, wantUntil)
	}
	result, err := c.Read("user:404")
	if err != nil {
		t.Fatalf("Read(negative) failed: %v", err)
	}
	if !result.ConfirmedAbsent {
		t.Fatalf("Read(negative).ConfirmedAbsent = false, want true")
	}
	if result.SourceRequired {
		t.Fatal("Read(negative).SourceRequired = true, want false")
	}
}

func TestNegativeReadDoesNotRenewTTL(t *testing.T) {
	c := newNegativeCache()
	makeNegative(t, c, "user:404", negativeBaseTime)
	before, ok := c.KeyStatus("user:404")
	if !ok {
		t.Fatal("KeyStatus(negative) not found")
	}

	c.SetNow(negativeBaseTime.Add(20 * time.Second))
	result, err := c.Read("user:404")
	if err != nil {
		t.Fatalf("Read(negative) failed: %v", err)
	}
	if !result.ConfirmedAbsent {
		t.Fatalf("Read(negative) = %+v, want confirmed absence", result)
	}
	after, ok := c.KeyStatus("user:404")
	if !ok {
		t.Fatal("KeyStatus(negative) lost after read")
	}
	if !after.NegativeUntil.Equal(before.NegativeUntil) {
		t.Fatalf("negative until changed on read from %v to %v", before.NegativeUntil, after.NegativeUntil)
	}

	c.SetNow(negativeBaseTime.Add(30 * time.Second))
	expired, err := c.Read("user:404")
	if err != nil {
		t.Fatalf("Read at negative deadline failed: %v", err)
	}
	if expired.State != impl.KeyStateUnknown || !expired.SourceRequired {
		t.Fatalf("Read at deadline = %+v, want unknown state requiring origin", expired)
	}
	if _, ok := c.KeyStatus("user:404"); ok {
		t.Fatal("expired negative entry still present")
	}
}

func TestOriginErrorDoesNotCountAsConfirmation(t *testing.T) {
	c := newNegativeCache()
	c.SetNow(negativeBaseTime)

	if _, err := c.RecordOriginError("user:503", "upstream 500"); err != nil {
		t.Fatalf("first RecordOriginError failed: %v", err)
	}
	record, err := c.RecordOriginError("user:503", "upstream timeout")
	if err != nil {
		t.Fatalf("second RecordOriginError failed: %v", err)
	}
	if record.State != impl.KeyStateUnknown {
		t.Fatalf("state after origin errors = %q, want %q", record.State, impl.KeyStateUnknown)
	}
	if record.Confirmations != 0 {
		t.Fatalf("confirmations after origin errors = %d, want 0", record.Confirmations)
	}
	if record.ErrorCount != 2 {
		t.Fatalf("error count = %d, want 2", record.ErrorCount)
	}
	result, err := c.Read("user:503")
	if err != nil {
		t.Fatalf("Read after origin errors failed: %v", err)
	}
	if !result.SourceRequired || result.ConfirmedAbsent {
		t.Fatalf("Read after origin errors = %+v, want origin retry", result)
	}
}

func TestPendingSurvivesOriginError(t *testing.T) {
	c := newNegativeCache()
	c.SetNow(negativeBaseTime)
	if _, err := c.RecordOriginMiss("user:404"); err != nil {
		t.Fatalf("first RecordOriginMiss failed: %v", err)
	}
	if _, err := c.RecordOriginError("user:404", "upstream 502"); err != nil {
		t.Fatalf("RecordOriginError failed: %v", err)
	}
	pending, ok := c.KeyStatus("user:404")
	if !ok || pending.State != impl.KeyStatePending || pending.Confirmations != 1 {
		t.Fatalf("record after error = %+v, want pending with one confirmation", pending)
	}
	record, err := c.RecordOriginMiss("user:404")
	if err != nil {
		t.Fatalf("second RecordOriginMiss failed: %v", err)
	}
	if record.State != impl.KeyStateNegative || record.Confirmations != 2 {
		t.Fatalf("record after second miss = %+v, want negative with two confirmations", record)
	}
}

func TestOriginHitClearsPending(t *testing.T) {
	c := newNegativeCache()
	c.SetNow(negativeBaseTime)
	if _, err := c.RecordOriginMiss("user:404"); err != nil {
		t.Fatalf("RecordOriginMiss failed: %v", err)
	}
	c.SetNow(negativeBaseTime.Add(2 * time.Second))
	record, err := c.RecordOriginHit("user:404", "alice")
	if err != nil {
		t.Fatalf("RecordOriginHit failed: %v", err)
	}
	if record.State != impl.KeyStatePositive || record.Value != "alice" {
		t.Fatalf("record after origin hit = %+v, want positive alice", record)
	}
	result, err := c.Read("user:404")
	if err != nil {
		t.Fatalf("Read(positive) failed: %v", err)
	}
	if !result.Hit || result.Value != "alice" || result.SourceRequired {
		t.Fatalf("Read(positive) = %+v, want cached alice", result)
	}
}

func TestWriteKeyClearsNegativeEntry(t *testing.T) {
	c := newNegativeCache()
	makeNegative(t, c, "user:404", negativeBaseTime)
	c.SetNow(negativeBaseTime.Add(5 * time.Second))

	record, err := c.WriteKey("user:404", "bob")
	if err != nil {
		t.Fatalf("WriteKey failed: %v", err)
	}
	if record.State != impl.KeyStatePositive || record.Value != "bob" {
		t.Fatalf("record after WriteKey = %+v, want positive bob", record)
	}
	result, err := c.Read("user:404")
	if err != nil {
		t.Fatalf("Read after WriteKey failed: %v", err)
	}
	if result.ConfirmedAbsent {
		t.Fatal("Read after WriteKey still reports confirmed absence")
	}
	if !result.Hit || result.Value != "bob" {
		t.Fatalf("Read after WriteKey = %+v, want bob", result)
	}
	if stats := c.Stats(); stats.NegativeEntries != 0 {
		t.Fatalf("negative entries after write = %d, want 0", stats.NegativeEntries)
	}
}

func TestNegativeExpiresAndSweepCounts(t *testing.T) {
	c := newNegativeCache()
	makeNegative(t, c, "user:1", negativeBaseTime)

	c.SetNow(negativeBaseTime.Add(31 * time.Second))
	if result, err := c.Read("user:1"); err != nil || result.State != impl.KeyStateUnknown {
		t.Fatalf("Read after TTL = %+v, %v, want unknown", result, err)
	}

	c.SetNow(negativeBaseTime.Add(31 * time.Second))
	if _, err := c.RecordOriginMiss("user:2"); err != nil {
		t.Fatalf("first miss for user:2 failed: %v", err)
	}
	c.SetNow(negativeBaseTime.Add(32 * time.Second))
	if _, err := c.RecordOriginMiss("user:2"); err != nil {
		t.Fatalf("second miss for user:2 failed: %v", err)
	}
	if _, err := c.RecordOriginMiss("user:3"); err != nil {
		t.Fatalf("miss for user:3 failed: %v", err)
	}
	c.SetNow(negativeBaseTime.Add(63 * time.Second))
	count, err := c.ExpireNegative(negativeBaseTime.Add(63 * time.Second))
	if err != nil {
		t.Fatalf("ExpireNegative failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("ExpireNegative count = %d, want 1", count)
	}
	if _, ok := c.KeyStatus("user:2"); ok {
		t.Fatal("expired negative entry user:2 still present")
	}
	if pending, ok := c.KeyStatus("user:3"); !ok || pending.State != impl.KeyStatePending {
		t.Fatalf("pending entry after sweep = %+v, want pending", pending)
	}
}

func TestConfirmationWindowRestartsAfterRetention(t *testing.T) {
	c := newNegativeCache()
	c.SetNow(negativeBaseTime)
	if _, err := c.RecordOriginMiss("user:404"); err != nil {
		t.Fatalf("first RecordOriginMiss failed: %v", err)
	}

	later := negativeBaseTime.Add(10*time.Minute + time.Second)
	c.SetNow(later)
	record, err := c.RecordOriginMiss("user:404")
	if err != nil {
		t.Fatalf("late RecordOriginMiss failed: %v", err)
	}
	if record.State != impl.KeyStatePending {
		t.Fatalf("state after retained-gap miss = %q, want %q", record.State, impl.KeyStatePending)
	}
	if record.Confirmations != 1 {
		t.Fatalf("confirmations after retained-gap miss = %d, want 1", record.Confirmations)
	}
	if !record.PendingSince.Equal(later) {
		t.Fatalf("pending since = %v, want %v", record.PendingSince, later)
	}
	confirmed, err := c.RecordOriginMiss("user:404")
	if err != nil {
		t.Fatalf("confirmation RecordOriginMiss failed: %v", err)
	}
	if confirmed.State != impl.KeyStateNegative {
		t.Fatalf("state after fresh pair = %q, want %q", confirmed.State, impl.KeyStateNegative)
	}
}

func TestNegativeCapacityLimit(t *testing.T) {
	c := impl.NewCacheNegativeCache(impl.NegativeCacheConfig{
		Confirmations:    2,
		NegativeTTL:      30 * time.Second,
		MaxNegative:      1,
		MaxKeys:          10,
		ConfirmRetention: 10 * time.Minute,
	})
	c.SetNow(negativeBaseTime)
	makeNegative(t, c, "user:1", negativeBaseTime)

	c.SetNow(negativeBaseTime.Add(time.Second))
	if _, err := c.RecordOriginMiss("user:2"); err != nil {
		t.Fatalf("first miss for user:2 failed: %v", err)
	}
	if _, err := c.RecordOriginMiss("user:2"); !errors.Is(err, impl.ErrNegativeLimit) {
		t.Fatalf("second miss beyond negative capacity error = %v, want ErrNegativeLimit", err)
	}
	if record, ok := c.KeyStatus("user:2"); !ok || record.State != impl.KeyStatePending || record.Confirmations != 2 {
		t.Fatalf("record for user:2 = %+v, want pending with two confirmations", record)
	}
	if result, err := c.Read("user:2"); err != nil || result.SourceRequired != true {
		t.Fatalf("Read(user:2) = %+v, %v, want origin required", result, err)
	}
	if result, err := c.Read("user:1"); err != nil || !result.ConfirmedAbsent {
		t.Fatalf("Read(user:1) = %+v, %v, want confirmed absence", result, err)
	}
}

func TestKeyCapacityLimit(t *testing.T) {
	c := impl.NewCacheNegativeCache(impl.NegativeCacheConfig{
		Confirmations:    2,
		NegativeTTL:      30 * time.Second,
		MaxNegative:      10,
		MaxKeys:          1,
		ConfirmRetention: 10 * time.Minute,
	})
	c.SetNow(negativeBaseTime)
	if _, err := c.RecordOriginMiss("user:1"); err != nil {
		t.Fatalf("first key miss failed: %v", err)
	}
	if _, err := c.RecordOriginMiss("user:2"); !errors.Is(err, impl.ErrKeyLimit) {
		t.Fatalf("miss on second key error = %v, want ErrKeyLimit", err)
	}
	if _, err := c.WriteKey("user:2", "bob"); !errors.Is(err, impl.ErrKeyLimit) {
		t.Fatalf("WriteKey on second key error = %v, want ErrKeyLimit", err)
	}
	if result, err := c.Read("user:2"); err != nil || !result.SourceRequired {
		t.Fatalf("Read(user:2) = %+v, %v, want origin required", result, err)
	}
}

func TestPurgePrefixRemovesOnlyMatchingNegatives(t *testing.T) {
	c := newNegativeCache()
	makeNegative(t, c, "user:1", negativeBaseTime)
	makeNegative(t, c, "user:2", negativeBaseTime)
	makeNegative(t, c, "order:9", negativeBaseTime)

	count, err := c.PurgePrefix("user:")
	if err != nil {
		t.Fatalf("PurgePrefix failed: %v", err)
	}
	if count != 2 {
		t.Fatalf("PurgePrefix count = %d, want 2", count)
	}
	if result, err := c.Read("order:9"); err != nil || !result.ConfirmedAbsent {
		t.Fatalf("Read(order:9) = %+v, %v, want confirmed absence preserved", result, err)
	}
	if stats := c.Stats(); stats.NegativeEntries != 1 {
		t.Fatalf("negative entries after purge = %d, want 1", stats.NegativeEntries)
	}
}

func TestConcurrentMissesCapConfirmations(t *testing.T) {
	c := newNegativeCache()
	c.SetNow(negativeBaseTime)

	const workers = 8
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, errs[idx] = c.RecordOriginMiss("user:404")
		}(i)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("concurrent RecordOriginMiss error = %v", err)
		}
	}
	record, ok := c.KeyStatus("user:404")
	if !ok {
		t.Fatal("KeyStatus after concurrent misses not found")
	}
	if record.State != impl.KeyStateNegative {
		t.Fatalf("state after concurrent misses = %q, want %q", record.State, impl.KeyStateNegative)
	}
	if record.Confirmations != 2 {
		t.Fatalf("confirmations after concurrent misses = %d, want 2", record.Confirmations)
	}
	if !record.NegativeUntil.Equal(negativeBaseTime.Add(30 * time.Second)) {
		t.Fatalf("negative until = %v, want base+30s", record.NegativeUntil)
	}
}

func TestSnapshotRestoreKeepsKeyStates(t *testing.T) {
	c := newNegativeCache()
	makeNegative(t, c, "user:404", negativeBaseTime)
	if _, err := c.RecordOriginHit("user:1", "alice"); err != nil {
		t.Fatalf("RecordOriginHit failed: %v", err)
	}
	if _, err := c.RecordOriginMiss("order:9"); err != nil {
		t.Fatalf("RecordOriginMiss failed: %v", err)
	}

	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newNegativeCache()
	restored.SetNow(negativeBaseTime.Add(10 * time.Second))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	negative, ok := restored.KeyStatus("user:404")
	if !ok || negative.State != impl.KeyStateNegative || negative.Confirmations != 2 {
		t.Fatalf("restored negative record = %+v, want negative with two confirmations", negative)
	}
	positive, ok := restored.KeyStatus("user:1")
	if !ok || positive.State != impl.KeyStatePositive || positive.Value != "alice" {
		t.Fatalf("restored positive record = %+v, want positive alice", positive)
	}
	pending, ok := restored.KeyStatus("order:9")
	if !ok || pending.State != impl.KeyStatePending || pending.Confirmations != 1 {
		t.Fatalf("restored pending record = %+v, want pending with one confirmation", pending)
	}

	if err := restored.Restore([]byte(`{"keys":[{"key":"broken"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if record, ok := restored.KeyStatus("user:404"); !ok || record.State != impl.KeyStateNegative {
		t.Fatalf("negative record after malformed restore = %+v, want unchanged", record)
	}
}
