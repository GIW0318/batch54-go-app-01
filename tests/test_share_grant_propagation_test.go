package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch54-go-app-share-10"
)

var shareBaseTime = time.Date(2026, 9, 8, 14, 0, 0, 0, time.UTC)

func newShareModule(maxCollaborators int) *impl.ShareGrantPropagation {
	return impl.NewShareGrantPropagation(impl.ShareConfig{
		MaxCollaborators:   maxCollaborators,
		MaxPendingUpgrades: 1,
	})
}

func newDefaultShareModule() *impl.ShareGrantPropagation {
	return newShareModule(500)
}

func mustAddCollaborator(t *testing.T, module *impl.ShareGrantPropagation, resourceID, collaboratorID, level string) impl.GrantView {
	t.Helper()
	view, err := module.AddCollaborator(resourceID, collaboratorID, level)
	if err != nil {
		t.Fatalf("AddCollaborator(%q, %q, %q) failed: %v", resourceID, collaboratorID, level, err)
	}
	return view
}

func mustSetBody(t *testing.T, module *impl.ShareGrantPropagation, resourceID, body string) {
	t.Helper()
	if err := module.SetResourceBody(resourceID, body); err != nil {
		t.Fatalf("SetResourceBody(%q) failed: %v", resourceID, err)
	}
}

func mustRequestUpgrade(t *testing.T, module *impl.ShareGrantPropagation, resourceID, collaboratorID, level string) impl.GrantChange {
	t.Helper()
	change, err := module.RequestUpgrade(resourceID, collaboratorID, level, "admin")
	if err != nil {
		t.Fatalf("RequestUpgrade(%q, %q, %q) failed: %v", resourceID, collaboratorID, level, err)
	}
	return change
}

func mustValidateWrite(t *testing.T, module *impl.ShareGrantPropagation, resourceID, collaboratorID, sessionID, body string) impl.WriteDecision {
	t.Helper()
	decision, err := module.ValidateWrite(resourceID, collaboratorID, sessionID, body)
	if err != nil {
		t.Fatalf("ValidateWrite(%q, %q) failed: %v", resourceID, collaboratorID, err)
	}
	return decision
}

func TestAddCollaboratorInitialView(t *testing.T) {
	module := newDefaultShareModule()
	module.SetNow(shareBaseTime)

	view := mustAddCollaborator(t, module, "doc-1", "user-1", impl.GrantLevelEdit)
	if view.Level != impl.GrantLevelEdit {
		t.Fatalf("initial level = %q, want %q", view.Level, impl.GrantLevelEdit)
	}
	if view.ViewVersion != 1 || view.RefreshState != impl.ViewStateConsistent {
		t.Fatalf("initial view = %+v, want version 1 consistent", view)
	}
	if _, err := module.AddCollaborator("doc-1", "user-1", impl.GrantLevelView); !errors.Is(err, impl.ErrCollaboratorExists) {
		t.Fatalf("duplicate collaborator error = %v, want ErrCollaboratorExists", err)
	}
	if _, err := module.AddCollaborator("doc-1", "user-2", "owner"); !errors.Is(err, impl.ErrInvalidLevel) {
		t.Fatalf("invalid level error = %v, want ErrInvalidLevel", err)
	}
	if _, err := module.AddCollaborator("", "user-3", impl.GrantLevelView); !errors.Is(err, impl.ErrInvalidCollaborator) {
		t.Fatalf("blank resource error = %v, want ErrInvalidCollaborator", err)
	}
	if got, ok := module.GrantFor("doc-1", "user-1"); !ok || got.Level != impl.GrantLevelEdit {
		t.Fatalf("GrantFor = %+v/%v, want edit", got, ok)
	}
}

func TestCollaboratorLimit(t *testing.T) {
	module := newShareModule(2)
	module.SetNow(shareBaseTime)
	mustAddCollaborator(t, module, "doc-1", "user-1", impl.GrantLevelView)
	mustAddCollaborator(t, module, "doc-1", "user-2", impl.GrantLevelComment)
	if _, err := module.AddCollaborator("doc-1", "user-3", impl.GrantLevelEdit); !errors.Is(err, impl.ErrCollaboratorLimit) {
		t.Fatalf("third collaborator error = %v, want ErrCollaboratorLimit", err)
	}
}

