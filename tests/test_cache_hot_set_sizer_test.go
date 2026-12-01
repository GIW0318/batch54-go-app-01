package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-cache-07"
)

func sizerBaseTime() time.Time {
	return time.Date(2026, 2, 9, 8, 0, 0, 0, time.UTC)
}

func newSizer() *impl.CacheHotSetSizer {
	s := impl.NewCacheHotSetSizer(impl.SizerConfig{
		Window:             time.Minute,
		PromoteRatio:       0.2,
		DemoteRatio:        0.05,
		ConfirmWindows:     3,
		MaxReplicasPerKey:  3,
		MaxTrackedKeys:     5,
		MaxHotKeys:         2,
		TotalReplicaBudget: 4,
	})
	s.SetNow(sizerBaseTime())
	return s
}

func recordWindow(t *testing.T, s *impl.CacheHotSetSizer, key string, hits, misses int, at time.Time) {
	t.Helper()
	s.SetNow(at)
	for i := 0; i < hits; i++ {
		if err := s.RegisterAccess(key, "", true); err != nil {
			t.Fatalf("RegisterAccess(%q, hit) failed: %v", key, err)
		}
	}
	for i := 0; i < misses; i++ {
		if err := s.RegisterAccess(key, "", false); err != nil {
			t.Fatalf("RegisterAccess(%q, miss) failed: %v", key, err)
		}
	}
}

func settleAt(t *testing.T, s *impl.CacheHotSetSizer, at time.Time) int {
	t.Helper()
	s.SetNow(at)
	promoted, err := s.SettleWindow(at)
	if err != nil {
		t.Fatalf("SettleWindow(%v) failed: %v", at, err)
	}
	return promoted
}

func promoteHot(t *testing.T, s *impl.CacheHotSetSizer, key string) {
	t.Helper()
	base := sizerBaseTime()
	for i := 0; i < 3; i++ {
		recordWindow(t, s, key, 8, 2, base.Add(time.Duration(i)*time.Minute))
		settleAt(t, s, base.Add(time.Duration(i+1)*time.Minute))
	}
	if _, err := s.Promote(key); err != nil {
		t.Fatalf("Promote(%q) failed: %v", key, err)
	}
}

func TestRegisterAccessRejectsBlankKey(t *testing.T) {
	s := newSizer()
	if err := s.RegisterAccess("  ", "", true); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank key error = %v, want ErrInvalidKey", err)
	}
	if err := s.RegisterAccess("key-a", "", true); err != nil {
		t.Fatalf("RegisterAccess(key-a) failed: %v", err)
	}
}

func TestRegisterAccessUnknownReplica(t *testing.T) {
	s := newSizer()
	if err := s.RegisterAccess("key-a", "", true); err != nil {
		t.Fatalf("primary access failed: %v", err)
	}
	if err := s.RegisterAccess("key-a", "r9", true); !errors.Is(err, impl.ErrReplicaNotFound) {
		t.Fatalf("unknown replica error = %v, want ErrReplicaNotFound", err)
	}
}

func TestTrackedKeyLimit(t *testing.T) {
	s := impl.NewCacheHotSetSizer(impl.SizerConfig{
		Window:             time.Minute,
		PromoteRatio:       0.2,
		DemoteRatio:        0.05,
		ConfirmWindows:     3,
		MaxReplicasPerKey:  3,
		MaxTrackedKeys:     2,
		MaxHotKeys:         2,
		TotalReplicaBudget: 4,
	})
	s.SetNow(sizerBaseTime())
	if err := s.RegisterAccess("key-a", "", true); err != nil {
		t.Fatalf("key-a access failed: %v", err)
	}
	if err := s.RegisterAccess("key-b", "", true); err != nil {
		t.Fatalf("key-b access failed: %v", err)
	}
	if err := s.RegisterAccess("key-c", "", true); !errors.Is(err, impl.ErrKeyLimit) {
		t.Fatalf("third key error = %v, want ErrKeyLimit", err)
	}
}

func TestSingleWindowSpikeStaysNonCandidate(t *testing.T) {
	s := newSizer()
	base := sizerBaseTime()
	recordWindow(t, s, "key-a", 9, 1, base)
	settleAt(t, s, base.Add(time.Minute))
	recordWindow(t, s, "key-a", 0, 10, base.Add(time.Minute))
	settleAt(t, s, base.Add(2*time.Minute))
	recordWindow(t, s, "key-a", 0, 10, base.Add(2*time.Minute))
	settleAt(t, s, base.Add(3*time.Minute))

	if _, err := s.Promote("key-a"); !errors.Is(err, impl.ErrNotCandidate) {
		t.Fatalf("promote after single spike error = %v, want ErrNotCandidate", err)
	}
	set, err := s.ReplicaSet("key-a")
	if err != nil {
		t.Fatalf("ReplicaSet failed: %v", err)
	}
	if set.State != impl.HotStateObserve {
		t.Fatalf("state after single spike = %q, want %q", set.State, impl.HotStateObserve)
	}
	if len(set.Replicas) != 1 {
		t.Fatalf("replica count after single spike = %d, want 1", len(set.Replicas))
	}
}

