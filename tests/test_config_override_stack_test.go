package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-config-07"
)

var overrideBase = time.Date(2026, 8, 17, 19, 30, 0, 0, time.UTC)

func newOverrideStack() *impl.ConfigOverrideStack {
	return impl.NewConfigOverrideStack(impl.OverrideConfig{
		MaxLayersPerKey: 8,
		MaxTTL:          24 * time.Hour,
	})
}

func setBase(t *testing.T, s *impl.ConfigOverrideStack, key, value string) impl.BaseValue {
	t.Helper()
	base, err := s.SetBase(key, value)
	if err != nil {
		t.Fatalf("SetBase(%q,%q) failed: %v", key, value, err)
	}
	return base
}

func registerOverride(t *testing.T, s *impl.ConfigOverrideStack, spec impl.OverrideSpec) impl.Override {
	t.Helper()
	override, err := s.RegisterOverride(spec)
	if err != nil {
		t.Fatalf("RegisterOverride(%q) failed: %v", spec.OverrideID, err)
	}
	if override.OverrideID != spec.OverrideID {
		t.Fatalf("RegisterOverride(%q).OverrideID = %q", spec.OverrideID, override.OverrideID)
	}
	return override
}

func tenantSpec(id, key, tenantID, value string, ttl time.Duration) impl.OverrideSpec {
	return impl.OverrideSpec{
		OverrideID: id,
		Key:        key,
		Scope:      impl.ScopeTenant,
		ScopeID:    tenantID,
		Value:      value,
		TTL:        ttl,
	}
}

func overrideOf(t *testing.T, s *impl.ConfigOverrideStack, overrideID string) impl.Override {
	t.Helper()
	override, ok := s.OverrideState(overrideID)
	if !ok {
		t.Fatalf("OverrideState(%q) not found", overrideID)
	}
	return override
}

func effectiveOf(t *testing.T, s *impl.ConfigOverrideStack, key string, subject impl.Subject) impl.EffectiveValue {
	t.Helper()
	value, err := s.Effective(key, subject)
	if err != nil {
		t.Fatalf("Effective(%q) failed: %v", key, err)
	}
	return value
}

func TestRegisterOverrideBecomesActive(t *testing.T) {
	s := newOverrideStack()
	s.SetNow(overrideBase)
	setBase(t, s, "timeout", "30s")

	override := registerOverride(t, s, tenantSpec("o-1", "timeout", "tenant-a", "60s", 5*time.Minute))
	if override.State != impl.OverrideStateActive {
		t.Fatalf("override state = %q, want %q", override.State, impl.OverrideStateActive)
	}
	if override.Seq != 1 {
		t.Fatalf("override seq = %d, want 1", override.Seq)
	}
	if !override.StartsAt.Equal(overrideBase) {
		t.Fatalf("override starts at = %v, want %v", override.StartsAt, overrideBase)
	}
	if !override.ExpiresAt.Equal(overrideBase.Add(5 * time.Minute)) {
		t.Fatalf("override expires at = %v, want %v", override.ExpiresAt, overrideBase.Add(5*time.Minute))
	}
	stack := s.StackFor("timeout")
	if len(stack) != 1 || stack[0].OverrideID != "o-1" {
		t.Fatalf("stack = %+v, want [o-1]", stack)
	}
	if got := overrideOf(t, s, "o-1"); got.Value != "60s" {
		t.Fatalf("stored override value = %q, want 60s", got.Value)
	}
}

