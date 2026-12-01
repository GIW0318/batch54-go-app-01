package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-file-05"
)

var prunerBaseTime = time.Date(2026, 6, 15, 8, 0, 0, 0, time.UTC)

func newPruner() *impl.FileRetentionPruner {
	return impl.NewFileRetentionPruner(impl.RetentionConfig{
		MaxVersionsPerFile: 10,
		DefaultPolicy:      impl.RetentionPolicy{KeepRecent: 2, MinRetentionDays: 0},
	})
}

func createFile(t *testing.T, p *impl.FileRetentionPruner, fileID string) impl.FileRecord {
	t.Helper()
	record, err := p.CreateFile(fileID)
	if err != nil {
		t.Fatalf("CreateFile(%q) failed: %v", fileID, err)
	}
	return record
}

func addVersion(t *testing.T, p *impl.FileRetentionPruner, fileID, content string) impl.FileVersion {
	t.Helper()
	version, err := p.AddVersion(fileID, content)
	if err != nil {
		t.Fatalf("AddVersion(%q) failed: %v", fileID, err)
	}
	return version
}

func versionState(t *testing.T, p *impl.FileRetentionPruner, fileID string, version int) impl.FileVersion {
	t.Helper()
	got, ok := p.VersionState(fileID, version)
	if !ok {
		t.Fatalf("VersionState(%q,%d) not found", fileID, version)
	}
	return got
}

func TestAddVersionSequentialAndHead(t *testing.T) {
	p := newPruner()
	p.SetNow(prunerBaseTime)
	record := createFile(t, p, "contract-1")
	if record.HeadVersion != 0 || record.VersionCount != 0 {
		t.Fatalf("new file record = %+v, want empty", record)
	}
	if record.Policy.KeepRecent != 2 {
		t.Fatalf("new file policy = %+v, want default keep 2", record.Policy)
	}

	first := addVersion(t, p, "contract-1", "clause-v1")
	if first.Version != 1 || first.State != impl.VersionStateLive {
		t.Fatalf("first version = %+v, want live version 1", first)
	}
	if first.Size != len("clause-v1") || !first.CreatedAt.Equal(prunerBaseTime) {
		t.Fatalf("first version size/time = %d/%v", first.Size, first.CreatedAt)
	}
	second := addVersion(t, p, "contract-1", "clause-v1-plus")
	if second.Version != 2 {
		t.Fatalf("second version = %d, want 2", second.Version)
	}
	record, ok := p.FileState("contract-1")
	if !ok || record.HeadVersion != 2 || record.VersionCount != 2 {
		t.Fatalf("file state = %+v, ok=%v", record, ok)
	}
	if _, err := p.CreateFile("contract-1"); !errors.Is(err, impl.ErrFileExists) {
		t.Fatalf("duplicate CreateFile error = %v, want ErrFileExists", err)
	}
}

func TestAddVersionValidationAndLimit(t *testing.T) {
	p := impl.NewFileRetentionPruner(impl.RetentionConfig{
		MaxVersionsPerFile: 2,
		DefaultPolicy:      impl.RetentionPolicy{KeepRecent: 1, MinRetentionDays: 0},
	})
	p.SetNow(prunerBaseTime)
	if _, err := p.CreateFile("  "); !errors.Is(err, impl.ErrInvalidFileID) {
		t.Fatalf("blank CreateFile error = %v, want ErrInvalidFileID", err)
	}
	createFile(t, p, "contract-1")
	if _, err := p.AddVersion("contract-1", "  "); !errors.Is(err, impl.ErrInvalidContent) {
		t.Fatalf("blank content error = %v, want ErrInvalidContent", err)
	}
	if _, err := p.AddVersion("contract-404", "x"); !errors.Is(err, impl.ErrFileNotFound) {
		t.Fatalf("unknown file error = %v, want ErrFileNotFound", err)
	}
	addVersion(t, p, "contract-1", "v1")
	addVersion(t, p, "contract-1", "v2")
	if _, err := p.AddVersion("contract-1", "v3"); !errors.Is(err, impl.ErrVersionLimit) {
		t.Fatalf("version limit error = %v, want ErrVersionLimit", err)
	}
	record, _ := p.FileState("contract-1")
	if record.HeadVersion != 2 || record.VersionCount != 2 {
		t.Fatalf("file after rejected version = %+v", record)
	}
}

