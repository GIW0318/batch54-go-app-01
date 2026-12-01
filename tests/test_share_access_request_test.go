package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-share-05"
)

var shareBaseTime = time.Date(2026, 8, 3, 10, 0, 0, 0, time.UTC)

func newShareBook() *impl.ShareAccessRequest {
	return impl.NewShareAccessRequest(impl.ShareConfig{
		Cooldown:              24 * time.Hour,
		MaxGrantTTL:           7 * 24 * time.Hour,
		MaxPendingPerUser:     20,
		MaxPendingPerResource: 100,
	})
}

func submitShareRequest(t *testing.T, s *impl.ShareAccessRequest, userID, resourceID, reason string) impl.AccessRequest {
	t.Helper()
	request, err := s.SubmitRequest(userID, resourceID, reason)
	if err != nil {
		t.Fatalf("SubmitRequest(%q,%q,%q) failed: %v", userID, resourceID, reason, err)
	}
	return request
}

func approveShareRequest(t *testing.T, s *impl.ShareAccessRequest, requestID, level string, ttl time.Duration) impl.Grant {
	t.Helper()
	grant, err := s.Approve(requestID, level, ttl)
	if err != nil {
		t.Fatalf("Approve(%q,%q,%v) failed: %v", requestID, level, ttl, err)
	}
	return grant
}

func mustShareRequest(t *testing.T, s *impl.ShareAccessRequest, requestID string) impl.AccessRequest {
	t.Helper()
	request, ok := s.RequestState(requestID)
	if !ok {
		t.Fatalf("RequestState(%q) not found", requestID)
	}
	return request
}

func TestSubmitCreatesPendingAndDedupes(t *testing.T) {
	s := newShareBook()
	s.SetNow(shareBaseTime)

	first := submitShareRequest(t, s, "user-1", "report-q3", "need review")
	if first.State != impl.RequestStatePending {
		t.Fatalf("new request state = %q, want %q", first.State, impl.RequestStatePending)
	}
	if first.RequestID == "" {
		t.Fatal("new request has empty id")
	}
	if first.UserID != "user-1" || first.ResourceID != "report-q3" {
		t.Fatalf("new request = %+v, want user-1/report-q3", first)
	}
	if !first.CreatedAt.Equal(shareBaseTime) {
		t.Fatalf("request created at = %v, want %v", first.CreatedAt, shareBaseTime)
	}

	second := submitShareRequest(t, s, "user-1", "report-q3", "again")
	if second.RequestID != first.RequestID {
		t.Fatalf("second request id = %q, want %q", second.RequestID, first.RequestID)
	}
	pending := s.PendingRequests("user-1")
	if len(pending) != 1 {
		t.Fatalf("pending request count = %d, want 1", len(pending))
	}
	if got := mustShareRequest(t, s, first.RequestID); got.State != impl.RequestStatePending {
		t.Fatalf("request state = %q, want pending", got.State)
	}
}

func TestSubmitValidatesIdentifiers(t *testing.T) {
	s := newShareBook()
	s.SetNow(shareBaseTime)

	if _, err := s.SubmitRequest("  ", "report-q3", "reason"); !errors.Is(err, impl.ErrInvalidUserID) {
		t.Fatalf("blank user error = %v, want ErrInvalidUserID", err)
	}
	if _, err := s.SubmitRequest("user-1", "  ", "reason"); !errors.Is(err, impl.ErrInvalidResourceID) {
		t.Fatalf("blank resource error = %v, want ErrInvalidResourceID", err)
	}
}

func TestPendingPerUserLimit(t *testing.T) {
	s := impl.NewShareAccessRequest(impl.ShareConfig{
		Cooldown:              24 * time.Hour,
		MaxGrantTTL:           7 * 24 * time.Hour,
		MaxPendingPerUser:     2,
		MaxPendingPerResource: 100,
	})
	s.SetNow(shareBaseTime)
	submitShareRequest(t, s, "user-1", "resource-1", "first")
	submitShareRequest(t, s, "user-1", "resource-2", "second")

	if _, err := s.SubmitRequest("user-1", "resource-3", "third"); !errors.Is(err, impl.ErrUserPendingLimit) {
		t.Fatalf("third pending request error = %v, want ErrUserPendingLimit", err)
	}
	if got := len(s.PendingRequests("user-1")); got != 2 {
		t.Fatalf("pending count at user limit = %d, want 2", got)
	}
}