func TestRegisterOverrideValidation(t *testing.T) {
	s := newOverrideStack()
	s.SetNow(overrideBase)

	cases := []struct {
		name string
		spec impl.OverrideSpec
		want error
	}{
		{
			name: "blank override id",
			spec: impl.OverrideSpec{Key: "timeout", Scope: impl.ScopeTenant, ScopeID: "tenant-a", Value: "60s", TTL: time.Minute},
			want: impl.ErrInvalidOverride,
		},
		{
			name: "blank key",
			spec: impl.OverrideSpec{OverrideID: "o-1", Scope: impl.ScopeTenant, ScopeID: "tenant-a", Value: "60s", TTL: time.Minute},
			want: impl.ErrInvalidOverride,
		},
		{
			name: "unknown scope",
			spec: impl.OverrideSpec{OverrideID: "o-1", Key: "timeout", Scope: "region", ScopeID: "r-1", Value: "60s", TTL: time.Minute},
			want: impl.ErrInvalidOverride,
		},
		{
			name: "tenant scope without tenant",
			spec: impl.OverrideSpec{OverrideID: "o-1", Key: "timeout", Scope: impl.ScopeTenant, Value: "60s", TTL: time.Minute},
			want: impl.ErrInvalidOverride,
		},
		{
			name: "zero ttl",
			spec: impl.OverrideSpec{OverrideID: "o-1", Key: "timeout", Scope: impl.ScopeTenant, ScopeID: "tenant-a", Value: "60s", TTL: 0},
			want: impl.ErrInvalidTTL,
		},
		{
			name: "oversized ttl",
			spec: impl.OverrideSpec{OverrideID: "o-1", Key: "timeout", Scope: impl.ScopeTenant, ScopeID: "tenant-a", Value: "60s", TTL: 25 * time.Hour},
			want: impl.ErrInvalidTTL,
		},
	}
	for _, tc := range cases {
		if _, err := s.RegisterOverride(tc.spec); !errors.Is(err, tc.want) {
			t.Fatalf("%s error = %v, want %v", tc.name, err, tc.want)
		}
	}

	registerOverride(t, s, tenantSpec("o-1", "timeout", "tenant-a", "60s", time.Minute))
	if _, err := s.RegisterOverride(tenantSpec("o-1", "timeout", "tenant-b", "70s", time.Minute)); !errors.Is(err, impl.ErrOverrideExists) {
		t.Fatalf("duplicate override error = %v, want ErrOverrideExists", err)
	}
}

func TestPerKeyStackLimit(t *testing.T) {
	s := impl.NewConfigOverrideStack(impl.OverrideConfig{
		MaxLayersPerKey: 2,
		MaxTTL:          24 * time.Hour,
	})
	s.SetNow(overrideBase)
	setBase(t, s, "timeout", "30s")
	registerOverride(t, s, tenantSpec("o-1", "timeout", "tenant-a", "40s", time.Minute))
	registerOverride(t, s, tenantSpec("o-2", "timeout", "tenant-a", "50s", time.Minute))

	if _, err := s.RegisterOverride(tenantSpec("o-3", "timeout", "tenant-a", "60s", time.Minute)); !errors.Is(err, impl.ErrStackLimit) {
		t.Fatalf("stack limit error = %v, want ErrStackLimit", err)
	}
	if _, err := s.RevokeOverride("o-1"); err != nil {
		t.Fatalf("RevokeOverride(o-1) failed: %v", err)
	}
	third := registerOverride(t, s, tenantSpec("o-3", "timeout", "tenant-a", "60s", time.Minute))
	if third.Seq != 3 {
		t.Fatalf("new override seq = %d, want 3", third.Seq)
	}
	stack := s.StackFor("timeout")
	if len(stack) != 2 || stack[0].OverrideID != "o-2" || stack[1].OverrideID != "o-3" {
		t.Fatalf("stack = %+v, want [o-2 o-3]", stack)
	}
}