func TestSetPolicyValidation(t *testing.T) {
	p := newPruner()
	createFile(t, p, "contract-1")

	if _, err := p.SetPolicy("contract-1", impl.RetentionPolicy{KeepRecent: 0, MinRetentionDays: 0}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("zero keep recent error = %v, want ErrInvalidPolicy", err)
	}
	if _, err := p.SetPolicy("contract-1", impl.RetentionPolicy{KeepRecent: 1, MinRetentionDays: -1}); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("negative retention days error = %v, want ErrInvalidPolicy", err)
	}
	if _, err := p.SetPolicy("contract-404", impl.RetentionPolicy{KeepRecent: 1}); !errors.Is(err, impl.ErrFileNotFound) {
		t.Fatalf("unknown file policy error = %v, want ErrFileNotFound", err)
	}
	record, err := p.SetPolicy("contract-1", impl.RetentionPolicy{KeepRecent: 1, MinRetentionDays: 0})
	if err != nil {
		t.Fatalf("SetPolicy failed: %v", err)
	}
	if record.Policy.KeepRecent != 1 {
		t.Fatalf("policy after set = %+v", record.Policy)
	}
}

func TestPlanPruneSelectsCandidates(t *testing.T) {
	p := newPruner()
	p.SetNow(prunerBaseTime)
	createFile(t, p, "contract-1")
	for i := 0; i < 4; i++ {
		addVersion(t, p, "contract-1", "content")
	}

	plan, err := p.PlanPrune("contract-1")
	if err != nil {
		t.Fatalf("PlanPrune failed: %v", err)
	}
	if len(plan.Candidates) != 2 || plan.Candidates[0] != 1 || plan.Candidates[1] != 2 {
		t.Fatalf("candidates = %v, want [1 2]", plan.Candidates)
	}
	if len(plan.Protected) != 2 || plan.Protected[0] != 3 || plan.Protected[1] != 4 {
		t.Fatalf("protected = %v, want [3 4]", plan.Protected)
	}
	if !plan.GeneratedAt.Equal(prunerBaseTime) || plan.Policy.KeepRecent != 2 {
		t.Fatalf("plan meta = %+v", plan)
	}
	if got := versionState(t, p, "contract-1", 1); got.State != impl.VersionStatePrunable {
		t.Fatalf("version 1 state = %q, want prunable", got.State)
	}
	if got := versionState(t, p, "contract-1", 2); got.State != impl.VersionStatePrunable {
		t.Fatalf("version 2 state = %q, want prunable", got.State)
	}
	if got := versionState(t, p, "contract-1", 4); got.State != impl.VersionStateLive {
		t.Fatalf("head state = %q, want live", got.State)
	}
}

func TestPlanPruneExcludesHeadAndHeld(t *testing.T) {
	p := newPruner()
	p.SetNow(prunerBaseTime)
	createFile(t, p, "contract-1")
	for i := 0; i < 3; i++ {
		addVersion(t, p, "contract-1", "content")
	}
	if _, err := p.SetPolicy("contract-1", impl.RetentionPolicy{KeepRecent: 1, MinRetentionDays: 0}); err != nil {
		t.Fatalf("SetPolicy failed: %v", err)
	}
	held, err := p.HoldVersion("contract-1", 2, "litigation hold")
	if err != nil {
		t.Fatalf("HoldVersion failed: %v", err)
	}
	if !held.Held || held.HoldReason != "litigation hold" {
		t.Fatalf("held version = %+v", held)
	}

	plan, err := p.PlanPrune("contract-1")
	if err != nil {
		t.Fatalf("PlanPrune failed: %v", err)
	}
	if len(plan.Candidates) != 1 || plan.Candidates[0] != 1 {
		t.Fatalf("candidates = %v, want [1]", plan.Candidates)
	}
	if len(plan.Protected) != 2 || plan.Protected[0] != 2 || plan.Protected[1] != 3 {
		t.Fatalf("protected = %v, want [2 3]", plan.Protected)
	}
}

