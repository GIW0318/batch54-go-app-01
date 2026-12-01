package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-cache-10"
)

var cacheBase = time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)

func newCachePolicy(t *testing.T) *impl.CacheAdmissionPolicy {
	t.Helper()
	p := impl.NewCacheAdmissionPolicy(impl.AdmissionConfig{
		Capacity:              10,
		ObserveAccesses:       2,
		ProbationHits:         5,
		ProbationSharePercent: 20,
		Cooldown:              10 * time.Minute,
		MaxRejections:         16,
	})
	p.SetNow(cacheBase)
	if err := p.SetWatermark(10, 100); err != nil {
		t.Fatalf("SetWatermark failed: %v", err)
	}
	return p
}

func admitKey(t *testing.T, p *impl.CacheAdmissionPolicy, key string) impl.Admission {
	t.Helper()
	admission, err := p.Admit(key)
	if err != nil {
		t.Fatalf("Admit(%q) failed: %v", key, err)
	}
	return admission
}

func accessKey(t *testing.T, p *impl.CacheAdmissionPolicy, key string, times int) impl.KeyEntry {
	t.Helper()
	var entry impl.KeyEntry
	for i := 0; i < times; i++ {
		next, err := p.RecordAccess(key)
		if err != nil {
			t.Fatalf("RecordAccess(%q) failed: %v", key, err)
		}
		entry = next
	}
	return entry
}

func toProbation(t *testing.T, p *impl.CacheAdmissionPolicy, key string) impl.KeyEntry {
	t.Helper()
	admitKey(t, p, key)
	accessKey(t, p, key, 2)
	entry, err := p.PromoteProbation(key)
	if err != nil {
		t.Fatalf("PromoteProbation(%q) failed: %v", key, err)
	}
	return entry
}

func toOfficial(t *testing.T, p *impl.CacheAdmissionPolicy, key string) impl.KeyEntry {
	t.Helper()
	toProbation(t, p, key)
	accessKey(t, p, key, 5)
	entry, err := p.PromoteOfficial(key)
	if err != nil {
		t.Fatalf("PromoteOfficial(%q) failed: %v", key, err)
	}
	return entry
}

func TestAdmitRejectsBlankKey(t *testing.T) {
	p := newCachePolicy(t)
	for _, key := range []string{"", "   "} {
		if _, err := p.Admit(key); !errors.Is(err, impl.ErrInvalidKey) {
			t.Fatalf("Admit(%q) error = %v, want ErrInvalidKey", key, err)
		}
	}
	if got := len(p.Entries()); got != 0 {
		t.Fatalf("entries after blank keys = %d, want 0", got)
	}
}

func TestAdmitRelaxedCreatesObserving(t *testing.T) {
	p := newCachePolicy(t)

	admission := admitKey(t, p, "cache:a")
	if !admission.Admitted || admission.Segment != impl.SegmentObserving {
		t.Fatalf("admission = %+v, want admitted observing", admission)
	}
	if admission.Reason != impl.ReasonAdmitted {
		t.Fatalf("admission reason = %q, want %q", admission.Reason, impl.ReasonAdmitted)
	}
	if admission.Watermark.Level != impl.WatermarkRelaxed || admission.Watermark.Used != 10 || admission.Watermark.Capacity != 100 {
		t.Fatalf("admission watermark = %+v, want relaxed 10/100", admission.Watermark)
	}
	entry, ok := p.Segment("cache:a")
	if !ok {
		t.Fatal("Segment(cache:a) missing after admission")
	}
	if entry.Accesses != 0 || entry.Hits != 0 {
		t.Fatalf("new entry counters = %d/%d, want 0/0", entry.Accesses, entry.Hits)
	}
	if got := len(p.Entries()); got != 1 {
		t.Fatalf("entries = %d, want 1", got)
	}
}

func TestAdmitOfficialIgnoresPressure(t *testing.T) {
	p := newCachePolicy(t)
	toOfficial(t, p, "cache:hot")

	if err := p.SetWatermark(90, 100); err != nil {
		t.Fatalf("SetWatermark tight failed: %v", err)
	}
	admission := admitKey(t, p, "cache:hot")
	if !admission.Admitted || admission.Segment != impl.SegmentOfficial {
		t.Fatalf("official admission under tight = %+v, want admitted official", admission)
	}
	if admission.Watermark.Level != impl.WatermarkTight {
		t.Fatalf("tight watermark level = %q, want tight", admission.Watermark.Level)
	}
	if err := p.SetWatermark(99, 100); err != nil {
		t.Fatalf("SetWatermark reject failed: %v", err)
	}
	admission = admitKey(t, p, "cache:hot")
	if !admission.Admitted || admission.Segment != impl.SegmentOfficial {
		t.Fatalf("official admission under reject = %+v, want admitted official", admission)
	}
	if entry, _ := p.Segment("cache:hot"); entry.Segment != impl.SegmentOfficial {
		t.Fatalf("official entry segment = %q after pressure, want official", entry.Segment)
	}
}

