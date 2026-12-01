package task

import (
	"errors"
	"regexp"
	"testing"
	"time"

	impl "gsb/batch54-go-app-io-01"
)

var importTestNow = time.Date(2026, 4, 20, 14, 0, 0, 0, time.UTC)

const tenLineSource = "p01,Keyboard,100\n" +
	"p02,Mouse,50\n" +
	"p03,Monitor,300\n" +
	"p04,Chair,220\n" +
	"p05,Desk,450\n" +
	"p06,Lamp,35\n" +
	"p07,Cable,12\n" +
	"p08,Dock,180\n" +
	"broken-row\n" +
	"p10,Speaker,abc"

func newImportModule() *impl.ImportExportPlanPreview {
	p := impl.NewImportExportPlanPreview(impl.ImportConfig{
		MaxRows:  500,
		PlanTTL:  24 * time.Hour,
		MaxPlans: 8,
	})
	p.SetNow(importTestNow)
	return p
}

func uploadSource(t *testing.T, p *impl.ImportExportPlanPreview, name, body string) impl.SourceRef {
	t.Helper()
	ref, err := p.UploadSource(name, []byte(body))
	if err != nil {
		t.Fatalf("UploadSource(%q) failed: %v", name, err)
	}
	return ref
}

func registerMapping(t *testing.T, p *impl.ImportExportPlanPreview, version int, fields []string) impl.MappingSpec {
	t.Helper()
	spec, err := p.RegisterMapping(version, fields)
	if err != nil {
		t.Fatalf("RegisterMapping(%d) failed: %v", version, err)
	}
	return spec
}

func previewSource(t *testing.T, p *impl.ImportExportPlanPreview, sourceID string, mappingVersion int) impl.ImportPlan {
	t.Helper()
	plan, err := p.Preview(sourceID, mappingVersion)
	if err != nil {
		t.Fatalf("Preview(%q, %d) failed: %v", sourceID, mappingVersion, err)
	}
	return plan
}

func planRecord(t *testing.T, p *impl.ImportExportPlanPreview, planID string) impl.ImportPlan {
	t.Helper()
	plan, ok := p.GetPlan(planID)
	if !ok {
		t.Fatalf("GetPlan(%q) not found", planID)
	}
	return plan
}

func TestUploadSourceValidation(t *testing.T) {
	p := newImportModule()

	if _, err := p.UploadSource("  ", []byte("p01,Keyboard,100")); !errors.Is(err, impl.ErrInvalidSource) {
		t.Fatalf("blank source name error = %v, want ErrInvalidSource", err)
	}
	if _, err := p.UploadSource("empty.csv", nil); !errors.Is(err, impl.ErrEmptySource) {
		t.Fatalf("empty source error = %v, want ErrEmptySource", err)
	}
	ref := uploadSource(t, p, "catalog.csv", "p01,Keyboard,100\np02,Mouse,50")
	if ref.SourceID == "" || ref.Revision != 1 {
		t.Fatalf("uploaded source = %+v, want identifier and revision 1", ref)
	}
	if ref.Bytes != len("p01,Keyboard,100\np02,Mouse,50") {
		t.Fatalf("source bytes = %d, want %d", ref.Bytes, len("p01,Keyboard,100\np02,Mouse,50"))
	}
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(ref.Fingerprint) {
		t.Fatalf("fingerprint %q is not a lowercase sha256 hex digest", ref.Fingerprint)
	}
	second := uploadSource(t, p, "catalog-2.csv", "p03,Monitor,300")
	if second.SourceID == ref.SourceID {
		t.Fatalf("second upload reused source identifier %q", second.SourceID)
	}
}

func TestReplaceSourceBumpsRevision(t *testing.T) {
	p := newImportModule()
	ref := uploadSource(t, p, "catalog.csv", "p01,Keyboard,100\np02,Mouse,50")

	replaced, err := p.ReplaceSource(ref.SourceID, []byte("p01,Keyboard,100\np02,Mouse,50\np03,Monitor,300"))
	if err != nil {
		t.Fatalf("ReplaceSource failed: %v", err)
	}
	if replaced.Revision != 2 {
		t.Fatalf("revision = %d, want 2", replaced.Revision)
	}
	if replaced.Bytes == ref.Bytes {
		t.Fatalf("bytes did not change: %d", replaced.Bytes)
	}
	if replaced.Fingerprint == ref.Fingerprint {
		t.Fatal("fingerprint did not change after content replacement")
	}
	if _, err := p.ReplaceSource("src-999", []byte("p01,Keyboard,100")); !errors.Is(err, impl.ErrSourceNotFound) {
		t.Fatalf("unknown source error = %v, want ErrSourceNotFound", err)
	}
	if _, err := p.ReplaceSource(ref.SourceID, nil); !errors.Is(err, impl.ErrEmptySource) {
		t.Fatalf("empty replacement error = %v, want ErrEmptySource", err)
	}
}