func TestSetLevelDowngradeImmediate(t *testing.T) {
	module := newDefaultShareModule()
	module.SetNow(shareBaseTime)
	mustAddCollaborator(t, module, "doc-1", "user-1", impl.GrantLevelManage)
	mustSetBody(t, module, "doc-1", "original")

	view, err := module.SetLevel("doc-1", "user-1", impl.GrantLevelEdit, "admin")
	if err != nil {
		t.Fatalf("SetLevel downgrade failed: %v", err)
	}
	if view.Level != impl.GrantLevelEdit || view.ViewVersion != 2 {
		t.Fatalf("downgraded view = %+v, want edit version 2", view)
	}
	if view.RefreshState != impl.ViewStatePendingRefresh {
		t.Fatalf("refresh state = %q, want %q", view.RefreshState, impl.ViewStatePendingRefresh)
	}
	changes := module.Changes("doc-1")
	if len(changes) != 1 {
		t.Fatalf("change count = %d, want 1", len(changes))
	}
	if changes[0].Kind != impl.GrantChangeDowngrade || changes[0].State != impl.GrantChangeApplied {
		t.Fatalf("change = %+v, want applied downgrade", changes[0])
	}
	if changes[0].FromLevel != impl.GrantLevelManage || changes[0].ToLevel != impl.GrantLevelEdit || changes[0].RequestedBy != "admin" {
		t.Fatalf("change fields = %+v, want manage->edit by admin", changes[0])
	}
	decision := mustValidateWrite(t, module, "doc-1", "user-1", "session-1", "edited")
	if !decision.Allowed || decision.Level != impl.GrantLevelEdit {
		t.Fatalf("write after downgrade = %+v, want allowed at edit", decision)
	}
}

func TestSetLevelUpgradeRequiresConfirmation(t *testing.T) {
	module := newDefaultShareModule()
	module.SetNow(shareBaseTime)
	mustAddCollaborator(t, module, "doc-1", "user-1", impl.GrantLevelView)

	if _, err := module.SetLevel("doc-1", "user-1", impl.GrantLevelEdit, "admin"); !errors.Is(err, impl.ErrConfirmationRequired) {
		t.Fatalf("direct upgrade error = %v, want ErrConfirmationRequired", err)
	}
	view, _ := module.GrantFor("doc-1", "user-1")
	if view.Level != impl.GrantLevelView || view.ViewVersion != 1 {
		t.Fatalf("view after rejected upgrade = %+v, want view version 1", view)
	}
}

func TestSetLevelValidation(t *testing.T) {
	module := newDefaultShareModule()
	module.SetNow(shareBaseTime)
	mustAddCollaborator(t, module, "doc-1", "user-1", impl.GrantLevelView)

	if _, err := module.SetLevel("missing", "user-1", impl.GrantLevelEdit, "admin"); !errors.Is(err, impl.ErrCollaboratorNotFound) {
		t.Fatalf("unknown resource error = %v, want ErrCollaboratorNotFound", err)
	}
	if _, err := module.SetLevel("doc-1", "missing", impl.GrantLevelEdit, "admin"); !errors.Is(err, impl.ErrCollaboratorNotFound) {
		t.Fatalf("unknown collaborator error = %v, want ErrCollaboratorNotFound", err)
	}
	if _, err := module.SetLevel("doc-1", "user-1", "owner", "admin"); !errors.Is(err, impl.ErrInvalidLevel) {
		t.Fatalf("invalid target level error = %v, want ErrInvalidLevel", err)
	}
	if _, err := module.Downgrade("doc-1", "user-1", impl.GrantLevelEdit, "admin"); !errors.Is(err, impl.ErrNotDowngrade) {
		t.Fatalf("downgrade to higher level error = %v, want ErrNotDowngrade", err)
	}
}

