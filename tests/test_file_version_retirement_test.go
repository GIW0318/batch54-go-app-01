package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-file-04"
)

var retirementBaseTime = time.Date(2026, 6, 15, 14, 0, 0, 0, time.UTC)

func newRetirement() *impl.FileVersionRetirement {
	return impl.NewFileVersionRetirement(impl.RetirementConfig{
		GracePeriod: time.Hour,
		MaxSessions: 10,
	})
}

func mustRegisterVersion(t *testing.T, reg *impl.FileVersionRetirement, versionID string) impl.VersionRecord {
	t.Helper()
	version, err := reg.RegisterVersion(versionID)
	if err != nil {
		t.Fatalf("RegisterVersion(%q) failed: %v", versionID, err)
	}
	return version
}

func mustOpenSession(t *testing.T, reg *impl.FileVersionRetirement, versionID, recipientID string) impl.DownloadSession {
	t.Helper()
	session, err := reg.OpenSession(versionID, recipientID)
	if err != nil {
		t.Fatalf("OpenSession(%q,%q) failed: %v", versionID, recipientID, err)
	}
	return session
}

func sessionByID(t *testing.T, reg *impl.FileVersionRetirement, versionID, sessionID string) impl.DownloadSession {
	t.Helper()
	for _, session := range reg.Sessions(versionID) {
		if session.SessionID == sessionID {
			return session
		}
	}
	t.Fatalf("session %q not present for version %q", sessionID, versionID)
	return impl.DownloadSession{}
}

func TestRegisterVersionStartsActive(t *testing.T) {
	reg := newRetirement()
	reg.SetNow(retirementBaseTime)

	version := mustRegisterVersion(t, reg, "version-a")
	if version.State != impl.VersionActive {
		t.Fatalf("version state = %q, want active", version.State)
	}
	if !version.RegisteredAt.Equal(retirementBaseTime) {
		t.Fatalf("registered at = %v, want %v", version.RegisteredAt, retirementBaseTime)
	}
	if _, err := reg.RegisterVersion("version-a"); !errors.Is(err, impl.ErrVersionExists) {
		t.Fatalf("duplicate version error = %v, want ErrVersionExists", err)
	}
	if _, err := reg.RegisterVersion("  "); !errors.Is(err, impl.ErrInvalidVersionID) {
		t.Fatalf("blank version error = %v, want ErrInvalidVersionID", err)
	}
}

func TestOpenSessionOnActiveVersion(t *testing.T) {
	reg := newRetirement()
	reg.SetNow(retirementBaseTime)
	mustRegisterVersion(t, reg, "version-a")

	session := mustOpenSession(t, reg, "version-a", "recipient-1")
	if session.State != impl.SessionStateOpen || session.Bytes != 0 {
		t.Fatalf("session = %q/%d, want open/0", session.State, session.Bytes)
	}
	if session.VersionID != "version-a" || session.RecipientID != "recipient-1" {
		t.Fatalf("session identity = %q/%q", session.VersionID, session.RecipientID)
	}
	if !session.OpenedAt.Equal(retirementBaseTime) {
		t.Fatalf("opened at = %v, want %v", session.OpenedAt, retirementBaseTime)
	}
	list := reg.Sessions("version-a")
	if len(list) != 1 || list[0].SessionID != session.SessionID {
		t.Fatalf("sessions = %+v, want one session", list)
	}
	if _, err := reg.OpenSession("version-a", "   "); !errors.Is(err, impl.ErrInvalidRecipientID) {
		t.Fatalf("blank recipient error = %v, want ErrInvalidRecipientID", err)
	}
	if _, err := reg.OpenSession("missing", "recipient-1"); !errors.Is(err, impl.ErrVersionNotFound) {
		t.Fatalf("unknown version error = %v, want ErrVersionNotFound", err)
	}
}

