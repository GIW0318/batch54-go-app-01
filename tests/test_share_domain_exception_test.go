package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-share-07"
)

var shareBaseTime = time.Date(2026, 6, 8, 9, 0, 0, 0, time.UTC)

func newShareDirectory() *impl.ShareDomainException {
	return impl.NewShareDomainException(impl.ShareConfig{
		MaxDomainsPerTenant:      4,
		MaxExceptionsPerResource: 4,
	})
}

func registerDomain(t *testing.T, s *impl.ShareDomainException, tenant, domain string, maxLevel, defaultLevel int) impl.DomainEntry {
	t.Helper()
	entry, err := s.RegisterDomain(tenant, domain, maxLevel, defaultLevel)
	if err != nil {
		t.Fatalf("RegisterDomain(%q,%q) failed: %v", tenant, domain, err)
	}
	return entry
}

func verifyDomain(t *testing.T, s *impl.ShareDomainException, tenant, domain string, maxLevel, defaultLevel int, ttl time.Duration) impl.DomainEntry {
	t.Helper()
	registerDomain(t, s, tenant, domain, maxLevel, defaultLevel)
	if _, err := s.SubmitVerification(tenant, domain); err != nil {
		t.Fatalf("SubmitVerification(%q,%q) failed: %v", tenant, domain, err)
	}
	entry, err := s.ConfirmVerification(tenant, domain, ttl)
	if err != nil {
		t.Fatalf("ConfirmVerification(%q,%q) failed: %v", tenant, domain, err)
	}
	return entry
}

func TestRegisterDomainStartsPending(t *testing.T) {
	s := newShareDirectory()
	s.SetNow(shareBaseTime)

	entry := registerDomain(t, s, "tenant-1", "partner.example.com", 3, 1)
	if entry.State != impl.DomainStatePending {
		t.Fatalf("new domain state = %q, want %q", entry.State, impl.DomainStatePending)
	}
	if entry.MaxLevel != 3 || entry.DefaultLevel != 1 {
		t.Fatalf("domain levels = %d/%d, want 3/1", entry.MaxLevel, entry.DefaultLevel)
	}
	if !entry.VerifiedUntil.IsZero() {
		t.Fatalf("new domain verified until = %v, want zero", entry.VerifiedUntil)
	}
	stored, ok := s.DomainState("tenant-1", "partner.example.com")
	if !ok || stored.State != impl.DomainStatePending {
		t.Fatalf("DomainState = %+v, ok=%v; want pending", stored, ok)
	}
}

func TestRegisterDomainValidatesInput(t *testing.T) {
	s := newShareDirectory()
	s.SetNow(shareBaseTime)

	if _, err := s.RegisterDomain("  ", "partner.example.com", 3, 1); !errors.Is(err, impl.ErrInvalidTenant) {
		t.Fatalf("blank tenant error = %v, want ErrInvalidTenant", err)
	}
	if _, err := s.RegisterDomain("tenant-1", "  ", 3, 1); !errors.Is(err, impl.ErrInvalidDomain) {
		t.Fatalf("blank domain error = %v, want ErrInvalidDomain", err)
	}
	if _, err := s.RegisterDomain("tenant-1", "partner.example.com", 0, 0); !errors.Is(err, impl.ErrInvalidLevel) {
		t.Fatalf("zero max level error = %v, want ErrInvalidLevel", err)
	}
	if _, err := s.RegisterDomain("tenant-1", "partner.example.com", 4, 1); !errors.Is(err, impl.ErrInvalidLevel) {
		t.Fatalf("max level above range error = %v, want ErrInvalidLevel", err)
	}
	if _, err := s.RegisterDomain("tenant-1", "partner.example.com", 1, 2); !errors.Is(err, impl.ErrLevelExceedsDomain) {
		t.Fatalf("default above max error = %v, want ErrLevelExceedsDomain", err)
	}
}

func TestDomainLimitPerTenant(t *testing.T) {
	s := impl.NewShareDomainException(impl.ShareConfig{
		MaxDomainsPerTenant:      2,
		MaxExceptionsPerResource: 4,
	})
	s.SetNow(shareBaseTime)
	registerDomain(t, s, "tenant-1", "a.example.com", 3, 1)
	registerDomain(t, s, "tenant-1", "b.example.com", 3, 1)

	if _, err := s.RegisterDomain("tenant-1", "c.example.com", 3, 1); !errors.Is(err, impl.ErrDomainLimit) {
		t.Fatalf("third domain error = %v, want ErrDomainLimit", err)
	}
	if _, ok := s.DomainState("tenant-1", "c.example.com"); ok {
		t.Fatal("rejected domain was recorded anyway")
	}
}

