package task

import (
	"errors"
	"sort"
	"testing"
	"time"

	impl "gsb/batch54-go-app-share-09"
)

func newLineageBook() *impl.ShareRevocationLineage {
	return impl.NewShareRevocationLineage(impl.LineageConfig{
		MaxDepth:       5,
		MaxCredentials: 100,
	})
}

func mustRegisterRoot(t *testing.T, l *impl.ShareRevocationLineage, rootID string) impl.DerivationNode {
	t.Helper()
	node, err := l.RegisterRoot(rootID)
	if err != nil {
		t.Fatalf("RegisterRoot(%q) failed: %v", rootID, err)
	}
	return node
}

func mustDerive(t *testing.T, l *impl.ShareRevocationLineage, rootID, parentID, credentialID, kind string, revocable bool, lifetime time.Duration) impl.DerivationNode {
	t.Helper()
	node, err := l.Derive(rootID, parentID, credentialID, kind, revocable, lifetime)
	if err != nil {
		t.Fatalf("Derive(%q) failed: %v", credentialID, err)
	}
	return node
}

func mustSealRoot(t *testing.T, l *impl.ShareRevocationLineage, rootID string) impl.DerivationNode {
	t.Helper()
	node, err := l.SealRoot(rootID)
	if err != nil {
		t.Fatalf("SealRoot(%q) failed: %v", rootID, err)
	}
	return node
}

func mustRevokeLayer(t *testing.T, l *impl.ShareRevocationLineage, rootID string) impl.LayerRevocation {
	t.Helper()
	layer, err := l.RevokeLayer(rootID)
	if err != nil {
		t.Fatalf("RevokeLayer(%q) failed: %v", rootID, err)
	}
	return layer
}

func sameIDs(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	left := append([]string(nil), got...)
	right := append([]string(nil), want...)
	sort.Strings(left)
	sort.Strings(right)
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func TestRegisterRootValidations(t *testing.T) {
	l := newLineageBook()
	if _, err := l.RegisterRoot(" "); !errors.Is(err, impl.ErrInvalidRoot) {
		t.Fatalf("blank root error = %v, want ErrInvalidRoot", err)
	}
	root := mustRegisterRoot(t, l, "share-1")
	if root.State != impl.RootStateActive {
		t.Fatalf("root state = %q, want %q", root.State, impl.RootStateActive)
	}
	if root.Depth != 0 || root.RootID != "share-1" {
		t.Fatalf("root node = %+v, want depth 0 of share-1", root)
	}
	if _, err := l.RegisterRoot("share-1"); !errors.Is(err, impl.ErrRootExists) {
		t.Fatalf("duplicate root error = %v, want ErrRootExists", err)
	}
}

func TestDeriveValidations(t *testing.T) {
	l := newLineageBook()
	if _, err := l.Derive("share-1", "share-1", "cred-1", impl.KindDownload, true, 0); !errors.Is(err, impl.ErrRootNotFound) {
		t.Fatalf("derive unknown root error = %v, want ErrRootNotFound", err)
	}
	mustRegisterRoot(t, l, "share-1")

	if _, err := l.Derive("share-1", "share-1", " ", impl.KindDownload, true, 0); !errors.Is(err, impl.ErrInvalidCredential) {
		t.Fatalf("blank credential error = %v, want ErrInvalidCredential", err)
	}
	if _, err := l.Derive("share-1", "share-1", "cred-1", "zip", true, 0); !errors.Is(err, impl.ErrInvalidKind) {
		t.Fatalf("invalid kind error = %v, want ErrInvalidKind", err)
	}
	node := mustDerive(t, l, "share-1", "share-1", "cred-1", impl.KindDownload, true, 0)
	if node.Depth != 1 || node.State != impl.CredentialStateAvailable {
		t.Fatalf("derived node = %+v, want depth 1 available", node)
	}
	if _, err := l.Derive("share-1", "share-1", "cred-1", impl.KindPreview, true, 0); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate credential error = %v, want ErrCredentialExists", err)
	}
}

func TestDeriveParentMustBelongToRoot(t *testing.T) {
	l := newLineageBook()
	mustRegisterRoot(t, l, "share-1")
	mustRegisterRoot(t, l, "share-2")
	mustDerive(t, l, "share-1", "share-1", "cred-1", impl.KindDownload, true, 0)

	if _, err := l.Derive("share-2", "cred-1", "cred-2", impl.KindDownload, true, 0); !errors.Is(err, impl.ErrParentNotFound) {
		t.Fatalf("foreign parent error = %v, want ErrParentNotFound", err)
	}
}

