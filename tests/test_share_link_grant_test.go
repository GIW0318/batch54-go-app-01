package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-share-01"
)

var shareBase = time.Date(2026, 1, 10, 9, 0, 0, 0, time.UTC)

func newShareService(maxRedemptions, maxLifetimeDays int) *impl.ShareLinkGrant {
	return impl.NewShareLinkGrant(impl.ShareConfig{
		MaxRedemptionsPerLink: maxRedemptions,
		MaxLifetimeDays:       maxLifetimeDays,
	})
}

func linkSpec(linkID, resourceID, ownerID, ownerPermission, permission string, maxRedemptions int, expiresAt time.Time) impl.LinkSpec {
	return impl.LinkSpec{
		LinkID:          linkID,
		ResourceID:      resourceID,
		OwnerID:         ownerID,
		OwnerPermission: ownerPermission,
		Permission:      permission,
		MaxRedemptions:  maxRedemptions,
		ExpiresAt:       expiresAt,
	}
}

func mustCreateLink(t *testing.T, s *impl.ShareLinkGrant, spec impl.LinkSpec) impl.ShareLink {
	t.Helper()
	link, err := s.CreateLink(spec)
	if err != nil {
		t.Fatalf("CreateLink(%q) failed: %v", spec.LinkID, err)
	}
	return link
}

func mustRedeem(t *testing.T, s *impl.ShareLinkGrant, linkID, subject string) impl.RedeemResult {
	t.Helper()
	result, err := s.Redeem(linkID, subject)
	if err != nil {
		t.Fatalf("Redeem(%q, %q) failed: %v", linkID, subject, err)
	}
	return result
}

func shareLinkByID(t *testing.T, s *impl.ShareLinkGrant, linkID string) impl.ShareLink {
	t.Helper()
	link, ok := s.Link(linkID)
	if !ok {
		t.Fatalf("link %q not found", linkID)
	}
	return link
}

func TestCreateLinkValidation(t *testing.T) {
	s := newShareService(1000, 30)
	s.SetNow(shareBase)
	base := linkSpec("link-1", "res-1", "owner-1", impl.PermissionWrite, impl.PermissionRead, 10, shareBase.Add(7*24*time.Hour))

	spec := base
	spec.LinkID = "  "
	if _, err := s.CreateLink(spec); !errors.Is(err, impl.ErrInvalidLinkID) {
		t.Fatalf("blank link id error = %v, want ErrInvalidLinkID", err)
	}
	spec = base
	spec.ResourceID = " "
	if _, err := s.CreateLink(spec); !errors.Is(err, impl.ErrInvalidResource) {
		t.Fatalf("blank resource error = %v, want ErrInvalidResource", err)
	}
	spec = base
	spec.OwnerID = ""
	if _, err := s.CreateLink(spec); !errors.Is(err, impl.ErrInvalidOwnerID) {
		t.Fatalf("blank owner error = %v, want ErrInvalidOwnerID", err)
	}
	spec = base
	spec.Permission = "owner"
	if _, err := s.CreateLink(spec); !errors.Is(err, impl.ErrInvalidPermission) {
		t.Fatalf("invalid permission error = %v, want ErrInvalidPermission", err)
	}
	spec = base
	spec.OwnerPermission = impl.PermissionRead
	spec.Permission = impl.PermissionWrite
	if _, err := s.CreateLink(spec); !errors.Is(err, impl.ErrPermissionTooHigh) {
		t.Fatalf("permission above owner error = %v, want ErrPermissionTooHigh", err)
	}
	spec = base
	spec.MaxRedemptions = 0
	if _, err := s.CreateLink(spec); !errors.Is(err, impl.ErrInvalidLimit) {
		t.Fatalf("zero limit error = %v, want ErrInvalidLimit", err)
	}
	spec = base
	spec.MaxRedemptions = 1001
	if _, err := s.CreateLink(spec); !errors.Is(err, impl.ErrInvalidLimit) {
		t.Fatalf("over limit error = %v, want ErrInvalidLimit", err)
	}
	spec = base
	spec.ExpiresAt = shareBase
	if _, err := s.CreateLink(spec); !errors.Is(err, impl.ErrInvalidExpiry) {
		t.Fatalf("past expiry error = %v, want ErrInvalidExpiry", err)
	}
	spec = base
	spec.ExpiresAt = shareBase.Add(31 * 24 * time.Hour)
	if _, err := s.CreateLink(spec); !errors.Is(err, impl.ErrLifetimeExceeded) {
		t.Fatalf("long lifetime error = %v, want ErrLifetimeExceeded", err)
	}
	mustCreateLink(t, s, base)
	if _, err := s.CreateLink(base); !errors.Is(err, impl.ErrLinkExists) {
		t.Fatalf("duplicate link error = %v, want ErrLinkExists", err)
	}
}