func TestSubmitVerificationStateRules(t *testing.T) {
	s := newShareDirectory()
	s.SetNow(shareBaseTime)
	registerDomain(t, s, "tenant-1", "partner.example.com", 3, 1)

	if _, err := s.ConfirmVerification("tenant-1", "partner.example.com", 10*time.Second); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("confirm without submit error = %v, want ErrStateConflict", err)
	}
	submitted, err := s.SubmitVerification("tenant-1", "partner.example.com")
	if err != nil {
		t.Fatalf("SubmitVerification failed: %v", err)
	}
	if submitted.State != impl.DomainStatePending {
		t.Fatalf("submitted state = %q, want pending", submitted.State)
	}
	if _, err := s.SubmitVerification("tenant-1", "partner.example.com"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second SubmitVerification error = %v, want ErrStateConflict", err)
	}
	if _, err := s.ConfirmVerification("tenant-1", "partner.example.com", 10*time.Second); err != nil {
		t.Fatalf("ConfirmVerification failed: %v", err)
	}
	if _, err := s.SubmitVerification("tenant-1", "partner.example.com"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("SubmitVerification on verified domain error = %v, want ErrStateConflict", err)
	}
}

func TestConfirmVerificationSetsExpiry(t *testing.T) {
	s := newShareDirectory()
	s.SetNow(shareBaseTime)
	entry := verifyDomain(t, s, "tenant-1", "partner.example.com", 3, 1, 10*time.Second)

	if entry.State != impl.DomainStateVerified {
		t.Fatalf("verified state = %q, want verified", entry.State)
	}
	wantUntil := shareBaseTime.Add(10 * time.Second)
	if !entry.VerifiedUntil.Equal(wantUntil) {
		t.Fatalf("verified until = %v, want %v", entry.VerifiedUntil, wantUntil)
	}
	registerDomain(t, s, "tenant-1", "other.example.com", 3, 1)
	if _, err := s.SubmitVerification("tenant-1", "other.example.com"); err != nil {
		t.Fatalf("SubmitVerification(other) failed: %v", err)
	}
	if _, err := s.ConfirmVerification("tenant-1", "other.example.com", 0); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("zero ttl error = %v, want ErrInvalidTTL", err)
	}
}

func TestPendingDomainDeniesAccess(t *testing.T) {
	s := newShareDirectory()
	s.SetNow(shareBaseTime)
	registerDomain(t, s, "tenant-1", "partner.example.com", 3, 1)

	access, err := s.CheckShare("tenant-1", "doc-1", "partner.example.com")
	if err != nil {
		t.Fatalf("CheckShare failed: %v", err)
	}
	if access.Allowed {
		t.Fatalf("pending domain access = %+v, want denied", access)
	}
	if access.Level != 0 {
		t.Fatalf("denied level = %d, want 0", access.Level)
	}
	if access.Reason == "" {
		t.Fatal("denied access has empty reason")
	}
	if _, err := s.EffectiveLevel("tenant-1", "doc-1", "partner.example.com"); !errors.Is(err, impl.ErrDomainNotVerified) {
		t.Fatalf("EffectiveLevel(pending) error = %v, want ErrDomainNotVerified", err)
	}
}

func TestPausedDomainDeniesAccess(t *testing.T) {
	s := newShareDirectory()
	s.SetNow(shareBaseTime)
	verifyDomain(t, s, "tenant-1", "partner.example.com", 3, 1, time.Hour)

	paused, err := s.PauseDomain("tenant-1", "partner.example.com")
	if err != nil {
		t.Fatalf("PauseDomain failed: %v", err)
	}
	if paused.State != impl.DomainStatePaused {
		t.Fatalf("paused state = %q, want paused", paused.State)
	}
	access, err := s.CheckShare("tenant-1", "doc-1", "partner.example.com")
	if err != nil {
		t.Fatalf("CheckShare failed: %v", err)
	}
	if access.Allowed {
		t.Fatalf("paused domain access = %+v, want denied", access)
	}
	registerDomain(t, s, "tenant-1", "other.example.com", 3, 1)
	if _, err := s.PauseDomain("tenant-1", "other.example.com"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("PauseDomain(pending) error = %v, want ErrStateConflict", err)
	}
}