func TestDepthLimit(t *testing.T) {
	l := impl.NewShareRevocationLineage(impl.LineageConfig{MaxDepth: 2, MaxCredentials: 100})
	mustRegisterRoot(t, l, "share-1")
	mustDerive(t, l, "share-1", "share-1", "cred-1", impl.KindDownload, true, 0)
	mustDerive(t, l, "share-1", "cred-1", "cred-2", impl.KindPreview, true, 0)

	if _, err := l.Derive("share-1", "cred-2", "cred-3", impl.KindDownload, true, 0); !errors.Is(err, impl.ErrDepthLimit) {
		t.Fatalf("depth limit error = %v, want ErrDepthLimit", err)
	}
}

func TestCredentialLimit(t *testing.T) {
	l := impl.NewShareRevocationLineage(impl.LineageConfig{MaxDepth: 5, MaxCredentials: 2})
	mustRegisterRoot(t, l, "share-1")
	mustDerive(t, l, "share-1", "share-1", "cred-1", impl.KindDownload, true, 0)
	mustDerive(t, l, "share-1", "share-1", "cred-2", impl.KindPreview, true, 0)

	if _, err := l.Derive("share-1", "share-1", "cred-3", impl.KindDownload, true, 0); !errors.Is(err, impl.ErrCredentialLimit) {
		t.Fatalf("credential limit error = %v, want ErrCredentialLimit", err)
	}
}

func TestSealRootBlocksNewDerivations(t *testing.T) {
	l := newLineageBook()
	mustRegisterRoot(t, l, "share-1")
	mustDerive(t, l, "share-1", "share-1", "cred-1", impl.KindDownload, true, 0)

	sealed := mustSealRoot(t, l, "share-1")
	if sealed.State != impl.RootStateSealed {
		t.Fatalf("sealed root state = %q, want %q", sealed.State, impl.RootStateSealed)
	}
	if _, err := l.Derive("share-1", "share-1", "cred-2", impl.KindDownload, true, 0); !errors.Is(err, impl.ErrRootSealed) {
		t.Fatalf("derive after seal error = %v, want ErrRootSealed", err)
	}
	if _, err := l.SealRoot("share-1"); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second seal error = %v, want ErrStateConflict", err)
	}
}

func TestRevokeLayerNearToFar(t *testing.T) {
	l := newLineageBook()
	mustRegisterRoot(t, l, "share-1")
	mustDerive(t, l, "share-1", "share-1", "cred-a", impl.KindDownload, true, 0)
	mustDerive(t, l, "share-1", "share-1", "cred-b", impl.KindPreview, true, 0)
	mustDerive(t, l, "share-1", "cred-a", "cred-c", impl.KindDownload, true, 0)
	mustDerive(t, l, "share-1", "cred-c", "cred-d", impl.KindSubShare, true, 0)
	mustSealRoot(t, l, "share-1")

	first := mustRevokeLayer(t, l, "share-1")
	if first.Depth != 1 || !sameIDs(first.Revoked, []string{"cred-a", "cred-b"}) {
		t.Fatalf("first layer = %+v, want depth 1 with cred-a and cred-b", first)
	}
	second := mustRevokeLayer(t, l, "share-1")
	if second.Depth != 2 || !sameIDs(second.Revoked, []string{"cred-c"}) {
		t.Fatalf("second layer = %+v, want depth 2 with cred-c", second)
	}
	third := mustRevokeLayer(t, l, "share-1")
	if third.Depth != 3 || !sameIDs(third.Revoked, []string{"cred-d"}) {
		t.Fatalf("third layer = %+v, want depth 3 with cred-d", third)
	}
	if _, err := l.RevokeLayer("share-1"); !errors.Is(err, impl.ErrLayerNotReady) {
		t.Fatalf("fourth layer error = %v, want ErrLayerNotReady", err)
	}
}

func TestRevokeClosesLineage(t *testing.T) {
	l := newLineageBook()
	mustRegisterRoot(t, l, "share-1")
	mustDerive(t, l, "share-1", "share-1", "cred-a", impl.KindDownload, true, 0)
	mustDerive(t, l, "share-1", "cred-a", "cred-b", impl.KindPreview, true, 0)

	report, err := l.Revoke("share-1")
	if err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if report.RootState != impl.RootStateRevoked || !report.Closed {
		t.Fatalf("revocation report = %+v, want revoked and closed", report)
	}
	for _, id := range []string{"cred-a", "cred-b"} {
		node, ok := l.Credential(id)
		if !ok || node.State != impl.CredentialStateRevoked {
			t.Fatalf("credential %q = %+v, want revoked", id, node)
		}
	}
	if unclosed := l.Unclosed("share-1"); len(unclosed) != 0 {
		t.Fatalf("unclosed after Revoke = %+v, want empty", unclosed)
	}
	if _, err := l.Derive("share-1", "share-1", "cred-c", impl.KindDownload, true, 0); !errors.Is(err, impl.ErrRootSealed) {
		t.Fatalf("derive after Revoke error = %v, want ErrRootSealed", err)
	}
}