func TestRegisterMappingValidation(t *testing.T) {
	p := newImportModule()

	if _, err := p.RegisterMapping(0, []string{"id", "name", "amount"}); !errors.Is(err, impl.ErrInvalidMapping) {
		t.Fatalf("zero version error = %v, want ErrInvalidMapping", err)
	}
	if _, err := p.RegisterMapping(1, []string{"id", "name"}); !errors.Is(err, impl.ErrInvalidMapping) {
		t.Fatalf("short field list error = %v, want ErrInvalidMapping", err)
	}
	spec := registerMapping(t, p, 1, []string{"id", "name", "amount"})
	if spec.Version != 1 || len(spec.Fields) != 3 {
		t.Fatalf("mapping = %+v, want version 1 with 3 fields", spec)
	}
	if _, err := p.RegisterMapping(1, []string{"id", "name", "amount"}); !errors.Is(err, impl.ErrMappingExists) {
		t.Fatalf("duplicate mapping error = %v, want ErrMappingExists", err)
	}
	registerMapping(t, p, 2, []string{"id", "label", "amount"})
	current, ok := p.CurrentMapping()
	if !ok || current.Version != 2 {
		t.Fatalf("current mapping = %+v ok=%v, want version 2", current, ok)
	}
}

func TestPreviewProducesRowDecisions(t *testing.T) {
	p := newImportModule()
	ref := uploadSource(t, p, "catalog.csv", tenLineSource)
	registerMapping(t, p, 1, []string{"id", "name", "amount"})

	plan := previewSource(t, p, ref.SourceID, 1)
	if plan.PlanID == "" || plan.State != impl.PlanStateReady {
		t.Fatalf("plan = %+v, want ready with identifier", plan)
	}
	if plan.SourceID != ref.SourceID || plan.Fingerprint != ref.Fingerprint || plan.MappingVersion != 1 {
		t.Fatalf("plan binding = %+v, want source and mapping version 1", plan)
	}
	if want := importTestNow.Add(24 * time.Hour); !plan.ExpiresAt.Equal(want) {
		t.Fatalf("plan expiry = %v, want %v", plan.ExpiresAt, want)
	}
	if plan.InsertCount != 8 || plan.UpdateCount != 0 || plan.RejectCount != 2 {
		t.Fatalf("plan counts = insert %d update %d reject %d, want 8/0/2", plan.InsertCount, plan.UpdateCount, plan.RejectCount)
	}
	if len(plan.Rows) != 10 {
		t.Fatalf("plan rows = %d, want 10", len(plan.Rows))
	}
	var rejects []impl.RowDecision
	for _, row := range plan.Rows {
		if row.Action == impl.RowActionReject {
			rejects = append(rejects, row)
		}
	}
	if len(rejects) != 2 {
		t.Fatalf("reject rows = %v, want 2", rejects)
	}
	if rejects[0].Line != 9 || rejects[0].Reason != impl.RejectReasonFieldCount {
		t.Fatalf("first reject = %+v, want line 9 field_count", rejects[0])
	}
	if rejects[1].Line != 10 || rejects[1].Reason != impl.RejectReasonBadAmount || rejects[1].TargetID != "p10" {
		t.Fatalf("second reject = %+v, want line 10 bad_amount for p10", rejects[1])
	}
}

func TestPreviewRowLimit(t *testing.T) {
	p := impl.NewImportExportPlanPreview(impl.ImportConfig{
		MaxRows:  3,
		PlanTTL:  time.Hour,
		MaxPlans: 4,
	})
	p.SetNow(importTestNow)
	ref := uploadSource(t, p, "catalog.csv", "p01,A,1\np02,B,2\np03,C,3\np04,D,4")
	registerMapping(t, p, 1, []string{"id", "name", "amount"})

	if _, err := p.Preview(ref.SourceID, 1); !errors.Is(err, impl.ErrTooManyRows) {
		t.Fatalf("row over limit error = %v, want ErrTooManyRows", err)
	}
}