func TestExecutePruneRemovesCandidates(t *testing.T) {
	p := newPruner()
	p.SetNow(prunerBaseTime)
	createFile(t, p, "contract-1")
	for i := 0; i < 4; i++ {
		addVersion(t, p, "contract-1", "content")
	}
	if _, err := p.PlanPrune("contract-1"); err != nil {
		t.Fatalf("PlanPrune failed: %v", err)
	}

	p.SetNow(prunerBaseTime.Add(time.Hour))
	result, err := p.ExecutePrune("contract-1")
	if err != nil {
		t.Fatalf("ExecutePrune failed: %v", err)
	}
	if len(result.Pruned) != 2 || result.Pruned[0] != 1 || result.Pruned[1] != 2 {
		t.Fatalf("pruned = %v, want [1 2]", result.Pruned)
	}
	if len(result.Skipped) != 0 {
		t.Fatalf("skipped = %+v, want none", result.Skipped)
	}
	if !result.ExecutedAt.Equal(prunerBaseTime.Add(time.Hour)) {
		t.Fatalf("executed at = %v", result.ExecutedAt)
	}
	pruned := versionState(t, p, "contract-1", 1)
	if pruned.State != impl.VersionStatePruned || pruned.Content != "" || pruned.Size != 0 {
		t.Fatalf("pruned version = %+v", pruned)
	}
	if !pruned.PrunedAt.Equal(prunerBaseTime.Add(time.Hour)) {
		t.Fatalf("pruned at = %v", pruned.PrunedAt)
	}
	if head := versionState(t, p, "contract-1", 4); head.State != impl.VersionStateLive {
		t.Fatalf("head state = %q, want live", head.State)
	}
}

func TestExecutePruneRechecksHold(t *testing.T) {
	p := newPruner()
	p.SetNow(prunerBaseTime)
	createFile(t, p, "contract-1")
	for i := 0; i < 4; i++ {
		addVersion(t, p, "contract-1", "content")
	}
	if _, err := p.PlanPrune("contract-1"); err != nil {
		t.Fatalf("PlanPrune failed: %v", err)
	}
	if _, err := p.HoldVersion("contract-1", 2, "late hold"); err != nil {
		t.Fatalf("HoldVersion after plan failed: %v", err)
	}

	result, err := p.ExecutePrune("contract-1")
	if err != nil {
		t.Fatalf("ExecutePrune failed: %v", err)
	}
	if len(result.Pruned) != 1 || result.Pruned[0] != 1 {
		t.Fatalf("pruned = %v, want [1]", result.Pruned)
	}
	if len(result.Skipped) != 1 || result.Skipped[0].Version != 2 || result.Skipped[0].Reason == "" {
		t.Fatalf("skipped = %+v, want version 2 with a reason", result.Skipped)
	}
	second := versionState(t, p, "contract-1", 2)
	if second.State != impl.VersionStateLive || !second.Held {
		t.Fatalf("skipped version = %+v, want live and held", second)
	}
}

func TestExecutePruneRechecksRestoreSource(t *testing.T) {
	p := newPruner()
	p.SetNow(prunerBaseTime)
	createFile(t, p, "contract-1")
	for i := 0; i < 4; i++ {
		addVersion(t, p, "contract-1", "content")
	}
	if _, err := p.PlanPrune("contract-1"); err != nil {
		t.Fatalf("PlanPrune failed: %v", err)
	}
	restored, err := p.RestoreVersion("contract-1", 2)
	if err != nil {
		t.Fatalf("RestoreVersion(2) failed: %v", err)
	}
	if restored.NewVersion != 5 || restored.SourceVersion != 2 {
		t.Fatalf("restore record = %+v", restored)
	}

	result, err := p.ExecutePrune("contract-1")
	if err != nil {
		t.Fatalf("ExecutePrune failed: %v", err)
	}
	if len(result.Pruned) != 1 || result.Pruned[0] != 1 {
		t.Fatalf("pruned = %v, want [1]", result.Pruned)
	}
	if len(result.Skipped) != 1 || result.Skipped[0].Version != 2 || result.Skipped[0].Reason == "" {
		t.Fatalf("skipped = %+v, want version 2 with a reason", result.Skipped)
	}
	if source := versionState(t, p, "contract-1", 2); source.State != impl.VersionStateLive {
		t.Fatalf("restore source state = %q, want live", source.State)
	}
}

func TestExecutePruneRequiresPlan(t *testing.T) {
	p := newPruner()
	p.SetNow(prunerBaseTime)
	createFile(t, p, "contract-1")
	for i := 0; i < 4; i++ {
		addVersion(t, p, "contract-1", "content")
	}

	if _, err := p.ExecutePrune("contract-1"); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("execute without plan error = %v, want ErrNoPlan", err)
	}
	if _, err := p.PlanPrune("contract-1"); err != nil {
		t.Fatalf("PlanPrune failed: %v", err)
	}
	if _, err := p.ExecutePrune("contract-1"); err != nil {
		t.Fatalf("first ExecutePrune failed: %v", err)
	}
	if _, err := p.ExecutePrune("contract-1"); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("second execute error = %v, want ErrNoPlan", err)
	}
}

