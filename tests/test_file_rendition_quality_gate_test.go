package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-file-02"
)

var renditionBaseTime = time.Date(2026, 5, 12, 10, 30, 0, 0, time.UTC)

func newQualityGate(cfg impl.RenditionConfig) *impl.FileRenditionQualityGate {
	gate := impl.NewFileRenditionQualityGate(cfg)
	gate.SetNow(renditionBaseTime)
	return gate
}

func standardGate() *impl.FileRenditionQualityGate {
	return newQualityGate(impl.RenditionConfig{
		MaxSpecsPerAsset: 8,
		MaxSpecs:         16,
		MaxRetries:       3,
		MaxProductBytes:  200000,
	})
}

func registerStandardSpecs(t *testing.T, gate *impl.FileRenditionQualityGate) {
	t.Helper()

	specs := []impl.RenditionSpec{
		{Name: "4K", Rank: 3, MinWidth: 3840, MinHeight: 2160, MinBitrate: 12000, MaxBytes: 100000, ChecksumAlgo: "sha256"},
		{Name: "1440p", Rank: 2, MinWidth: 2560, MinHeight: 1440, MinBitrate: 6000, MaxBytes: 50000, ChecksumAlgo: "sha256"},
		{Name: "1080p", Rank: 1, MinWidth: 1920, MinHeight: 1080, MinBitrate: 4000, MaxBytes: 30000, ChecksumAlgo: "sha256"},
	}
	for _, spec := range specs {
		if err := gate.RegisterSpec(spec); err != nil {
			t.Fatalf("RegisterSpec(%q) failed: %v", spec.Name, err)
		}
	}
}

func exactItem(spec string, round int) impl.RenditionItem {
	switch spec {
	case "4K":
		return impl.RenditionItem{Round: round, Digest: "digest-4k", ExpectedDigest: "digest-4k", Bytes: 90000, Width: 3840, Height: 2160, BitrateKbps: 12000}
	case "1440p":
		return impl.RenditionItem{Round: round, Digest: "digest-1440", ExpectedDigest: "digest-1440", Bytes: 40000, Width: 2560, Height: 1440, BitrateKbps: 6000}
	default:
		return impl.RenditionItem{Round: round, Digest: "digest-1080", ExpectedDigest: "digest-1080", Bytes: 20000, Width: 1920, Height: 1080, BitrateKbps: 4000}
	}
}

func mustSubmit(t *testing.T, gate *impl.FileRenditionQualityGate, assetID, spec string, item impl.RenditionItem) impl.Rendition {
	t.Helper()

	rendition, err := gate.SubmitRendition(assetID, spec, item)
	if err != nil {
		t.Fatalf("SubmitRendition(%q, %q) failed: %v", assetID, spec, err)
	}
	return rendition
}

func mustResolve(t *testing.T, gate *impl.FileRenditionQualityGate, assetID, spec string) impl.RenditionResolution {
	t.Helper()

	resolution, err := gate.Resolve(assetID, spec)
	if err != nil {
		t.Fatalf("Resolve(%q, %q) failed: %v", assetID, spec, err)
	}
	return resolution
}