func TestCreateLinkInitialState(t *testing.T) {
	s := newShareService(1000, 30)
	s.SetNow(shareBase)
	expires := shareBase.Add(7 * 24 * time.Hour)

	link := mustCreateLink(t, s, linkSpec("link-1", "res-1", "owner-1", impl.PermissionWrite, impl.PermissionRead, 5, expires))
	if link.State != impl.LinkStateActive {
		t.Fatalf("new link state = %q, want active", link.State)
	}
	if link.Generation != 1 {
		t.Fatalf("new link generation = %d, want 1", link.Generation)
	}
	if link.Remaining != 5 || link.MaxRedemptions != 5 {
		t.Fatalf("new link quota = %d/%d, want 5/5", link.Remaining, link.MaxRedemptions)
	}
	if link.Permission != impl.PermissionRead || link.ResourceID != "res-1" {
		t.Fatalf("new link scope = %s on %s, want read on res-1", link.Permission, link.ResourceID)
	}
	if !link.ExpiresAt.Equal(expires) {
		t.Fatalf("new link expiry = %v, want %v", link.ExpiresAt, expires)
	}
}

func TestRedeemIssuesCredentialAndDecrements(t *testing.T) {
	s := newShareService(1000, 30)
	s.SetNow(shareBase)
	expires := shareBase.Add(7 * 24 * time.Hour)
	mustCreateLink(t, s, linkSpec("link-1", "res-1", "owner-1", impl.PermissionWrite, impl.PermissionRead, 2, expires))

	result := mustRedeem(t, s, "link-1", "alice")
	if result.Remaining != 1 {
		t.Fatalf("remaining after first redeem = %d, want 1", result.Remaining)
	}
	cred := result.Credential
	if cred.CredentialID == "" || cred.LinkID != "link-1" || cred.Generation != 1 {
		t.Fatalf("credential identity = %+v, want non-empty id link-1 generation 1", cred)
	}
	if cred.Subject != "alice" || cred.Permission != impl.PermissionRead || cred.ResourceID != "res-1" {
		t.Fatalf("credential scope = %+v, want alice read res-1", cred)
	}
	if !cred.IssuedAt.Equal(shareBase) || !cred.ExpiresAt.Equal(expires) {
		t.Fatalf("credential times = %v/%v, want %v/%v", cred.IssuedAt, cred.ExpiresAt, shareBase, expires)
	}
	link := shareLinkByID(t, s, "link-1")
	if link.Remaining != 1 || link.State != impl.LinkStateActive {
		t.Fatalf("link after first redeem = %+v, want remaining 1 active", link)
	}

	second := mustRedeem(t, s, "link-1", "bob")
	if second.Remaining != 0 {
		t.Fatalf("remaining after second redeem = %d, want 0", second.Remaining)
	}
	link = shareLinkByID(t, s, "link-1")
	if link.State != impl.LinkStateExhausted {
		t.Fatalf("link state after exhaustion = %q, want exhausted", link.State)
	}
	creds := s.Credentials("link-1")
	if len(creds) != 2 || creds[0].Subject != "alice" || creds[1].Subject != "bob" {
		t.Fatalf("credentials = %+v, want alice then bob", creds)
	}
}

func TestRedeemExhaustsLink(t *testing.T) {
	s := newShareService(1000, 30)
	s.SetNow(shareBase)
	mustCreateLink(t, s, linkSpec("link-1", "res-1", "owner-1", impl.PermissionRead, impl.PermissionRead, 1, shareBase.Add(7*24*time.Hour)))

	mustRedeem(t, s, "link-1", "alice")
	if _, err := s.Redeem("link-1", "bob"); !errors.Is(err, impl.ErrLinkExhausted) {
		t.Fatalf("redeem exhausted error = %v, want ErrLinkExhausted", err)
	}
	link := shareLinkByID(t, s, "link-1")
	if link.Remaining != 0 || link.State != impl.LinkStateExhausted {
		t.Fatalf("link after rejected redeem = %+v, want remaining 0 exhausted", link)
	}
	if creds := s.Credentials("link-1"); len(creds) != 1 {
		t.Fatalf("credentials after rejected redeem = %d, want 1", len(creds))
	}
}