func TestPendingPerResourceLimit(t *testing.T) {
	s := impl.NewShareAccessRequest(impl.ShareConfig{
		Cooldown:              24 * time.Hour,
		MaxGrantTTL:           7 * 24 * time.Hour,
		MaxPendingPerUser:     20,
		MaxPendingPerResource: 2,
	})
	s.SetNow(shareBaseTime)
	submitShareRequest(t, s, "user-1", "resource-1", "first")
	submitShareRequest(t, s, "user-2", "resource-1", "second")

	if _, err := s.SubmitRequest("user-3", "resource-1", "third"); !errors.Is(err, impl.ErrResourcePendingLimit) {
		t.Fatalf("third resource request error = %v, want ErrResourcePendingLimit", err)
	}
}

func TestApproveCreatesGrantWithAbsoluteExpiry(t *testing.T) {
	s := newShareBook()
	s.SetNow(shareBaseTime)
	request := submitShareRequest(t, s, "user-1", "report-q3", "need review")

	grant := approveShareRequest(t, s, request.RequestID, impl.LevelRead, 30*time.Minute)
	if grant.State != impl.GrantStateActive {
		t.Fatalf("grant state = %q, want active", grant.State)
	}
	if grant.Level != impl.LevelRead || grant.UserID != "user-1" || grant.ResourceID != "report-q3" {
		t.Fatalf("grant = %+v, want read on report-q3 for user-1", grant)
	}
	if !grant.ExpiresAt.Equal(shareBaseTime.Add(30 * time.Minute)) {
		t.Fatalf("grant expiry = %v, want %v", grant.ExpiresAt, shareBaseTime.Add(30*time.Minute))
	}
	if grant.RequestID != request.RequestID {
		t.Fatalf("grant request id = %q, want %q", grant.RequestID, request.RequestID)
	}
	decided := mustShareRequest(t, s, request.RequestID)
	if decided.State != impl.RequestStateApproved || decided.GrantID != grant.GrantID {
		t.Fatalf("approved request = %+v, want approved with grant %q", decided, grant.GrantID)
	}

	decision, err := s.AccessCheck("user-1", "report-q3", impl.LevelRead)
	if err != nil {
		t.Fatalf("AccessCheck failed: %v", err)
	}
	if !decision.Allowed || decision.GrantID != grant.GrantID {
		t.Fatalf("access decision = %+v, want allowed via %q", decision, grant.GrantID)
	}
	if got := len(s.PendingRequests("user-1")); got != 0 {
		t.Fatalf("pending count after approve = %d, want 0", got)
	}
}

func TestApproveRejectsInvalidTTLAndLevel(t *testing.T) {
	s := newShareBook()
	s.SetNow(shareBaseTime)
	request := submitShareRequest(t, s, "user-1", "report-q3", "need review")

	if _, err := s.Approve(request.RequestID, impl.LevelRead, 0); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("zero ttl error = %v, want ErrInvalidTTL", err)
	}
	if _, err := s.Approve(request.RequestID, impl.LevelRead, 8*24*time.Hour); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("overlong ttl error = %v, want ErrInvalidTTL", err)
	}
	if _, err := s.Approve(request.RequestID, "owner", time.Hour); !errors.Is(err, impl.ErrInvalidLevel) {
		t.Fatalf("unknown level error = %v, want ErrInvalidLevel", err)
	}
	if got := mustShareRequest(t, s, request.RequestID); got.State != impl.RequestStatePending {
		t.Fatalf("request after rejected approvals = %q, want pending", got.State)
	}
}

func TestApproveRequiresPendingState(t *testing.T) {
	s := newShareBook()
	s.SetNow(shareBaseTime)
	request := submitShareRequest(t, s, "user-1", "report-q3", "need review")
	approveShareRequest(t, s, request.RequestID, impl.LevelRead, time.Hour)

	if _, err := s.Approve(request.RequestID, impl.LevelRead, time.Hour); !errors.Is(err, impl.ErrRequestState) {
		t.Fatalf("second approve error = %v, want ErrRequestState", err)
	}
	if _, err := s.Approve("request-missing", impl.LevelRead, time.Hour); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("unknown request approve error = %v, want ErrRequestNotFound", err)
	}
}

