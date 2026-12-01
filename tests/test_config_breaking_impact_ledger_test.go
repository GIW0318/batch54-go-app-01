package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-config-05"
)

var ledgerBaseTime = time.Date(2026, 8, 3, 11, 0, 0, 0, time.UTC)

func newLedger() *impl.ConfigBreakingImpactLedger {
	return impl.NewConfigBreakingImpactLedger(impl.LedgerConfig{
		MaxImpactsPerKey: 50,
		MaxExemptionTTL:  30 * 24 * time.Hour,
		MaxDeclarations:  10,
	})
}

func registerDeclaration(t *testing.T, l *impl.ConfigBreakingImpactLedger, consumerID string, keys ...impl.KeyDeclaration) impl.ConsumerDeclaration {
	t.Helper()
	got, err := l.RegisterDeclaration(impl.ConsumerDeclaration{ConsumerID: consumerID, Keys: keys})
	if err != nil {
		t.Fatalf("RegisterDeclaration(%q) failed: %v", consumerID, err)
	}
	return got
}

func candidateWith(keys ...impl.KeyDeclaration) impl.CandidateSchema {
	return impl.CandidateSchema{Version: "v-next", Keys: keys}
}

func impactsFor(t *testing.T, l *impl.ConfigBreakingImpactLedger, candidate impl.CandidateSchema) []impl.ImpactItem {
	t.Helper()
	items, err := l.ComputeImpacts(candidate)
	if err != nil {
		t.Fatalf("ComputeImpacts failed: %v", err)
	}
	return items
}

func TestRegisterDeclarationValidation(t *testing.T) {
	l := newLedger()
	l.SetNow(ledgerBaseTime)
	got := registerDeclaration(t, l, "svc-a", impl.KeyDeclaration{Key: "order.mode", Type: "string", Required: true})
	if got.ConsumerID != "svc-a" || got.Revoked || !got.RegisteredAt.Equal(ledgerBaseTime) {
		t.Fatalf("registered declaration = %+v", got)
	}
	if _, err := l.RegisterDeclaration(impl.ConsumerDeclaration{ConsumerID: "svc-a", Keys: []impl.KeyDeclaration{{Key: "k", Type: "string"}}}); !errors.Is(err, impl.ErrDeclarationExists) {
		t.Fatalf("duplicate declaration error = %v, want ErrDeclarationExists", err)
	}
	if _, err := l.RegisterDeclaration(impl.ConsumerDeclaration{ConsumerID: "  ", Keys: []impl.KeyDeclaration{{Key: "k", Type: "string"}}}); !errors.Is(err, impl.ErrInvalidConsumer) {
		t.Fatalf("blank consumer error = %v, want ErrInvalidConsumer", err)
	}
	if _, err := l.RegisterDeclaration(impl.ConsumerDeclaration{ConsumerID: "svc-b"}); !errors.Is(err, impl.ErrInvalidConsumer) {
		t.Fatalf("empty key set error = %v, want ErrInvalidConsumer", err)
	}
	if _, err := l.RegisterDeclaration(impl.ConsumerDeclaration{ConsumerID: "svc-b", Keys: []impl.KeyDeclaration{
		{Key: "k", Type: "string"},
		{Key: "k", Type: "int"},
	}}); !errors.Is(err, impl.ErrDuplicateKey) {
		t.Fatalf("duplicate key error = %v, want ErrDuplicateKey", err)
	}
	if _, err := l.RegisterDeclaration(impl.ConsumerDeclaration{ConsumerID: "svc-b", Keys: []impl.KeyDeclaration{{Key: "k", Type: " "}}}); !errors.Is(err, impl.ErrInvalidType) {
		t.Fatalf("blank type error = %v, want ErrInvalidType", err)
	}
	if _, err := l.RegisterDeclaration(impl.ConsumerDeclaration{ConsumerID: "svc-b", Keys: []impl.KeyDeclaration{{Key: "k", Type: "string", Enum: []string{"a", "a"}}}}); !errors.Is(err, impl.ErrInvalidEnum) {
		t.Fatalf("duplicate enum error = %v, want ErrInvalidEnum", err)
	}

	tiny := impl.NewConfigBreakingImpactLedger(impl.LedgerConfig{
		MaxImpactsPerKey: 50,
		MaxExemptionTTL:  time.Hour,
		MaxDeclarations:  1,
	})
	registerDeclaration(t, tiny, "svc-a", impl.KeyDeclaration{Key: "k", Type: "string"})
	if _, err := tiny.RegisterDeclaration(impl.ConsumerDeclaration{ConsumerID: "svc-b", Keys: []impl.KeyDeclaration{{Key: "k", Type: "string"}}}); !errors.Is(err, impl.ErrDeclarationLimit) {
		t.Fatalf("declaration limit error = %v, want ErrDeclarationLimit", err)
	}
}

