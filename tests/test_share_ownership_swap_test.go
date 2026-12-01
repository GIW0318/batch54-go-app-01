package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-share-03"
)

var swapNow = time.Date(2026, 6, 8, 15, 20, 0, 0, time.UTC)

func newSwap(cfg impl.SwapConfig) *impl.ShareOwnershipSwap {
	s := impl.NewShareOwnershipSwap(cfg)
	s.SetNow(swapNow)
	return s
}

func defaultSwapConfig() impl.SwapConfig {
	return impl.SwapConfig{
		MaxSharesPerResource:     20,
		MaxACLEntriesPerResource: 20,
		CollaboratorPermission:   "edit",
	}
}

func mustMember(t *testing.T, s *impl.ShareOwnershipSwap, userID string) {
	t.Helper()
	if err := s.AddMember(userID); err != nil {
		t.Fatalf("AddMember(%s) failed: %v", userID, err)
	}
}

func mustResource(t *testing.T, s *impl.ShareOwnershipSwap, id, owner string) {
	t.Helper()
	if err := s.RegisterResource(impl.Resource{ID: id, OwnerID: owner}); err != nil {
		t.Fatalf("RegisterResource(%s,%s) failed: %v", id, owner, err)
	}
}

func mustShare(t *testing.T, s *impl.ShareOwnershipSwap, resourceID, userID, permission string) impl.ShareEntry {
	t.Helper()
	entry, err := s.AddShare(resourceID, userID, permission)
	if err != nil {
		t.Fatalf("AddShare(%s,%s) failed: %v", resourceID, userID, err)
	}
	return entry
}

func mustPropose(t *testing.T, s *impl.ShareOwnershipSwap, swapID, resourceID, from, to string) impl.SwapOrder {
	t.Helper()
	order, err := s.ProposeSwap(impl.SwapRequest{
		SwapID:     swapID,
		ResourceID: resourceID,
		FromOwner:  from,
		ToOwner:    to,
	})
	if err != nil {
		t.Fatalf("ProposeSwap(%s) failed: %v", swapID, err)
	}
	return order
}

func mustSubmit(t *testing.T, s *impl.ShareOwnershipSwap, swapID string) impl.SwapOrder {
	t.Helper()
	order, err := s.SubmitSwap(swapID)
	if err != nil {
		t.Fatalf("SubmitSwap(%s) failed: %v", swapID, err)
	}
	return order
}

func TestRegisterResourceCreatesOwnerEntry(t *testing.T) {
	s := newSwap(defaultSwapConfig())
	mustMember(t, s, "alice")
	mustResource(t, s, "res-1", "alice")

	resource, ok := s.ResourceByID("res-1")
	if !ok {
		t.Fatal("resource res-1 missing")
	}
	if resource.OwnerID != "alice" || resource.ACLOwner != "alice" {
		t.Fatalf("resource = %+v, want owner and acl owner alice", resource)
	}
	shares, err := s.ListShares("res-1")
	if err != nil {
		t.Fatalf("ListShares failed: %v", err)
	}
	if len(shares) != 1 {
		t.Fatalf("share count = %d, want 1", len(shares))
	}
	entry := shares[0]
	if entry.UserID != "alice" || entry.Role != impl.RoleOwner || entry.Permission != "owner" {
		t.Fatalf("owner entry = %+v, want owner role for alice", entry)
	}
	if err := s.RegisterResource(impl.Resource{ID: "res-1", OwnerID: "alice"}); !errors.Is(err, impl.ErrResourceExists) {
		t.Fatalf("duplicate resource error = %v, want ErrResourceExists", err)
	}
}