func TestRemovedDomainDeniesAccess(t *testing.T) {
	s := newShareDirectory()
	s.SetNow(shareBaseTime)
	verifyDomain(t, s, "tenant-1", "partner.example.com", 3, 1, time.Hour)
	if _, err := s.RequestException("tenant-1", "doc-1", "partner.example.com", 3, time.Hour); err != nil {
		t.Fatalf("RequestException failed: %v", err)
	}

	removed, err := s.RemoveDomain("tenant-1", "partner.example.com")
	if err != nil {
		t.Fatalf("RemoveDomain failed: %v", err)
	}
	if removed.State != impl.DomainStateRemoved {
		t.Fatalf("removed state = %q, want removed", removed.State)
	}
	access, err := s.CheckShare("tenant-1", "doc-1", "partner.example.com")
	if err != nil {
		t.Fatalf("CheckShare failed: %v", err)
	}
	if access.Allowed {
		t.Fatalf("removed domain access = %+v, want denied", access)
	}
	if access.Reason == "" {
		t.Fatal("removed denial has empty reason")
	}
	if _, err := s.RemoveDomain("tenant-1", "partner.example.com"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second RemoveDomain error = %v, want ErrStateConflict", err)
	}
	if got := len(s.Exceptions("tenant-1", "doc-1")); got != 1 {
		t.Fatalf("removed domain exceptions = %d, want 1 record", got)
	}
}

func TestVerificationExpiryBlocksExistingShare(t *testing.T) {
	s := newShareDirectory()
	s.SetNow(shareBaseTime)
	verifyDomain(t, s, "tenant-1", "partner.example.com", 3, 1, 10*time.Second)

	s.SetNow(shareBaseTime.Add(5 * time.Second))
	access, err := s.CheckShare("tenant-1", "doc-1", "partner.example.com")
	if err != nil {
		t.Fatalf("CheckShare before expiry failed: %v", err)
	}
	if !access.Allowed || access.Level != 1 {
		t.Fatalf("access before expiry = %+v, want allowed level 1", access)
	}

	s.SetNow(shareBaseTime.Add(11 * time.Second))
	access, err = s.CheckShare("tenant-1", "doc-1", "partner.example.com")
	if err != nil {
		t.Fatalf("CheckShare after expiry failed: %v", err)
	}
	if access.Allowed {
		t.Fatalf("access after expiry = %+v, want denied", access)
	}
	stored, ok := s.DomainState("tenant-1", "partner.example.com")
	if !ok || stored.State != impl.DomainStateExpired {
		t.Fatalf("domain state after expiry = %+v, ok=%v; want expired", stored, ok)
	}
}

func TestRequestExceptionRequiresVerifiedDomain(t *testing.T) {
	s := newShareDirectory()
	s.SetNow(shareBaseTime)
	registerDomain(t, s, "tenant-1", "partner.example.com", 3, 1)

	if _, err := s.RequestException("tenant-1", "doc-1", "partner.example.com", 2, time.Hour); !errors.Is(err, impl.ErrDomainNotVerified) {
		t.Fatalf("exception on pending domain error = %v, want ErrDomainNotVerified", err)
	}
	if _, err := s.RequestException("tenant-1", "doc-1", "missing.example.com", 2, time.Hour); !errors.Is(err, impl.ErrDomainNotFound) {
		t.Fatalf("exception on unknown domain error = %v, want ErrDomainNotFound", err)
	}
	if _, err := s.SubmitVerification("tenant-1", "partner.example.com"); err != nil {
		t.Fatalf("SubmitVerification failed: %v", err)
	}
	if _, err := s.ConfirmVerification("tenant-1", "partner.example.com", time.Hour); err != nil {
		t.Fatalf("ConfirmVerification failed: %v", err)
	}
	if _, err := s.RequestException("tenant-1", "doc-1", "partner.example.com", 0, time.Hour); !errors.Is(err, impl.ErrInvalidLevel) {
		t.Fatalf("zero level error = %v, want ErrInvalidLevel", err)
	}
	if _, err := s.RequestException("tenant-1", "  ", "partner.example.com", 2, time.Hour); !errors.Is(err, impl.ErrInvalidResource) {
		t.Fatalf("blank resource error = %v, want ErrInvalidResource", err)
	}
	if _, err := s.RequestException("tenant-1", "doc-1", "partner.example.com", 2, 0); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("zero ttl error = %v, want ErrInvalidTTL", err)
	}
	exception, err := s.RequestException("tenant-1", "doc-1", "partner.example.com", 2, time.Hour)
	if err != nil {
		t.Fatalf("RequestException failed: %v", err)
	}
	if exception.State != impl.ExceptionStateActive || exception.Level != 2 {
		t.Fatalf("new exception = %+v, want active level 2", exception)
	}
}