func TestRevokeDeclarationRemovesImpacts(t *testing.T) {
	l := newLedger()
	l.SetNow(ledgerBaseTime)
	registerDeclaration(t, l, "svc-a", impl.KeyDeclaration{Key: "pay.retry", Type: "int"})
	if items := impactsFor(t, l, candidateWith()); len(items) != 1 {
		t.Fatalf("impact count before revoke = %d, want 1", len(items))
	}
	if _, err := l.RevokeDeclaration("svc-404"); !errors.Is(err, impl.ErrDeclarationNotFound) {
		t.Fatalf("revoke unknown error = %v, want ErrDeclarationNotFound", err)
	}
	got, err := l.RevokeDeclaration("svc-a")
	if err != nil {
		t.Fatalf("RevokeDeclaration failed: %v", err)
	}
	if !got.Revoked {
		t.Fatal("revoked declaration not marked")
	}
	if items := impactsFor(t, l, candidateWith()); len(items) != 0 {
		t.Fatalf("impact count after revoke = %d, want 0", len(items))
	}
	if _, err := l.RevokeDeclaration("svc-a"); !errors.Is(err, impl.ErrAlreadyRevoked) {
		t.Fatalf("second revoke error = %v, want ErrAlreadyRevoked", err)
	}
}

func TestDeletionExpandsPerConsumer(t *testing.T) {
	l := newLedger()
	l.SetNow(ledgerBaseTime)
	registerDeclaration(t, l, "svc-b", impl.KeyDeclaration{Key: "pay.retry", Type: "int"})
	registerDeclaration(t, l, "svc-a", impl.KeyDeclaration{Key: "pay.retry", Type: "int"})

	items := impactsFor(t, l, candidateWith())
	if len(items) != 2 {
		t.Fatalf("impact count = %d, want 2", len(items))
	}
	if items[0].ConsumerID != "svc-a" || items[1].ConsumerID != "svc-b" {
		t.Fatalf("impact order = %s, %s, want svc-a then svc-b", items[0].ConsumerID, items[1].ConsumerID)
	}
	for _, item := range items {
		if item.Key != "pay.retry" || item.ChangeType != impl.ChangeDeleted || item.State != impl.ImpactStatePending {
			t.Fatalf("impact item = %+v", item)
		}
		if item.ImpactID == "" || item.Detail == "" {
			t.Fatalf("impact item missing id or detail: %+v", item)
		}
	}
	if items[0].ImpactID == items[1].ImpactID {
		t.Fatal("two consumers share the same impact id")
	}
	if stored := l.Impacts(); len(stored) != 2 || stored[1].ImpactID != items[1].ImpactID {
		t.Fatalf("Impacts() = %+v", stored)
	}
}

func TestTypeNarrowingDetected(t *testing.T) {
	l := newLedger()
	l.SetNow(ledgerBaseTime)
	registerDeclaration(t, l, "svc-a", impl.KeyDeclaration{Key: "limit", Type: "any"})

	items := impactsFor(t, l, candidateWith(impl.KeyDeclaration{Key: "limit", Type: "string"}))
	if len(items) != 1 || items[0].ChangeType != impl.ChangeTypeNarrowing {
		t.Fatalf("narrowing impacts = %+v", items)
	}
	items = impactsFor(t, l, candidateWith(impl.KeyDeclaration{Key: "limit", Type: "any"}))
	if len(items) != 0 {
		t.Fatalf("same type impacts = %+v, want none", items)
	}
}