func TestRestoreDerivesNewVersion(t *testing.T) {
	p := newPruner()
	p.SetNow(prunerBaseTime)
	createFile(t, p, "contract-1")
	for i := 0; i < 4; i++ {
		addVersion(t, p, "contract-1", "content")
	}
	original := versionState(t, p, "contract-1", 1)

	p.SetNow(prunerBaseTime.Add(2 * time.Hour))
	restored, err := p.RestoreVersion("contract-1", 1)
	if err != nil {
		t.Fatalf("RestoreVersion failed: %v", err)
	}
	if restored.NewVersion != 5 || restored.SourceVersion != 1 {
		t.Fatalf("restore record = %+v, want new 5 from 1", restored)
	}
	if !restored.DerivedAt.Equal(prunerBaseTime.Add(2 * time.Hour)) {
		t.Fatalf("derived at = %v", restored.DerivedAt)
	}
	derived := versionState(t, p, "contract-1", 5)
	if derived.State != impl.VersionStateLive || derived.DerivedFrom != 1 || derived.Content != original.Content {
		t.Fatalf("derived version = %+v", derived)
	}
	if !derived.CreatedAt.Equal(prunerBaseTime.Add(2 * time.Hour)) {
		t.Fatalf("derived created at = %v", derived.CreatedAt)
	}
	source := versionState(t, p, "contract-1", 1)
	if source.Content != original.Content || source.DerivedFrom != 0 || source.State != impl.VersionStateLive {
		t.Fatalf("source version changed: %+v", source)
	}
	record, _ := p.FileState("contract-1")
	if record.HeadVersion != 5 || record.VersionCount != 5 {
		t.Fatalf("file after restore = %+v", record)
	}
	if got, ok := p.RestoreSource("contract-1", 5); !ok || got != 1 {
		t.Fatalf("RestoreSource(5) = %d,%v, want 1,true", got, ok)
	}
	if got, ok := p.RestoreSource("contract-1", 4); ok || got != 0 {
		t.Fatalf("RestoreSource(4) = %d,%v, want 0,false", got, ok)
	}
}

func TestRestorePrunedVersionRejected(t *testing.T) {
	p := newPruner()
	p.SetNow(prunerBaseTime)
	createFile(t, p, "contract-1")
	for i := 0; i < 4; i++ {
		addVersion(t, p, "contract-1", "content")
	}
	if _, err := p.PlanPrune("contract-1"); err != nil {
		t.Fatalf("PlanPrune failed: %v", err)
	}
	if _, err := p.ExecutePrune("contract-1"); err != nil {
		t.Fatalf("ExecutePrune failed: %v", err)
	}

	before, _ := p.FileState("contract-1")
	if _, err := p.RestoreVersion("contract-1", 1); !errors.Is(err, impl.ErrVersionPruned) {
		t.Fatalf("restore pruned error = %v, want ErrVersionPruned", err)
	}
	after, _ := p.FileState("contract-1")
	if after.VersionCount != before.VersionCount || after.HeadVersion != before.HeadVersion {
		t.Fatalf("file changed by rejected restore: before %+v after %+v", before, after)
	}
	if _, ok := p.VersionState("contract-1", 5); ok {
		t.Fatal("rejected restore created version 5")
	}
}

func TestHoldReleaseChangesCandidacy(t *testing.T) {
	p := newPruner()
	p.SetNow(prunerBaseTime)
	createFile(t, p, "contract-1")
	for i := 0; i < 3; i++ {
		addVersion(t, p, "contract-1", "content")
	}
	if _, err := p.SetPolicy("contract-1", impl.RetentionPolicy{KeepRecent: 1, MinRetentionDays: 0}); err != nil {
		t.Fatalf("SetPolicy failed: %v", err)
	}
	if _, err := p.HoldVersion("contract-1", 1, "  "); !errors.Is(err, impl.ErrInvalidReason) {
		t.Fatalf("blank hold reason error = %v, want ErrInvalidReason", err)
	}
	if _, err := p.HoldVersion("contract-1", 1, "review"); err != nil {
		t.Fatalf("HoldVersion failed: %v", err)
	}
	if _, err := p.HoldVersion("contract-1", 1, "again"); !errors.Is(err, impl.ErrAlreadyHeld) {
		t.Fatalf("second hold error = %v, want ErrAlreadyHeld", err)
	}
	plan, err := p.PlanPrune("contract-1")
	if err != nil {
		t.Fatalf("PlanPrune failed: %v", err)
	}
	if len(plan.Candidates) != 1 || plan.Candidates[0] != 2 {
		t.Fatalf("candidates with hold = %v, want [2]", plan.Candidates)
	}
	if _, err := p.ReleaseHold("contract-1", 2); !errors.Is(err, impl.ErrNotHeld) {
		t.Fatalf("release unheld version error = %v, want ErrNotHeld", err)
	}
	if _, err := p.ReleaseHold("contract-1", 1); err != nil {
		t.Fatalf("ReleaseHold failed: %v", err)
	}
	plan, err = p.PlanPrune("contract-1")
	if err != nil {
		t.Fatalf("second PlanPrune failed: %v", err)
	}
	if len(plan.Candidates) != 2 || plan.Candidates[0] != 1 || plan.Candidates[1] != 2 {
		t.Fatalf("candidates after release = %v, want [1 2]", plan.Candidates)
	}
}