func TestRegisterSpecValidationAndOrdering(t *testing.T) {
	gate := newQualityGate(impl.RenditionConfig{MaxSpecsPerAsset: 4, MaxSpecs: 2, MaxRetries: 2, MaxProductBytes: 100000})

	if err := gate.RegisterSpec(impl.RenditionSpec{Name: "4K", Rank: 3, MinWidth: 3840, MinHeight: 2160, MaxBytes: 90000, ChecksumAlgo: "sha256"}); err != nil {
		t.Fatalf("register 4K failed: %v", err)
	}
	if err := gate.RegisterSpec(impl.RenditionSpec{Name: "1440p", Rank: 2, MinBitrate: 6000, MaxBytes: 50000, ChecksumAlgo: "sha256"}); err != nil {
		t.Fatalf("register 1440p failed: %v", err)
	}
	if err := gate.RegisterSpec(impl.RenditionSpec{Name: "1080p", Rank: 1, MinBitrate: 4000, MaxBytes: 30000, ChecksumAlgo: "sha256"}); !errors.Is(err, impl.ErrSpecLimit) {
		t.Fatalf("third spec error = %v, want ErrSpecLimit", err)
	}
	if err := gate.RegisterSpec(impl.RenditionSpec{Name: "4K", Rank: 3, MinWidth: 3840, MaxBytes: 90000, ChecksumAlgo: "sha256"}); !errors.Is(err, impl.ErrSpecExists) {
		t.Fatalf("duplicate spec error = %v, want ErrSpecExists", err)
	}
	if err := gate.RegisterSpec(impl.RenditionSpec{Name: "  ", Rank: 1, MinWidth: 640, MaxBytes: 1000, ChecksumAlgo: "sha256"}); !errors.Is(err, impl.ErrInvalidSpec) {
		t.Fatalf("blank spec error = %v, want ErrInvalidSpec", err)
	}
	if err := gate.RegisterSpec(impl.RenditionSpec{Name: "tiny", Rank: 0, MinWidth: 640, MaxBytes: 1000, ChecksumAlgo: "sha256"}); !errors.Is(err, impl.ErrInvalidSpec) {
		t.Fatalf("zero rank spec error = %v, want ErrInvalidSpec", err)
	}
	if err := gate.RegisterSpec(impl.RenditionSpec{Name: "empty", Rank: 1, MaxBytes: 1000, ChecksumAlgo: "sha256"}); !errors.Is(err, impl.ErrInvalidSpec) {
		t.Fatalf("spec without target error = %v, want ErrInvalidSpec", err)
	}

	specs := gate.Specs()
	if len(specs) != 2 || specs[0].Name != "4K" || specs[1].Name != "1440p" {
		t.Fatalf("spec order = %+v, want [4K 1440p]", specs)
	}
	if spec, ok := gate.Spec("4K"); !ok || spec.Rank != 3 {
		t.Fatalf("Spec(4K) = %+v, %v", spec, ok)
	}
	if _, ok := gate.Spec("missing"); ok {
		t.Fatal("Spec(missing) unexpectedly found")
	}
}

func TestSubmitExactRendition(t *testing.T) {
	gate := standardGate()
	registerStandardSpecs(t, gate)

	rendition := mustSubmit(t, gate, "asset-1", "4K", exactItem("4K", 1))
	if rendition.State != impl.RenditionStateExact {
		t.Fatalf("rendition state = %q, want %q", rendition.State, impl.RenditionStateExact)
	}
	if rendition.Digest != "digest-4k" || rendition.Bytes != 90000 || rendition.Round != 1 {
		t.Fatalf("rendition record = %+v, want digest, size and round of the item", rendition)
	}
	stored, ok := gate.Rendition("asset-1", "4K")
	if !ok || stored.State != impl.RenditionStateExact {
		t.Fatalf("stored rendition = %+v, %v", stored, ok)
	}
	if matrix := gate.AssetMatrix("asset-1"); len(matrix) != 1 || matrix[0].SpecName != "4K" {
		t.Fatalf("asset matrix = %+v, want only 4K", matrix)
	}

	resolution := mustResolve(t, gate, "asset-1", "4K")
	if resolution.Degraded || resolution.ActualSpec != "4K" || resolution.Reason != "" {
		t.Fatalf("resolution = %+v, want exact 4K with no reason", resolution)
	}
}

func TestSubmitBelowTargetIsDegraded(t *testing.T) {
	gate := standardGate()
	registerStandardSpecs(t, gate)

	item := exactItem("4K", 1)
	item.Width = 1920
	item.Height = 1080
	rendition := mustSubmit(t, gate, "asset-1", "4K", item)
	if rendition.State != impl.RenditionStateDegraded {
		t.Fatalf("below-target state = %q, want %q", rendition.State, impl.RenditionStateDegraded)
	}
	if rendition.Reason == "" {
		t.Fatal("degraded rendition has empty reason")
	}

	resolution := mustResolve(t, gate, "asset-1", "4K")
	if !resolution.Degraded {
		t.Fatalf("resolution = %+v, want degraded", resolution)
	}
	if resolution.ActualSpec != "4K" || resolution.Reason == "" {
		t.Fatalf("degraded resolution = %+v, want actual spec 4K with reason", resolution)
	}
}