func TestProposeSwapValidations(t *testing.T) {
	s := newSwap(defaultSwapConfig())
	mustMember(t, s, "alice")
	mustMember(t, s, "bob")
	mustResource(t, s, "res-1", "alice")

	if _, err := s.ProposeSwap(impl.SwapRequest{SwapID: " ", ResourceID: "res-1", FromOwner: "alice", ToOwner: "bob"}); !errors.Is(err, impl.ErrInvalidSwap) {
		t.Fatalf("blank swap id error = %v, want ErrInvalidSwap", err)
	}
	if _, err := s.ProposeSwap(impl.SwapRequest{SwapID: "swap-x", ResourceID: "res-missing", FromOwner: "alice", ToOwner: "bob"}); !errors.Is(err, impl.ErrResourceNotFound) {
		t.Fatalf("missing resource error = %v, want ErrResourceNotFound", err)
	}
	if _, err := s.ProposeSwap(impl.SwapRequest{SwapID: "swap-x", ResourceID: "res-1", FromOwner: "bob", ToOwner: "alice"}); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("wrong owner error = %v, want ErrNotOwner", err)
	}
	if _, err := s.ProposeSwap(impl.SwapRequest{SwapID: "swap-x", ResourceID: "res-1", FromOwner: "alice", ToOwner: "alice"}); !errors.Is(err, impl.ErrInvalidSwap) {
		t.Fatalf("same owner error = %v, want ErrInvalidSwap", err)
	}
	order := mustPropose(t, s, "swap-1", "res-1", "alice", "bob")
	if order.Phase != impl.SwapPhasePrechecking || !order.ProposedAt.Equal(swapNow) {
		t.Fatalf("proposed order = %+v, want prechecking at %v", order, swapNow)
	}
	receipt, err := s.GetReceipt("swap-1")
	if err != nil {
		t.Fatalf("GetReceipt failed: %v", err)
	}
	if receipt.Phase != impl.SwapPhasePrechecking {
		t.Fatalf("receipt phase = %q, want prechecking", receipt.Phase)
	}
	if _, err := s.ProposeSwap(impl.SwapRequest{SwapID: "swap-1", ResourceID: "res-1", FromOwner: "alice", ToOwner: "bob"}); !errors.Is(err, impl.ErrSwapExists) {
		t.Fatalf("duplicate swap error = %v, want ErrSwapExists", err)
	}
	if _, err := s.GetReceipt("swap-missing"); !errors.Is(err, impl.ErrSwapNotFound) {
		t.Fatalf("missing receipt error = %v, want ErrSwapNotFound", err)
	}
}

func TestPrecheckDoesNotWriteBusinessState(t *testing.T) {
	s := newSwap(defaultSwapConfig())
	mustMember(t, s, "alice")
	mustMember(t, s, "bob")
	mustResource(t, s, "res-1", "alice")
	mustPropose(t, s, "swap-1", "res-1", "alice", "bob")

	eligibility, err := s.Precheck("swap-1")
	if err != nil {
		t.Fatalf("Precheck failed: %v", err)
	}
	if !eligibility.Allowed || eligibility.Reason != impl.ReasonOK {
		t.Fatalf("eligibility = %+v, want allowed ok", eligibility)
	}
	resource, ok := s.ResourceByID("res-1")
	if !ok || resource.OwnerID != "alice" || resource.ACLOwner != "alice" {
		t.Fatalf("resource after precheck = %+v, %v", resource, ok)
	}
	shares, err := s.ListShares("res-1")
	if err != nil {
		t.Fatalf("ListShares failed: %v", err)
	}
	if len(shares) != 1 || shares[0].UserID != "alice" {
		t.Fatalf("shares after precheck = %+v, want original owner entry", shares)
	}
	if _, err := s.GetReceipt("swap-1"); err != nil {
		t.Fatalf("receipt after precheck failed: %v", err)
	}
}