func TestRedeemExpiredLink(t *testing.T) {
	s := newShareService(1000, 30)
	s.SetNow(shareBase)
	mustCreateLink(t, s, linkSpec("link-1", "res-1", "owner-1", impl.PermissionRead, impl.PermissionRead, 5, shareBase.Add(7*24*time.Hour)))

	s.SetNow(shareBase.Add(8 * 24 * time.Hour))
	if _, err := s.Redeem("link-1", "alice"); !errors.Is(err, impl.ErrLinkExpired) {
		t.Fatalf("redeem expired error = %v, want ErrLinkExpired", err)
	}
	link := shareLinkByID(t, s, "link-1")
	if link.State != impl.LinkStateExpired {
		t.Fatalf("link state after redeem expiry = %q, want expired", link.State)
	}
	if link.Remaining != 5 {
		t.Fatalf("remaining after rejected redeem = %d, want 5", link.Remaining)
	}
}

func TestRedeemValidation(t *testing.T) {
	s := newShareService(1000, 30)
	s.SetNow(shareBase)
	mustCreateLink(t, s, linkSpec("link-1", "res-1", "owner-1", impl.PermissionRead, impl.PermissionRead, 5, shareBase.Add(7*24*time.Hour)))

	if _, err := s.Redeem("link-1", "  "); !errors.Is(err, impl.ErrInvalidSubject) {
		t.Fatalf("blank subject error = %v, want ErrInvalidSubject", err)
	}
	if _, err := s.Redeem("link-missing", "alice"); !errors.Is(err, impl.ErrLinkNotFound) {
		t.Fatalf("unknown link error = %v, want ErrLinkNotFound", err)
	}
	if _, err := s.Remaining("link-missing"); !errors.Is(err, impl.ErrLinkNotFound) {
		t.Fatalf("remaining unknown link error = %v, want ErrLinkNotFound", err)
	}
}

func TestRevokeBumpsGenerationAndClearsRemaining(t *testing.T) {
	s := newShareService(1000, 30)
	s.SetNow(shareBase)
	mustCreateLink(t, s, linkSpec("link-1", "res-1", "owner-1", impl.PermissionRead, impl.PermissionRead, 5, shareBase.Add(7*24*time.Hour)))
	mustRedeem(t, s, "link-1", "alice")

	link, err := s.Revoke("link-1", "policy violation")
	if err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if link.State != impl.LinkStateRevoked || link.RevokeReason != "policy violation" {
		t.Fatalf("revoked link = %+v, want revoked with policy violation", link)
	}
	if link.Generation != 2 {
		t.Fatalf("revoked link generation = %d, want 2", link.Generation)
	}
	if link.Remaining != 0 {
		t.Fatalf("revoked link remaining = %d, want 0", link.Remaining)
	}
	if _, err := s.Revoke("link-1", "again"); !errors.Is(err, impl.ErrLinkTerminal) {
		t.Fatalf("second revoke error = %v, want ErrLinkTerminal", err)
	}
}

func TestRevokeTerminalStates(t *testing.T) {
	s := newShareService(1000, 30)
	s.SetNow(shareBase)
	mustCreateLink(t, s, linkSpec("link-full", "res-1", "owner-1", impl.PermissionRead, impl.PermissionRead, 1, shareBase.Add(7*24*time.Hour)))
	mustCreateLink(t, s, linkSpec("link-old", "res-2", "owner-1", impl.PermissionRead, impl.PermissionRead, 5, shareBase.Add(7*24*time.Hour)))
	mustRedeem(t, s, "link-full", "alice")

	if _, err := s.Revoke("link-full", "cleanup"); !errors.Is(err, impl.ErrLinkTerminal) {
		t.Fatalf("revoke exhausted error = %v, want ErrLinkTerminal", err)
	}
	s.SetNow(shareBase.Add(8 * 24 * time.Hour))
	if _, err := s.PurgeExpired(); err != nil {
		t.Fatalf("PurgeExpired failed: %v", err)
	}
	if _, err := s.Revoke("link-old", "cleanup"); !errors.Is(err, impl.ErrLinkTerminal) {
		t.Fatalf("revoke expired error = %v, want ErrLinkTerminal", err)
	}
	if _, err := s.Revoke("link-missing", "cleanup"); !errors.Is(err, impl.ErrLinkNotFound) {
		t.Fatalf("revoke unknown link error = %v, want ErrLinkNotFound", err)
	}
}

func TestValidateCredentialAllowed(t *testing.T) {
	s := newShareService(1000, 30)
	s.SetNow(shareBase)
	mustCreateLink(t, s, linkSpec("link-1", "res-1", "owner-1", impl.PermissionWrite, impl.PermissionRead, 5, shareBase.Add(7*24*time.Hour)))
	cred := mustRedeem(t, s, "link-1", "alice").Credential

	decision, err := s.Validate(cred.CredentialID, "alice")
	if err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	if !decision.Allowed || decision.Reason != impl.AccessReasonOK {
		t.Fatalf("decision = %+v, want allowed ok", decision)
	}
	if decision.ResourceID != "res-1" || decision.Permission != impl.PermissionRead {
		t.Fatalf("decision scope = %s/%s, want res-1/read", decision.ResourceID, decision.Permission)
	}
}