func TestRetireHighSensitivityCutsOpenSessions(t *testing.T) {
	reg := newRetirement()
	reg.SetNow(retirementBaseTime)
	mustRegisterVersion(t, reg, "version-a")
	first := mustOpenSession(t, reg, "version-a", "recipient-1")
	mustOpenSession(t, reg, "version-a", "recipient-2")
	if _, err := reg.ReportProgress(first.SessionID, 40); err != nil {
		t.Fatalf("ReportProgress failed: %v", err)
	}

	observedAt := retirementBaseTime.Add(10 * time.Minute)
	reg.SetNow(observedAt)
	retirement, err := reg.RetireVersion("version-a", impl.SensitivityHigh)
	if err != nil {
		t.Fatalf("RetireVersion failed: %v", err)
	}
	if retirement.State != impl.VersionRetired || retirement.CutSessions != 2 {
		t.Fatalf("retirement = %+v, want retired cutting 2", retirement)
	}
	if !retirement.RetiredAt.Equal(observedAt) {
		t.Fatalf("retired at = %v, want %v", retirement.RetiredAt, observedAt)
	}
	for _, session := range reg.Sessions("version-a") {
		if session.State != impl.SessionStateCut || !session.Partial {
			t.Fatalf("session after high retire = %+v, want cut partial", session)
		}
	}
	cut := sessionByID(t, reg, "version-a", first.SessionID)
	if cut.Bytes != 40 {
		t.Fatalf("cut session bytes = %d, want 40", cut.Bytes)
	}
	if _, err := reg.OpenSession("version-a", "recipient-3"); !errors.Is(err, impl.ErrVersionRetired) {
		t.Fatalf("new session after retire error = %v, want ErrVersionRetired", err)
	}
}

func TestRetireNormalStartsGrace(t *testing.T) {
	reg := newRetirement()
	reg.SetNow(retirementBaseTime)
	mustRegisterVersion(t, reg, "version-a")
	session := mustOpenSession(t, reg, "version-a", "recipient-1")

	retirement, err := reg.RetireVersion("version-a", impl.SensitivityNormal)
	if err != nil {
		t.Fatalf("RetireVersion failed: %v", err)
	}
	if retirement.State != impl.VersionRetiring || retirement.CutSessions != 0 {
		t.Fatalf("retirement = %+v, want retiring with no cuts", retirement)
	}
	if !retirement.GraceDeadline.Equal(retirementBaseTime.Add(time.Hour)) {
		t.Fatalf("grace deadline = %v, want %v", retirement.GraceDeadline, retirementBaseTime.Add(time.Hour))
	}
	stored, ok := reg.RetirementState("version-a")
	if !ok || stored.State != impl.VersionRetiring {
		t.Fatalf("stored retirement = %+v/%v, want retiring", stored, ok)
	}
	open := sessionByID(t, reg, "version-a", session.SessionID)
	if open.State != impl.SessionStateOpen {
		t.Fatalf("session during grace = %q, want open", open.State)
	}
	if _, err := reg.OpenSession("version-a", "recipient-2"); !errors.Is(err, impl.ErrVersionRetired) {
		t.Fatalf("new session during grace error = %v, want ErrVersionRetired", err)
	}
}

func TestDuplicateRetireReturnsSameCase(t *testing.T) {
	reg := newRetirement()
	reg.SetNow(retirementBaseTime)
	mustRegisterVersion(t, reg, "version-a")
	first, err := reg.RetireVersion("version-a", impl.SensitivityHigh)
	if err != nil {
		t.Fatalf("first RetireVersion failed: %v", err)
	}

	reg.SetNow(retirementBaseTime.Add(30 * time.Minute))
	second, err := reg.RetireVersion("version-a", impl.SensitivityHigh)
	if err != nil {
		t.Fatalf("duplicate RetireVersion failed: %v", err)
	}
	if second.State != first.State || second.CutSessions != first.CutSessions {
		t.Fatalf("duplicate retirement = %+v, want %+v", second, first)
	}
	if !second.RetiredAt.Equal(first.RetiredAt) {
		t.Fatalf("duplicate retired at = %v, want %v", second.RetiredAt, first.RetiredAt)
	}
	mustRegisterVersion(t, reg, "version-b")
	if _, err := reg.RetireVersion("version-b", "secret"); !errors.Is(err, impl.ErrInvalidSensitivity) {
		t.Fatalf("invalid sensitivity error = %v, want ErrInvalidSensitivity", err)
	}
	if _, err := reg.RetireVersion("missing", impl.SensitivityNormal); !errors.Is(err, impl.ErrVersionNotFound) {
		t.Fatalf("unknown retire error = %v, want ErrVersionNotFound", err)
	}
}

