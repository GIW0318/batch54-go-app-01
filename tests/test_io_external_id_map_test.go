package task

import (
	"errors"
	"fmt"
	"testing"
	"time"

	impl "gsb/batch54-go-app-io-05"
)

var idMapBaseTime = time.Date(2026, 7, 6, 9, 0, 0, 0, time.UTC)

func newIdMap() *impl.ImportExportExternalIdMap {
	return impl.NewImportExportExternalIdMap(impl.MapConfig{
		PlaceholderTTL:           10 * time.Minute,
		ClaimWait:                2 * time.Second,
		MaxMappingsPerSource:     50,
		MaxPlaceholdersPerSource: 10,
	})
}

func registerSource(t *testing.T, s *impl.ImportExportExternalIdMap, sourceID string) impl.Source {
	t.Helper()
	source, err := s.RegisterSource(sourceID)
	if err != nil {
		t.Fatalf("RegisterSource(%q) failed: %v", sourceID, err)
	}
	return source
}

func claimKey(t *testing.T, s *impl.ImportExportExternalIdMap, sourceID, externalKey, holder string) impl.ClaimResult {
	t.Helper()
	result, err := s.Claim(sourceID, externalKey, holder)
	if err != nil {
		t.Fatalf("Claim(%q,%q,%q) failed: %v", sourceID, externalKey, holder, err)
	}
	if result.Outcome != impl.ClaimOutcomeClaimed {
		t.Fatalf("Claim(%q,%q,%q) outcome = %q, want %q", sourceID, externalKey, holder, result.Outcome, impl.ClaimOutcomeClaimed)
	}
	return result
}

func confirmKey(t *testing.T, s *impl.ImportExportExternalIdMap, placeholderID, internalID, bizType string) impl.ExternalIdMapping {
	t.Helper()
	mapping, err := s.Confirm(placeholderID, internalID, bizType)
	if err != nil {
		t.Fatalf("Confirm(%q,%q,%q) failed: %v", placeholderID, internalID, bizType, err)
	}
	return mapping
}

func mapExternalKey(t *testing.T, s *impl.ImportExportExternalIdMap, sourceID, externalKey, internalID, bizType string) impl.ExternalIdMapping {
	t.Helper()
	result := claimKey(t, s, sourceID, externalKey, "importer")
	return confirmKey(t, s, result.Placeholder.PlaceholderID, internalID, bizType)
}

func TestRegisterSourceValidation(t *testing.T) {
	s := newIdMap()
	s.SetNow(idMapBaseTime)

	source := registerSource(t, s, "vendor-a")
	if source.Generation != 1 || source.State != impl.SourceStateActive {
		t.Fatalf("registered source = %+v, want generation 1 and active", source)
	}
	if !source.RegisteredAt.Equal(idMapBaseTime) {
		t.Fatalf("registered at = %v, want %v", source.RegisteredAt, idMapBaseTime)
	}
	if _, err := s.RegisterSource("vendor-a"); !errors.Is(err, impl.ErrSourceExists) {
		t.Fatalf("duplicate source error = %v, want ErrSourceExists", err)
	}
	if _, err := s.RegisterSource("   "); !errors.Is(err, impl.ErrInvalidSourceID) {
		t.Fatalf("blank source error = %v, want ErrInvalidSourceID", err)
	}
	stored, ok := s.SourceState("vendor-a")
	if !ok || stored.Generation != 1 {
		t.Fatalf("SourceState = %+v,%v, want generation 1", stored, ok)
	}
}

func TestClaimGrantsPlaceholder(t *testing.T) {
	s := newIdMap()
	s.SetNow(idMapBaseTime)
	registerSource(t, s, "vendor-a")

	result := claimKey(t, s, "vendor-a", "ext-1", "importer-1")
	placeholder := result.Placeholder
	if placeholder.State != impl.PlaceholderStateHeld || placeholder.Generation != 1 {
		t.Fatalf("placeholder = %+v, want held at generation 1", placeholder)
	}
	if placeholder.Holder != "importer-1" || placeholder.ExternalKey != "ext-1" {
		t.Fatalf("placeholder = %+v, want holder importer-1 for ext-1", placeholder)
	}
	if !placeholder.ExpiresAt.Equal(idMapBaseTime.Add(10 * time.Minute)) {
		t.Fatalf("placeholder expiry = %v, want %v", placeholder.ExpiresAt, idMapBaseTime.Add(10*time.Minute))
	}
	if got := s.PlaceholderCount("vendor-a"); got != 1 {
		t.Fatalf("placeholder count = %d, want 1", got)
	}
}