func TestConvergenceKeepsRootSealed(t *testing.T) {
	l := newLineageBook()
	mustRegisterRoot(t, l, "share-1")
	token := mustDerive(t, l, "share-1", "share-1", "token-1", impl.KindToken, false, 10*time.Minute)
	if token.State != impl.CredentialStateAvailable {
		t.Fatalf("token state = %q, want %q", token.State, impl.CredentialStateAvailable)
	}

	report, err := l.Revoke("share-1")
	if err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if report.RootState != impl.RootStateSealed || report.Closed {
		t.Fatalf("report before convergence = %+v, want sealed and open", report)
	}
	node, ok := l.Credential("token-1")
	if !ok || node.State != impl.CredentialStatePending {
		t.Fatalf("token after Revoke = %+v, want pending", node)
	}
	if node.ConvergeAt != 10*time.Minute {
		t.Fatalf("token convergence deadline = %v, want 10m", node.ConvergeAt)
	}

	if err := l.Advance(5 * time.Minute); err != nil {
		t.Fatalf("Advance(5m) failed: %v", err)
	}
	report, err = l.CheckConvergence("share-1")
	if err != nil {
		t.Fatalf("CheckConvergence(5m) failed: %v", err)
	}
	if report.RootState != impl.RootStateSealed || report.Closed {
		t.Fatalf("report at 5m = %+v, want sealed and open", report)
	}

	if err := l.Advance(6 * time.Minute); err != nil {
		t.Fatalf("Advance(6m) failed: %v", err)
	}
	report, err = l.CheckConvergence("share-1")
	if err != nil {
		t.Fatalf("CheckConvergence(11m) failed: %v", err)
	}
	if report.RootState != impl.RootStateRevoked || !report.Closed {
		t.Fatalf("report at 11m = %+v, want revoked and closed", report)
	}
	node, ok = l.Credential("token-1")
	if !ok || node.State != impl.CredentialStateConverged {
		t.Fatalf("token at 11m = %+v, want converged", node)
	}
}

func TestPendingLayerDoesNotBlockDeeper(t *testing.T) {
	l := newLineageBook()
	mustRegisterRoot(t, l, "share-1")
	mustDerive(t, l, "share-1", "share-1", "token-1", impl.KindToken, false, 10*time.Minute)
	mustDerive(t, l, "share-1", "token-1", "cred-child", impl.KindDownload, true, 0)
	mustSealRoot(t, l, "share-1")

	first := mustRevokeLayer(t, l, "share-1")
	if first.Depth != 1 || len(first.Revoked) != 0 || !sameIDs(first.Pending, []string{"token-1"}) {
		t.Fatalf("first layer = %+v, want depth 1 pending token only", first)
	}
	second := mustRevokeLayer(t, l, "share-1")
	if second.Depth != 2 || !sameIDs(second.Revoked, []string{"cred-child"}) {
		t.Fatalf("second layer = %+v, want depth 2 with cred-child", second)
	}
	unclosed := l.Unclosed("share-1")
	if len(unclosed) != 1 || unclosed[0].CredentialID != "token-1" {
		t.Fatalf("unclosed = %+v, want token-1 only", unclosed)
	}
	if report, ok := l.LineageState("share-1"); !ok || report.RootState != impl.RootStateSealed {
		t.Fatalf("lineage state = %+v, want sealed", report)
	}
}

func TestUnclosedReporting(t *testing.T) {
	l := newLineageBook()
	mustRegisterRoot(t, l, "share-1")
	mustDerive(t, l, "share-1", "share-1", "cred-a", impl.KindDownload, true, 0)
	mustDerive(t, l, "share-1", "share-1", "token-1", impl.KindToken, false, time.Hour)
	mustSealRoot(t, l, "share-1")
	mustRevokeLayer(t, l, "share-1")

	unclosed := l.Unclosed("share-1")
	if len(unclosed) != 1 || unclosed[0].CredentialID != "token-1" {
		t.Fatalf("unclosed = %+v, want [token-1]", unclosed)
	}
	report, ok := l.LineageState("share-1")
	if !ok {
		t.Fatal("lineage state missing")
	}
	if report.Closed {
		t.Fatal("lineage reported closed while token is pending")
	}
	if !sameIDs(report.Pending, []string{"token-1"}) {
		t.Fatalf("pending = %v, want [token-1]", report.Pending)
	}
	if !sameIDs(report.Revoked, []string{"cred-a"}) {
		t.Fatalf("revoked = %v, want [cred-a]", report.Revoked)
	}
}

