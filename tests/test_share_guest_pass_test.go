package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-share-08"
)

func newPassService() *impl.ShareGuestPass {
	return impl.NewShareGuestPass(impl.PassConfig{
		MaxPassDuration:      30 * 24 * time.Hour,
		MaxResourcesPerGuest: 50,
		MaxPassesPerSponsor:  100,
	})
}

func passClock(hour, minute int) time.Time {
	return time.Date(2026, 6, 8, hour, minute, 0, 0, time.UTC)
}

func registerResources(t *testing.T, s *impl.ShareGuestPass, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if err := s.RegisterResource(id); err != nil {
			t.Fatalf("RegisterResource(%q) failed: %v", id, err)
		}
	}
}

func issuePass(t *testing.T, s *impl.ShareGuestPass, req impl.PassRequest) impl.GuestPass {
	t.Helper()
	pass, err := s.IssuePass(req)
	if err != nil {
		t.Fatalf("IssuePass(%q) failed: %v", req.PassID, err)
	}
	return pass
}

func activatePass(t *testing.T, s *impl.ShareGuestPass, passID string) impl.GuestPass {
	t.Helper()
	pass, err := s.ActivatePass(passID)
	if err != nil {
		t.Fatalf("ActivatePass(%q) failed: %v", passID, err)
	}
	return pass
}

func activePass(t *testing.T, s *impl.ShareGuestPass, passID, guestID, sponsorID string, resources []string) impl.GuestPass {
	t.Helper()
	issuePass(t, s, impl.PassRequest{
		PassID:      passID,
		GuestID:     guestID,
		SponsorID:   sponsorID,
		ResourceIDs: resources,
		Level:       impl.AccessActionWrite,
		ExpiresAt:   passClock(18, 0),
	})
	return activatePass(t, s, passID)
}

func TestIssuePassValidationAndLimits(t *testing.T) {
	s := newPassService()
	s.SetNow(passClock(9, 0))

	if _, err := s.IssuePass(impl.PassRequest{GuestID: "guest-1", SponsorID: "alice", Level: impl.AccessActionRead, ExpiresAt: passClock(10, 0)}); !errors.Is(err, impl.ErrInvalidPass) {
		t.Fatalf("blank pass id error = %v, want ErrInvalidPass", err)
	}
	if _, err := s.IssuePass(impl.PassRequest{PassID: "pass-1", GuestID: " ", SponsorID: "alice", Level: impl.AccessActionRead, ExpiresAt: passClock(10, 0)}); !errors.Is(err, impl.ErrInvalidPass) {
		t.Fatalf("blank guest error = %v, want ErrInvalidPass", err)
	}
	if _, err := s.IssuePass(impl.PassRequest{PassID: "pass-1", GuestID: "alice", SponsorID: "alice", Level: impl.AccessActionRead, ExpiresAt: passClock(10, 0)}); !errors.Is(err, impl.ErrInvalidPass) {
		t.Fatalf("self sponsored error = %v, want ErrInvalidPass", err)
	}
	if _, err := s.IssuePass(impl.PassRequest{PassID: "pass-1", GuestID: "guest-1", SponsorID: "alice", Level: "admin", ExpiresAt: passClock(10, 0)}); !errors.Is(err, impl.ErrInvalidLevel) {
		t.Fatalf("invalid level error = %v, want ErrInvalidLevel", err)
	}
	if _, err := s.IssuePass(impl.PassRequest{PassID: "pass-1", GuestID: "guest-1", SponsorID: "alice", Level: impl.AccessActionRead, ExpiresAt: passClock(9, 0)}); !errors.Is(err, impl.ErrInvalidExpiry) {
		t.Fatalf("expired at issue error = %v, want ErrInvalidExpiry", err)
	}
	if _, err := s.IssuePass(impl.PassRequest{PassID: "pass-1", GuestID: "guest-1", SponsorID: "alice", Level: impl.AccessActionRead, ExpiresAt: passClock(9, 0).Add(31 * 24 * time.Hour)}); !errors.Is(err, impl.ErrPassTooLong) {
		t.Fatalf("overlong pass error = %v, want ErrPassTooLong", err)
	}

	pass := issuePass(t, s, impl.PassRequest{PassID: "pass-1", GuestID: "guest-1", SponsorID: "alice", Level: impl.AccessActionRead, ExpiresAt: passClock(10, 0)})
	if pass.State != impl.PassStatePending || pass.Level != impl.AccessActionRead {
		t.Fatalf("issued pass = %+v", pass)
	}

	limited := impl.NewShareGuestPass(impl.PassConfig{MaxPassDuration: 30 * 24 * time.Hour, MaxResourcesPerGuest: 50, MaxPassesPerSponsor: 2})
	limited.SetNow(passClock(9, 0))
	for _, id := range []string{"pass-a", "pass-b"} {
		issuePass(t, limited, impl.PassRequest{PassID: id, GuestID: "guest-" + id, SponsorID: "alice", Level: impl.AccessActionRead, ExpiresAt: passClock(10, 0)})
	}
	if _, err := limited.IssuePass(impl.PassRequest{PassID: "pass-c", GuestID: "guest-c", SponsorID: "alice", Level: impl.AccessActionRead, ExpiresAt: passClock(10, 0)}); !errors.Is(err, impl.ErrSponsorLimit) {
		t.Fatalf("sponsor limit error = %v, want ErrSponsorLimit", err)
	}
}