func TestClaimWaitsThenTimesOut(t *testing.T) {
	s := impl.NewImportExportExternalIdMap(impl.MapConfig{
		PlaceholderTTL:           10 * time.Minute,
		ClaimWait:                20 * time.Millisecond,
		MaxMappingsPerSource:     50,
		MaxPlaceholdersPerSource: 10,
	})
	s.SetNow(idMapBaseTime)
	registerSource(t, s, "vendor-a")
	claimKey(t, s, "vendor-a", "ext-1", "importer-1")

	if _, err := s.Claim("vendor-a", "ext-1", "importer-2"); !errors.Is(err, impl.ErrClaimTimeout) {
		t.Fatalf("waiting claim error = %v, want ErrClaimTimeout", err)
	}
	if got := s.PlaceholderCount("vendor-a"); got != 1 {
		t.Fatalf("placeholder count = %d, want the held placeholder only", got)
	}
}

func TestClaimReclaimsExpiredPlaceholder(t *testing.T) {
	s := newIdMap()
	s.SetNow(idMapBaseTime)
	registerSource(t, s, "vendor-a")

	first := claimKey(t, s, "vendor-a", "ext-1", "importer-1")
	s.SetNow(idMapBaseTime.Add(11 * time.Minute))
	second := claimKey(t, s, "vendor-a", "ext-1", "importer-2")
	if second.Placeholder.PlaceholderID == first.Placeholder.PlaceholderID {
		t.Fatal("expired placeholder must be replaced by a new one")
	}
	if got := s.PlaceholderCount("vendor-a"); got != 1 {
		t.Fatalf("placeholder count after reclaim = %d, want 1", got)
	}

	s.SetNow(idMapBaseTime.Add(22 * time.Minute))
	expired, err := s.ExpirePlaceholders(idMapBaseTime.Add(22 * time.Minute))
	if err != nil {
		t.Fatalf("ExpirePlaceholders failed: %v", err)
	}
	if expired != 1 {
		t.Fatalf("expired placeholders = %d, want 1", expired)
	}
	if got := s.PlaceholderCount("vendor-a"); got != 0 {
		t.Fatalf("placeholder count after expiry sweep = %d, want 0", got)
	}
}

func TestReleaseAllowsReclaim(t *testing.T) {
	s := newIdMap()
	s.SetNow(idMapBaseTime)
	registerSource(t, s, "vendor-a")
	result := claimKey(t, s, "vendor-a", "ext-1", "importer-1")

	released, err := s.Release(result.Placeholder.PlaceholderID, "row-rejected")
	if err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if released.State != impl.PlaceholderStateReleased || released.Reason != "row-rejected" {
		t.Fatalf("released placeholder = %+v, want released with reason", released)
	}
	if _, err := s.Confirm(result.Placeholder.PlaceholderID, "int-1", "invoice"); !errors.Is(err, impl.ErrPlaceholderState) {
		t.Fatalf("confirm released placeholder error = %v, want ErrPlaceholderState", err)
	}
	claimKey(t, s, "vendor-a", "ext-1", "importer-2")
}

func TestConfirmCreatesMapping(t *testing.T) {
	s := newIdMap()
	s.SetNow(idMapBaseTime)
	registerSource(t, s, "vendor-a")
	result := claimKey(t, s, "vendor-a", "ext-1", "importer-1")

	mapping := confirmKey(t, s, result.Placeholder.PlaceholderID, "int-1", "invoice")
	if mapping.State != impl.MappingStateConfirmed || mapping.Generation != 1 {
		t.Fatalf("mapping = %+v, want confirmed at generation 1", mapping)
	}
	if mapping.InternalID != "int-1" || mapping.BizType != "invoice" {
		t.Fatalf("mapping = %+v, want int-1 of type invoice", mapping)
	}
	if !mapping.ConfirmedAt.Equal(idMapBaseTime) {
		t.Fatalf("mapping confirmed at = %v, want %v", mapping.ConfirmedAt, idMapBaseTime)
	}
	stored, ok := s.Lookup("vendor-a", "ext-1")
	if !ok || stored.InternalID != "int-1" {
		t.Fatalf("Lookup = %+v,%v, want int-1", stored, ok)
	}
	if got := s.MappingCount("vendor-a"); got != 1 {
		t.Fatalf("mapping count = %d, want 1", got)
	}
}