func TestChecksumMismatchQuarantinesAndFallsBack(t *testing.T) {
	gate := standardGate()
	registerStandardSpecs(t, gate)
	mustSubmit(t, gate, "asset-1", "1080p", exactItem("1080p", 1))

	bad := exactItem("4K", 1)
	bad.Digest = "not-the-expected-digest"
	quarantined := mustSubmit(t, gate, "asset-1", "4K", bad)
	if quarantined.State != impl.RenditionStateQuarantined {
		t.Fatalf("checksum mismatch state = %q, want %q", quarantined.State, impl.RenditionStateQuarantined)
	}
	if quarantined.Reason == "" {
		t.Fatal("quarantined rendition has empty reason")
	}

	resolution := mustResolve(t, gate, "asset-1", "4K")
	if !resolution.Degraded || resolution.ActualSpec != "1080p" {
		t.Fatalf("fallback resolution = %+v, want degraded 1080p", resolution)
	}
	if exact := mustResolve(t, gate, "asset-1", "1080p"); exact.Degraded || exact.ActualSpec != "1080p" {
		t.Fatalf("1080p resolution = %+v, want exact", exact)
	}
	if matrix := gate.AssetMatrix("asset-1"); len(matrix) != 2 {
		t.Fatalf("asset matrix size = %d, want 2", len(matrix))
	}
}

func TestRoundUniqueness(t *testing.T) {
	gate := standardGate()
	registerStandardSpecs(t, gate)

	mustSubmit(t, gate, "asset-1", "4K", exactItem("4K", 1))
	if _, err := gate.SubmitRendition("asset-1", "4K", exactItem("4K", 1)); !errors.Is(err, impl.ErrRenditionExists) {
		t.Fatalf("duplicate round error = %v, want ErrRenditionExists", err)
	}
	if matrix := gate.AssetMatrix("asset-1"); len(matrix) != 1 {
		t.Fatalf("asset matrix after duplicate round = %d, want 1", len(matrix))
	}
	if _, err := gate.SubmitRendition("asset-1", "4K", exactItem("4K", 2)); !errors.Is(err, impl.ErrRenditionState) {
		t.Fatalf("new round without retry error = %v, want ErrRenditionState", err)
	}
}

func TestProductSizeCap(t *testing.T) {
	gate := standardGate()
	registerStandardSpecs(t, gate)

	tooBig := exactItem("4K", 1)
	tooBig.Bytes = 150000
	if _, err := gate.SubmitRendition("asset-1", "4K", tooBig); !errors.Is(err, impl.ErrProductTooLarge) {
		t.Fatalf("spec size cap error = %v, want ErrProductTooLarge", err)
	}
	if _, ok := gate.Rendition("asset-1", "4K"); ok {
		t.Fatal("oversized product was recorded")
	}

	configCapped := newQualityGate(impl.RenditionConfig{MaxSpecsPerAsset: 8, MaxSpecs: 16, MaxRetries: 3, MaxProductBytes: 25000})
	registerStandardSpecs(t, configCapped)
	item := exactItem("1080p", 1)
	item.Bytes = 26000
	if _, err := configCapped.SubmitRendition("asset-1", "1080p", item); !errors.Is(err, impl.ErrProductTooLarge) {
		t.Fatalf("config size cap error = %v, want ErrProductTooLarge", err)
	}
}

func TestResolveExactPreferred(t *testing.T) {
	gate := standardGate()
	registerStandardSpecs(t, gate)
	mustSubmit(t, gate, "asset-1", "4K", exactItem("4K", 1))
	mustSubmit(t, gate, "asset-1", "1080p", exactItem("1080p", 1))

	resolution := mustResolve(t, gate, "asset-1", "4K")
	if resolution.Degraded || resolution.ActualSpec != "4K" || resolution.Digest != "digest-4k" {
		t.Fatalf("resolution = %+v, want exact 4K", resolution)
	}
}

func TestFallbackOnlyToLowerAndRecovers(t *testing.T) {
	gate := standardGate()
	registerStandardSpecs(t, gate)
	mustSubmit(t, gate, "asset-1", "1080p", exactItem("1080p", 1))

	fallback := mustResolve(t, gate, "asset-1", "4K")
	if !fallback.Degraded || fallback.ActualSpec != "1080p" {
		t.Fatalf("fallback resolution = %+v, want degraded 1080p", fallback)
	}
	if fallback.Reason == "" {
		t.Fatal("fallback resolution has empty reason")
	}

	mustSubmit(t, gate, "asset-1", "4K", exactItem("4K", 1))
	recovered := mustResolve(t, gate, "asset-1", "4K")
	if recovered.Degraded || recovered.ActualSpec != "4K" {
		t.Fatalf("recovered resolution = %+v, want exact 4K", recovered)
	}

	lower := mustResolve(t, gate, "asset-1", "1440p")
	if !lower.Degraded || lower.ActualSpec != "1080p" {
		t.Fatalf("1440p resolution = %+v, want degraded 1080p and never the higher 4K", lower)
	}
}