func TestAccessCheckEnforcesLevelOrder(t *testing.T) {
	s := newShareBook()
	s.SetNow(shareBaseTime)
	request := submitShareRequest(t, s, "user-1", "report-q3", "need review")
	approveShareRequest(t, s, request.RequestID, impl.LevelComment, time.Hour)

	read, err := s.AccessCheck("user-1", "report-q3", impl.LevelRead)
	if err != nil || !read.Allowed {
		t.Fatalf("read check = %+v,%v, want allowed", read, err)
	}
	comment, err := s.AccessCheck("user-1", "report-q3", impl.LevelComment)
	if err != nil || !comment.Allowed {
		t.Fatalf("comment check = %+v,%v, want allowed", comment, err)
	}
	write, err := s.AccessCheck("user-1", "report-q3", impl.LevelWrite)
	if err != nil {
		t.Fatalf("write check failed: %v", err)
	}
	if write.Allowed {
		t.Fatalf("write check = %+v, want denied", write)
	}
	if write.Reason == "" {
		t.Fatal("denied write check has empty reason")
	}
	other, err := s.AccessCheck("user-2", "report-q3", impl.LevelRead)
	if err != nil {
		t.Fatalf("other user check failed: %v", err)
	}
	if other.Allowed {
		t.Fatalf("other user check = %+v, want denied", other)
	}
	if _, err := s.AccessCheck("user-1", "report-q3", "owner"); !errors.Is(err, impl.ErrInvalidLevel) {
		t.Fatalf("unknown level check error = %v, want ErrInvalidLevel", err)
	}
}

func TestGrantExpiresAtCheckBoundary(t *testing.T) {
	s := newShareBook()
	s.SetNow(shareBaseTime)
	request := submitShareRequest(t, s, "user-1", "report-q3", "need review")
	grant := approveShareRequest(t, s, request.RequestID, impl.LevelRead, 30*time.Minute)

	s.SetNow(shareBaseTime.Add(31 * time.Minute))
	decision, err := s.AccessCheck("user-1", "report-q3", impl.LevelRead)
	if err != nil {
		t.Fatalf("expired check failed: %v", err)
	}
	if decision.Allowed {
		t.Fatalf("expired access decision = %+v, want denied", decision)
	}
	if decision.Reason == "" {
		t.Fatal("expired access decision has empty reason")
	}
	state, ok := s.GrantState(grant.GrantID)
	if !ok || state.State != impl.GrantStateExpired {
		t.Fatalf("grant after expiry = %+v ok=%v, want expired", state, ok)
	}
}

func TestExpireGrantsSweepIsIdempotent(t *testing.T) {
	s := newShareBook()
	s.SetNow(shareBaseTime)
	first := submitShareRequest(t, s, "user-1", "resource-1", "first")
	second := submitShareRequest(t, s, "user-2", "resource-2", "second")
	grantOne := approveShareRequest(t, s, first.RequestID, impl.LevelRead, time.Hour)
	grantTwo := approveShareRequest(t, s, second.RequestID, impl.LevelWrite, time.Hour)

	s.SetNow(shareBaseTime.Add(61 * time.Minute))
	moved, err := s.ExpireGrants(shareBaseTime.Add(61 * time.Minute))
	if err != nil {
		t.Fatalf("ExpireGrants failed: %v", err)
	}
	if moved != 2 {
		t.Fatalf("ExpireGrants transitions = %d, want 2", moved)
	}
	for _, grantID := range []string{grantOne.GrantID, grantTwo.GrantID} {
		state, ok := s.GrantState(grantID)
		if !ok || state.State != impl.GrantStateExpired {
			t.Fatalf("grant %q after sweep = %+v ok=%v, want expired", grantID, state, ok)
		}
	}
	again, err := s.ExpireGrants(shareBaseTime.Add(61 * time.Minute))
	if err != nil {
		t.Fatalf("second ExpireGrants failed: %v", err)
	}
	if again != 0 {
		t.Fatalf("second ExpireGrants transitions = %d, want 0", again)
	}
}

func TestRevokeGrantTakesEffectImmediately(t *testing.T) {
	s := newShareBook()
	s.SetNow(shareBaseTime)
	request := submitShareRequest(t, s, "user-1", "report-q3", "need review")
	grant := approveShareRequest(t, s, request.RequestID, impl.LevelRead, time.Hour)

	revoked, err := s.RevokeGrant(grant.GrantID, "incident")
	if err != nil {
		t.Fatalf("RevokeGrant failed: %v", err)
	}
	if revoked.State != impl.GrantStateRevoked || revoked.Reason != "incident" {
		t.Fatalf("revoked grant = %+v, want revoked with reason", revoked)
	}
	if !revoked.RevokedAt.Equal(shareBaseTime) {
		t.Fatalf("revoked at = %v, want %v", revoked.RevokedAt, shareBaseTime)
	}
	decision, err := s.AccessCheck("user-1", "report-q3", impl.LevelRead)
	if err != nil {
		t.Fatalf("post-revoke check failed: %v", err)
	}
	if decision.Allowed {
		t.Fatalf("post-revoke decision = %+v, want denied", decision)
	}
	if _, err := s.RevokeGrant(grant.GrantID, "again"); !errors.Is(err, impl.ErrGrantState) {
		t.Fatalf("second revoke error = %v, want ErrGrantState", err)
	}
	if _, err := s.RevokeGrant("grant-missing", "again"); !errors.Is(err, impl.ErrGrantNotFound) {
		t.Fatalf("unknown revoke error = %v, want ErrGrantNotFound", err)
	}
}