func TestValidateCredentialAfterRevoke(t *testing.T) {
	s := newShareService(1000, 30)
	s.SetNow(shareBase)
	mustCreateLink(t, s, linkSpec("link-1", "res-1", "owner-1", impl.PermissionRead, impl.PermissionRead, 5, shareBase.Add(7*24*time.Hour)))
	cred := mustRedeem(t, s, "link-1", "alice").Credential
	if _, err := s.Revoke("link-1", "offboarding"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}

	decision, err := s.Validate(cred.CredentialID, "alice")
	if err != nil {
		t.Fatalf("Validate after revoke failed: %v", err)
	}
	if decision.Allowed {
		t.Fatalf("decision after revoke = %+v, want denied", decision)
	}
	if decision.Reason != impl.AccessReasonLinkRevoked {
		t.Fatalf("decision reason after revoke = %q, want %q", decision.Reason, impl.AccessReasonLinkRevoked)
	}
}

func TestValidateCredentialExpiry(t *testing.T) {
	s := newShareService(1000, 30)
	s.SetNow(shareBase)
	mustCreateLink(t, s, linkSpec("link-1", "res-1", "owner-1", impl.PermissionRead, impl.PermissionRead, 5, shareBase.Add(7*24*time.Hour)))
	cred := mustRedeem(t, s, "link-1", "alice").Credential

	s.SetNow(shareBase.Add(8 * 24 * time.Hour))
	decision, err := s.Validate(cred.CredentialID, "alice")
	if err != nil {
		t.Fatalf("Validate after expiry failed: %v", err)
	}
	if decision.Allowed || decision.Reason != impl.AccessReasonLinkExpired {
		t.Fatalf("decision after expiry = %+v, want denied link_expired", decision)
	}
}