func TestSameScopeLaterRegistrationWins(t *testing.T) {
	s := newOverrideStack()
	s.SetNow(overrideBase)
	setBase(t, s, "timeout", "30s")
	registerOverride(t, s, tenantSpec("o-1", "timeout", "tenant-a", "40s", time.Minute))
	registerOverride(t, s, tenantSpec("o-2", "timeout", "tenant-a", "50s", time.Minute))

	value := effectiveOf(t, s, "timeout", impl.Subject{TenantID: "tenant-a", UserID: "user-1"})
	if value.Value != "50s" {
		t.Fatalf("effective value = %q, want 50s", value.Value)
	}
	if value.Source != impl.EffectiveSourceOverride {
		t.Fatalf("effective source = %q, want %q", value.Source, impl.EffectiveSourceOverride)
	}
	if value.OverrideID != "o-2" || value.Scope != impl.ScopeTenant || value.ScopeID != "tenant-a" {
		t.Fatalf("effective metadata = %+v, want o-2 tenant-a", value)
	}
	stack := s.StackFor("timeout")
	if len(stack) != 2 || stack[0].OverrideID != "o-1" || stack[1].OverrideID != "o-2" {
		t.Fatalf("stack = %+v, want [o-1 o-2]", stack)
	}
}

func TestRevokeTopFallsBackToLowerLayer(t *testing.T) {
	s := newOverrideStack()
	s.SetNow(overrideBase)
	setBase(t, s, "timeout", "30s")
	registerOverride(t, s, tenantSpec("o-1", "timeout", "tenant-a", "40s", time.Minute))
	registerOverride(t, s, tenantSpec("o-2", "timeout", "tenant-a", "50s", time.Minute))

	revoked, err := s.RevokeOverride("o-2")
	if err != nil {
		t.Fatalf("RevokeOverride(o-2) failed: %v", err)
	}
	if revoked.State != impl.OverrideStateRevoked {
		t.Fatalf("revoked state = %q, want %q", revoked.State, impl.OverrideStateRevoked)
	}
	if value := effectiveOf(t, s, "timeout", impl.Subject{TenantID: "tenant-a"}); value.Value != "40s" {
		t.Fatalf("effective value after revoke = %q, want 40s", value.Value)
	}
	if stack := s.StackFor("timeout"); len(stack) != 1 || stack[0].OverrideID != "o-1" {
		t.Fatalf("stack after revoke = %+v, want [o-1]", stack)
	}
	if _, err := s.RevokeOverride("o-2"); err != nil {
		t.Fatalf("repeat RevokeOverride failed: %v", err)
	}
	if value := effectiveOf(t, s, "timeout", impl.Subject{TenantID: "tenant-a"}); value.Value != "40s" {
		t.Fatalf("effective value after repeat revoke = %q, want 40s", value.Value)
	}
}

func TestRevokeMiddleKeepsUpperLayer(t *testing.T) {
	s := newOverrideStack()
	s.SetNow(overrideBase)
	setBase(t, s, "timeout", "30s")
	registerOverride(t, s, tenantSpec("o-1", "timeout", "tenant-a", "40s", time.Minute))
	registerOverride(t, s, tenantSpec("o-2", "timeout", "tenant-a", "50s", time.Minute))
	registerOverride(t, s, tenantSpec("o-3", "timeout", "tenant-a", "60s", time.Minute))

	if _, err := s.RevokeOverride("o-2"); err != nil {
		t.Fatalf("RevokeOverride(o-2) failed: %v", err)
	}
	stack := s.StackFor("timeout")
	if len(stack) != 2 || stack[0].OverrideID != "o-1" || stack[1].OverrideID != "o-3" {
		t.Fatalf("stack = %+v, want [o-1 o-3]", stack)
	}
	if value := effectiveOf(t, s, "timeout", impl.Subject{TenantID: "tenant-a"}); value.Value != "60s" {
		t.Fatalf("effective value = %q, want 60s", value.Value)
	}
}