func TestTightWatermarkRejectsNewKey(t *testing.T) {
	p := newCachePolicy(t)
	if err := p.SetWatermark(90, 100); err != nil {
		t.Fatalf("SetWatermark failed: %v", err)
	}

	admission := admitKey(t, p, "cache:new")
	if admission.Admitted {
		t.Fatalf("new key admitted under tight watermark: %+v", admission)
	}
	if admission.Reason != impl.ReasonWatermarkTight {
		t.Fatalf("rejection reason = %q, want %q", admission.Reason, impl.ReasonWatermarkTight)
	}
	if admission.Watermark.Level != impl.WatermarkTight {
		t.Fatalf("rejection watermark = %+v, want tight", admission.Watermark)
	}
	if _, ok := p.Segment("cache:new"); ok {
		t.Fatal("rejected key entered a segment, want no entry")
	}
	rejection, ok := p.RejectionReason("cache:new")
	if !ok {
		t.Fatal("RejectionReason(cache:new) missing")
	}
	if rejection.Reason != impl.ReasonWatermarkTight || rejection.Watermark.Level != impl.WatermarkTight {
		t.Fatalf("rejection record = %+v, want tight watermark", rejection)
	}
}

func TestRejectWatermarkRejectsProbationKey(t *testing.T) {
	p := newCachePolicy(t)
	toProbation(t, p, "cache:try")
	if err := p.SetWatermark(99, 100); err != nil {
		t.Fatalf("SetWatermark failed: %v", err)
	}

	admission := admitKey(t, p, "cache:try")
	if admission.Admitted {
		t.Fatalf("probation key admitted under reject watermark: %+v", admission)
	}
	if admission.Segment != impl.SegmentProbation {
		t.Fatalf("rejected probation segment = %q, want probation", admission.Segment)
	}
	if admission.Reason != impl.ReasonWatermarkReject {
		t.Fatalf("rejection reason = %q, want %q", admission.Reason, impl.ReasonWatermarkReject)
	}
	if entry, ok := p.Segment("cache:try"); !ok || entry.Segment != impl.SegmentProbation {
		t.Fatalf("stored probation entry = %+v/%v, want probation kept", entry, ok)
	}
}

func TestObservingNeedsTwoAccesses(t *testing.T) {
	p := newCachePolicy(t)
	admitKey(t, p, "cache:one")
	accessKey(t, p, "cache:one", 1)

	if _, err := p.PromoteProbation("cache:one"); !errors.Is(err, impl.ErrNotPromotable) {
		t.Fatalf("PromoteProbation after one access error = %v, want ErrNotPromotable", err)
	}
	if entry, _ := p.Segment("cache:one"); entry.Segment != impl.SegmentObserving {
		t.Fatalf("segment after refused promotion = %q, want observing", entry.Segment)
	}
	accessKey(t, p, "cache:one", 1)
	entry, err := p.PromoteProbation("cache:one")
	if err != nil {
		t.Fatalf("PromoteProbation after two accesses failed: %v", err)
	}
	if entry.Segment != impl.SegmentProbation || entry.Hits != 0 {
		t.Fatalf("promoted entry = %+v, want probation with zero hits", entry)
	}
	if entry.Accesses != 2 {
		t.Fatalf("promoted accesses = %d, want 2 kept for audit", entry.Accesses)
	}
}

func TestProbationNeedsFiveHits(t *testing.T) {
	p := newCachePolicy(t)
	toProbation(t, p, "cache:try")
	accessKey(t, p, "cache:try", 4)

	if _, err := p.PromoteOfficial("cache:try"); !errors.Is(err, impl.ErrNotPromotable) {
		t.Fatalf("PromoteOfficial after four hits error = %v, want ErrNotPromotable", err)
	}
	if entry, _ := p.Segment("cache:try"); entry.Segment != impl.SegmentProbation {
		t.Fatalf("segment after refused official promotion = %q, want probation", entry.Segment)
	}
	entry := accessKey(t, p, "cache:try", 1)
	if entry.Hits != 5 {
		t.Fatalf("probation hits = %d, want 5", entry.Hits)
	}
	official, err := p.PromoteOfficial("cache:try")
	if err != nil {
		t.Fatalf("PromoteOfficial after five hits failed: %v", err)
	}
	if official.Segment != impl.SegmentOfficial {
		t.Fatalf("official segment = %q, want official", official.Segment)
	}
}