func TestReportProgressMonotonic(t *testing.T) {
	reg := newRetirement()
	reg.SetNow(retirementBaseTime)
	mustRegisterVersion(t, reg, "version-a")
	session := mustOpenSession(t, reg, "version-a", "recipient-1")

	updated, err := reg.ReportProgress(session.SessionID, 100)
	if err != nil {
		t.Fatalf("ReportProgress(100) failed: %v", err)
	}
	if updated.Bytes != 100 || updated.State != impl.SessionStateOpen {
		t.Fatalf("progress = %d/%q, want 100/open", updated.Bytes, updated.State)
	}
	if _, err := reg.ReportProgress(session.SessionID, 50); !errors.Is(err, impl.ErrProgressRegression) {
		t.Fatalf("regression error = %v, want ErrProgressRegression", err)
	}
	if _, err := reg.ReportProgress(session.SessionID, -1); !errors.Is(err, impl.ErrInvalidProgress) {
		t.Fatalf("negative progress error = %v, want ErrInvalidProgress", err)
	}
	again, err := reg.ReportProgress(session.SessionID, 100)
	if err != nil {
		t.Fatalf("equal progress failed: %v", err)
	}
	if again.Bytes != 100 {
		t.Fatalf("equal progress bytes = %d, want 100", again.Bytes)
	}
}

func TestReportProgressAfterTerminalRejected(t *testing.T) {
	reg := newRetirement()
	reg.SetNow(retirementBaseTime)
	mustRegisterVersion(t, reg, "version-a")
	completed := mustOpenSession(t, reg, "version-a", "recipient-1")
	cut := mustOpenSession(t, reg, "version-a", "recipient-2")
	if _, err := reg.ReportProgress(completed.SessionID, 10); err != nil {
		t.Fatalf("ReportProgress failed: %v", err)
	}
	if _, err := reg.CompleteSession(completed.SessionID); err != nil {
		t.Fatalf("CompleteSession failed: %v", err)
	}
	if _, err := reg.CutSession(cut.SessionID, "operator"); err != nil {
		t.Fatalf("CutSession failed: %v", err)
	}

	if _, err := reg.ReportProgress(completed.SessionID, 20); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("progress on completed error = %v, want ErrSessionClosed", err)
	}
	if _, err := reg.ReportProgress(cut.SessionID, 20); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("progress on cut error = %v, want ErrSessionClosed", err)
	}
}

func TestCompleteSessionOnce(t *testing.T) {
	reg := newRetirement()
	reg.SetNow(retirementBaseTime)
	mustRegisterVersion(t, reg, "version-a")
	session := mustOpenSession(t, reg, "version-a", "recipient-1")
	if _, err := reg.ReportProgress(session.SessionID, 500); err != nil {
		t.Fatalf("ReportProgress failed: %v", err)
	}

	completedAt := retirementBaseTime.Add(5 * time.Minute)
	reg.SetNow(completedAt)
	completed, err := reg.CompleteSession(session.SessionID)
	if err != nil {
		t.Fatalf("CompleteSession failed: %v", err)
	}
	if completed.State != impl.SessionStateCompleted || completed.Bytes != 500 || completed.Partial {
		t.Fatalf("completed session = %+v, want completed 500 non-partial", completed)
	}
	if !completed.ClosedAt.Equal(completedAt) {
		t.Fatalf("closed at = %v, want %v", completed.ClosedAt, completedAt)
	}
	if _, err := reg.CompleteSession(session.SessionID); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("duplicate complete error = %v, want ErrSessionClosed", err)
	}
	if _, err := reg.CutSession(session.SessionID, "late"); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("cut after complete error = %v, want ErrSessionClosed", err)
	}
}