func TestLineageOrder(t *testing.T) {
	l := newLineageBook()
	mustRegisterRoot(t, l, "share-1")
	mustDerive(t, l, "share-1", "share-1", "cred-b", impl.KindPreview, true, 0)
	mustDerive(t, l, "share-1", "share-1", "cred-a", impl.KindDownload, true, 0)
	mustDerive(t, l, "share-1", "cred-a", "cred-c", impl.KindDownload, true, 0)

	nodes := l.Lineage("share-1")
	if len(nodes) != 4 {
		t.Fatalf("lineage size = %d, want 4", len(nodes))
	}
	if nodes[0].Depth != 0 || nodes[0].RootID != "share-1" {
		t.Fatalf("first node = %+v, want the root", nodes[0])
	}
	if nodes[1].CredentialID != "cred-a" || nodes[2].CredentialID != "cred-b" {
		t.Fatalf("depth 1 order = [%s %s], want [cred-a cred-b]", nodes[1].CredentialID, nodes[2].CredentialID)
	}
	if nodes[3].CredentialID != "cred-c" || nodes[3].Depth != 2 {
		t.Fatalf("last node = %+v, want cred-c at depth 2", nodes[3])
	}
}

func TestRevokeLayerRequiresSealed(t *testing.T) {
	l := newLineageBook()
	mustRegisterRoot(t, l, "share-1")
	mustDerive(t, l, "share-1", "share-1", "cred-1", impl.KindDownload, true, 0)

	if _, err := l.RevokeLayer("share-1"); !errors.Is(err, impl.ErrLayerNotReady) {
		t.Fatalf("layer before seal error = %v, want ErrLayerNotReady", err)
	}
	if _, err := l.SealRoot("share-missing"); !errors.Is(err, impl.ErrRootNotFound) {
		t.Fatalf("seal unknown root error = %v, want ErrRootNotFound", err)
	}
}

func TestMultipleRootsIsolated(t *testing.T) {
	l := newLineageBook()
	mustRegisterRoot(t, l, "share-1")
	mustRegisterRoot(t, l, "share-2")
	mustDerive(t, l, "share-1", "share-1", "cred-1", impl.KindDownload, true, 0)
	mustSealRoot(t, l, "share-1")

	if _, err := l.Derive("share-1", "share-1", "cred-2", impl.KindDownload, true, 0); !errors.Is(err, impl.ErrRootSealed) {
		t.Fatalf("sealed root derive error = %v, want ErrRootSealed", err)
	}
	node := mustDerive(t, l, "share-2", "share-2", "cred-3", impl.KindPreview, true, 0)
	if node.RootID != "share-2" || node.State != impl.CredentialStateAvailable {
		t.Fatalf("second root node = %+v, want available under share-2", node)
	}
}

func TestSnapshotRestoreAndBadData(t *testing.T) {
	cfg := impl.LineageConfig{MaxDepth: 5, MaxCredentials: 50}
	l := impl.NewShareRevocationLineage(cfg)
	mustRegisterRoot(t, l, "share-1")
	mustDerive(t, l, "share-1", "share-1", "cred-a", impl.KindDownload, true, 0)
	mustDerive(t, l, "share-1", "share-1", "token-1", impl.KindToken, false, 10*time.Minute)
	if _, err := l.Revoke("share-1"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}

	payload, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("snapshot payload is empty")
	}
	restored := impl.NewShareRevocationLineage(cfg)
	if err := restored.Restore(payload); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	report, ok := restored.LineageState("share-1")
	if !ok || report.RootState != impl.RootStateSealed || report.Closed {
		t.Fatalf("restored lineage = %+v, want sealed and open", report)
	}
	node, ok := restored.Credential("token-1")
	if !ok || node.State != impl.CredentialStatePending || node.ConvergeAt != 10*time.Minute {
		t.Fatalf("restored token = %+v, want pending at 10m", node)
	}
	if _, err := restored.Derive("share-1", "share-1", "cred-new", impl.KindDownload, true, 0); !errors.Is(err, impl.ErrRootSealed) {
		t.Fatalf("derive after Restore error = %v, want ErrRootSealed", err)
	}
	if err := restored.Advance(11 * time.Minute); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	report, err = restored.CheckConvergence("share-1")
	if err != nil {
		t.Fatalf("CheckConvergence failed: %v", err)
	}
	if !report.Closed || report.RootState != impl.RootStateRevoked {
		t.Fatalf("converged report = %+v, want revoked and closed", report)
	}

	if err := restored.Restore([]byte("broken-lineage-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := restored.Credential("token-1"); !ok {
		t.Fatal("credential lost after rejected Restore")
	}
}