func TestRequestUpgradePendingState(t *testing.T) {
	module := newDefaultShareModule()
	module.SetNow(shareBaseTime)
	mustAddCollaborator(t, module, "doc-1", "user-1", impl.GrantLevelView)

	change := mustRequestUpgrade(t, module, "doc-1", "user-1", impl.GrantLevelEdit)
	if change.State != impl.GrantChangePending || change.Kind != impl.GrantChangeUpgrade {
		t.Fatalf("requested change = %+v, want pending upgrade", change)
	}
	if change.FromLevel != impl.GrantLevelView || change.ToLevel != impl.GrantLevelEdit || change.RequestedBy != "admin" {
		t.Fatalf("change fields = %+v, want view->edit by admin", change)
	}
	view, _ := module.GrantFor("doc-1", "user-1")
	if view.Level != impl.GrantLevelView || view.ViewVersion != 1 {
		t.Fatalf("view while pending = %+v, want unchanged view", view)
	}
	if _, err := module.RequestUpgrade("doc-1", "user-1", impl.GrantLevelEdit, "admin"); !errors.Is(err, impl.ErrPendingUpgradeExists) {
		t.Fatalf("second pending upgrade error = %v, want ErrPendingUpgradeExists", err)
	}
	if pending := module.PendingUpgrades("doc-1"); len(pending) != 1 || pending[0].ID != change.ID {
		t.Fatalf("pending upgrades = %+v, want one change %q", pending, change.ID)
	}
}

func TestConfirmUpgradeAppliesLevel(t *testing.T) {
	module := newDefaultShareModule()
	module.SetNow(shareBaseTime)
	mustAddCollaborator(t, module, "doc-1", "user-1", impl.GrantLevelView)
	change := mustRequestUpgrade(t, module, "doc-1", "user-1", impl.GrantLevelEdit)

	confirmed, err := module.ConfirmUpgrade(change.ID)
	if err != nil {
		t.Fatalf("ConfirmUpgrade failed: %v", err)
	}
	if confirmed.State != impl.GrantChangeApplied {
		t.Fatalf("confirmed state = %q, want %q", confirmed.State, impl.GrantChangeApplied)
	}
	if !confirmed.ConfirmedAt.Equal(shareBaseTime) {
		t.Fatalf("confirmed time = %v, want %v", confirmed.ConfirmedAt, shareBaseTime)
	}
	view, _ := module.GrantFor("doc-1", "user-1")
	if view.Level != impl.GrantLevelEdit || view.ViewVersion != 2 {
		t.Fatalf("view after confirm = %+v, want edit version 2", view)
	}
	if pending := module.PendingUpgrades("doc-1"); len(pending) != 0 {
		t.Fatalf("pending after confirm = %d, want 0", len(pending))
	}
	if decision := mustValidateWrite(t, module, "doc-1", "user-1", "new-session", "text"); !decision.Allowed {
		t.Fatalf("write after confirm = %+v, want allowed", decision)
	}
	if _, err := module.ConfirmUpgrade(change.ID); !errors.Is(err, impl.ErrChangeState) {
		t.Fatalf("repeat confirm error = %v, want ErrChangeState", err)
	}
}

func TestRejectUpgradeKeepsLevel(t *testing.T) {
	module := newDefaultShareModule()
	module.SetNow(shareBaseTime)
	mustAddCollaborator(t, module, "doc-1", "user-1", impl.GrantLevelView)
	change := mustRequestUpgrade(t, module, "doc-1", "user-1", impl.GrantLevelComment)

	rejected, err := module.RejectUpgrade(change.ID)
	if err != nil {
		t.Fatalf("RejectUpgrade failed: %v", err)
	}
	if rejected.State != impl.GrantChangeRejected {
		t.Fatalf("rejected state = %q, want %q", rejected.State, impl.GrantChangeRejected)
	}
	if !rejected.RejectedAt.Equal(shareBaseTime) {
		t.Fatalf("rejected time = %v, want %v", rejected.RejectedAt, shareBaseTime)
	}
	view, _ := module.GrantFor("doc-1", "user-1")
	if view.Level != impl.GrantLevelView || view.ViewVersion != 1 {
		t.Fatalf("view after reject = %+v, want unchanged view", view)
	}
	if _, err := module.ConfirmUpgrade(change.ID); !errors.Is(err, impl.ErrChangeState) {
		t.Fatalf("confirm rejected change error = %v, want ErrChangeState", err)
	}
	if decision := mustValidateWrite(t, module, "doc-1", "user-1", "session-1", "text"); decision.Allowed {
		t.Fatalf("write after reject = %+v, want denied", decision)
	}
}