func TestConfirmValidationRules(t *testing.T) {
	s := newIdMap()
	s.SetNow(idMapBaseTime)
	registerSource(t, s, "vendor-a")
	result := claimKey(t, s, "vendor-a", "ext-1", "importer-1")

	if _, err := s.Confirm("placeholder-missing", "int-1", "invoice"); !errors.Is(err, impl.ErrPlaceholderNotFound) {
		t.Fatalf("unknown placeholder error = %v, want ErrPlaceholderNotFound", err)
	}
	if _, err := s.Confirm(result.Placeholder.PlaceholderID, "   ", "invoice"); !errors.Is(err, impl.ErrInvalidInternalID) {
		t.Fatalf("blank internal id error = %v, want ErrInvalidInternalID", err)
	}
	if _, err := s.Confirm(result.Placeholder.PlaceholderID, "int-1", "  "); !errors.Is(err, impl.ErrInvalidBizType) {
		t.Fatalf("blank business type error = %v, want ErrInvalidBizType", err)
	}
	confirmKey(t, s, result.Placeholder.PlaceholderID, "int-1", "invoice")
	if _, err := s.Confirm(result.Placeholder.PlaceholderID, "int-1", "invoice"); !errors.Is(err, impl.ErrPlaceholderState) {
		t.Fatalf("second confirm error = %v, want ErrPlaceholderState", err)
	}
	if got := s.MappingCount("vendor-a"); got != 1 {
		t.Fatalf("mapping count = %d, want 1", got)
	}
}

func TestConfirmAfterRotationRejected(t *testing.T) {
	s := newIdMap()
	s.SetNow(idMapBaseTime)
	registerSource(t, s, "vendor-a")
	result := claimKey(t, s, "vendor-a", "ext-1", "importer-1")

	rotated, err := s.RotateGeneration("vendor-a")
	if err != nil {
		t.Fatalf("RotateGeneration failed: %v", err)
	}
	if rotated.Generation != 2 {
		t.Fatalf("source generation = %d, want 2", rotated.Generation)
	}
	if _, err := s.Confirm(result.Placeholder.PlaceholderID, "int-1", "invoice"); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale confirm error = %v, want ErrStaleGeneration", err)
	}
	if got := s.PlaceholderCount("vendor-a"); got != 0 {
		t.Fatalf("placeholder count after rotation = %d, want 0", got)
	}
}

func TestConcurrentClaimConvergesOnOneMapping(t *testing.T) {
	s := newIdMap()
	s.SetNow(idMapBaseTime)
	registerSource(t, s, "vendor-a")

	type claimOutcome struct {
		result impl.ClaimResult
		err    error
	}
	outcomes := make(chan claimOutcome, 2)
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		go func(n int) {
			<-start
			result, err := s.Claim("vendor-a", "ext-1", fmt.Sprintf("importer-%d", n))
			outcomes <- claimOutcome{result: result, err: err}
		}(i)
	}
	close(start)

	first := <-outcomes
	if first.err != nil {
		t.Fatalf("first Claim failed: %v", first.err)
	}
	if first.result.Outcome != impl.ClaimOutcomeClaimed {
		t.Fatalf("first claim outcome = %q, want %q", first.result.Outcome, impl.ClaimOutcomeClaimed)
	}
	if _, err := s.Confirm(first.result.Placeholder.PlaceholderID, "int-1", "invoice"); err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}

	second := <-outcomes
	if second.err != nil {
		t.Fatalf("second Claim failed: %v", second.err)
	}
	if second.result.Outcome != impl.ClaimOutcomeResolved {
		t.Fatalf("second claim outcome = %q, want %q", second.result.Outcome, impl.ClaimOutcomeResolved)
	}
	if second.result.Mapping.InternalID != "int-1" {
		t.Fatalf("second claim mapping = %+v, want the confirmed int-1", second.result.Mapping)
	}
	if got := s.MappingCount("vendor-a"); got != 1 {
		t.Fatalf("mapping count = %d, want exactly one internal id", got)
	}
}