func TestDenySetsCooldownWindow(t *testing.T) {
	s := newShareBook()
	s.SetNow(shareBaseTime)
	request := submitShareRequest(t, s, "user-1", "report-q3", "need review")

	denied, err := s.Deny(request.RequestID, "policy")
	if err != nil {
		t.Fatalf("Deny failed: %v", err)
	}
	if denied.State != impl.RequestStateDenied {
		t.Fatalf("denied request state = %q, want denied", denied.State)
	}
	wantCooldown := shareBaseTime.Add(24 * time.Hour)
	if !denied.CooldownUntil.Equal(wantCooldown) {
		t.Fatalf("request cooldown = %v, want %v", denied.CooldownUntil, wantCooldown)
	}
	until, active := s.CooldownUntil("user-1", "report-q3")
	if !active || !until.Equal(wantCooldown) {
		t.Fatalf("CooldownUntil = %v,%v, want %v,true", until, active, wantCooldown)
	}
	if _, err := s.SubmitRequest("user-1", "report-q3", "again"); !errors.Is(err, impl.ErrCooldown) {
		t.Fatalf("submit during cooldown error = %v, want ErrCooldown", err)
	}
}

func TestCooldownExpiresAllowsNewRequest(t *testing.T) {
	s := newShareBook()
	s.SetNow(shareBaseTime)
	request := submitShareRequest(t, s, "user-1", "report-q3", "need review")
	if _, err := s.Deny(request.RequestID, "policy"); err != nil {
		t.Fatalf("Deny failed: %v", err)
	}

	s.SetNow(shareBaseTime.Add(25 * time.Hour))
	if _, active := s.CooldownUntil("user-1", "report-q3"); active {
		t.Fatal("cooldown still active after window")
	}
	renewed := submitShareRequest(t, s, "user-1", "report-q3", "second attempt")
	if renewed.RequestID == request.RequestID {
		t.Fatalf("new request reused denied id %q", renewed.RequestID)
	}
	if renewed.State != impl.RequestStatePending {
		t.Fatalf("new request state = %q, want pending", renewed.State)
	}
}

func TestDeniedRequestCannotBeApproved(t *testing.T) {
	s := newShareBook()
	s.SetNow(shareBaseTime)
	request := submitShareRequest(t, s, "user-1", "report-q3", "need review")
	if _, err := s.Deny(request.RequestID, "policy"); err != nil {
		t.Fatalf("Deny failed: %v", err)
	}

	if _, err := s.Approve(request.RequestID, impl.LevelRead, time.Hour); !errors.Is(err, impl.ErrRequestState) {
		t.Fatalf("approve denied request error = %v, want ErrRequestState", err)
	}
	if got := mustShareRequest(t, s, request.RequestID); got.State != impl.RequestStateDenied {
		t.Fatalf("denied request state after approve = %q, want denied", got.State)
	}
}

func TestSnapshotRestoreKeepsPendingAndGrants(t *testing.T) {
	s := newShareBook()
	s.SetNow(shareBaseTime)
	pending := submitShareRequest(t, s, "user-1", "resource-1", "need review")
	granted := submitShareRequest(t, s, "user-2", "resource-2", "need access")
	grant := approveShareRequest(t, s, granted.RequestID, impl.LevelWrite, 30*time.Minute)

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newShareBook()
	restored.SetNow(shareBaseTime.Add(31 * time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, ok := restored.RequestState(pending.RequestID); !ok {
		t.Fatal("pending request missing after restore")
	}
	decision, err := restored.AccessCheck("user-2", "resource-2", impl.LevelWrite)
	if err != nil {
		t.Fatalf("restored AccessCheck failed: %v", err)
	}
	if decision.Allowed {
		t.Fatalf("restored expired grant decision = %+v, want denied", decision)
	}
	state, ok := restored.GrantState(grant.GrantID)
	if !ok || state.State != impl.GrantStateExpired {
		t.Fatalf("restored grant = %+v ok=%v, want expired", state, ok)
	}
	reused := submitShareRequest(t, restored, "user-1", "resource-1", "again")
	if reused.RequestID != pending.RequestID {
		t.Fatalf("restored pending reuse id = %q, want %q", reused.RequestID, pending.RequestID)
	}
	if err := restored.Restore([]byte(`{"requests":[{"request_id":"request-1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.RequestState(pending.RequestID); !ok {
		t.Fatal("pending request lost after malformed restore")
	}
}