func TestPendingUpgradeDoesNotGrantWrite(t *testing.T) {
	module := newDefaultShareModule()
	module.SetNow(shareBaseTime)
	mustAddCollaborator(t, module, "doc-1", "user-1", impl.GrantLevelView)
	mustSetBody(t, module, "doc-1", "base body")
	mustRequestUpgrade(t, module, "doc-1", "user-1", impl.GrantLevelEdit)

	decision := mustValidateWrite(t, module, "doc-1", "user-1", "session-pending", "draft text")
	if decision.Allowed || decision.Level != impl.GrantLevelView {
		t.Fatalf("write while pending = %+v, want denied at view", decision)
	}
	if decision.ConflictCopyID == "" {
		t.Fatal("denied write produced no conflict copy id")
	}
	copies := module.ConflictCopies("doc-1")
	if len(copies) != 1 || copies[0].Body != "draft text" || copies[0].SessionID != "session-pending" {
		t.Fatalf("conflict copies = %+v, want one draft copy", copies)
	}
	body, err := module.ResourceBody("doc-1")
	if err != nil || body != "base body" {
		t.Fatalf("body after denied write = %q/%v, want base body", body, err)
	}
}

func TestDowngradeDeniesOldSessionWrite(t *testing.T) {
	module := newDefaultShareModule()
	module.SetNow(shareBaseTime)
	mustAddCollaborator(t, module, "doc-1", "user-1", impl.GrantLevelEdit)
	mustSetBody(t, module, "doc-1", "original body")
	if _, err := module.Downgrade("doc-1", "user-1", impl.GrantLevelView, "admin"); err != nil {
		t.Fatalf("Downgrade failed: %v", err)
	}

	decision := mustValidateWrite(t, module, "doc-1", "user-1", "old-session", "stale draft")
	if decision.Allowed || decision.Level != impl.GrantLevelView {
		t.Fatalf("old session write = %+v, want denied at view", decision)
	}
	copies := module.ConflictCopies("doc-1")
	if len(copies) != 1 {
		t.Fatalf("conflict copy count = %d, want 1", len(copies))
	}
	if copies[0].Body != "stale draft" || copies[0].SessionID != "old-session" {
		t.Fatalf("conflict copy = %+v, want stale draft from old-session", copies[0])
	}
	body, err := module.ResourceBody("doc-1")
	if err != nil || body != "original body" {
		t.Fatalf("body after denied write = %q/%v, want original", body, err)
	}
}

func TestCommentLevelCannotWrite(t *testing.T) {
	module := newDefaultShareModule()
	module.SetNow(shareBaseTime)
	mustAddCollaborator(t, module, "doc-1", "user-1", impl.GrantLevelComment)

	decision := mustValidateWrite(t, module, "doc-1", "user-1", "session-comment", "comment text")
	if decision.Allowed || decision.Level != impl.GrantLevelComment {
		t.Fatalf("comment write = %+v, want denied at comment", decision)
	}
	if decision.ConflictCopyID == "" {
		t.Fatal("comment denied write produced no conflict copy id")
	}
	if len(module.ConflictCopies("doc-1")) != 1 {
		t.Fatalf("conflict copy count = %d, want 1", len(module.ConflictCopies("doc-1")))
	}
}

func TestDowngradeOnlyAffectsTarget(t *testing.T) {
	module := newDefaultShareModule()
	module.SetNow(shareBaseTime)
	mustAddCollaborator(t, module, "doc-1", "user-1", impl.GrantLevelEdit)
	mustAddCollaborator(t, module, "doc-1", "user-2", impl.GrantLevelEdit)
	mustSetBody(t, module, "doc-1", "body")

	if _, err := module.Downgrade("doc-1", "user-1", impl.GrantLevelView, "admin"); err != nil {
		t.Fatalf("Downgrade failed: %v", err)
	}
	other, _ := module.GrantFor("doc-1", "user-2")
	if other.Level != impl.GrantLevelEdit || other.ViewVersion != 1 {
		t.Fatalf("other collaborator view = %+v, want edit version 1", other)
	}
	decision := mustValidateWrite(t, module, "doc-1", "user-2", "session-2", "other edit")
	if !decision.Allowed || decision.Level != impl.GrantLevelEdit {
		t.Fatalf("other collaborator write = %+v, want allowed", decision)
	}
	denied := mustValidateWrite(t, module, "doc-1", "user-1", "session-1", "target edit")
	if denied.Allowed {
		t.Fatalf("target collaborator write = %+v, want denied", denied)
	}
}