func TestPreviewUnknownInputs(t *testing.T) {
	p := newImportModule()
	ref := uploadSource(t, p, "catalog.csv", "p01,Keyboard,100")
	registerMapping(t, p, 1, []string{"id", "name", "amount"})

	if _, err := p.Preview("src-999", 1); !errors.Is(err, impl.ErrSourceNotFound) {
		t.Fatalf("unknown source error = %v, want ErrSourceNotFound", err)
	}
	if _, err := p.Preview(ref.SourceID, 9); !errors.Is(err, impl.ErrMappingNotFound) {
		t.Fatalf("unknown mapping error = %v, want ErrMappingNotFound", err)
	}
}

func TestPreviewInsertVersusUpdate(t *testing.T) {
	p := newImportModule()
	mapping := registerMapping(t, p, 1, []string{"id", "name", "amount"})

	first := uploadSource(t, p, "first.csv", "p01,Keyboard,100\np02,Mouse,50")
	firstPlan := previewSource(t, p, first.SourceID, mapping.Version)
	if _, err := p.CommitPlan(firstPlan.PlanID); err != nil {
		t.Fatalf("first CommitPlan failed: %v", err)
	}

	second := uploadSource(t, p, "second.csv", "p01,Keyboard Pro,120\np03,Monitor,300")
	secondPlan := previewSource(t, p, second.SourceID, mapping.Version)
	if secondPlan.InsertCount != 1 || secondPlan.UpdateCount != 1 || secondPlan.RejectCount != 0 {
		t.Fatalf("second plan counts = %d/%d/%d, want insert 1 update 1 reject 0", secondPlan.InsertCount, secondPlan.UpdateCount, secondPlan.RejectCount)
	}
	if _, err := p.CommitPlan(secondPlan.PlanID); err != nil {
		t.Fatalf("second CommitPlan failed: %v", err)
	}
	rows := p.TargetRows()
	if len(rows) != 3 {
		t.Fatalf("target rows = %v, want 3 rows", rows)
	}
	byID := map[string]impl.TargetRow{}
	for _, row := range rows {
		byID[row.ID] = row
	}
	if got := byID["p01"]; got.Name != "Keyboard Pro" || got.Amount != 120 {
		t.Fatalf("updated row = %+v, want Keyboard Pro at 120", got)
	}
	if _, ok := byID["p03"]; !ok {
		t.Fatalf("inserted row p03 missing from %v", rows)
	}
}

func TestCommitAppliesPlannedRowsAndLedger(t *testing.T) {
	p := newImportModule()
	mapping := registerMapping(t, p, 1, []string{"id", "name", "amount"})
	ref := uploadSource(t, p, "catalog.csv", tenLineSource)
	plan := previewSource(t, p, ref.SourceID, mapping.Version)

	result, err := p.CommitPlan(plan.PlanID)
	if err != nil {
		t.Fatalf("CommitPlan failed: %v", err)
	}
	if result.Inserted != 8 || result.Updated != 0 || result.Rejected != 2 || result.State != impl.PlanStateCommitted {
		t.Fatalf("commit result = %+v, want 8 inserted 2 rejected committed", result)
	}
	if rows := p.TargetRows(); len(rows) != 8 {
		t.Fatalf("target rows = %d, want 8", len(rows))
	}
	rejected, err := p.RejectedRows(plan.PlanID)
	if err != nil {
		t.Fatalf("RejectedRows failed: %v", err)
	}
	if len(rejected) != 2 {
		t.Fatalf("rejected rows = %d, want 2", len(rejected))
	}
	if rejected[0].Line != 9 || rejected[0].Reason != impl.RejectReasonFieldCount {
		t.Fatalf("first rejected row = %+v, want line 9 field_count", rejected[0])
	}
	if rejected[1].Line != 10 || rejected[1].Reason != impl.RejectReasonBadAmount {
		t.Fatalf("second rejected row = %+v, want line 10 bad_amount", rejected[1])
	}
	if state := planRecord(t, p, plan.PlanID).State; state != impl.PlanStateCommitted {
		t.Fatalf("plan state = %q, want committed", state)
	}
	if _, err := p.RejectedRows("plan-999"); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("unknown plan ledger error = %v, want ErrPlanNotFound", err)
	}
}