func TestTypeWideningAllowed(t *testing.T) {
	l := newLedger()
	l.SetNow(ledgerBaseTime)
	registerDeclaration(t, l, "svc-a", impl.KeyDeclaration{Key: "limit", Type: "string"})

	items := impactsFor(t, l, candidateWith(impl.KeyDeclaration{Key: "limit", Type: "any"}))
	if len(items) != 0 {
		t.Fatalf("widening impacts = %+v, want none", items)
	}
	items = impactsFor(t, l, candidateWith(impl.KeyDeclaration{Key: "limit", Type: "string"}))
	if len(items) != 0 {
		t.Fatalf("same type impacts = %+v, want none", items)
	}
}

func TestRequiredTightenedDetected(t *testing.T) {
	l := newLedger()
	l.SetNow(ledgerBaseTime)
	registerDeclaration(t, l, "svc-a", impl.KeyDeclaration{Key: "ship.city", Type: "string", Required: false})

	items := impactsFor(t, l, candidateWith(impl.KeyDeclaration{Key: "ship.city", Type: "string", Required: true}))
	if len(items) != 1 || items[0].ChangeType != impl.ChangeRequiredTightened {
		t.Fatalf("required tightened impacts = %+v", items)
	}
	items = impactsFor(t, l, candidateWith(impl.KeyDeclaration{Key: "ship.city", Type: "string", Required: false}))
	if len(items) != 0 {
		t.Fatalf("optional candidate impacts = %+v, want none", items)
	}
}

func TestEnumShrunkDetected(t *testing.T) {
	l := newLedger()
	l.SetNow(ledgerBaseTime)
	registerDeclaration(t, l, "svc-a", impl.KeyDeclaration{Key: "order.mode", Type: "string", Enum: []string{"express", "standard"}})

	items := impactsFor(t, l, candidateWith(impl.KeyDeclaration{Key: "order.mode", Type: "string", Enum: []string{"express"}}))
	if len(items) != 1 || items[0].ChangeType != impl.ChangeEnumShrunk {
		t.Fatalf("enum shrunk impacts = %+v", items)
	}
	items = impactsFor(t, l, candidateWith(impl.KeyDeclaration{Key: "order.mode", Type: "string", Enum: []string{"express", "standard", "freight"}}))
	if len(items) != 0 {
		t.Fatalf("enum widened impacts = %+v, want none", items)
	}
	items = impactsFor(t, l, candidateWith(impl.KeyDeclaration{Key: "order.mode", Type: "string"}))
	if len(items) != 0 {
		t.Fatalf("enum removed impacts = %+v, want none", items)
	}
}

func TestImpactOrderingStable(t *testing.T) {
	l := newLedger()
	l.SetNow(ledgerBaseTime)
	registerDeclaration(t, l, "svc-b",
		impl.KeyDeclaration{Key: "z.key", Type: "string"},
		impl.KeyDeclaration{Key: "a.key", Type: "string"},
	)
	registerDeclaration(t, l, "svc-a",
		impl.KeyDeclaration{Key: "z.key", Type: "string"},
		impl.KeyDeclaration{Key: "a.key", Type: "string"},
	)
	first := impactsFor(t, l, candidateWith())
	if len(first) != 4 {
		t.Fatalf("impact count = %d, want 4", len(first))
	}
	want := [][3]string{
		{"a.key", impl.ChangeDeleted, "svc-a"},
		{"a.key", impl.ChangeDeleted, "svc-b"},
		{"z.key", impl.ChangeDeleted, "svc-a"},
		{"z.key", impl.ChangeDeleted, "svc-b"},
	}
	for i, expected := range want {
		item := first[i]
		if item.Key != expected[0] || item.ChangeType != expected[1] || item.ConsumerID != expected[2] {
			t.Fatalf("impact %d = %+v, want %v", i, item, expected)
		}
	}
	second := impactsFor(t, l, candidateWith())
	for i := range first {
		if first[i].ImpactID != second[i].ImpactID {
			t.Fatalf("impact order changed between computations: %+v vs %+v", first, second)
		}
	}

	tiny := impl.NewConfigBreakingImpactLedger(impl.LedgerConfig{
		MaxImpactsPerKey: 1,
		MaxExemptionTTL:  time.Hour,
		MaxDeclarations:  10,
	})
	registerDeclaration(t, tiny, "svc-a", impl.KeyDeclaration{Key: "same.key", Type: "string"})
	registerDeclaration(t, tiny, "svc-b", impl.KeyDeclaration{Key: "same.key", Type: "string"})
	if _, err := tiny.ComputeImpacts(candidateWith()); !errors.Is(err, impl.ErrImpactLimit) {
		t.Fatalf("impact limit error = %v, want ErrImpactLimit", err)
	}
}