func TestCutSessionKeepsBytes(t *testing.T) {
	reg := newRetirement()
	reg.SetNow(retirementBaseTime)
	mustRegisterVersion(t, reg, "version-a")
	session := mustOpenSession(t, reg, "version-a", "recipient-1")
	if _, err := reg.ReportProgress(session.SessionID, 120); err != nil {
		t.Fatalf("ReportProgress failed: %v", err)
	}

	cut, err := reg.CutSession(session.SessionID, "policy-hold")
	if err != nil {
		t.Fatalf("CutSession failed: %v", err)
	}
	if cut.State != impl.SessionStateCut || cut.Bytes != 120 || !cut.Partial {
		t.Fatalf("cut session = %+v, want cut 120 partial", cut)
	}
	if cut.Reason != "policy-hold" {
		t.Fatalf("cut reason = %q, want policy-hold", cut.Reason)
	}
	if _, err := reg.ReportProgress(session.SessionID, 200); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("progress after cut error = %v, want ErrSessionClosed", err)
	}
	if _, err := reg.CompleteSession(session.SessionID); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("complete after cut error = %v, want ErrSessionClosed", err)
	}
	stored := sessionByID(t, reg, "version-a", session.SessionID)
	if stored.State != impl.SessionStateCut {
		t.Fatalf("stored state = %q, want cut", stored.State)
	}
}

func TestSweepExpiredCutsOpenSessions(t *testing.T) {
	reg := newRetirement()
	reg.SetNow(retirementBaseTime)
	mustRegisterVersion(t, reg, "version-a")
	first := mustOpenSession(t, reg, "version-a", "recipient-1")
	second := mustOpenSession(t, reg, "version-a", "recipient-2")
	if _, err := reg.ReportProgress(first.SessionID, 30); err != nil {
		t.Fatalf("ReportProgress failed: %v", err)
	}
	if _, err := reg.RetireVersion("version-a", impl.SensitivityNormal); err != nil {
		t.Fatalf("RetireVersion failed: %v", err)
	}
	if _, err := reg.ReportProgress(second.SessionID, 5); err != nil {
		t.Fatalf("ReportProgress during grace failed: %v", err)
	}

	sweptAt := retirementBaseTime.Add(time.Hour + time.Minute)
	reg.SetNow(sweptAt)
	count, err := reg.SweepExpired(sweptAt)
	if err != nil {
		t.Fatalf("SweepExpired failed: %v", err)
	}
	if count != 2 {
		t.Fatalf("swept count = %d, want 2", count)
	}
	retirement, ok := reg.RetirementState("version-a")
	if !ok || retirement.State != impl.VersionRetired {
		t.Fatalf("retirement after sweep = %+v/%v, want retired", retirement, ok)
	}
	for _, session := range reg.Sessions("version-a") {
		if session.State != impl.SessionStateCut {
			t.Fatalf("session after sweep = %+v, want cut", session)
		}
	}
	if _, err := reg.OpenSession("version-a", "recipient-3"); !errors.Is(err, impl.ErrVersionRetired) {
		t.Fatalf("new session after sweep error = %v, want ErrVersionRetired", err)
	}
}

func TestCompleteAfterGraceRejected(t *testing.T) {
	reg := newRetirement()
	reg.SetNow(retirementBaseTime)
	mustRegisterVersion(t, reg, "version-a")
	session := mustOpenSession(t, reg, "version-a", "recipient-1")
	if _, err := reg.RetireVersion("version-a", impl.SensitivityNormal); err != nil {
		t.Fatalf("RetireVersion failed: %v", err)
	}

	reg.SetNow(retirementBaseTime.Add(time.Hour + time.Minute))
	if _, err := reg.CompleteSession(session.SessionID); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("late complete error = %v, want ErrSessionClosed", err)
	}
	stored := sessionByID(t, reg, "version-a", session.SessionID)
	if stored.State == impl.SessionStateCompleted {
		t.Fatalf("late completion produced state %q", stored.State)
	}
}