func TestNarrowestScopeWins(t *testing.T) {
	s := newOverrideStack()
	s.SetNow(overrideBase)
	setBase(t, s, "timeout", "30s")
	registerOverride(t, s, impl.OverrideSpec{
		OverrideID: "o-global",
		Key:        "timeout",
		Scope:      impl.ScopeGlobal,
		Value:      "40s",
		TTL:        time.Minute,
	})
	registerOverride(t, s, tenantSpec("o-tenant", "timeout", "tenant-a", "50s", time.Minute))
	registerOverride(t, s, impl.OverrideSpec{
		OverrideID: "o-user",
		Key:        "timeout",
		Scope:      impl.ScopeUser,
		ScopeID:    "user-1",
		Value:      "60s",
		TTL:        time.Minute,
	})
	subject := impl.Subject{TenantID: "tenant-a", UserID: "user-1"}

	if value := effectiveOf(t, s, "timeout", subject); value.Value != "60s" || value.OverrideID != "o-user" {
		t.Fatalf("user effective value = %+v, want o-user 60s", value)
	}
	if _, err := s.RevokeOverride("o-user"); err != nil {
		t.Fatalf("revoke user override failed: %v", err)
	}
	if value := effectiveOf(t, s, "timeout", subject); value.Value != "50s" || value.OverrideID != "o-tenant" {
		t.Fatalf("tenant effective value = %+v, want o-tenant 50s", value)
	}
	if _, err := s.RevokeOverride("o-tenant"); err != nil {
		t.Fatalf("revoke tenant override failed: %v", err)
	}
	if value := effectiveOf(t, s, "timeout", subject); value.Value != "40s" || value.OverrideID != "o-global" {
		t.Fatalf("global effective value = %+v, want o-global 40s", value)
	}
	if _, err := s.RevokeOverride("o-global"); err != nil {
		t.Fatalf("revoke global override failed: %v", err)
	}
	base := effectiveOf(t, s, "timeout", subject)
	if base.Value != "30s" || base.Source != impl.EffectiveSourceBase {
		t.Fatalf("base effective value = %+v, want base 30s", base)
	}
}

func TestFallbackReadsCurrentBase(t *testing.T) {
	s := newOverrideStack()
	s.SetNow(overrideBase)
	first := setBase(t, s, "timeout", "30s")
	if first.Revision != 1 {
		t.Fatalf("first base revision = %d, want 1", first.Revision)
	}
	registerOverride(t, s, tenantSpec("o-1", "timeout", "tenant-a", "60s", time.Minute))
	second := setBase(t, s, "timeout", "45s")
	if second.Revision != 2 {
		t.Fatalf("second base revision = %d, want 2", second.Revision)
	}
	if _, err := s.RevokeOverride("o-1"); err != nil {
		t.Fatalf("RevokeOverride failed: %v", err)
	}

	value := effectiveOf(t, s, "timeout", impl.Subject{TenantID: "tenant-a"})
	if value.Value != "45s" {
		t.Fatalf("effective value = %q, want current base 45s", value.Value)
	}
	if value.Source != impl.EffectiveSourceBase {
		t.Fatalf("effective source = %q, want base", value.Source)
	}
	if value.BaseRevision != 2 {
		t.Fatalf("effective base revision = %d, want 2", value.BaseRevision)
	}
}

func TestOverrideWorksWithoutBase(t *testing.T) {
	s := newOverrideStack()
	s.SetNow(overrideBase)
	registerOverride(t, s, tenantSpec("o-1", "timeout", "tenant-a", "60s", time.Minute))

	value := effectiveOf(t, s, "timeout", impl.Subject{TenantID: "tenant-a"})
	if value.Value != "60s" || value.Source != impl.EffectiveSourceOverride {
		t.Fatalf("effective value without base = %+v, want override 60s", value)
	}
	if _, err := s.RevokeOverride("o-1"); err != nil {
		t.Fatalf("RevokeOverride failed: %v", err)
	}
	if _, err := s.Effective("timeout", impl.Subject{TenantID: "tenant-a"}); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("effective without base or override error = %v, want ErrKeyNotFound", err)
	}
}