func TestResolveMissingWhenUsableAbsent(t *testing.T) {
	gate := standardGate()
	registerStandardSpecs(t, gate)
	bad := exactItem("1080p", 1)
	bad.Digest = "mismatch"
	mustSubmit(t, gate, "asset-1", "1080p", bad)

	if _, err := gate.Resolve("asset-1", "4K"); !errors.Is(err, impl.ErrRenditionMissing) {
		t.Fatalf("resolve with only quarantined lower error = %v, want ErrRenditionMissing", err)
	}
	if _, err := gate.Resolve("asset-1", "1080p"); !errors.Is(err, impl.ErrRenditionMissing) {
		t.Fatalf("resolve of quarantined spec error = %v, want ErrRenditionMissing", err)
	}
}

func TestResolvePrefersLowerExactOverHigherDegraded(t *testing.T) {
	gate := standardGate()
	registerStandardSpecs(t, gate)
	degraded := exactItem("1440p", 1)
	degraded.Width = 1920
	degraded.Height = 1080
	mustSubmit(t, gate, "asset-1", "1440p", degraded)
	mustSubmit(t, gate, "asset-1", "1080p", exactItem("1080p", 1))

	resolution := mustResolve(t, gate, "asset-1", "4K")
	if !resolution.Degraded || resolution.ActualSpec != "1080p" {
		t.Fatalf("resolution = %+v, want the lower exact 1080p", resolution)
	}
}

func TestRetryQuarantinedCreatesNewRound(t *testing.T) {
	gate := standardGate()
	registerStandardSpecs(t, gate)
	bad := exactItem("4K", 1)
	bad.Digest = "mismatch"
	mustSubmit(t, gate, "asset-1", "4K", bad)

	retrying, err := gate.RetryRendition("asset-1", "4K")
	if err != nil {
		t.Fatalf("RetryRendition failed: %v", err)
	}
	if retrying.State != impl.RenditionStateRetrying || retrying.Retries != 1 || retrying.Round != 1 {
		t.Fatalf("retrying rendition = %+v, want retrying round 1 with one retry", retrying)
	}
	if _, err := gate.Resolve("asset-1", "4K"); !errors.Is(err, impl.ErrRenditionMissing) {
		t.Fatalf("resolve while retrying error = %v, want ErrRenditionMissing", err)
	}
	if _, err := gate.SubmitRendition("asset-1", "4K", exactItem("4K", 1)); !errors.Is(err, impl.ErrRenditionState) {
		t.Fatalf("resubmit old round error = %v, want ErrRenditionState", err)
	}

	exact := mustSubmit(t, gate, "asset-1", "4K", exactItem("4K", 2))
	if exact.State != impl.RenditionStateExact || exact.Round != 2 || exact.Retries != 1 {
		t.Fatalf("retried rendition = %+v, want exact round 2 with one retry preserved", exact)
	}
	resolution := mustResolve(t, gate, "asset-1", "4K")
	if resolution.Degraded || resolution.ActualSpec != "4K" || resolution.Round != 2 {
		t.Fatalf("resolution after retry = %+v, want exact round 2", resolution)
	}
}