func TestRegisterResidualForCompletedSession(t *testing.T) {
	reg := newRetirement()
	reg.SetNow(retirementBaseTime)
	mustRegisterVersion(t, reg, "version-a")
	completed := mustOpenSession(t, reg, "version-a", "recipient-1")
	cut := mustOpenSession(t, reg, "version-a", "recipient-2")
	if _, err := reg.ReportProgress(completed.SessionID, 300); err != nil {
		t.Fatalf("ReportProgress failed: %v", err)
	}
	if _, err := reg.CompleteSession(completed.SessionID); err != nil {
		t.Fatalf("CompleteSession failed: %v", err)
	}
	if _, err := reg.CutSession(cut.SessionID, "operator"); err != nil {
		t.Fatalf("CutSession failed: %v", err)
	}

	residual, err := reg.RegisterResidual(completed.SessionID)
	if err != nil {
		t.Fatalf("RegisterResidual failed: %v", err)
	}
	if residual.State != impl.ResidualStateRecorded || residual.Bytes != 300 || residual.RecipientID != "recipient-1" {
		t.Fatalf("residual = %+v, want recorded 300 recipient-1", residual)
	}
	again, err := reg.RegisterResidual(completed.SessionID)
	if err != nil {
		t.Fatalf("duplicate RegisterResidual failed: %v", err)
	}
	if again.ResidualID != residual.ResidualID {
		t.Fatalf("duplicate residual id = %q, want %q", again.ResidualID, residual.ResidualID)
	}
	if _, err := reg.RegisterResidual(cut.SessionID); !errors.Is(err, impl.ErrSessionNotCompleted) {
		t.Fatalf("cut residual error = %v, want ErrSessionNotCompleted", err)
	}
	copies := reg.Residuals("version-a")
	if len(copies) != 1 || copies[0].ResidualID != residual.ResidualID {
		t.Fatalf("residual list = %+v, want one copy", copies)
	}
}

func TestResidualNotificationSeparatedFromCopy(t *testing.T) {
	reg := newRetirement()
	reg.SetNow(retirementBaseTime)
	mustRegisterVersion(t, reg, "version-a")
	first := mustOpenSession(t, reg, "version-a", "recipient-1")
	second := mustOpenSession(t, reg, "version-a", "recipient-2")
	for _, session := range []impl.DownloadSession{first, second} {
		if _, err := reg.ReportProgress(session.SessionID, 10); err != nil {
			t.Fatalf("ReportProgress failed: %v", err)
		}
		if _, err := reg.CompleteSession(session.SessionID); err != nil {
			t.Fatalf("CompleteSession failed: %v", err)
		}
	}
	residual, err := reg.RegisterResidual(first.SessionID)
	if err != nil {
		t.Fatalf("RegisterResidual failed: %v", err)
	}
	other, err := reg.RegisterResidual(second.SessionID)
	if err != nil {
		t.Fatalf("RegisterResidual(second) failed: %v", err)
	}

	notifiedAt := retirementBaseTime.Add(2 * time.Minute)
	reg.SetNow(notifiedAt)
	notified, err := reg.MarkNotified(residual.ResidualID)
	if err != nil {
		t.Fatalf("MarkNotified failed: %v", err)
	}
	if notified.State != impl.ResidualStateNotified || notified.Bytes != 10 || notified.RecipientID != "recipient-1" {
		t.Fatalf("notified residual = %+v, want notified with copy facts intact", notified)
	}
	if !notified.NotifiedAt.Equal(notifiedAt) {
		t.Fatalf("notified at = %v, want %v", notified.NotifiedAt, notifiedAt)
	}
	again, err := reg.MarkNotified(residual.ResidualID)
	if err != nil {
		t.Fatalf("duplicate MarkNotified failed: %v", err)
	}
	if again.State != impl.ResidualStateNotified {
		t.Fatalf("duplicate notify state = %q, want notified", again.State)
	}
	acknowledged, err := reg.MarkAcknowledged(residual.ResidualID)
	if err != nil {
		t.Fatalf("MarkAcknowledged failed: %v", err)
	}
	if acknowledged.State != impl.ResidualStateAcknowledged {
		t.Fatalf("acknowledged state = %q, want acknowledged", acknowledged.State)
	}
	if _, err := reg.MarkAcknowledged(other.ResidualID); !errors.Is(err, impl.ErrResidualState) {
		t.Fatalf("acknowledge before notify error = %v, want ErrResidualState", err)
	}
}