func TestCommitRejectsFingerprintChange(t *testing.T) {
	p := newImportModule()
	mapping := registerMapping(t, p, 1, []string{"id", "name", "amount"})
	ref := uploadSource(t, p, "catalog.csv", tenLineSource)
	plan := previewSource(t, p, ref.SourceID, mapping.Version)

	replaced, err := p.ReplaceSource(ref.SourceID, []byte("p01,Keyboard,101"))
	if err != nil {
		t.Fatalf("ReplaceSource failed: %v", err)
	}
	if _, err := p.CommitPlan(plan.PlanID); !errors.Is(err, impl.ErrPlanInvalidated) {
		t.Fatalf("commit after source replacement error = %v, want ErrPlanInvalidated", err)
	}
	if rows := p.TargetRows(); len(rows) != 0 {
		t.Fatalf("target rows after invalid commit = %v, want empty", rows)
	}
	if state := planRecord(t, p, plan.PlanID).State; state != impl.PlanStateInvalidated {
		t.Fatalf("plan state = %q, want invalidated", state)
	}

	rebuilt, err := p.RebuildPlan(plan.PlanID)
	if err != nil {
		t.Fatalf("RebuildPlan failed: %v", err)
	}
	if rebuilt.PlanID == plan.PlanID || rebuilt.State != impl.PlanStateReady {
		t.Fatalf("rebuilt plan = %+v, want a new ready plan", rebuilt)
	}
	if rebuilt.Fingerprint != replaced.Fingerprint {
		t.Fatalf("rebuilt fingerprint = %q, want %q", rebuilt.Fingerprint, replaced.Fingerprint)
	}
	if rebuilt.InsertCount != 1 || rebuilt.RejectCount != 0 {
		t.Fatalf("rebuilt counts = insert %d reject %d, want 1/0", rebuilt.InsertCount, rebuilt.RejectCount)
	}
	if state := planRecord(t, p, plan.PlanID).State; state != impl.PlanStateInvalidated {
		t.Fatalf("old plan state after rebuild = %q, want invalidated", state)
	}
}

func TestCommitRejectsMappingVersionChange(t *testing.T) {
	p := newImportModule()
	registerMapping(t, p, 1, []string{"id", "name", "amount"})
	ref := uploadSource(t, p, "catalog.csv", tenLineSource)
	plan := previewSource(t, p, ref.SourceID, 1)

	registerMapping(t, p, 2, []string{"id", "label", "amount"})
	if _, err := p.CommitPlan(plan.PlanID); !errors.Is(err, impl.ErrPlanInvalidated) {
		t.Fatalf("commit after mapping change error = %v, want ErrPlanInvalidated", err)
	}
	if rows := p.TargetRows(); len(rows) != 0 {
		t.Fatalf("target rows after invalid commit = %v, want empty", rows)
	}
	if state := planRecord(t, p, plan.PlanID).State; state != impl.PlanStateInvalidated {
		t.Fatalf("plan state = %q, want invalidated", state)
	}
}

func TestDuplicateCommitReturnsFirstResult(t *testing.T) {
	p := newImportModule()
	mapping := registerMapping(t, p, 1, []string{"id", "name", "amount"})
	ref := uploadSource(t, p, "catalog.csv", tenLineSource)
	plan := previewSource(t, p, ref.SourceID, mapping.Version)

	first, err := p.CommitPlan(plan.PlanID)
	if err != nil {
		t.Fatalf("first CommitPlan failed: %v", err)
	}
	second, err := p.CommitPlan(plan.PlanID)
	if err != nil {
		t.Fatalf("second CommitPlan failed: %v", err)
	}
	if first != second {
		t.Fatalf("second commit result = %+v, want first result %+v", second, first)
	}
	if rows := p.TargetRows(); len(rows) != 8 {
		t.Fatalf("target rows after duplicate commit = %d, want 8", len(rows))
	}
}

func TestExpiredPlanRejected(t *testing.T) {
	p := newImportModule()
	mapping := registerMapping(t, p, 1, []string{"id", "name", "amount"})
	ref := uploadSource(t, p, "catalog.csv", tenLineSource)
	plan := previewSource(t, p, ref.SourceID, mapping.Version)

	p.SetNow(importTestNow.Add(25 * time.Hour))
	if _, err := p.CommitPlan(plan.PlanID); !errors.Is(err, impl.ErrPlanExpired) {
		t.Fatalf("expired commit error = %v, want ErrPlanExpired", err)
	}
	if rows := p.TargetRows(); len(rows) != 0 {
		t.Fatalf("target rows after expired commit = %v, want empty", rows)
	}
	if state := planRecord(t, p, plan.PlanID).State; state != impl.PlanStateExpired {
		t.Fatalf("plan state = %q, want expired", state)
	}

	rebuilt, err := p.RebuildPlan(plan.PlanID)
	if err != nil {
		t.Fatalf("RebuildPlan failed: %v", err)
	}
	if want := importTestNow.Add(49 * time.Hour); !rebuilt.ExpiresAt.Equal(want) {
		t.Fatalf("rebuilt expiry = %v, want %v", rebuilt.ExpiresAt, want)
	}
}