func TestGrantExemptionValidation(t *testing.T) {
	l := newLedger()
	l.SetNow(ledgerBaseTime)
	registerDeclaration(t, l, "svc-a", impl.KeyDeclaration{Key: "pay.retry", Type: "int"})
	items := impactsFor(t, l, candidateWith())
	if len(items) != 1 {
		t.Fatalf("impact count = %d, want 1", len(items))
	}
	impactID := items[0].ImpactID

	if _, err := l.GrantExemption("impact-404", "ops-li", time.Hour); !errors.Is(err, impl.ErrInvalidImpact) {
		t.Fatalf("unknown impact error = %v, want ErrInvalidImpact", err)
	}
	if _, err := l.GrantExemption(impactID, " ", time.Hour); !errors.Is(err, impl.ErrInvalidOperator) {
		t.Fatalf("blank operator error = %v, want ErrInvalidOperator", err)
	}
	if _, err := l.GrantExemption(impactID, "ops-li", 0); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("zero ttl error = %v, want ErrInvalidTTL", err)
	}
	if _, err := l.GrantExemption(impactID, "ops-li", 31*24*time.Hour); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("oversized ttl error = %v, want ErrInvalidTTL", err)
	}
	got, err := l.GrantExemption(impactID, "ops-li", time.Hour)
	if err != nil {
		t.Fatalf("GrantExemption failed: %v", err)
	}
	if got.ExemptionID == "" || got.ImpactID != impactID || got.Operator != "ops-li" {
		t.Fatalf("exemption = %+v", got)
	}
	if !got.GrantedAt.Equal(ledgerBaseTime) || !got.ExpiresAt.Equal(ledgerBaseTime.Add(time.Hour)) {
		t.Fatalf("exemption times = %v / %v", got.GrantedAt, got.ExpiresAt)
	}
	if stored := l.Impacts(); len(stored) != 1 || stored[0].State != impl.ImpactStateExempted {
		t.Fatalf("item state after grant = %+v", stored)
	}
	if _, err := l.GrantExemption(impactID, "ops-wang", time.Hour); !errors.Is(err, impl.ErrExemptionExists) {
		t.Fatalf("second active exemption error = %v, want ErrExemptionExists", err)
	}
}

func TestPartialExemptionStillBlocks(t *testing.T) {
	l := newLedger()
	l.SetNow(ledgerBaseTime)
	registerDeclaration(t, l, "svc-a", impl.KeyDeclaration{Key: "pay.retry", Type: "int"})
	registerDeclaration(t, l, "svc-b", impl.KeyDeclaration{Key: "pay.retry", Type: "int"})
	candidate := candidateWith()
	items := impactsFor(t, l, candidate)
	if len(items) != 2 {
		t.Fatalf("impact count = %d, want 2", len(items))
	}
	if _, err := l.GrantExemption(items[0].ImpactID, "ops-li", time.Hour); err != nil {
		t.Fatalf("GrantExemption failed: %v", err)
	}
	decision, err := l.ReleaseDecision(candidate)
	if err != nil {
		t.Fatalf("ReleaseDecision failed: %v", err)
	}
	if decision.Allowed {
		t.Fatal("release allowed with one blocking impact")
	}
	if decision.BlockedCount != 1 || decision.ExemptedCount != 1 {
		t.Fatalf("decision counts = blocked %d exempted %d, want 1/1", decision.BlockedCount, decision.ExemptedCount)
	}
	if len(decision.Blocking) != 1 || decision.Blocking[0] != items[1].ImpactID {
		t.Fatalf("decision blocking = %v, want %v", decision.Blocking, items[1].ImpactID)
	}
}