func TestPromoteOfficialRequiresProbation(t *testing.T) {
	p := newCachePolicy(t)
	admitKey(t, p, "cache:new")

	if _, err := p.PromoteOfficial("cache:new"); !errors.Is(err, impl.ErrNotPromotable) {
		t.Fatalf("PromoteOfficial from observing error = %v, want ErrNotPromotable", err)
	}
	if _, err := p.PromoteOfficial("cache:missing"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("PromoteOfficial(unknown) error = %v, want ErrEntryNotFound", err)
	}
	if _, err := p.PromoteProbation("cache:missing"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("PromoteProbation(unknown) error = %v, want ErrEntryNotFound", err)
	}
}

func TestDemoteToCoolingAndReaccess(t *testing.T) {
	p := newCachePolicy(t)
	before := toOfficial(t, p, "cache:hot")

	cooling, err := p.Demote("cache:hot", "suspected stale")
	if err != nil {
		t.Fatalf("Demote failed: %v", err)
	}
	if cooling.Segment != impl.SegmentCooling {
		t.Fatalf("demoted segment = %q, want cooling", cooling.Segment)
	}
	if cooling.CooldownUntil.IsZero() || !cooling.CooldownUntil.After(cacheBase) {
		t.Fatalf("cooldown until = %v, want after base", cooling.CooldownUntil)
	}
	if _, err := p.Demote("cache:hot", "again"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("repeat Demote error = %v, want ErrStateConflict", err)
	}

	admission := admitKey(t, p, "cache:hot")
	if admission.Admitted {
		t.Fatalf("cooling key admitted: %+v", admission)
	}
	if admission.Segment != impl.SegmentCooling || admission.Reason != impl.ReasonCooling {
		t.Fatalf("cooling admission = %+v, want cooling segment and reason", admission)
	}
	after := accessKey(t, p, "cache:hot", 1)
	if after.Segment != impl.SegmentCooling {
		t.Fatalf("segment after cooling access = %q, want cooling", after.Segment)
	}
	if after.Hits != before.Hits || after.Accesses != before.Accesses {
		t.Fatalf("cooling counters = %d/%d, want unchanged %d/%d", after.Hits, after.Accesses, before.Hits, before.Accesses)
	}
}

func TestPurgeCoolingReturnsToObserving(t *testing.T) {
	p := newCachePolicy(t)
	toOfficial(t, p, "cache:stale")
	if _, err := p.Demote("cache:stale", "invalidated"); err != nil {
		t.Fatalf("Demote failed: %v", err)
	}

	early, err := p.PurgeCooling(cacheBase.Add(9 * time.Minute))
	if err != nil {
		t.Fatalf("PurgeCooling early failed: %v", err)
	}
	if early != 0 {
		t.Fatalf("early purge count = %d, want 0", early)
	}
	if entry, _ := p.Segment("cache:stale"); entry.Segment != impl.SegmentCooling {
		t.Fatalf("segment before cooldown end = %q, want cooling", entry.Segment)
	}

	due, err := p.PurgeCooling(cacheBase.Add(10 * time.Minute))
	if err != nil {
		t.Fatalf("PurgeCooling due failed: %v", err)
	}
	if due != 1 {
		t.Fatalf("due purge count = %d, want 1", due)
	}
	entry, ok := p.Segment("cache:stale")
	if !ok {
		t.Fatal("Segment(cache:stale) missing after purge")
	}
	if entry.Segment != impl.SegmentObserving || entry.Accesses != 0 || entry.Hits != 0 {
		t.Fatalf("purged entry = %+v, want fresh observing", entry)
	}
	if !entry.CooldownUntil.IsZero() {
		t.Fatalf("purged cooldown until = %v, want zero", entry.CooldownUntil)
	}
}

func TestEntryCapacityHardLimit(t *testing.T) {
	p := impl.NewCacheAdmissionPolicy(impl.AdmissionConfig{
		Capacity:              2,
		ObserveAccesses:       2,
		ProbationHits:         5,
		ProbationSharePercent: 20,
		Cooldown:              10 * time.Minute,
		MaxRejections:         8,
	})
	p.SetNow(cacheBase)
	if err := p.SetWatermark(10, 100); err != nil {
		t.Fatalf("SetWatermark failed: %v", err)
	}
	admitKey(t, p, "cache:a")
	admitKey(t, p, "cache:b")

	admission := admitKey(t, p, "cache:c")
	if admission.Admitted {
		t.Fatalf("third key admitted over capacity: %+v", admission)
	}
	if admission.Reason != impl.ReasonCapacityFull {
		t.Fatalf("capacity rejection reason = %q, want %q", admission.Reason, impl.ReasonCapacityFull)
	}
	if got := len(p.Entries()); got != 2 {
		t.Fatalf("entries after capacity rejection = %d, want 2", got)
	}
	if _, ok := p.Segment("cache:c"); ok {
		t.Fatal("capacity-rejected key stored, want no entry")
	}
}