func TestWriteAllowedAtEditAndManage(t *testing.T) {
	module := newDefaultShareModule()
	module.SetNow(shareBaseTime)
	mustAddCollaborator(t, module, "doc-1", "editor", impl.GrantLevelEdit)
	mustAddCollaborator(t, module, "doc-1", "manager", impl.GrantLevelManage)

	editor := mustValidateWrite(t, module, "doc-1", "editor", "session-editor", "edit body")
	if !editor.Allowed || editor.Level != impl.GrantLevelEdit {
		t.Fatalf("editor decision = %+v, want allowed at edit", editor)
	}
	manager := mustValidateWrite(t, module, "doc-1", "manager", "session-manager", "manage body")
	if !manager.Allowed || manager.Level != impl.GrantLevelManage {
		t.Fatalf("manager decision = %+v, want allowed at manage", manager)
	}
	if len(module.ConflictCopies("doc-1")) != 0 {
		t.Fatalf("conflict copies = %d, want 0", len(module.ConflictCopies("doc-1")))
	}
}

func TestSnapshotRestoreGrantState(t *testing.T) {
	module := newDefaultShareModule()
	module.SetNow(shareBaseTime)
	mustAddCollaborator(t, module, "doc-1", "user-1", impl.GrantLevelEdit)
	mustAddCollaborator(t, module, "doc-1", "user-2", impl.GrantLevelManage)
	mustSetBody(t, module, "doc-1", "shared body")
	if _, err := module.Downgrade("doc-1", "user-1", impl.GrantLevelView, "admin"); err != nil {
		t.Fatalf("Downgrade failed: %v", err)
	}
	mustRequestUpgrade(t, module, "doc-1", "user-1", impl.GrantLevelEdit)
	mustValidateWrite(t, module, "doc-1", "user-1", "session-1", "saved draft")

	data, err := module.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newDefaultShareModule()
	restored.SetNow(shareBaseTime.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	view, ok := restored.GrantFor("doc-1", "user-1")
	if !ok || view.Level != impl.GrantLevelView || view.ViewVersion != 2 {
		t.Fatalf("restored user-1 = %+v, want view version 2", view)
	}
	body, err := restored.ResourceBody("doc-1")
	if err != nil || body != "shared body" {
		t.Fatalf("restored body = %q/%v, want shared body", body, err)
	}
	if pending := restored.PendingUpgrades("doc-1"); len(pending) != 1 {
		t.Fatalf("restored pending = %d, want 1", len(pending))
	}
	copies := restored.ConflictCopies("doc-1")
	if len(copies) != 1 || copies[0].Body != "saved draft" {
		t.Fatalf("restored copies = %+v, want one saved draft", copies)
	}
	if err := restored.Restore([]byte(`{"resources":[{"id":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if view, ok := restored.GrantFor("doc-1", "user-1"); !ok || view.Level != impl.GrantLevelView {
		t.Fatalf("grant after malformed restore = %+v, want view", view)
	}
}

func TestConcurrentConfirmUpgradeOnlyOnce(t *testing.T) {
	module := newDefaultShareModule()
	module.SetNow(shareBaseTime)
	mustAddCollaborator(t, module, "doc-1", "user-1", impl.GrantLevelView)
	change := mustRequestUpgrade(t, module, "doc-1", "user-1", impl.GrantLevelEdit)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, errs[idx] = module.ConfirmUpgrade(change.ID)
		}(i)
	}
	wg.Wait()

	success := 0
	for _, err := range errs {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("successful confirms = %d, want 1 (errors %v)", success, errs)
	}
	view, _ := module.GrantFor("doc-1", "user-1")
	if view.Level != impl.GrantLevelEdit {
		t.Fatalf("level after concurrent confirm = %q, want edit", view.Level)
	}
	if pending := module.PendingUpgrades("doc-1"); len(pending) != 0 {
		t.Fatalf("pending after confirm = %d, want 0", len(pending))
	}
}