func TestValidateUnknownCredential(t *testing.T) {
	s := newShareService(1000, 30)
	s.SetNow(shareBase)

	if _, err := s.Validate("cred-missing", "alice"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if _, ok := s.Credential("cred-missing"); ok {
		t.Fatal("unknown credential reported as found")
	}
}

func TestPurgeExpired(t *testing.T) {
	s := newShareService(1000, 30)
	s.SetNow(shareBase)
	mustCreateLink(t, s, linkSpec("link-a", "res-1", "owner-1", impl.PermissionRead, impl.PermissionRead, 5, shareBase.Add(7*24*time.Hour)))
	mustCreateLink(t, s, linkSpec("link-b", "res-2", "owner-1", impl.PermissionRead, impl.PermissionRead, 5, shareBase.Add(10*24*time.Hour)))

	s.SetNow(shareBase.Add(8 * 24 * time.Hour))
	count, err := s.PurgeExpired()
	if err != nil {
		t.Fatalf("PurgeExpired failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("purged link count = %d, want 1", count)
	}
	if state := shareLinkByID(t, s, "link-a").State; state != impl.LinkStateExpired {
		t.Fatalf("link-a state = %q, want expired", state)
	}
	if state := shareLinkByID(t, s, "link-b").State; state != impl.LinkStateActive {
		t.Fatalf("link-b state = %q, want active", state)
	}
	count, err = s.PurgeExpired()
	if err != nil {
		t.Fatalf("second PurgeExpired failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("second purged link count = %d, want 0", count)
	}
	remaining, err := s.Remaining("link-a")
	if err != nil {
		t.Fatalf("Remaining(link-a) failed: %v", err)
	}
	if remaining != 5 {
		t.Fatalf("remaining of expired link = %d, want 5", remaining)
	}
}

func TestRebuildAfterTerminal(t *testing.T) {
	s := newShareService(1000, 30)
	s.SetNow(shareBase)
	mustCreateLink(t, s, linkSpec("link-1", "res-1", "owner-1", impl.PermissionWrite, impl.PermissionRead, 2, shareBase.Add(7*24*time.Hour)))
	oldCred := mustRedeem(t, s, "link-1", "alice").Credential
	if _, err := s.Revoke("link-1", "rotated"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	mustCreateLink(t, s, linkSpec("link-active", "res-1", "owner-1", impl.PermissionWrite, impl.PermissionRead, 5, shareBase.Add(7*24*time.Hour)))

	if _, err := s.Rebuild("link-active", linkSpec("link-new-active", "res-1", "owner-1", impl.PermissionWrite, impl.PermissionRead, 3, shareBase.Add(20*24*time.Hour))); !errors.Is(err, impl.ErrLinkActive) {
		t.Fatalf("rebuild active error = %v, want ErrLinkActive", err)
	}
	if _, err := s.Rebuild("link-1", linkSpec("link-other", "res-2", "owner-1", impl.PermissionWrite, impl.PermissionRead, 3, shareBase.Add(20*24*time.Hour))); !errors.Is(err, impl.ErrResourceMismatch) {
		t.Fatalf("rebuild other resource error = %v, want ErrResourceMismatch", err)
	}

	rebuilt, err := s.Rebuild("link-1", linkSpec("link-2", "res-1", "owner-1", impl.PermissionWrite, impl.PermissionRead, 3, shareBase.Add(20*24*time.Hour)))
	if err != nil {
		t.Fatalf("Rebuild failed: %v", err)
	}
	if rebuilt.State != impl.LinkStateActive || rebuilt.Generation != 1 || rebuilt.Remaining != 3 {
		t.Fatalf("rebuilt link = %+v, want active generation 1 remaining 3", rebuilt)
	}
	result := mustRedeem(t, s, "link-2", "bob")
	if result.Remaining != 2 {
		t.Fatalf("remaining after rebuilt redeem = %d, want 2", result.Remaining)
	}
	old := shareLinkByID(t, s, "link-1")
	if old.State != impl.LinkStateRevoked || old.Generation != 2 {
		t.Fatalf("old link after rebuild = %+v, want revoked generation 2", old)
	}
	decision, err := s.Validate(oldCred.CredentialID, "alice")
	if err != nil {
		t.Fatalf("Validate old credential failed: %v", err)
	}
	if decision.Allowed || decision.Reason != impl.AccessReasonLinkRevoked {
		t.Fatalf("old credential decision = %+v, want denied link_revoked", decision)
	}
}

func TestSnapshotRestoreGenerations(t *testing.T) {
	s := newShareService(1000, 30)
	s.SetNow(shareBase)
	mustCreateLink(t, s, linkSpec("link-a", "res-1", "owner-1", impl.PermissionRead, impl.PermissionRead, 2, shareBase.Add(7*24*time.Hour)))
	oldCred := mustRedeem(t, s, "link-a", "alice").Credential
	if _, err := s.Revoke("link-a", "rotated"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	mustCreateLink(t, s, linkSpec("link-b", "res-2", "owner-1", impl.PermissionWrite, impl.PermissionRead, 5, shareBase.Add(10*24*time.Hour)))
	mustRedeem(t, s, "link-b", "bob")
	mustRedeem(t, s, "link-b", "carol")

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newShareService(1000, 30)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !restored.Now().Equal(shareBase) {
		t.Fatalf("restored clock = %v, want %v", restored.Now(), shareBase)
	}
	linkA := shareLinkByID(t, restored, "link-a")
	if linkA.State != impl.LinkStateRevoked || linkA.Generation != 2 || linkA.Remaining != 0 {
		t.Fatalf("restored link-a = %+v, want revoked generation 2 remaining 0", linkA)
	}
	linkB := shareLinkByID(t, restored, "link-b")
	if linkB.State != impl.LinkStateActive || linkB.Remaining != 3 {
		t.Fatalf("restored link-b = %+v, want active remaining 3", linkB)
	}
	if creds := restored.Credentials("link-b"); len(creds) != 2 {
		t.Fatalf("restored link-b credentials = %d, want 2", len(creds))
	}
	decision, err := restored.Validate(oldCred.CredentialID, "alice")
	if err != nil {
		t.Fatalf("restored Validate failed: %v", err)
	}
	if decision.Allowed || decision.Reason != impl.AccessReasonLinkRevoked {
		t.Fatalf("restored old credential decision = %+v, want denied link_revoked", decision)
	}
	result, err := restored.Redeem("link-b", "dave")
	if err != nil {
		t.Fatalf("restored Redeem failed: %v", err)
	}
	if result.Remaining != 2 {
		t.Fatalf("restored remaining after redeem = %d, want 2", result.Remaining)
	}
	if err := restored.Restore([]byte(`{"links":[{"link_id":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if _, err := restored.Remaining("link-b"); err != nil {
		t.Fatalf("Remaining after malformed restore failed: %v", err)
	}
	if got := shareLinkByID(t, restored, "link-b").Remaining; got != 2 {
		t.Fatalf("remaining after malformed restore = %d, want 2", got)
	}
}