func TestActivatePassLifecycle(t *testing.T) {
	s := newPassService()
	s.SetNow(passClock(9, 0))
	issuePass(t, s, impl.PassRequest{PassID: "pass-1", GuestID: "guest-1", SponsorID: "alice", Level: impl.AccessActionWrite, ExpiresAt: passClock(10, 0)})

	pass := activatePass(t, s, "pass-1")
	if pass.State != impl.PassStateActive {
		t.Fatalf("activated state = %q, want active", pass.State)
	}
	if _, err := s.ActivatePass("pass-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second activation error = %v, want ErrStateConflict", err)
	}
	if _, err := s.GetPass("pass-missing"); !errors.Is(err, impl.ErrPassNotFound) {
		t.Fatalf("unknown pass error = %v, want ErrPassNotFound", err)
	}
	fetched, err := s.GetPass("pass-1")
	if err != nil {
		t.Fatalf("GetPass failed: %v", err)
	}
	if fetched.State != impl.PassStateActive || fetched.GuestID != "guest-1" {
		t.Fatalf("fetched pass = %+v", fetched)
	}
}

func TestBindResources(t *testing.T) {
	s := newPassService()
	s.SetNow(passClock(9, 0))
	registerResources(t, s, "res-1", "res-2", "res-3")
	issuePass(t, s, impl.PassRequest{PassID: "pass-1", GuestID: "guest-1", SponsorID: "alice", Level: impl.AccessActionRead, ExpiresAt: passClock(10, 0)})

	pass, err := s.BindResources("pass-1", []string{"res-1", "res-2"})
	if err != nil {
		t.Fatalf("BindResources failed: %v", err)
	}
	if len(pass.ResourceIDs) != 2 {
		t.Fatalf("resource ids = %v, want 2 entries", pass.ResourceIDs)
	}
	pass, err = s.BindResources("pass-1", []string{"res-2"})
	if err != nil {
		t.Fatalf("BindResources duplicate failed: %v", err)
	}
	if len(pass.ResourceIDs) != 2 {
		t.Fatalf("resource ids after duplicate = %v, want 2 entries", pass.ResourceIDs)
	}
	activatePass(t, s, "pass-1")
	pass, err = s.BindResources("pass-1", []string{"res-3"})
	if err != nil {
		t.Fatalf("BindResources after activation failed: %v", err)
	}
	if len(pass.ResourceIDs) != 3 {
		t.Fatalf("resource ids after third bind = %v, want 3 entries", pass.ResourceIDs)
	}
	if _, err := s.BindResources("pass-1", []string{"res-unknown"}); !errors.Is(err, impl.ErrResourceNotFound) {
		t.Fatalf("unknown resource error = %v, want ErrResourceNotFound", err)
	}
	if err := s.RevokePass("pass-1"); err != nil {
		t.Fatalf("RevokePass failed: %v", err)
	}
	if _, err := s.BindResources("pass-1", []string{"res-1"}); !errors.Is(err, impl.ErrPassClosed) {
		t.Fatalf("bind revoked error = %v, want ErrPassClosed", err)
	}
}