func TestThreeWindowStreakMarksCandidate(t *testing.T) {
	s := newSizer()
	base := sizerBaseTime()
	promoted := 0
	for i := 0; i < 3; i++ {
		recordWindow(t, s, "key-a", 8, 2, base.Add(time.Duration(i)*time.Minute))
		promoted += settleAt(t, s, base.Add(time.Duration(i+1)*time.Minute))
	}
	if promoted != 1 {
		t.Fatalf("promotions after three hot windows = %d, want 1", promoted)
	}
	hotness, err := s.Promote("key-a")
	if err != nil {
		t.Fatalf("Promote failed: %v", err)
	}
	if hotness.State != impl.HotStateHot {
		t.Fatalf("state after promote = %q, want %q", hotness.State, impl.HotStateHot)
	}
	set, err := s.ReplicaSet("key-a")
	if err != nil {
		t.Fatalf("ReplicaSet failed: %v", err)
	}
	if len(set.Replicas) != 1 || set.Replicas[0].ReplicaID != "primary" {
		t.Fatalf("replica set after promote = %+v, want only primary", set.Replicas)
	}
}

func TestPromoteRequiresCandidate(t *testing.T) {
	s := newSizer()
	base := sizerBaseTime()
	recordWindow(t, s, "key-a", 8, 2, base)
	settleAt(t, s, base.Add(time.Minute))
	if _, err := s.Promote("key-a"); !errors.Is(err, impl.ErrNotCandidate) {
		t.Fatalf("promote unconfirmed key error = %v, want ErrNotCandidate", err)
	}
}

func TestExpandOneAddsSingleReplica(t *testing.T) {
	s := newSizer()
	promoteHot(t, s, "key-a")
	set, err := s.ExpandOne("key-a")
	if err != nil {
		t.Fatalf("ExpandOne failed: %v", err)
	}
	if len(set.Replicas) != 2 {
		t.Fatalf("replica count after expand = %d, want 2", len(set.Replicas))
	}
	if set.Replicas[1].ReplicaID != "r1" {
		t.Fatalf("new replica id = %q, want r1", set.Replicas[1].ReplicaID)
	}
	budget := s.BudgetRemaining()
	if budget.Used != 1 || budget.Remaining != 3 {
		t.Fatalf("budget after expand = %+v, want used 1 remaining 3", budget)
	}
}

func TestExpandRequiresThreeWindowConfirmation(t *testing.T) {
	s := newSizer()
	promoteHot(t, s, "key-a")
	base := sizerBaseTime()
	settleAt(t, s, base.Add(4*time.Minute))
	if _, err := s.ExpandOne("key-a"); !errors.Is(err, impl.ErrNotConfirmed) {
		t.Fatalf("expand after cool window error = %v, want ErrNotConfirmed", err)
	}
}

func TestReplicaPerKeyLimit(t *testing.T) {
	s := impl.NewCacheHotSetSizer(impl.SizerConfig{
		Window:             time.Minute,
		PromoteRatio:       0.2,
		DemoteRatio:        0.05,
		ConfirmWindows:     3,
		MaxReplicasPerKey:  2,
		MaxTrackedKeys:     5,
		MaxHotKeys:         2,
		TotalReplicaBudget: 4,
	})
	s.SetNow(sizerBaseTime())
	promoteHot(t, s, "key-a")
	if _, err := s.ExpandOne("key-a"); err != nil {
		t.Fatalf("first ExpandOne failed: %v", err)
	}
	if _, err := s.ExpandOne("key-a"); !errors.Is(err, impl.ErrReplicaLimit) {
		t.Fatalf("second ExpandOne error = %v, want ErrReplicaLimit", err)
	}
}