func TestAllExemptedReleases(t *testing.T) {
	l := newLedger()
	l.SetNow(ledgerBaseTime)
	registerDeclaration(t, l, "svc-a", impl.KeyDeclaration{Key: "pay.retry", Type: "int"})
	registerDeclaration(t, l, "svc-b", impl.KeyDeclaration{Key: "pay.retry", Type: "int"})
	candidate := candidateWith()
	items := impactsFor(t, l, candidate)
	for _, item := range items {
		if _, err := l.GrantExemption(item.ImpactID, "ops-li", time.Hour); err != nil {
			t.Fatalf("GrantExemption failed: %v", err)
		}
	}
	decision, err := l.ReleaseDecision(candidate)
	if err != nil {
		t.Fatalf("ReleaseDecision failed: %v", err)
	}
	if !decision.Allowed || decision.BlockedCount != 0 || decision.ExemptedCount != 2 {
		t.Fatalf("fully exempted decision = %+v", decision)
	}

	clean := candidateWith(impl.KeyDeclaration{Key: "pay.retry", Type: "int"})
	decision, err = l.ReleaseDecision(clean)
	if err != nil {
		t.Fatalf("ReleaseDecision(clean) failed: %v", err)
	}
	if !decision.Allowed || len(decision.Items) != 0 {
		t.Fatalf("clean candidate decision = %+v", decision)
	}
}

func TestExemptionExpiryReblocks(t *testing.T) {
	l := newLedger()
	l.SetNow(ledgerBaseTime)
	registerDeclaration(t, l, "svc-a", impl.KeyDeclaration{Key: "pay.retry", Type: "int"})
	candidate := candidateWith()
	items := impactsFor(t, l, candidate)
	if _, err := l.GrantExemption(items[0].ImpactID, "ops-li", time.Hour); err != nil {
		t.Fatalf("GrantExemption failed: %v", err)
	}

	l.SetNow(ledgerBaseTime.Add(59 * time.Minute))
	decision, err := l.ReleaseDecision(candidate)
	if err != nil {
		t.Fatalf("ReleaseDecision before expiry failed: %v", err)
	}
	if !decision.Allowed {
		t.Fatalf("release blocked before expiry: %+v", decision)
	}

	l.SetNow(ledgerBaseTime.Add(time.Hour))
	decision, err = l.ReleaseDecision(candidate)
	if err != nil {
		t.Fatalf("ReleaseDecision at expiry failed: %v", err)
	}
	if decision.Allowed || decision.BlockedCount != 1 {
		t.Fatalf("release at expiry = %+v, want blocked", decision)
	}
	if len(decision.Items) != 1 || decision.Items[0].State != impl.ImpactStateExpired {
		t.Fatalf("impact state at expiry = %+v", decision.Items)
	}
}

func TestRevokeExemptionReblocks(t *testing.T) {
	l := newLedger()
	l.SetNow(ledgerBaseTime)
	registerDeclaration(t, l, "svc-a", impl.KeyDeclaration{Key: "pay.retry", Type: "int"})
	candidate := candidateWith()
	items := impactsFor(t, l, candidate)
	granted, err := l.GrantExemption(items[0].ImpactID, "ops-li", time.Hour)
	if err != nil {
		t.Fatalf("GrantExemption failed: %v", err)
	}
	if _, err := l.RevokeExemption("ex-404"); !errors.Is(err, impl.ErrExemptionNotFound) {
		t.Fatalf("revoke unknown exemption error = %v, want ErrExemptionNotFound", err)
	}
	revoked, err := l.RevokeExemption(granted.ExemptionID)
	if err != nil {
		t.Fatalf("RevokeExemption failed: %v", err)
	}
	if !revoked.Revoked || !revoked.RevokedAt.Equal(ledgerBaseTime) {
		t.Fatalf("revoked exemption = %+v", revoked)
	}
	decision, err := l.ReleaseDecision(candidate)
	if err != nil {
		t.Fatalf("ReleaseDecision failed: %v", err)
	}
	if decision.Allowed || decision.BlockedCount != 1 {
		t.Fatalf("decision after revoke = %+v, want blocked", decision)
	}
	if len(decision.Items) != 1 || decision.Items[0].State != impl.ImpactStateBlocking {
		t.Fatalf("item state after revoke = %+v", decision.Items)
	}
	if _, err := l.RevokeExemption(granted.ExemptionID); !errors.Is(err, impl.ErrAlreadyRevoked) {
		t.Fatalf("second revoke error = %v, want ErrAlreadyRevoked", err)
	}
}