func TestGuestResourceLimit(t *testing.T) {
	s := impl.NewShareGuestPass(impl.PassConfig{MaxPassDuration: 30 * 24 * time.Hour, MaxResourcesPerGuest: 3, MaxPassesPerSponsor: 10})
	s.SetNow(passClock(9, 0))
	registerResources(t, s, "res-1", "res-2", "res-3", "res-4")
	issuePass(t, s, impl.PassRequest{PassID: "pass-1", GuestID: "guest-1", SponsorID: "alice", ResourceIDs: []string{"res-1", "res-2"}, Level: impl.AccessActionRead, ExpiresAt: passClock(10, 0)})

	if _, err := s.BindResources("pass-1", []string{"res-3"}); err != nil {
		t.Fatalf("BindResources to limit failed: %v", err)
	}
	if _, err := s.BindResources("pass-1", []string{"res-4"}); !errors.Is(err, impl.ErrResourceLimit) {
		t.Fatalf("over resource limit error = %v, want ErrResourceLimit", err)
	}
	pass, err := s.GetPass("pass-1")
	if err != nil {
		t.Fatalf("GetPass failed: %v", err)
	}
	if len(pass.ResourceIDs) != 3 {
		t.Fatalf("resource ids = %v, want 3 entries", pass.ResourceIDs)
	}
}

func TestSponsorDepartureInvalidatesPass(t *testing.T) {
	s := newPassService()
	s.SetNow(passClock(9, 0))
	registerResources(t, s, "res-1")
	activePass(t, s, "pass-1", "guest-1", "alice", []string{"res-1"})

	if _, err := s.SetSponsorStatus("alice", impl.SponsorStateDeparted); err != nil {
		t.Fatalf("SetSponsorStatus failed: %v", err)
	}
	pass, err := s.GetPass("pass-1")
	if err != nil {
		t.Fatalf("GetPass failed: %v", err)
	}
	if pass.State != impl.PassStateGuaranteeLost {
		t.Fatalf("pass state = %q, want guarantee_lost", pass.State)
	}
	if got := s.SponsorStatus("alice"); got != impl.SponsorStateDeparted {
		t.Fatalf("sponsor status = %q, want departed", got)
	}
	decision, err := s.CheckAccess("pass-1", "guest-1", "res-1", impl.AccessActionRead)
	if !errors.Is(err, impl.ErrGuaranteeLost) {
		t.Fatalf("access after departure error = %v, want ErrGuaranteeLost", err)
	}
	if decision.Allowed {
		t.Fatal("access after departure allowed = true, want false")
	}
	if decision.Reason != "guarantee_lost" {
		t.Fatalf("decision reason = %q, want guarantee_lost", decision.Reason)
	}
}

func TestSponsorPauseTurnsPassReadOnly(t *testing.T) {
	s := newPassService()
	s.SetNow(passClock(9, 0))
	registerResources(t, s, "res-1")
	activePass(t, s, "pass-1", "guest-1", "alice", []string{"res-1"})

	if _, err := s.SetSponsorStatus("alice", impl.SponsorStatePaused); err != nil {
		t.Fatalf("SetSponsorStatus failed: %v", err)
	}
	pass, err := s.GetPass("pass-1")
	if err != nil {
		t.Fatalf("GetPass failed: %v", err)
	}
	if pass.State != impl.PassStateReadOnly {
		t.Fatalf("pass state while paused = %q, want readonly", pass.State)
	}
	decision, err := s.CheckAccess("pass-1", "guest-1", "res-1", impl.AccessActionRead)
	if err != nil {
		t.Fatalf("read while paused failed: %v", err)
	}
	if !decision.Allowed || decision.EffectiveLevel != impl.AccessActionRead {
		t.Fatalf("read decision while paused = %+v", decision)
	}
	decision, err = s.CheckAccess("pass-1", "guest-1", "res-1", impl.AccessActionWrite)
	if !errors.Is(err, impl.ErrReadOnly) {
		t.Fatalf("write while paused error = %v, want ErrReadOnly", err)
	}
	if decision.Allowed {
		t.Fatal("write while paused allowed = true, want false")
	}
}

func TestSponsorResumeRestoresWrite(t *testing.T) {
	s := newPassService()
	s.SetNow(passClock(9, 0))
	registerResources(t, s, "res-1")
	activePass(t, s, "pass-1", "guest-1", "alice", []string{"res-1"})
	if _, err := s.SetSponsorStatus("alice", impl.SponsorStatePaused); err != nil {
		t.Fatalf("SetSponsorStatus(paused) failed: %v", err)
	}
	if _, err := s.SetSponsorStatus("alice", impl.SponsorStateActive); err != nil {
		t.Fatalf("SetSponsorStatus(active) failed: %v", err)
	}

	pass, err := s.GetPass("pass-1")
	if err != nil {
		t.Fatalf("GetPass failed: %v", err)
	}
	if pass.State != impl.PassStateActive {
		t.Fatalf("pass state after resume = %q, want active", pass.State)
	}
	decision, err := s.CheckAccess("pass-1", "guest-1", "res-1", impl.AccessActionWrite)
	if err != nil {
		t.Fatalf("write after resume failed: %v", err)
	}
	if !decision.Allowed || decision.EffectiveLevel != impl.AccessActionWrite {
		t.Fatalf("write decision after resume = %+v", decision)
	}
}