func TestExceptionLevelCannotExceedDomainMax(t *testing.T) {
	s := newShareDirectory()
	s.SetNow(shareBaseTime)
	verifyDomain(t, s, "tenant-1", "partner.example.com", 2, 1, time.Hour)

	if _, err := s.RequestException("tenant-1", "doc-1", "partner.example.com", 3, time.Hour); !errors.Is(err, impl.ErrLevelExceedsDomain) {
		t.Fatalf("level above domain max error = %v, want ErrLevelExceedsDomain", err)
	}
	access, err := s.CheckShare("tenant-1", "doc-1", "partner.example.com")
	if err != nil {
		t.Fatalf("CheckShare failed: %v", err)
	}
	if !access.Allowed || access.Level != 1 {
		t.Fatalf("access after rejected exception = %+v, want default level 1", access)
	}
	if _, err := s.RequestException("tenant-1", "doc-1", "partner.example.com", 2, time.Hour); err != nil {
		t.Fatalf("exception at domain max failed: %v", err)
	}
	access, err = s.CheckShare("tenant-1", "doc-1", "partner.example.com")
	if err != nil {
		t.Fatalf("second CheckShare failed: %v", err)
	}
	if access.Level != 2 {
		t.Fatalf("access level = %d, want 2", access.Level)
	}
}

func TestDuplicateExceptionRejected(t *testing.T) {
	s := newShareDirectory()
	s.SetNow(shareBaseTime)
	verifyDomain(t, s, "tenant-1", "partner.example.com", 3, 1, time.Hour)

	if _, err := s.RequestException("tenant-1", "doc-1", "partner.example.com", 3, time.Hour); err != nil {
		t.Fatalf("first RequestException failed: %v", err)
	}
	if _, err := s.RequestException("tenant-1", "doc-1", "partner.example.com", 1, time.Hour); !errors.Is(err, impl.ErrExceptionExists) {
		t.Fatalf("duplicate exception error = %v, want ErrExceptionExists", err)
	}
	if got := len(s.Exceptions("tenant-1", "doc-1")); got != 1 {
		t.Fatalf("exception count after duplicate = %d, want 1", got)
	}
	access, err := s.CheckShare("tenant-1", "doc-1", "partner.example.com")
	if err != nil {
		t.Fatalf("CheckShare failed: %v", err)
	}
	if access.Level != 3 {
		t.Fatalf("exception level after duplicate = %d, want 3", access.Level)
	}

	revoked, err := s.RevokeException("tenant-1", "doc-1", "partner.example.com")
	if err != nil {
		t.Fatalf("RevokeException failed: %v", err)
	}
	if revoked.State != impl.ExceptionStateRevoked {
		t.Fatalf("revoked state = %q, want revoked", revoked.State)
	}
	if _, err := s.RevokeException("tenant-1", "doc-1", "partner.example.com"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second RevokeException error = %v, want ErrStateConflict", err)
	}
	if _, err := s.RevokeException("tenant-1", "doc-9", "partner.example.com"); !errors.Is(err, impl.ErrExceptionNotFound) {
		t.Fatalf("RevokeException(unknown) error = %v, want ErrExceptionNotFound", err)
	}
	access, err = s.CheckShare("tenant-1", "doc-1", "partner.example.com")
	if err != nil {
		t.Fatalf("CheckShare after revoke failed: %v", err)
	}
	if !access.Allowed || access.Level != 1 {
		t.Fatalf("access after revoke = %+v, want default level 1", access)
	}
}