func TestBudgetExhaustedQueuesKey(t *testing.T) {
	s := impl.NewCacheHotSetSizer(impl.SizerConfig{
		Window:             time.Minute,
		PromoteRatio:       0.2,
		DemoteRatio:        0.05,
		ConfirmWindows:     3,
		MaxReplicasPerKey:  3,
		MaxTrackedKeys:     5,
		MaxHotKeys:         2,
		TotalReplicaBudget: 0,
	})
	s.SetNow(sizerBaseTime())
	promoteHot(t, s, "key-a")

	if _, err := s.ExpandOne("key-a"); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("expand without budget error = %v, want ErrBudgetExhausted", err)
	}
	waiting := s.WaitingForBudget()
	if len(waiting) != 1 || waiting[0] != "key-a" {
		t.Fatalf("waiting keys = %v, want [key-a]", waiting)
	}
	budget := s.BudgetRemaining()
	if budget.Total != 0 || budget.Remaining != 0 {
		t.Fatalf("budget without capacity = %+v, want total 0 remaining 0", budget)
	}
}

func TestShrinkRemovesLowestRatioReplica(t *testing.T) {
	s := newSizer()
	promoteHot(t, s, "key-a")
	if _, err := s.ExpandOne("key-a"); err != nil {
		t.Fatalf("ExpandOne failed: %v", err)
	}
	now := sizerBaseTime().Add(3 * time.Minute)
	s.SetNow(now)
	for i := 0; i < 10; i++ {
		if err := s.RegisterAccess("key-a", "r1", false); err != nil {
			t.Fatalf("r1 miss failed: %v", err)
		}
	}
	for i := 0; i < 10; i++ {
		if err := s.RegisterAccess("key-a", "", true); err != nil {
			t.Fatalf("primary hit failed: %v", err)
		}
	}
	set, err := s.ShrinkOne("key-a")
	if err != nil {
		t.Fatalf("ShrinkOne failed: %v", err)
	}
	if len(set.Replicas) != 1 {
		t.Fatalf("replica count after shrink = %d, want 1", len(set.Replicas))
	}
	if set.Replicas[0].ReplicaID != "primary" {
		t.Fatalf("remaining replica = %q, want primary", set.Replicas[0].ReplicaID)
	}
}

func TestShrinkKeepsPrimary(t *testing.T) {
	s := newSizer()
	promoteHot(t, s, "key-a")
	if _, err := s.ShrinkOne("key-a"); !errors.Is(err, impl.ErrMinimumReplicas) {
		t.Fatalf("shrink primary-only set error = %v, want ErrMinimumReplicas", err)
	}
}

func TestDemoteAfterTwoCoolWindows(t *testing.T) {
	s := newSizer()
	promoteHot(t, s, "key-a")
	if _, err := s.ExpandOne("key-a"); err != nil {
		t.Fatalf("ExpandOne failed: %v", err)
	}
	base := sizerBaseTime()
	settleAt(t, s, base.Add(4*time.Minute))
	settleAt(t, s, base.Add(5*time.Minute))

	set, err := s.ReplicaSet("key-a")
	if err != nil {
		t.Fatalf("ReplicaSet failed: %v", err)
	}
	if set.State != impl.HotStateObserve {
		t.Fatalf("state after two cool windows = %q, want %q", set.State, impl.HotStateObserve)
	}
	if len(set.Replicas) != 1 {
		t.Fatalf("replica count after demotion = %d, want 1", len(set.Replicas))
	}
}

func TestSweepCoolRemovesIdleKeys(t *testing.T) {
	s := newSizer()
	base := sizerBaseTime()
	recordWindow(t, s, "key-cold", 0, 5, base)
	recordWindow(t, s, "key-warm", 0, 5, base.Add(4*time.Minute))
	s.SetNow(base.Add(5 * time.Minute))
	removed, err := s.SweepCool(base.Add(5 * time.Minute))
	if err != nil {
		t.Fatalf("SweepCool failed: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed keys = %d, want 1", removed)
	}
	if _, err := s.WindowStats("key-cold"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("cold key lookup error = %v, want ErrKeyNotFound", err)
	}
	if _, err := s.WindowStats("key-warm"); err != nil {
		t.Fatalf("warm key lookup failed: %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	s := newSizer()
	promoteHot(t, s, "key-a")
	if _, err := s.ExpandOne("key-a"); err != nil {
		t.Fatalf("ExpandOne failed: %v", err)
	}
	payload, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newSizer()
	if err := restored.Restore(payload); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	set, err := restored.ReplicaSet("key-a")
	if err != nil {
		t.Fatalf("restored ReplicaSet failed: %v", err)
	}
	if set.State != impl.HotStateHot || len(set.Replicas) != 2 {
		t.Fatalf("restored set = %+v, want hot with two replicas", set)
	}
	if budget := restored.BudgetRemaining(); budget.Used != 1 {
		t.Fatalf("restored budget used = %d, want 1", budget.Used)
	}
	if err := restored.Restore([]byte("{")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, err := restored.ReplicaSet("key-a"); err != nil {
		t.Fatalf("existing keys lost after malformed snapshot: %v", err)
	}
}