func TestPassExpiryDeniesAccess(t *testing.T) {
	s := newPassService()
	s.SetNow(passClock(9, 0))
	registerResources(t, s, "res-1", "res-2")
	issuePass(t, s, impl.PassRequest{PassID: "pass-a", GuestID: "guest-a", SponsorID: "alice", ResourceIDs: []string{"res-1"}, Level: impl.AccessActionRead, ExpiresAt: passClock(10, 0)})
	activatePass(t, s, "pass-a")
	issuePass(t, s, impl.PassRequest{PassID: "pass-b", GuestID: "guest-b", SponsorID: "alice", ResourceIDs: []string{"res-2"}, Level: impl.AccessActionRead, ExpiresAt: passClock(11, 0)})
	activatePass(t, s, "pass-b")

	s.SetNow(passClock(10, 0))
	decision, err := s.CheckAccess("pass-a", "guest-a", "res-1", impl.AccessActionRead)
	if !errors.Is(err, impl.ErrPassExpired) {
		t.Fatalf("expired access error = %v, want ErrPassExpired", err)
	}
	if decision.Allowed {
		t.Fatal("expired access allowed = true, want false")
	}
	pass, err := s.GetPass("pass-a")
	if err != nil {
		t.Fatalf("GetPass(pass-a) failed: %v", err)
	}
	if pass.State != impl.PassStateExpired {
		t.Fatalf("expired pass state = %q, want expired", pass.State)
	}
	decision, err = s.CheckAccess("pass-b", "guest-b", "res-2", impl.AccessActionRead)
	if err != nil {
		t.Fatalf("other pass access failed: %v", err)
	}
	if !decision.Allowed {
		t.Fatalf("other pass decision = %+v, want allowed", decision)
	}
}

func TestReclaimExpiredIsIdempotent(t *testing.T) {
	s := newPassService()
	s.SetNow(passClock(9, 0))
	registerResources(t, s, "res-1")
	for _, item := range []struct {
		id      string
		expires time.Time
	}{
		{"pass-a", passClock(10, 0)},
		{"pass-b", passClock(11, 0)},
	} {
		issuePass(t, s, impl.PassRequest{PassID: item.id, GuestID: "guest-" + item.id, SponsorID: "alice", ResourceIDs: []string{"res-1"}, Level: impl.AccessActionRead, ExpiresAt: item.expires})
		activatePass(t, s, item.id)
	}

	s.SetNow(passClock(12, 0))
	count, err := s.ReclaimExpired()
	if err != nil {
		t.Fatalf("ReclaimExpired failed: %v", err)
	}
	if count != 2 {
		t.Fatalf("reclaimed count = %d, want 2", count)
	}
	for _, pass := range s.Passes() {
		if pass.State != impl.PassStateExpired {
			t.Fatalf("pass %s state = %q, want expired", pass.ID, pass.State)
		}
	}
	count, err = s.ReclaimExpired()
	if err != nil {
		t.Fatalf("second ReclaimExpired failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("second reclaimed count = %d, want 0", count)
	}
}

func TestRevokePassDeniesAccess(t *testing.T) {
	s := newPassService()
	s.SetNow(passClock(9, 0))
	registerResources(t, s, "res-1")
	activePass(t, s, "pass-1", "guest-1", "alice", []string{"res-1"})

	if err := s.RevokePass("pass-1"); err != nil {
		t.Fatalf("RevokePass failed: %v", err)
	}
	pass, err := s.GetPass("pass-1")
	if err != nil {
		t.Fatalf("GetPass failed: %v", err)
	}
	if pass.State != impl.PassStateRevoked {
		t.Fatalf("revoked state = %q, want revoked", pass.State)
	}
	if _, err := s.CheckAccess("pass-1", "guest-1", "res-1", impl.AccessActionRead); !errors.Is(err, impl.ErrPassRevoked) {
		t.Fatalf("access after revoke error = %v, want ErrPassRevoked", err)
	}
	if err := s.RevokePass("pass-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second revoke error = %v, want ErrStateConflict", err)
	}
}