func TestSubmitSwapMovesOwnershipAndDemotesOwner(t *testing.T) {
	s := newSwap(defaultSwapConfig())
	for _, user := range []string{"alice", "bob", "carol", "dave"} {
		mustMember(t, s, user)
	}
	mustResource(t, s, "res-1", "alice")
	mustShare(t, s, "res-1", "carol", "view")
	mustShare(t, s, "res-1", "dave", "comment")
	mustPropose(t, s, "swap-1", "res-1", "alice", "bob")

	order := mustSubmit(t, s, "swap-1")
	if order.Phase != impl.SwapPhaseCommitted || !order.CommittedAt.Equal(swapNow) {
		t.Fatalf("submitted order = %+v, want committed at %v", order, swapNow)
	}
	resource, ok := s.ResourceByID("res-1")
	if !ok || resource.OwnerID != "bob" || resource.ACLOwner != "bob" {
		t.Fatalf("resource after submit = %+v, %v, want bob owner", resource, ok)
	}
	shares, err := s.ListShares("res-1")
	if err != nil {
		t.Fatalf("ListShares failed: %v", err)
	}
	if len(shares) != 4 {
		t.Fatalf("share count = %d, want 4 (%+v)", len(shares), shares)
	}
	roles := make(map[string]impl.ShareEntry, len(shares))
	for _, entry := range shares {
		roles[entry.UserID] = entry
	}
	if old := roles["alice"]; old.Role != impl.RoleCollaborator || old.Permission != "edit" {
		t.Fatalf("former owner entry = %+v, want collaborator with edit", old)
	}
	if owner := roles["bob"]; owner.Role != impl.RoleOwner || owner.Permission != "owner" {
		t.Fatalf("new owner entry = %+v, want owner role", owner)
	}
	if roles["carol"].Permission != "view" || roles["dave"].Permission != "comment" {
		t.Fatalf("retained shares changed: %+v", roles)
	}
	original, err := s.OriginalOwnerEntries("swap-1")
	if err != nil {
		t.Fatalf("OriginalOwnerEntries failed: %v", err)
	}
	if len(original) != 1 || original[0].UserID != "alice" || original[0].Role != impl.RoleCollaborator {
		t.Fatalf("original owner entries = %+v, want one collaborator entry", original)
	}
	receipt, err := s.GetReceipt("swap-1")
	if err != nil {
		t.Fatalf("GetReceipt failed: %v", err)
	}
	if receipt.Phase != impl.SwapPhaseCommitted || len(receipt.RetainedShares) != 4 || receipt.ACLRewritten != 0 {
		t.Fatalf("receipt = %+v, want committed with 4 retained shares", receipt)
	}
}

func TestCollaboratorPermissionFromConfig(t *testing.T) {
	cfg := defaultSwapConfig()
	cfg.CollaboratorPermission = "view"
	s := newSwap(cfg)
	for _, user := range []string{"alice", "bob", "carol"} {
		mustMember(t, s, user)
	}
	mustResource(t, s, "res-1", "alice")
	mustShare(t, s, "res-1", "carol", "edit")
	mustPropose(t, s, "swap-1", "res-1", "alice", "bob")
	mustSubmit(t, s, "swap-1")

	original, err := s.OriginalOwnerEntries("swap-1")
	if err != nil {
		t.Fatalf("OriginalOwnerEntries failed: %v", err)
	}
	if len(original) != 1 || original[0].Permission != "view" || original[0].Role != impl.RoleCollaborator {
		t.Fatalf("former owner entries = %+v, want collaborator view", original)
	}
	shares, err := s.ListShares("res-1")
	if err != nil {
		t.Fatalf("ListShares failed: %v", err)
	}
	for _, entry := range shares {
		if entry.UserID == "bob" && entry.Permission != "owner" {
			t.Fatalf("new owner entry = %+v, want owner permission", entry)
		}
	}
}