func TestCancelPlan(t *testing.T) {
	p := newImportModule()
	mapping := registerMapping(t, p, 1, []string{"id", "name", "amount"})
	ref := uploadSource(t, p, "catalog.csv", tenLineSource)
	plan := previewSource(t, p, ref.SourceID, mapping.Version)

	canceled, err := p.CancelPlan(plan.PlanID)
	if err != nil {
		t.Fatalf("CancelPlan failed: %v", err)
	}
	if canceled.State != impl.PlanStateCanceled {
		t.Fatalf("canceled state = %q, want canceled", canceled.State)
	}
	if _, err := p.CommitPlan(plan.PlanID); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("commit after cancel error = %v, want ErrStateConflict", err)
	}
	if _, err := p.CancelPlan(plan.PlanID); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second cancel error = %v, want ErrStateConflict", err)
	}
	if rejected, err := p.RejectedRows(plan.PlanID); err != nil || len(rejected) != 2 {
		t.Fatalf("ledger after cancel = %v, %v; want 2 rows", rejected, err)
	}
	if _, err := p.CancelPlan("plan-999"); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("unknown cancel error = %v, want ErrPlanNotFound", err)
	}
}

func TestSnapshotRestorePlansAndLedger(t *testing.T) {
	p := newImportModule()
	mapping := registerMapping(t, p, 1, []string{"id", "name", "amount"})
	ref := uploadSource(t, p, "catalog.csv", tenLineSource)
	plan := previewSource(t, p, ref.SourceID, mapping.Version)

	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewImportExportPlanPreview(impl.ImportConfig{
		MaxRows:  500,
		PlanTTL:  24 * time.Hour,
		MaxPlans: 8,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored.SetNow(importTestNow.Add(time.Hour))

	recovered := planRecord(t, restored, plan.PlanID)
	if recovered.State != impl.PlanStateReady || recovered.RejectCount != 2 || len(recovered.Rows) != 10 {
		t.Fatalf("restored plan = %+v, want ready with 10 rows and 2 rejects", recovered)
	}
	if recovered.Fingerprint != ref.Fingerprint || recovered.MappingVersion != 1 {
		t.Fatalf("restored binding = %+v, want original fingerprint and mapping", recovered)
	}
	if want := importTestNow.Add(24 * time.Hour); !recovered.ExpiresAt.Equal(want) {
		t.Fatalf("restored expiry = %v, want %v", recovered.ExpiresAt, want)
	}
	if rejected, err := restored.RejectedRows(plan.PlanID); err != nil || len(rejected) != 2 {
		t.Fatalf("restored ledger = %v, %v; want 2 rows", rejected, err)
	}
	if current, ok := restored.CurrentMapping(); !ok || current.Version != 1 {
		t.Fatalf("restored mapping = %+v ok=%v, want version 1", current, ok)
	}

	first, err := restored.CommitPlan(plan.PlanID)
	if err != nil {
		t.Fatalf("CommitPlan after restore failed: %v", err)
	}
	if first.Inserted != 8 || first.Rejected != 2 {
		t.Fatalf("commit after restore = %+v, want 8 inserted 2 rejected", first)
	}
	second, err := restored.CommitPlan(plan.PlanID)
	if err != nil {
		t.Fatalf("duplicate commit after restore failed: %v", err)
	}
	if first != second {
		t.Fatalf("duplicate result = %+v, want %+v", second, first)
	}
	if rows := restored.TargetRows(); len(rows) != 8 {
		t.Fatalf("target rows after restore commit = %d, want 8", len(rows))
	}
}

func TestMalformedSnapshotRejected(t *testing.T) {
	p := newImportModule()
	mapping := registerMapping(t, p, 1, []string{"id", "name", "amount"})
	ref := uploadSource(t, p, "catalog.csv", tenLineSource)
	plan := previewSource(t, p, ref.SourceID, mapping.Version)

	if err := p.Restore([]byte(`{"plans":[{"plan_id":"plan-1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	if state := planRecord(t, p, plan.PlanID).State; state != impl.PlanStateReady {
		t.Fatalf("plan state after malformed restore = %q, want ready", state)
	}
	if rows := p.TargetRows(); len(rows) != 0 {
		t.Fatalf("target rows after malformed restore = %v, want empty", rows)
	}
}