func TestRetryLimitRejectsRendition(t *testing.T) {
	gate := newQualityGate(impl.RenditionConfig{MaxSpecsPerAsset: 8, MaxSpecs: 16, MaxRetries: 1, MaxProductBytes: 200000})
	registerStandardSpecs(t, gate)
	bad := exactItem("4K", 1)
	bad.Digest = "mismatch"
	mustSubmit(t, gate, "asset-1", "4K", bad)

	if _, err := gate.RetryRendition("asset-1", "4K"); err != nil {
		t.Fatalf("first retry failed: %v", err)
	}
	rejected, err := gate.RetryRendition("asset-1", "4K")
	if !errors.Is(err, impl.ErrRetryLimit) {
		t.Fatalf("second retry error = %v, want ErrRetryLimit", err)
	}
	if rejected.State != impl.RenditionStateRejected {
		t.Fatalf("state after retry limit = %q, want %q", rejected.State, impl.RenditionStateRejected)
	}
	if _, err := gate.RetryRendition("asset-1", "4K"); !errors.Is(err, impl.ErrRenditionState) {
		t.Fatalf("retry on rejected rendition error = %v, want ErrRenditionState", err)
	}
	if _, err := gate.Resolve("asset-1", "4K"); !errors.Is(err, impl.ErrRenditionMissing) {
		t.Fatalf("resolve rejected rendition error = %v, want ErrRenditionMissing", err)
	}
}

func TestPerAssetSpecLimit(t *testing.T) {
	gate := newQualityGate(impl.RenditionConfig{MaxSpecsPerAsset: 2, MaxSpecs: 16, MaxRetries: 3, MaxProductBytes: 200000})
	registerStandardSpecs(t, gate)

	mustSubmit(t, gate, "asset-1", "4K", exactItem("4K", 1))
	mustSubmit(t, gate, "asset-1", "1080p", exactItem("1080p", 1))
	if _, err := gate.SubmitRendition("asset-1", "1440p", exactItem("1440p", 1)); !errors.Is(err, impl.ErrSpecLimit) {
		t.Fatalf("third spec for asset error = %v, want ErrSpecLimit", err)
	}
	if _, err := gate.SubmitRendition("asset-2", "1440p", exactItem("1440p", 1)); err != nil {
		t.Fatalf("1440p for another asset failed: %v", err)
	}
}

func TestExportRestorePreservesStates(t *testing.T) {
	gate := standardGate()
	registerStandardSpecs(t, gate)
	mustSubmit(t, gate, "asset-1", "4K", exactItem("4K", 1))
	mustSubmit(t, gate, "asset-1", "1440p", exactItem("1440p", 1))
	bad := exactItem("1080p", 1)
	bad.Digest = "mismatch"
	mustSubmit(t, gate, "asset-1", "1080p", bad)

	data, err := gate.Export()
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	restored := newQualityGate(impl.RenditionConfig{MaxSpecsPerAsset: 8, MaxSpecs: 16, MaxRetries: 3, MaxProductBytes: 200000})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if specs := restored.Specs(); len(specs) != 3 || specs[0].Name != "4K" {
		t.Fatalf("restored specs = %+v, want three specs ordered by rank", specs)
	}
	matrix := restored.AssetMatrix("asset-1")
	if len(matrix) != 3 || matrix[0].SpecName != "4K" {
		t.Fatalf("restored matrix = %+v, want three records ordered by rank", matrix)
	}
	for _, rendition := range matrix {
		if rendition.SpecName == "1080p" && rendition.State != impl.RenditionStateQuarantined {
			t.Fatalf("restored 1080p state = %q, want quarantined", rendition.State)
		}
	}
	if resolution := mustResolve(t, restored, "asset-1", "4K"); resolution.Degraded || resolution.ActualSpec != "4K" {
		t.Fatalf("restored resolve = %+v, want exact 4K", resolution)
	}
	retried, err := restored.RetryRendition("asset-1", "1080p")
	if err != nil {
		t.Fatalf("restored retry failed: %v", err)
	}
	if retried.State != impl.RenditionStateRetrying || retried.Retries != 1 {
		t.Fatalf("restored retry record = %+v, want retrying with one retry", retried)
	}
}

func TestMalformedSnapshotKeepsContent(t *testing.T) {
	gate := standardGate()
	registerStandardSpecs(t, gate)
	mustSubmit(t, gate, "asset-1", "4K", exactItem("4K", 1))

	if err := gate.Restore([]byte(`{"specs":[{"name":"4K"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := gate.Rendition("asset-1", "4K"); !ok {
		t.Fatal("rendition lost after malformed restore")
	}
	if resolution := mustResolve(t, gate, "asset-1", "4K"); resolution.Degraded {
		t.Fatalf("resolution after malformed restore = %+v, want exact", resolution)
	}
	if specs := gate.Specs(); len(specs) != 3 {
		t.Fatalf("specs after malformed restore = %d, want 3", len(specs))
	}
}