func TestGuestMismatchAndActionValidation(t *testing.T) {
	s := newPassService()
	s.SetNow(passClock(9, 0))
	registerResources(t, s, "res-1")
	activePass(t, s, "pass-1", "guest-1", "alice", []string{"res-1"})

	if _, err := s.CheckAccess("pass-1", "guest-2", "res-1", impl.AccessActionRead); !errors.Is(err, impl.ErrGuestMismatch) {
		t.Fatalf("guest mismatch error = %v, want ErrGuestMismatch", err)
	}
	if _, err := s.CheckAccess("pass-1", "guest-1", "res-1", "delete"); !errors.Is(err, impl.ErrInvalidAction) {
		t.Fatalf("invalid action error = %v, want ErrInvalidAction", err)
	}
}

func TestAccessUnboundResource(t *testing.T) {
	s := newPassService()
	s.SetNow(passClock(9, 0))
	registerResources(t, s, "res-1", "res-2")
	activePass(t, s, "pass-1", "guest-1", "alice", []string{"res-1"})

	decision, err := s.CheckAccess("pass-1", "guest-1", "res-2", impl.AccessActionRead)
	if !errors.Is(err, impl.ErrResourceNotBound) {
		t.Fatalf("unbound resource error = %v, want ErrResourceNotBound", err)
	}
	if decision.Allowed {
		t.Fatal("unbound resource allowed = true, want false")
	}
}

func TestRegrantRejected(t *testing.T) {
	s := newPassService()
	s.SetNow(passClock(9, 0))
	registerResources(t, s, "res-1")
	activePass(t, s, "pass-1", "guest-1", "alice", []string{"res-1"})

	if err := s.RegrantPass("pass-1", "guest-2"); !errors.Is(err, impl.ErrRegrantDenied) {
		t.Fatalf("regrant error = %v, want ErrRegrantDenied", err)
	}
	pass, err := s.GetPass("pass-1")
	if err != nil {
		t.Fatalf("GetPass failed: %v", err)
	}
	if pass.GuestID != "guest-1" {
		t.Fatalf("pass guest = %q, want guest-1", pass.GuestID)
	}
	if got := len(s.Passes()); got != 1 {
		t.Fatalf("pass count = %d, want 1", got)
	}
}

func TestExportRestorePreservesPassesAndSponsors(t *testing.T) {
	s := newPassService()
	s.SetNow(passClock(9, 0))
	registerResources(t, s, "res-1")
	activePass(t, s, "pass-1", "guest-1", "alice", []string{"res-1"})
	if _, err := s.SetSponsorStatus("alice", impl.SponsorStatePaused); err != nil {
		t.Fatalf("SetSponsorStatus failed: %v", err)
	}

	payload, err := s.ExportState()
	if err != nil {
		t.Fatalf("ExportState failed: %v", err)
	}
	restored := newPassService()
	if err := restored.RestoreState(payload); err != nil {
		t.Fatalf("RestoreState failed: %v", err)
	}
	pass, err := restored.GetPass("pass-1")
	if err != nil {
		t.Fatalf("restored GetPass failed: %v", err)
	}
	if pass.State != impl.PassStateReadOnly || len(pass.ResourceIDs) != 1 {
		t.Fatalf("restored pass = %+v", pass)
	}
	if got := restored.SponsorStatus("alice"); got != impl.SponsorStatePaused {
		t.Fatalf("restored sponsor status = %q, want paused", got)
	}
	if _, err := restored.CheckAccess("pass-1", "guest-1", "res-1", impl.AccessActionWrite); !errors.Is(err, impl.ErrReadOnly) {
		t.Fatalf("restored write error = %v, want ErrReadOnly", err)
	}
	decision, err := restored.CheckAccess("pass-1", "guest-1", "res-1", impl.AccessActionRead)
	if err != nil {
		t.Fatalf("restored read failed: %v", err)
	}
	if !decision.Allowed {
		t.Fatalf("restored read decision = %+v, want allowed", decision)
	}
}

func TestMalformedRestoreKeepsState(t *testing.T) {
	s := newPassService()
	s.SetNow(passClock(9, 0))
	registerResources(t, s, "res-1")
	activePass(t, s, "pass-1", "guest-1", "alice", []string{"res-1"})

	if err := s.RestoreState([]byte(`{"passes":`)); !errors.Is(err, impl.ErrBadPassState) {
		t.Fatalf("malformed restore error = %v, want ErrBadPassState", err)
	}
	pass, err := s.GetPass("pass-1")
	if err != nil {
		t.Fatalf("GetPass after malformed restore failed: %v", err)
	}
	if pass.State != impl.PassStateActive || pass.GuestID != "guest-1" {
		t.Fatalf("pass after malformed restore = %+v", pass)
	}
}