func TestDuplicateConfirmSameTypeRejected(t *testing.T) {
	s := newIdMap()
	s.SetNow(idMapBaseTime)
	registerSource(t, s, "vendor-a")
	original := mapExternalKey(t, s, "vendor-a", "ext-1", "int-1", "invoice")

	again := claimKey(t, s, "vendor-a", "ext-1", "importer-2")
	if _, err := s.Confirm(again.Placeholder.PlaceholderID, "int-other", "invoice"); !errors.Is(err, impl.ErrMappingExists) {
		t.Fatalf("same type confirm error = %v, want ErrMappingExists", err)
	}
	stored, ok := s.Lookup("vendor-a", "ext-1")
	if !ok || stored.MappingID != original.MappingID || stored.InternalID != "int-1" {
		t.Fatalf("mapping after rejected confirm = %+v, want the original int-1", stored)
	}
	if got := s.MappingCount("vendor-a"); got != 1 {
		t.Fatalf("mapping count = %d, want 1", got)
	}

	results, err := s.ResolveBatch("vendor-a", []string{"ext-1", "ext-missing"})
	if err != nil {
		t.Fatalf("ResolveBatch failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("batch results = %v, want two entries", results)
	}
	if !results[0].Mapped || results[0].InternalID != "int-1" || results[0].Generation != 1 {
		t.Fatalf("first batch result = %+v, want int-1 at generation 1", results[0])
	}
	if results[1].Mapped || results[1].ExternalKey != "ext-missing" {
		t.Fatalf("second batch result = %+v, want an unmapped entry", results[1])
	}
	if _, err := s.ResolveBatch("vendor-missing", []string{"ext-1"}); !errors.Is(err, impl.ErrSourceNotFound) {
		t.Fatalf("unknown source batch error = %v, want ErrSourceNotFound", err)
	}
}

func TestTypeConflictCreatesAdjudication(t *testing.T) {
	s := newIdMap()
	s.SetNow(idMapBaseTime)
	registerSource(t, s, "vendor-a")
	original := mapExternalKey(t, s, "vendor-a", "ext-1", "int-1", "invoice")

	again := claimKey(t, s, "vendor-a", "ext-1", "importer-2")
	if _, err := s.Confirm(again.Placeholder.PlaceholderID, "int-2", "receipt"); !errors.Is(err, impl.ErrTypeConflict) {
		t.Fatalf("type conflict error = %v, want ErrTypeConflict", err)
	}
	stored, ok := s.Lookup("vendor-a", "ext-1")
	if !ok || stored.InternalID != "int-1" || stored.BizType != "invoice" || stored.MappingID != original.MappingID {
		t.Fatalf("mapping after type conflict = %+v, want the original invoice mapping", stored)
	}
	pending := s.PendingAdjudications("vendor-a")
	if len(pending) != 1 {
		t.Fatalf("pending adjudications = %v, want one", pending)
	}
	if pending[0].RequestedInternalID != "int-2" || pending[0].RequestedBizType != "receipt" {
		t.Fatalf("pending adjudication = %+v, want the requested receipt mapping", pending[0])
	}
	if got := s.MappingCount("vendor-a"); got != 1 {
		t.Fatalf("mapping count = %d, want 1", got)
	}
}

func TestAdjudicationKeep(t *testing.T) {
	s := newIdMap()
	s.SetNow(idMapBaseTime)
	registerSource(t, s, "vendor-a")
	original := mapExternalKey(t, s, "vendor-a", "ext-1", "int-1", "invoice")
	again := claimKey(t, s, "vendor-a", "ext-1", "importer-2")
	if _, err := s.Confirm(again.Placeholder.PlaceholderID, "int-2", "receipt"); !errors.Is(err, impl.ErrTypeConflict) {
		t.Fatalf("type conflict error = %v, want ErrTypeConflict", err)
	}
	pending := s.PendingAdjudications("vendor-a")
	if len(pending) != 1 {
		t.Fatalf("pending adjudications = %v, want one", pending)
	}

	if _, err := s.Adjudicate(pending[0].AdjudicationID, "merge", ""); !errors.Is(err, impl.ErrInvalidDecision) {
		t.Fatalf("invalid decision error = %v, want ErrInvalidDecision", err)
	}
	kept, err := s.Adjudicate(pending[0].AdjudicationID, impl.DecisionKeep, "")
	if err != nil {
		t.Fatalf("Adjudicate keep failed: %v", err)
	}
	if kept.State != impl.AdjudicationStateKept {
		t.Fatalf("adjudication state = %q, want %q", kept.State, impl.AdjudicationStateKept)
	}
	stored, ok := s.Lookup("vendor-a", "ext-1")
	if !ok || stored.InternalID != "int-1" || stored.MappingID != original.MappingID {
		t.Fatalf("mapping after keep = %+v, want the original int-1", stored)
	}
	if got := len(s.PendingAdjudications("vendor-a")); got != 0 {
		t.Fatalf("pending adjudications after keep = %d, want 0", got)
	}
	if _, err := s.Adjudicate(pending[0].AdjudicationID, impl.DecisionKeep, ""); !errors.Is(err, impl.ErrAdjudicationState) {
		t.Fatalf("second adjudication error = %v, want ErrAdjudicationState", err)
	}
	if _, err := s.Adjudicate("adj-missing", impl.DecisionKeep, ""); !errors.Is(err, impl.ErrAdjudicationNotFound) {
		t.Fatalf("unknown adjudication error = %v, want ErrAdjudicationNotFound", err)
	}
}

func TestAdjudicationReplaceCreatesReplacement(t *testing.T) {
	s := newIdMap()
	s.SetNow(idMapBaseTime)
	registerSource(t, s, "vendor-a")
	original := mapExternalKey(t, s, "vendor-a", "ext-1", "int-1", "invoice")
	again := claimKey(t, s, "vendor-a", "ext-1", "importer-2")
	if _, err := s.Confirm(again.Placeholder.PlaceholderID, "int-2", "receipt"); !errors.Is(err, impl.ErrTypeConflict) {
		t.Fatalf("type conflict error = %v, want ErrTypeConflict", err)
	}
	pending := s.PendingAdjudications("vendor-a")
	if len(pending) != 1 {
		t.Fatalf("pending adjudications = %v, want one", pending)
	}

	replaced, err := s.Adjudicate(pending[0].AdjudicationID, impl.DecisionReplace, "int-2")
	if err != nil {
		t.Fatalf("Adjudicate replace failed: %v", err)
	}
	if replaced.State != impl.AdjudicationStateReplaced {
		t.Fatalf("adjudication state = %q, want %q", replaced.State, impl.AdjudicationStateReplaced)
	}
	stored, ok := s.Lookup("vendor-a", "ext-1")
	if !ok || stored.InternalID != "int-2" || stored.BizType != "receipt" {
		t.Fatalf("mapping after replace = %+v, want int-2 of type receipt", stored)
	}
	if stored.SupersedesMappingID != original.MappingID {
		t.Fatalf("replacement supersedes = %q, want %q", stored.SupersedesMappingID, original.MappingID)
	}
	if got := s.MappingCount("vendor-a"); got != 1 {
		t.Fatalf("mapping count = %d, want one confirmed mapping", got)
	}
}

func TestRotateGenerationReclaimsMappings(t *testing.T) {
	s := newIdMap()
	s.SetNow(idMapBaseTime)
	registerSource(t, s, "vendor-a")
	mapExternalKey(t, s, "vendor-a", "ext-1", "int-1", "invoice")
	mapExternalKey(t, s, "vendor-a", "ext-2", "int-2", "invoice")

	rotated, err := s.RotateGeneration("vendor-a")
	if err != nil {
		t.Fatalf("RotateGeneration failed: %v", err)
	}
	if rotated.Generation != 2 {
		t.Fatalf("source generation = %d, want 2", rotated.Generation)
	}
	if got := s.MappingCount("vendor-a"); got != 0 {
		t.Fatalf("mapping count after rotation = %d, want 0", got)
	}

	mapping := mapExternalKey(t, s, "vendor-a", "ext-1", "int-9", "invoice")
	if mapping.Generation != 2 {
		t.Fatalf("mapping generation = %d, want 2", mapping.Generation)
	}
	stored, ok := s.Lookup("vendor-a", "ext-1")
	if !ok || stored.InternalID != "int-9" {
		t.Fatalf("Lookup after rotation = %+v,%v, want int-9 of the new generation", stored, ok)
	}
	if got := s.MappingCount("vendor-a"); got != 1 {
		t.Fatalf("mapping count = %d, want 1", got)
	}
}

func TestSnapshotRestoreKeepsState(t *testing.T) {
	s := newIdMap()
	s.SetNow(idMapBaseTime)
	registerSource(t, s, "vendor-a")
	mapExternalKey(t, s, "vendor-a", "ext-1", "int-1", "invoice")
	held := claimKey(t, s, "vendor-a", "ext-2", "importer-2")

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newIdMap()
	restored.SetNow(idMapBaseTime)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stored, ok := restored.Lookup("vendor-a", "ext-1")
	if !ok || stored.InternalID != "int-1" {
		t.Fatalf("restored lookup = %+v,%v, want int-1", stored, ok)
	}
	source, ok := restored.SourceState("vendor-a")
	if !ok || source.Generation != 1 {
		t.Fatalf("restored source = %+v, want generation 1", source)
	}
	if _, err := restored.Confirm(held.Placeholder.PlaceholderID, "int-2", "invoice"); err != nil {
		t.Fatalf("confirm after restore failed: %v", err)
	}
	if got := restored.MappingCount("vendor-a"); got != 2 {
		t.Fatalf("mapping count after restore = %d, want 2", got)
	}
	if err := restored.Restore([]byte(`{"sources":[{"source_id":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.MappingCount("vendor-a"); got != 2 {
		t.Fatalf("mapping count after malformed restore = %d, want 2", got)
	}
}