func TestDecisionUsesCurrentDeclarations(t *testing.T) {
	l := newLedger()
	l.SetNow(ledgerBaseTime)
	registerDeclaration(t, l, "svc-a", impl.KeyDeclaration{Key: "pay.retry", Type: "int"})
	registerDeclaration(t, l, "svc-b", impl.KeyDeclaration{Key: "pay.retry", Type: "int"})
	candidate := candidateWith()

	decision, err := l.ReleaseDecision(candidate)
	if err != nil {
		t.Fatalf("ReleaseDecision failed: %v", err)
	}
	if decision.Allowed || decision.BlockedCount != 2 {
		t.Fatalf("initial decision = %+v, want blocked by 2", decision)
	}
	if _, err := l.RevokeDeclaration("svc-a"); err != nil {
		t.Fatalf("RevokeDeclaration(svc-a) failed: %v", err)
	}
	decision, err = l.ReleaseDecision(candidate)
	if err != nil {
		t.Fatalf("second ReleaseDecision failed: %v", err)
	}
	if decision.Allowed || decision.BlockedCount != 1 {
		t.Fatalf("decision after first revoke = %+v, want blocked by 1", decision)
	}
	if _, err := l.RevokeDeclaration("svc-b"); err != nil {
		t.Fatalf("RevokeDeclaration(svc-b) failed: %v", err)
	}
	decision, err = l.ReleaseDecision(candidate)
	if err != nil {
		t.Fatalf("third ReleaseDecision failed: %v", err)
	}
	if !decision.Allowed || decision.BlockedCount != 0 || len(decision.Items) != 0 {
		t.Fatalf("decision after all revokes = %+v, want allowed", decision)
	}
}

func TestSnapshotRestoreKeepsExemptions(t *testing.T) {
	l := newLedger()
	l.SetNow(ledgerBaseTime)
	registerDeclaration(t, l, "svc-a", impl.KeyDeclaration{Key: "pay.retry", Type: "int"})
	registerDeclaration(t, l, "svc-b", impl.KeyDeclaration{Key: "pay.retry", Type: "int"})
	candidate := candidateWith()
	items := impactsFor(t, l, candidate)
	granted, err := l.GrantExemption(items[0].ImpactID, "ops-li", time.Hour)
	if err != nil {
		t.Fatalf("GrantExemption failed: %v", err)
	}

	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLedger()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored.SetNow(ledgerBaseTime)
	if _, ok := restored.ConsumerState("svc-a"); !ok {
		t.Fatal("consumer svc-a lost after restore")
	}
	stored, ok := restored.Exemption(granted.ExemptionID)
	if !ok || !stored.ExpiresAt.Equal(ledgerBaseTime.Add(time.Hour)) {
		t.Fatalf("restored exemption = %+v, ok=%v", stored, ok)
	}
	decision, err := restored.ReleaseDecision(candidate)
	if err != nil {
		t.Fatalf("restored ReleaseDecision failed: %v", err)
	}
	if decision.Allowed || decision.BlockedCount != 1 || decision.ExemptedCount != 1 {
		t.Fatalf("restored decision = %+v", decision)
	}

	restored.SetNow(ledgerBaseTime.Add(2 * time.Hour))
	decision, err = restored.ReleaseDecision(candidate)
	if err != nil {
		t.Fatalf("expired restored ReleaseDecision failed: %v", err)
	}
	if decision.Allowed || decision.BlockedCount != 2 || decision.ExemptedCount != 0 {
		t.Fatalf("restored expired decision = %+v", decision)
	}
	if err := restored.Restore([]byte(`{"declarations":[`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.ConsumerState("svc-b"); !ok {
		t.Fatal("consumer svc-b lost after malformed restore")
	}
}