func TestPlanProtectsRestoreSource(t *testing.T) {
	p := newPruner()
	p.SetNow(prunerBaseTime)
	createFile(t, p, "contract-1")
	for i := 0; i < 4; i++ {
		addVersion(t, p, "contract-1", "content")
	}
	if _, err := p.RestoreVersion("contract-1", 1); err != nil {
		t.Fatalf("RestoreVersion failed: %v", err)
	}
	plan, err := p.PlanPrune("contract-1")
	if err != nil {
		t.Fatalf("PlanPrune failed: %v", err)
	}
	if len(plan.Candidates) != 2 || plan.Candidates[0] != 2 || plan.Candidates[1] != 3 {
		t.Fatalf("candidates = %v, want [2 3]", plan.Candidates)
	}
	if len(plan.Protected) != 3 || plan.Protected[0] != 1 || plan.Protected[1] != 4 || plan.Protected[2] != 5 {
		t.Fatalf("protected = %v, want [1 4 5]", plan.Protected)
	}
}

func TestSnapshotRestoreKeepsPrunedTombstones(t *testing.T) {
	p := newPruner()
	p.SetNow(prunerBaseTime)
	createFile(t, p, "contract-1")
	for i := 0; i < 4; i++ {
		addVersion(t, p, "contract-1", "content")
	}
	if _, err := p.HoldVersion("contract-1", 3, "audit hold"); err != nil {
		t.Fatalf("HoldVersion failed: %v", err)
	}
	if _, err := p.PlanPrune("contract-1"); err != nil {
		t.Fatalf("PlanPrune failed: %v", err)
	}
	if _, err := p.ExecutePrune("contract-1"); err != nil {
		t.Fatalf("ExecutePrune failed: %v", err)
	}

	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPruner()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := versionState(t, restored, "contract-1", 1); got.State != impl.VersionStatePruned {
		t.Fatalf("restored version 1 state = %q, want pruned", got.State)
	}
	if _, err := restored.RestoreVersion("contract-1", 1); !errors.Is(err, impl.ErrVersionPruned) {
		t.Fatalf("restored pruned restore error = %v, want ErrVersionPruned", err)
	}
	held := versionState(t, restored, "contract-1", 3)
	if !held.Held || held.HoldReason != "audit hold" {
		t.Fatalf("restored hold = %+v", held)
	}
	record, _ := restored.FileState("contract-1")
	if record.HeadVersion != 4 || record.VersionCount != 4 {
		t.Fatalf("restored file = %+v", record)
	}
	if _, err := restored.ExecutePrune("contract-1"); !errors.Is(err, impl.ErrNoPlan) {
		t.Fatalf("executed plan survived restore: %v", err)
	}
	next := addVersion(t, restored, "contract-1", "v5")
	if next.Version != 5 {
		t.Fatalf("version after restore = %d, want 5", next.Version)
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	p := newPruner()
	p.SetNow(prunerBaseTime)
	createFile(t, p, "contract-1")
	addVersion(t, p, "contract-1", "v1")
	addVersion(t, p, "contract-1", "v2")

	if err := p.Restore([]byte(`{"files":[{"file_id":"contract-1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	record, ok := p.FileState("contract-1")
	if !ok || record.HeadVersion != 2 || record.VersionCount != 2 {
		t.Fatalf("file lost after malformed restore: %+v", record)
	}
	if got := versionState(t, p, "contract-1", 1); got.Content != "v1" || got.State != impl.VersionStateLive {
		t.Fatalf("version changed after malformed restore: %+v", got)
	}
}