func TestSubmitRewritesAclOwner(t *testing.T) {
	s := newSwap(defaultSwapConfig())
	for _, user := range []string{"alice", "bob", "carol"} {
		mustMember(t, s, user)
	}
	mustResource(t, s, "res-1", "alice")
	for i, user := range []string{"carol", "bob", "alice"} {
		if _, err := s.AddACLEntry("res-1", user, []string{"read", "edit", "comment"}[i]); err != nil {
			t.Fatalf("AddACLEntry(%s) failed: %v", user, err)
		}
	}
	mustPropose(t, s, "swap-1", "res-1", "alice", "bob")
	order := mustSubmit(t, s, "swap-1")

	if order.ACLRewritten != 3 {
		t.Fatalf("acl rewritten = %d, want 3", order.ACLRewritten)
	}
	entries, err := s.ListAclEntries("res-1")
	if err != nil {
		t.Fatalf("ListAclEntries failed: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("acl count = %d, want 3", len(entries))
	}
	for _, entry := range entries {
		if entry.OwnerID != "bob" {
			t.Fatalf("acl entry owner = %+v, want bob", entry)
		}
	}
	resource, ok := s.ResourceByID("res-1")
	if !ok || resource.ACLOwner != "bob" {
		t.Fatalf("resource acl owner = %+v, %v", resource, ok)
	}
}

func TestSubmitRejectedWhenReceiverLeftOrg(t *testing.T) {
	s := newSwap(defaultSwapConfig())
	for _, user := range []string{"alice", "bob", "carol"} {
		mustMember(t, s, user)
	}
	mustResource(t, s, "res-1", "alice")
	mustShare(t, s, "res-1", "carol", "view")
	mustPropose(t, s, "swap-1", "res-1", "alice", "bob")
	if _, err := s.Precheck("swap-1"); err != nil {
		t.Fatalf("Precheck failed: %v", err)
	}
	if err := s.RemoveMember("bob"); err != nil {
		t.Fatalf("RemoveMember failed: %v", err)
	}

	order, err := s.SubmitSwap("swap-1")
	if !errors.Is(err, impl.ErrIneligible) {
		t.Fatalf("SubmitSwap error = %v, want ErrIneligible", err)
	}
	if order.Phase != impl.SwapPhaseRejected || order.Reason != impl.ReasonMemberMissing {
		t.Fatalf("rejected order = %+v, want member_missing", order)
	}
	resource, ok := s.ResourceByID("res-1")
	if !ok || resource.OwnerID != "alice" || resource.ACLOwner != "alice" {
		t.Fatalf("resource after rejection = %+v, %v, want alice", resource, ok)
	}
	shares, err := s.ListShares("res-1")
	if err != nil {
		t.Fatalf("ListShares failed: %v", err)
	}
	if len(shares) != 2 {
		t.Fatalf("share count after rejection = %d, want 2", len(shares))
	}
	for _, entry := range shares {
		if entry.UserID == "bob" {
			t.Fatalf("rejected swap created bob entry: %+v", entry)
		}
	}
	entries, err := s.ListAclEntries("res-1")
	if err != nil {
		t.Fatalf("ListAclEntries failed: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("acl entries after rejection = %+v, want none", entries)
	}
	if _, err := s.OriginalOwnerEntries("swap-1"); !errors.Is(err, impl.ErrSwapNotCommitted) {
		t.Fatalf("OriginalOwnerEntries error = %v, want ErrSwapNotCommitted", err)
	}
}

func TestSubmitRejectedByQuota(t *testing.T) {
	s := newSwap(defaultSwapConfig())
	mustMember(t, s, "alice")
	mustMember(t, s, "bob")
	mustResource(t, s, "res-1", "alice")
	if err := s.SetQuota("bob", 0); err != nil {
		t.Fatalf("SetQuota failed: %v", err)
	}
	mustPropose(t, s, "swap-1", "res-1", "alice", "bob")

	eligibility, err := s.Precheck("swap-1")
	if err != nil {
		t.Fatalf("Precheck failed: %v", err)
	}
	if eligibility.Allowed || eligibility.Reason != impl.ReasonQuotaExceeded {
		t.Fatalf("eligibility = %+v, want quota_exceeded", eligibility)
	}
	if _, err := s.SubmitSwap("swap-1"); !errors.Is(err, impl.ErrIneligible) {
		t.Fatalf("SubmitSwap error = %v, want ErrIneligible", err)
	}
	resource, ok := s.ResourceByID("res-1")
	if !ok || resource.OwnerID != "alice" {
		t.Fatalf("resource after quota rejection = %+v, %v", resource, ok)
	}
	shares, err := s.ListShares("res-1")
	if err != nil {
		t.Fatalf("ListShares failed: %v", err)
	}
	if len(shares) != 1 {
		t.Fatalf("share count after quota rejection = %d, want 1", len(shares))
	}
}

func TestSubmitRejectedByOrgPolicy(t *testing.T) {
	s := newSwap(defaultSwapConfig())
	mustMember(t, s, "alice")
	mustMember(t, s, "bob")
	mustResource(t, s, "res-1", "alice")
	if err := s.SetOrgPolicy(impl.OrgPolicy{AllowOwnershipSwap: false, RequireMember: true}); err != nil {
		t.Fatalf("SetOrgPolicy failed: %v", err)
	}
	mustPropose(t, s, "swap-1", "res-1", "alice", "bob")

	eligibility, err := s.Precheck("swap-1")
	if err != nil {
		t.Fatalf("Precheck failed: %v", err)
	}
	if eligibility.Allowed || eligibility.Reason != impl.ReasonPolicyDenied {
		t.Fatalf("eligibility = %+v, want policy_denied", eligibility)
	}
	order, err := s.SubmitSwap("swap-1")
	if !errors.Is(err, impl.ErrIneligible) || order.Phase != impl.SwapPhaseRejected {
		t.Fatalf("SubmitSwap = %+v, %v; want rejected ErrIneligible", order, err)
	}
	resource, ok := s.ResourceByID("res-1")
	if !ok || resource.OwnerID != "alice" {
		t.Fatalf("resource after policy rejection = %+v, %v", resource, ok)
	}
}

func TestRepeatedSubmitReturnsSameResult(t *testing.T) {
	s := newSwap(defaultSwapConfig())
	for _, user := range []string{"alice", "bob", "carol"} {
		mustMember(t, s, user)
	}
	mustResource(t, s, "res-1", "alice")
	mustShare(t, s, "res-1", "carol", "view")
	mustPropose(t, s, "swap-1", "res-1", "alice", "bob")

	first := mustSubmit(t, s, "swap-1")
	sharesAfterFirst, err := s.ListShares("res-1")
	if err != nil {
		t.Fatalf("ListShares failed: %v", err)
	}
	second := mustSubmit(t, s, "swap-1")
	if !second.CommittedAt.Equal(first.CommittedAt) || second.Phase != impl.SwapPhaseCommitted {
		t.Fatalf("second submit = %+v, want same committed result as %+v", second, first)
	}
	sharesAfterSecond, err := s.ListShares("res-1")
	if err != nil {
		t.Fatalf("second ListShares failed: %v", err)
	}
	if len(sharesAfterSecond) != len(sharesAfterFirst) {
		t.Fatalf("share count changed on repeat: %d then %d", len(sharesAfterFirst), len(sharesAfterSecond))
	}
	ownerEntries := 0
	formerEntries := 0
	for _, entry := range sharesAfterSecond {
		if entry.UserID == "bob" && entry.Role == impl.RoleOwner {
			ownerEntries++
		}
		if entry.UserID == "alice" && entry.Role == impl.RoleCollaborator {
			formerEntries++
		}
	}
	if ownerEntries != 1 || formerEntries != 1 {
		t.Fatalf("entries after repeat = bob owners %d alice collaborators %d", ownerEntries, formerEntries)
	}
}

func TestShareLimitBlocksSwapWhenNewEntryNeeded(t *testing.T) {
	cfg := defaultSwapConfig()
	cfg.MaxSharesPerResource = 3
	s := newSwap(cfg)
	for _, user := range []string{"alice", "bob", "carol", "dave", "erin"} {
		mustMember(t, s, user)
	}
	mustResource(t, s, "res-1", "alice")
	mustShare(t, s, "res-1", "carol", "view")
	mustShare(t, s, "res-1", "dave", "view")
	if _, err := s.AddShare("res-1", "erin", "view"); !errors.Is(err, impl.ErrShareLimit) {
		t.Fatalf("over share limit error = %v, want ErrShareLimit", err)
	}
	mustPropose(t, s, "swap-1", "res-1", "alice", "bob")

	eligibility, err := s.Precheck("swap-1")
	if err != nil {
		t.Fatalf("Precheck failed: %v", err)
	}
	if eligibility.Allowed || eligibility.Reason != impl.ReasonShareLimit {
		t.Fatalf("eligibility = %+v, want share_limit", eligibility)
	}
	if _, err := s.SubmitSwap("swap-1"); !errors.Is(err, impl.ErrIneligible) {
		t.Fatalf("SubmitSwap error = %v, want ErrIneligible", err)
	}
	shares, err := s.ListShares("res-1")
	if err != nil {
		t.Fatalf("ListShares failed: %v", err)
	}
	if len(shares) != 3 {
		t.Fatalf("share count after rejection = %d, want 3", len(shares))
	}
	resource, ok := s.ResourceByID("res-1")
	if !ok || resource.OwnerID != "alice" {
		t.Fatalf("resource after share-limit rejection = %+v, %v", resource, ok)
	}
}

func TestAclLimit(t *testing.T) {
	cfg := defaultSwapConfig()
	cfg.MaxACLEntriesPerResource = 2
	s := newSwap(cfg)
	for _, user := range []string{"alice", "bob", "carol"} {
		mustMember(t, s, user)
	}
	mustResource(t, s, "res-1", "alice")
	if _, err := s.AddACLEntry("res-1", "carol", "read"); err != nil {
		t.Fatalf("first AddACLEntry failed: %v", err)
	}
	if _, err := s.AddACLEntry("res-1", "bob", "edit"); err != nil {
		t.Fatalf("second AddACLEntry failed: %v", err)
	}
	if _, err := s.AddACLEntry("res-1", "alice", "comment"); !errors.Is(err, impl.ErrACLLimit) {
		t.Fatalf("third AddACLEntry error = %v, want ErrACLLimit", err)
	}
	mustPropose(t, s, "swap-1", "res-1", "alice", "bob")
	order := mustSubmit(t, s, "swap-1")
	if order.ACLRewritten != 2 {
		t.Fatalf("acl rewritten = %d, want 2", order.ACLRewritten)
	}
	entries, err := s.ListAclEntries("res-1")
	if err != nil {
		t.Fatalf("ListAclEntries failed: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("acl count = %d, want 2", len(entries))
	}
	for _, entry := range entries {
		if entry.OwnerID != "bob" {
			t.Fatalf("acl entry after swap = %+v, want bob owner", entry)
		}
	}
}

func TestMembershipValidation(t *testing.T) {
	s := newSwap(defaultSwapConfig())
	mustMember(t, s, "alice")
	if err := s.AddMember("alice"); !errors.Is(err, impl.ErrMemberExists) {
		t.Fatalf("duplicate member error = %v, want ErrMemberExists", err)
	}
	if !s.IsMember("alice") {
		t.Fatal("IsMember(alice) = false, want true")
	}
	if err := s.RemoveMember("alice"); err != nil {
		t.Fatalf("RemoveMember(alice) failed: %v", err)
	}
	if s.IsMember("alice") {
		t.Fatal("IsMember(alice) = true after removal")
	}
	if err := s.RemoveMember("alice"); !errors.Is(err, impl.ErrMemberNotFound) {
		t.Fatalf("second RemoveMember error = %v, want ErrMemberNotFound", err)
	}
	if err := s.RegisterResource(impl.Resource{ID: "res-1", OwnerID: "bob"}); !errors.Is(err, impl.ErrMemberNotFound) {
		t.Fatalf("nonmember owner error = %v, want ErrMemberNotFound", err)
	}
	mustMember(t, s, "alice")
	mustResource(t, s, "res-1", "alice")
	if _, err := s.AddShare("res-1", "bob", "view"); !errors.Is(err, impl.ErrMemberNotFound) {
		t.Fatalf("nonmember share error = %v, want ErrMemberNotFound", err)
	}
	if err := s.SetQuota("bob", -1); !errors.Is(err, impl.ErrInvalidQuota) {
		t.Fatalf("negative quota error = %v, want ErrInvalidQuota", err)
	}
}

func TestCancelSwapLeavesNoResidue(t *testing.T) {
	s := newSwap(defaultSwapConfig())
	for _, user := range []string{"alice", "bob", "carol"} {
		mustMember(t, s, user)
	}
	mustResource(t, s, "res-1", "alice")
	mustShare(t, s, "res-1", "carol", "view")
	mustPropose(t, s, "swap-1", "res-1", "alice", "bob")
	before, err := s.ListShares("res-1")
	if err != nil {
		t.Fatalf("ListShares failed: %v", err)
	}

	order, err := s.CancelSwap("swap-1", "operator abort")
	if err != nil {
		t.Fatalf("CancelSwap failed: %v", err)
	}
	if order.Phase != impl.SwapPhaseCancelled || order.Reason != "operator abort" {
		t.Fatalf("cancelled order = %+v", order)
	}
	resource, ok := s.ResourceByID("res-1")
	if !ok || resource.OwnerID != "alice" || resource.ACLOwner != "alice" {
		t.Fatalf("resource after cancel = %+v, %v", resource, ok)
	}
	after, err := s.ListShares("res-1")
	if err != nil {
		t.Fatalf("second ListShares failed: %v", err)
	}
	if len(after) != len(before) {
		t.Fatalf("share count after cancel = %d, want %d", len(after), len(before))
	}
	entries, err := s.ListAclEntries("res-1")
	if err != nil {
		t.Fatalf("ListAclEntries failed: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("acl entries after cancel = %+v, want none", entries)
	}
	receipt, err := s.GetReceipt("swap-1")
	if err != nil {
		t.Fatalf("GetReceipt failed: %v", err)
	}
	if receipt.Phase != impl.SwapPhaseCancelled || receipt.Reason != "operator abort" {
		t.Fatalf("cancelled receipt = %+v", receipt)
	}
	if _, err := s.CancelSwap("swap-1", "again"); err != nil {
		t.Fatalf("second CancelSwap failed: %v", err)
	}
	if _, err := s.SubmitSwap("swap-1"); !errors.Is(err, impl.ErrIneligible) {
		t.Fatalf("SubmitSwap after cancel error = %v, want ErrIneligible", err)
	}
	if _, err := s.OriginalOwnerEntries("swap-1"); !errors.Is(err, impl.ErrSwapNotCommitted) {
		t.Fatalf("OriginalOwnerEntries after cancel error = %v, want ErrSwapNotCommitted", err)
	}
}

func TestConcurrentSubmitAppliesOnce(t *testing.T) {
	s := newSwap(defaultSwapConfig())
	for _, user := range []string{"alice", "bob", "carol"} {
		mustMember(t, s, user)
	}
	mustResource(t, s, "res-1", "alice")
	mustShare(t, s, "res-1", "carol", "view")
	mustPropose(t, s, "swap-1", "res-1", "alice", "bob")

	orders := make([]impl.SwapOrder, 2)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			orders[index], errs[index] = s.SubmitSwap("swap-1")
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent SubmitSwap %d failed: %v", i, err)
		}
		if orders[i].Phase != impl.SwapPhaseCommitted {
			t.Fatalf("order %d phase = %q, want committed", i, orders[i].Phase)
		}
	}
	if !orders[0].CommittedAt.Equal(orders[1].CommittedAt) {
		t.Fatalf("commit times differ: %v vs %v", orders[0].CommittedAt, orders[1].CommittedAt)
	}
	resource, ok := s.ResourceByID("res-1")
	if !ok || resource.OwnerID != "bob" || resource.ACLOwner != "bob" {
		t.Fatalf("resource after concurrent submit = %+v, %v", resource, ok)
	}
	shares, err := s.ListShares("res-1")
	if err != nil {
		t.Fatalf("ListShares failed: %v", err)
	}
	if len(shares) != 3 {
		t.Fatalf("share count = %d, want 3", len(shares))
	}
	counts := map[string]int{}
	for _, entry := range shares {
		counts[entry.UserID+"/"+entry.Role]++
	}
	if counts["alice/"+impl.RoleCollaborator] != 1 || counts["bob/"+impl.RoleOwner] != 1 {
		t.Fatalf("role counts after concurrent submit = %+v", counts)
	}
	receipt, err := s.GetReceipt("swap-1")
	if err != nil {
		t.Fatalf("GetReceipt failed: %v", err)
	}
	if len(receipt.RetainedShares) != 3 || receipt.Phase != impl.SwapPhaseCommitted {
		t.Fatalf("receipt after concurrent submit = %+v", receipt)
	}
}