func TestExpiryFallsBackWithinScope(t *testing.T) {
	s := newOverrideStack()
	s.SetNow(overrideBase)
	setBase(t, s, "timeout", "30s")
	registerOverride(t, s, tenantSpec("o-1", "timeout", "tenant-a", "40s", 10*time.Minute))
	registerOverride(t, s, tenantSpec("o-2", "timeout", "tenant-a", "50s", 2*time.Minute))

	later := overrideBase.Add(3 * time.Minute)
	s.SetNow(later)
	dropped, err := s.AdvanceDue(later)
	if err != nil {
		t.Fatalf("AdvanceDue failed: %v", err)
	}
	if dropped != 1 {
		t.Fatalf("dropped count = %d, want 1", dropped)
	}
	if got := overrideOf(t, s, "o-2").State; got != impl.OverrideStateExpired {
		t.Fatalf("o-2 state = %q, want expired", got)
	}
	if value := effectiveOf(t, s, "timeout", impl.Subject{TenantID: "tenant-a"}); value.Value != "40s" {
		t.Fatalf("effective value after expiry = %q, want 40s", value.Value)
	}
	again, err := s.AdvanceDue(later)
	if err != nil {
		t.Fatalf("repeat AdvanceDue failed: %v", err)
	}
	if again != 0 {
		t.Fatalf("repeat dropped count = %d, want 0", again)
	}
}

func TestPendingOverrideActivatesOnAdvance(t *testing.T) {
	s := newOverrideStack()
	s.SetNow(overrideBase)
	setBase(t, s, "timeout", "30s")
	spec := tenantSpec("o-1", "timeout", "tenant-a", "60s", 2*time.Minute)
	spec.StartsAt = overrideBase.Add(5 * time.Minute)
	registerOverride(t, s, spec)
	if got := overrideOf(t, s, "o-1").State; got != impl.OverrideStatePending {
		t.Fatalf("pending state = %q, want %q", got, impl.OverrideStatePending)
	}
	if value := effectiveOf(t, s, "timeout", impl.Subject{TenantID: "tenant-a"}); value.Value != "30s" {
		t.Fatalf("effective value before start = %q, want base 30s", value.Value)
	}

	later := overrideBase.Add(6 * time.Minute)
	s.SetNow(later)
	started, err := s.AdvanceDue(later)
	if err != nil {
		t.Fatalf("AdvanceDue failed: %v", err)
	}
	if started != 1 {
		t.Fatalf("started count = %d, want 1", started)
	}
	if got := overrideOf(t, s, "o-1").State; got != impl.OverrideStateActive {
		t.Fatalf("activated state = %q, want active", got)
	}
	if value := effectiveOf(t, s, "timeout", impl.Subject{TenantID: "tenant-a"}); value.Value != "60s" {
		t.Fatalf("effective value after start = %q, want 60s", value.Value)
	}
	again, err := s.AdvanceDue(later)
	if err != nil {
		t.Fatalf("repeat AdvanceDue failed: %v", err)
	}
	if again != 0 {
		t.Fatalf("repeat started count = %d, want 0", again)
	}
}

func TestConcurrentRevokeSingleRemoval(t *testing.T) {
	s := newOverrideStack()
	s.SetNow(overrideBase)
	setBase(t, s, "timeout", "30s")
	registerOverride(t, s, tenantSpec("o-1", "timeout", "tenant-a", "40s", time.Minute))
	registerOverride(t, s, tenantSpec("o-2", "timeout", "tenant-a", "50s", time.Minute))

	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.RevokeOverride("o-2")
			results <- err
		}()
	}
	wg.Wait()
	close(results)

	for err := range results {
		if err != nil {
			t.Fatalf("concurrent revoke error: %v", err)
		}
	}
	if stack := s.StackFor("timeout"); len(stack) != 1 || stack[0].OverrideID != "o-1" {
		t.Fatalf("stack after concurrent revoke = %+v, want [o-1]", stack)
	}
	if value := effectiveOf(t, s, "timeout", impl.Subject{TenantID: "tenant-a"}); value.Value != "40s" {
		t.Fatalf("effective value = %q, want 40s", value.Value)
	}
	if got := overrideOf(t, s, "o-2").State; got != impl.OverrideStateRevoked {
		t.Fatalf("o-2 state = %q, want revoked", got)
	}
}