func TestExceptionLimitPerResource(t *testing.T) {
	s := impl.NewShareDomainException(impl.ShareConfig{
		MaxDomainsPerTenant:      4,
		MaxExceptionsPerResource: 2,
	})
	s.SetNow(shareBaseTime)
	for _, domain := range []string{"a.example.com", "b.example.com", "c.example.com"} {
		verifyDomain(t, s, "tenant-1", domain, 3, 1, time.Hour)
	}

	if _, err := s.RequestException("tenant-1", "doc-1", "a.example.com", 2, time.Hour); err != nil {
		t.Fatalf("first RequestException failed: %v", err)
	}
	if _, err := s.RequestException("tenant-1", "doc-1", "b.example.com", 2, time.Hour); err != nil {
		t.Fatalf("second RequestException failed: %v", err)
	}
	if _, err := s.RequestException("tenant-1", "doc-1", "c.example.com", 2, time.Hour); !errors.Is(err, impl.ErrExceptionLimit) {
		t.Fatalf("third exception error = %v, want ErrExceptionLimit", err)
	}
	if got := len(s.Exceptions("tenant-1", "doc-1")); got != 2 {
		t.Fatalf("exception count = %d, want 2", got)
	}
}

func TestExceptionGrantsLevelThenFallsBackOnExpiry(t *testing.T) {
	s := newShareDirectory()
	s.SetNow(shareBaseTime)
	verifyDomain(t, s, "tenant-1", "partner.example.com", 3, 1, time.Hour)
	if _, err := s.RequestException("tenant-1", "doc-1", "partner.example.com", 3, 10*time.Second); err != nil {
		t.Fatalf("RequestException failed: %v", err)
	}

	s.SetNow(shareBaseTime.Add(5 * time.Second))
	access, err := s.CheckShare("tenant-1", "doc-1", "partner.example.com")
	if err != nil {
		t.Fatalf("CheckShare during exception failed: %v", err)
	}
	if !access.Allowed || access.Level != 3 {
		t.Fatalf("access during exception = %+v, want level 3", access)
	}
	if level, err := s.EffectiveLevel("tenant-1", "doc-1", "partner.example.com"); err != nil || level != 3 {
		t.Fatalf("EffectiveLevel during exception = %d, %v; want 3, nil", level, err)
	}

	s.SetNow(shareBaseTime.Add(11 * time.Second))
	access, err = s.CheckShare("tenant-1", "doc-1", "partner.example.com")
	if err != nil {
		t.Fatalf("CheckShare after exception expiry failed: %v", err)
	}
	if !access.Allowed || access.Level != 1 {
		t.Fatalf("access after exception expiry = %+v, want default level 1", access)
	}
	if level, err := s.EffectiveLevel("tenant-1", "doc-1", "partner.example.com"); err != nil || level != 1 {
		t.Fatalf("EffectiveLevel after exception expiry = %d, %v; want 1, nil", level, err)
	}
	exceptions := s.Exceptions("tenant-1", "doc-1")
	if len(exceptions) != 1 || exceptions[0].State != impl.ExceptionStateExpired {
		t.Fatalf("exceptions after expiry = %+v, want one expired record", exceptions)
	}
}

func TestSnapshotRestoreKeepsDomainsAndExceptions(t *testing.T) {
	s := newShareDirectory()
	s.SetNow(shareBaseTime)
	verifyDomain(t, s, "tenant-1", "partner.example.com", 3, 1, time.Hour)
	if _, err := s.RequestException("tenant-1", "doc-1", "partner.example.com", 3, 20*time.Second); err != nil {
		t.Fatalf("RequestException failed: %v", err)
	}

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newShareDirectory()
	restored.SetNow(shareBaseTime.Add(5 * time.Second))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	access, err := restored.CheckShare("tenant-1", "doc-1", "partner.example.com")
	if err != nil {
		t.Fatalf("CheckShare after restore failed: %v", err)
	}
	if !access.Allowed || access.Level != 3 {
		t.Fatalf("access after restore = %+v, want level 3", access)
	}
	restored.SetNow(shareBaseTime.Add(30 * time.Second))
	access, err = restored.CheckShare("tenant-1", "doc-1", "partner.example.com")
	if err != nil {
		t.Fatalf("CheckShare after restored expiry failed: %v", err)
	}
	if !access.Allowed || access.Level != 1 {
		t.Fatalf("access after restored expiry = %+v, want default level 1", access)
	}

	if err := restored.Restore([]byte(`{"domains":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	stored, ok := restored.DomainState("tenant-1", "partner.example.com")
	if !ok || stored.State != impl.DomainStateVerified {
		t.Fatalf("domain after malformed restore = %+v, ok=%v; want verified", stored, ok)
	}
}