func TestResidualsListAppendOnly(t *testing.T) {
	reg := newRetirement()
	reg.SetNow(retirementBaseTime)
	mustRegisterVersion(t, reg, "version-a")
	first := mustOpenSession(t, reg, "version-a", "recipient-1")
	second := mustOpenSession(t, reg, "version-a", "recipient-2")
	var residualIDs []string
	for _, session := range []impl.DownloadSession{first, second} {
		if _, err := reg.ReportProgress(session.SessionID, 7); err != nil {
			t.Fatalf("ReportProgress failed: %v", err)
		}
		if _, err := reg.CompleteSession(session.SessionID); err != nil {
			t.Fatalf("CompleteSession failed: %v", err)
		}
		residual, err := reg.RegisterResidual(session.SessionID)
		if err != nil {
			t.Fatalf("RegisterResidual failed: %v", err)
		}
		residualIDs = append(residualIDs, residual.ResidualID)
	}
	if _, err := reg.RetireVersion("version-a", impl.SensitivityHigh); err != nil {
		t.Fatalf("RetireVersion failed: %v", err)
	}

	copies := reg.Residuals("version-a")
	if len(copies) != 2 {
		t.Fatalf("residual count = %d, want 2", len(copies))
	}
	if copies[0].ResidualID != residualIDs[0] || copies[1].ResidualID != residualIDs[1] {
		t.Fatalf("residual order = %s/%s, want registration order", copies[0].ResidualID, copies[1].ResidualID)
	}
	if _, err := reg.MarkNotified(residualIDs[0]); err != nil {
		t.Fatalf("MarkNotified failed: %v", err)
	}
	copies = reg.Residuals("version-a")
	if len(copies) != 2 || copies[0].State != impl.ResidualStateNotified || copies[1].State != impl.ResidualStateRecorded {
		t.Fatalf("residuals after notify = %+v, want 2 copies with per-copy state", copies)
	}
}

func TestSnapshotRestoreAndBadPayload(t *testing.T) {
	reg := newRetirement()
	reg.SetNow(retirementBaseTime)
	mustRegisterVersion(t, reg, "version-a")
	done := mustOpenSession(t, reg, "version-a", "recipient-1")
	if _, err := reg.ReportProgress(done.SessionID, 100); err != nil {
		t.Fatalf("ReportProgress failed: %v", err)
	}
	if _, err := reg.CompleteSession(done.SessionID); err != nil {
		t.Fatalf("CompleteSession failed: %v", err)
	}
	residual, err := reg.RegisterResidual(done.SessionID)
	if err != nil {
		t.Fatalf("RegisterResidual failed: %v", err)
	}
	if _, err := reg.MarkNotified(residual.ResidualID); err != nil {
		t.Fatalf("MarkNotified failed: %v", err)
	}
	live := mustOpenSession(t, reg, "version-a", "recipient-2")
	if _, err := reg.ReportProgress(live.SessionID, 20); err != nil {
		t.Fatalf("ReportProgress failed: %v", err)
	}
	if _, err := reg.RetireVersion("version-a", impl.SensitivityNormal); err != nil {
		t.Fatalf("RetireVersion failed: %v", err)
	}

	payload, err := reg.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRetirement()
	restored.SetNow(retirementBaseTime)
	if err := restored.Restore(payload); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	retirement, ok := restored.RetirementState("version-a")
	if !ok || retirement.State != impl.VersionRetiring {
		t.Fatalf("restored retirement = %+v/%v, want retiring", retirement, ok)
	}
	if !retirement.GraceDeadline.Equal(retirementBaseTime.Add(time.Hour)) {
		t.Fatalf("restored grace deadline = %v, want %v", retirement.GraceDeadline, retirementBaseTime.Add(time.Hour))
	}
	doneCopy := sessionByID(t, restored, "version-a", done.SessionID)
	if doneCopy.State != impl.SessionStateCompleted || doneCopy.Bytes != 100 {
		t.Fatalf("restored completed session = %+v, want completed 100", doneCopy)
	}
	liveCopy := sessionByID(t, restored, "version-a", live.SessionID)
	if liveCopy.State != impl.SessionStateOpen || liveCopy.Bytes != 20 {
		t.Fatalf("restored live session = %+v, want open 20", liveCopy)
	}
	copies := restored.Residuals("version-a")
	if len(copies) != 1 || copies[0].State != impl.ResidualStateNotified {
		t.Fatalf("restored residuals = %+v, want one notified copy", copies)
	}
	if _, err := restored.ReportProgress(live.SessionID, 30); err != nil {
		t.Fatalf("ReportProgress after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad snapshot error = %v, want ErrBadSnapshot", err)
	}
	after, _ := restored.RetirementState("version-a")
	if after.State != impl.VersionRetiring {
		t.Fatalf("retirement after bad restore = %q, want retiring", after.State)
	}
}