func TestSetWatermarkValidationAndLevels(t *testing.T) {
	p := newCachePolicy(t)
	for _, tc := range []struct {
		used     int
		capacity int
	}{
		{-1, 100},
		{10, 0},
		{101, 100},
	} {
		if err := p.SetWatermark(tc.used, tc.capacity); !errors.Is(err, impl.ErrInvalidWatermark) {
			t.Fatalf("SetWatermark(%d, %d) error = %v, want ErrInvalidWatermark", tc.used, tc.capacity, err)
		}
	}
	cases := []struct {
		used  int
		level string
	}{
		{10, impl.WatermarkRelaxed},
		{90, impl.WatermarkTight},
		{99, impl.WatermarkReject},
	}
	for _, tc := range cases {
		if err := p.SetWatermark(tc.used, 100); err != nil {
			t.Fatalf("SetWatermark(%d, 100) failed: %v", tc.used, err)
		}
		state := p.Watermark()
		if state.Level != tc.level || state.Used != tc.used || state.Capacity != 100 {
			t.Fatalf("Watermark after %d/100 = %+v, want level %q", tc.used, state, tc.level)
		}
	}
}

func TestEvictRemovesEntry(t *testing.T) {
	p := newCachePolicy(t)
	admitKey(t, p, "cache:a")
	if err := p.Evict("cache:a"); err != nil {
		t.Fatalf("Evict failed: %v", err)
	}
	if _, ok := p.Segment("cache:a"); ok {
		t.Fatal("evicted key still present")
	}
	if got := len(p.Entries()); got != 0 {
		t.Fatalf("entries after evict = %d, want 0", got)
	}
	if err := p.Evict("cache:a"); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("repeat Evict error = %v, want ErrEntryNotFound", err)
	}
}

func TestSnapshotRestoreSegmentsAndWatermark(t *testing.T) {
	p := newCachePolicy(t)
	toOfficial(t, p, "cache:hot")
	toProbation(t, p, "cache:try")
	if _, err := p.Demote("cache:try", "stale"); err != nil {
		t.Fatalf("Demote failed: %v", err)
	}
	if err := p.SetWatermark(90, 100); err != nil {
		t.Fatalf("SetWatermark failed: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned empty payload")
	}

	restored := newCachePolicy(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if state := restored.Watermark(); state.Level != impl.WatermarkTight || state.Used != 90 {
		t.Fatalf("restored watermark = %+v, want tight 90/100", state)
	}
	if entry, ok := restored.Segment("cache:hot"); !ok || entry.Segment != impl.SegmentOfficial {
		t.Fatalf("restored official = %+v/%v, want official", entry, ok)
	}
	if entry, ok := restored.Segment("cache:try"); !ok || entry.Segment != impl.SegmentCooling {
		t.Fatalf("restored cooling = %+v/%v, want cooling", entry, ok)
	}
	purged, err := restored.PurgeCooling(cacheBase.Add(10 * time.Minute))
	if err != nil {
		t.Fatalf("restored PurgeCooling failed: %v", err)
	}
	if purged != 1 {
		t.Fatalf("restored purge count = %d, want 1", purged)
	}
	if err := restored.Restore([]byte(`{"entries":[`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if entry, _ := restored.Segment("cache:hot"); entry.Segment != impl.SegmentOfficial {
		t.Fatalf("official after malformed restore = %q, want official", entry.Segment)
	}
}

func TestConcurrentAdmitCreatesOneEntry(t *testing.T) {
	p := newCachePolicy(t)

	const workers = 8
	admissions := make([]impl.Admission, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			admissions[i], errs[i] = p.Admit("cache:shared")
		}(i)
	}
	close(start)
	wg.Wait()

	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent Admit[%d] error = %v", i, errs[i])
		}
		if !admissions[i].Admitted || admissions[i].Segment != impl.SegmentObserving {
			t.Fatalf("concurrent admission[%d] = %+v, want admitted observing", i, admissions[i])
		}
	}
	if got := len(p.Entries()); got != 1 {
		t.Fatalf("entries after concurrent admit = %d, want 1", got)
	}
	accessKey(t, p, "cache:shared", 2)
	entry, err := p.PromoteProbation("cache:shared")
	if err != nil {
		t.Fatalf("PromoteProbation after concurrent admit failed: %v", err)
	}
	if entry.Segment != impl.SegmentProbation {
		t.Fatalf("segment after promotion = %q, want probation", entry.Segment)
	}
	if entry.Accesses != 2 {
		t.Fatalf("accesses after concurrent admit = %d, want 2", entry.Accesses)
	}
}