func TestExplainSource(t *testing.T) {
	s := newOverrideStack()
	s.SetNow(overrideBase)
	setBase(t, s, "timeout", "30s")
	registerOverride(t, s, tenantSpec("o-tenant", "timeout", "tenant-a", "50s", time.Minute))
	registerOverride(t, s, impl.OverrideSpec{
		OverrideID: "o-user",
		Key:        "timeout",
		Scope:      impl.ScopeUser,
		ScopeID:    "user-1",
		Value:      "60s",
		TTL:        time.Minute,
	})

	explanation, err := s.ExplainSource("timeout", impl.Subject{TenantID: "tenant-a", UserID: "user-1"})
	if err != nil {
		t.Fatalf("ExplainSource failed: %v", err)
	}
	if explanation.Chosen != "o-user" {
		t.Fatalf("chosen source = %q, want o-user", explanation.Chosen)
	}
	if explanation.Value != "60s" {
		t.Fatalf("explained value = %q, want 60s", explanation.Value)
	}
	if len(explanation.Layers) != 2 {
		t.Fatalf("explanation layers = %v, want 2", explanation.Layers)
	}
}

func TestExportRestoreKeepsStackAndExpiry(t *testing.T) {
	s := newOverrideStack()
	s.SetNow(overrideBase)
	setBase(t, s, "timeout", "30s")
	registerOverride(t, s, tenantSpec("o-1", "timeout", "tenant-a", "40s", 10*time.Minute))
	registerOverride(t, s, tenantSpec("o-2", "timeout", "tenant-a", "50s", 3*time.Minute))

	data, err := s.Export()
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	restored := newOverrideStack()
	restored.SetNow(overrideBase)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	subject := impl.Subject{TenantID: "tenant-a"}
	if value := effectiveOf(t, restored, "timeout", subject); value.Value != "50s" {
		t.Fatalf("restored effective value = %q, want 50s", value.Value)
	}
	if base, ok := restored.BaseValue("timeout"); !ok || base.Revision != 1 || base.Value != "30s" {
		t.Fatalf("restored base = %+v, want revision 1 value 30s", base)
	}

	later := overrideBase.Add(4 * time.Minute)
	restored.SetNow(later)
	dropped, err := restored.AdvanceDue(later)
	if err != nil {
		t.Fatalf("restored AdvanceDue failed: %v", err)
	}
	if dropped != 1 {
		t.Fatalf("restored dropped count = %d, want 1", dropped)
	}
	if value := effectiveOf(t, restored, "timeout", subject); value.Value != "40s" {
		t.Fatalf("restored effective value after expiry = %q, want 40s", value.Value)
	}
}

func TestRestoreMalformedAndUnknownLookups(t *testing.T) {
	s := newOverrideStack()
	s.SetNow(overrideBase)
	setBase(t, s, "timeout", "30s")
	registerOverride(t, s, tenantSpec("o-1", "timeout", "tenant-a", "40s", time.Minute))

	if err := s.Restore([]byte(`{"overrides":[`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if stack := s.StackFor("timeout"); len(stack) != 1 || stack[0].OverrideID != "o-1" {
		t.Fatalf("stack after malformed restore = %+v, want [o-1]", stack)
	}
	if _, err := s.Effective("missing", impl.Subject{TenantID: "tenant-a"}); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("effective unknown key error = %v, want ErrKeyNotFound", err)
	}
	if _, err := s.RevokeOverride("o-missing"); !errors.Is(err, impl.ErrOverrideNotFound) {
		t.Fatalf("revoke unknown override error = %v, want ErrOverrideNotFound", err)
	}
}
