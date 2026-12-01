package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch54-go-app-notify-03"
)

func newMatrix(cfg impl.PreferenceConfig) *impl.NotifyPreferenceMatrix {
	return impl.NewNotifyPreferenceMatrix(cfg)
}

func defaultPreferenceConfig() impl.PreferenceConfig {
	return impl.PreferenceConfig{MaxCategoriesPerUser: 6, MaxChannels: 6}
}

func mustUserPreference(t *testing.T, m *impl.NotifyPreferenceMatrix, userID, category, channel string, enabled bool) {
	t.Helper()
	if err := m.SetUserPreference(userID, category, channel, enabled); err != nil {
		t.Fatalf("SetUserPreference(%s,%s,%s,%v) failed: %v", userID, category, channel, enabled, err)
	}
}

func mustResolve(t *testing.T, m *impl.NotifyPreferenceMatrix, userID, category, channel string) impl.Resolution {
	t.Helper()
	resolution, err := m.Resolve(userID, category, channel)
	if err != nil {
		t.Fatalf("Resolve(%s,%s,%s) failed: %v", userID, category, channel, err)
	}
	return resolution
}

func TestOrgPolicyWinsOverUserPreference(t *testing.T) {
	m := newMatrix(defaultPreferenceConfig())
	mustUserPreference(t, m, "u1", "news", "email", false)
	if err := m.SetOrgPolicy("news", "email", true); err != nil {
		t.Fatalf("SetOrgPolicy failed: %v", err)
	}
	mustUserPreference(t, m, "u1", "news", "email", false)

	resolution := mustResolve(t, m, "u1", "news", "email")
	if !resolution.Enabled || resolution.Source != impl.SourceOrg {
		t.Fatalf("resolution = %+v, want enabled from org", resolution)
	}
	other := mustResolve(t, m, "u2", "news", "email")
	if !other.Enabled || other.Source != impl.SourceOrg {
		t.Fatalf("second user resolution = %+v, want enabled from org", other)
	}
}

func TestUserPreferenceOverridesCategoryDefault(t *testing.T) {
	m := newMatrix(defaultPreferenceConfig())
	if err := m.SetCategoryDefault("news", true); err != nil {
		t.Fatalf("SetCategoryDefault failed: %v", err)
	}
	mustUserPreference(t, m, "u1", "news", "email", false)

	resolution := mustResolve(t, m, "u1", "news", "email")
	if resolution.Enabled || resolution.Source != impl.SourceUser {
		t.Fatalf("resolution = %+v, want disabled from user", resolution)
	}
}

func TestCategoryDefaultBeatsChannelDefault(t *testing.T) {
	m := newMatrix(defaultPreferenceConfig())
	if err := m.SetCategoryDefault("news", true); err != nil {
		t.Fatalf("SetCategoryDefault failed: %v", err)
	}
	if err := m.SetChannelDefault("email", false); err != nil {
		t.Fatalf("SetChannelDefault failed: %v", err)
	}

	resolution := mustResolve(t, m, "u1", "news", "email")
	if !resolution.Enabled || resolution.Source != impl.SourceCategory {
		t.Fatalf("resolution = %+v, want enabled from category", resolution)
	}
}

func TestChannelDefaultAppliesLast(t *testing.T) {
	m := newMatrix(defaultPreferenceConfig())
	if err := m.SetChannelDefault("sms", true); err != nil {
		t.Fatalf("SetChannelDefault(sms) failed: %v", err)
	}
	if err := m.SetChannelDefault("email", false); err != nil {
		t.Fatalf("SetChannelDefault(email) failed: %v", err)
	}

	sms := mustResolve(t, m, "u1", "news", "sms")
	if !sms.Enabled || sms.Source != impl.SourceChannel {
		t.Fatalf("sms resolution = %+v, want enabled from channel", sms)
	}
	email := mustResolve(t, m, "u1", "promo", "email")
	if email.Enabled || email.Source != impl.SourceChannel {
		t.Fatalf("email resolution = %+v, want disabled from channel", email)
	}
}

func TestLockRejectsUserWritesAndKeepsValue(t *testing.T) {
	m := newMatrix(defaultPreferenceConfig())
	mustUserPreference(t, m, "u1", "news", "email", false)
	if err := m.LockCategory("u1", "news"); err != nil {
		t.Fatalf("LockCategory failed: %v", err)
	}
	if err := m.SetUserPreference("u1", "news", "email", true); !errors.Is(err, impl.ErrLocked) {
		t.Fatalf("write under lock error = %v, want ErrLocked", err)
	}
	if err := m.SetUserPreference("u1", "news", "sms", true); !errors.Is(err, impl.ErrLocked) {
		t.Fatalf("second channel write under lock error = %v, want ErrLocked", err)
	}
	resolution := mustResolve(t, m, "u1", "news", "email")
	if resolution.Enabled || resolution.Source != impl.SourceUser || !resolution.Locked {
		t.Fatalf("resolution under lock = %+v, want disabled user value with lock flag", resolution)
	}
}

func TestUnlockRestoresUserValue(t *testing.T) {
	m := newMatrix(defaultPreferenceConfig())
	mustUserPreference(t, m, "u1", "news", "email", false)
	if err := m.LockCategory("u1", "news"); err != nil {
		t.Fatalf("LockCategory failed: %v", err)
	}
	if err := m.UnlockCategory("u1", "news"); err != nil {
		t.Fatalf("UnlockCategory failed: %v", err)
	}
	locked := mustResolve(t, m, "u1", "news", "email")
	if locked.Enabled || locked.Source != impl.SourceUser || locked.Locked {
		t.Fatalf("resolution after unlock = %+v, want original user value", locked)
	}
	mustUserPreference(t, m, "u1", "news", "email", true)
	changed := mustResolve(t, m, "u1", "news", "email")
	if !changed.Enabled || changed.Source != impl.SourceUser {
		t.Fatalf("resolution after unlocked write = %+v, want enabled user value", changed)
	}
}

func TestUnlockWithoutUserValueFallsBack(t *testing.T) {
	m := newMatrix(defaultPreferenceConfig())
	if err := m.SetCategoryDefault("news", true); err != nil {
		t.Fatalf("SetCategoryDefault failed: %v", err)
	}
	if err := m.LockCategory("u1", "news"); err != nil {
		t.Fatalf("LockCategory failed: %v", err)
	}
	locked := mustResolve(t, m, "u1", "news", "email")
	if !locked.Enabled || locked.Source != impl.SourceCategory || !locked.Locked {
		t.Fatalf("resolution while locked = %+v, want category default with lock", locked)
	}
	if err := m.UnlockCategory("u1", "news"); err != nil {
		t.Fatalf("UnlockCategory failed: %v", err)
	}
	unlocked := mustResolve(t, m, "u1", "news", "email")
	if !unlocked.Enabled || unlocked.Source != impl.SourceCategory || unlocked.Locked {
		t.Fatalf("resolution after unlock = %+v, want inherited category value", unlocked)
	}
}

func TestResolutionIndependentOfWriteOrder(t *testing.T) {
	build := func(reverse bool) *impl.NotifyPreferenceMatrix {
		m := newMatrix(defaultPreferenceConfig())
		steps := []func(){
			func() { _ = m.SetOrgPolicy("news", "sms", true) },
			func() { _ = m.SetCategoryDefault("news", true) },
			func() { _ = m.SetCategoryDefault("promo", false) },
			func() { _ = m.SetChannelDefault("email", false) },
			func() { _ = m.SetChannelDefault("sms", true) },
			func() { _ = m.SetUserPreference("u1", "news", "email", false) },
			func() { _ = m.SetUserPreference("u1", "promo", "sms", true) },
			func() { _ = m.SetUserPreference("u2", "promo", "email", true) },
		}
		if reverse {
			for i := len(steps) - 1; i >= 0; i-- {
				steps[i]()
			}
		} else {
			for _, step := range steps {
				step()
			}
		}
		return m
	}
	forward := build(false)
	backward := build(true)

	cells := [][3]string{
		{"u1", "news", "email"},
		{"u1", "news", "sms"},
		{"u1", "promo", "email"},
		{"u1", "promo", "sms"},
		{"u2", "news", "email"},
		{"u2", "promo", "sms"},
	}
	for _, cell := range cells {
		gotForward := mustResolve(t, forward, cell[0], cell[1], cell[2])
		gotBackward := mustResolve(t, backward, cell[0], cell[1], cell[2])
		if !reflect.DeepEqual(gotForward, gotBackward) {
			t.Fatalf("cell %v differs by write order: %+v vs %+v", cell, gotForward, gotBackward)
		}
	}
	for _, user := range []string{"u1", "u2"} {
		matrixForward, err := forward.GetMatrix(user)
		if err != nil {
			t.Fatalf("GetMatrix(%s) failed: %v", user, err)
		}
		matrixBackward, err := backward.GetMatrix(user)
		if err != nil {
			t.Fatalf("second GetMatrix(%s) failed: %v", user, err)
		}
		if !reflect.DeepEqual(matrixForward, matrixBackward) {
			t.Fatalf("matrix for %s differs by write order: %+v vs %+v", user, matrixForward, matrixBackward)
		}
	}
}

func TestExplainListsFourLayersInOrder(t *testing.T) {
	m := newMatrix(defaultPreferenceConfig())
	if err := m.SetOrgPolicy("news", "email", true); err != nil {
		t.Fatalf("SetOrgPolicy failed: %v", err)
	}
	mustUserPreference(t, m, "u1", "news", "email", false)
	if err := m.SetCategoryDefault("news", false); err != nil {
		t.Fatalf("SetCategoryDefault failed: %v", err)
	}
	if err := m.SetChannelDefault("email", false); err != nil {
		t.Fatalf("SetChannelDefault failed: %v", err)
	}
	explanation, err := m.Explain("u1", "news", "email")
	if err != nil {
		t.Fatalf("Explain failed: %v", err)
	}
	if !explanation.Enabled || explanation.Source != impl.SourceOrg || explanation.Locked {
		t.Fatalf("explanation = %+v, want org enabled", explanation)
	}
	wantLevels := []string{impl.SourceOrg, impl.SourceUser, impl.SourceCategory, impl.SourceChannel}
	if len(explanation.Layers) != 4 {
		t.Fatalf("layer count = %d, want 4", len(explanation.Layers))
	}
	for i, layer := range explanation.Layers {
		if layer.Level != wantLevels[i] {
			t.Fatalf("layer %d level = %q, want %q", i, layer.Level, wantLevels[i])
		}
	}
	if !explanation.Layers[0].Present || !explanation.Layers[0].Selected || !explanation.Layers[0].Value {
		t.Fatalf("org layer = %+v, want present selected true", explanation.Layers[0])
	}
	if !explanation.Layers[1].Present || explanation.Layers[1].Selected || explanation.Layers[1].Value {
		t.Fatalf("user layer = %+v, want present unselected false", explanation.Layers[1])
	}

	if err := m.SetChannelDefault("sms", true); err != nil {
		t.Fatalf("SetChannelDefault(sms) failed: %v", err)
	}
	fallback, err := m.Explain("u2", "promo", "sms")
	if err != nil {
		t.Fatalf("Explain fallback failed: %v", err)
	}
	if !fallback.Enabled || fallback.Source != impl.SourceChannel || len(fallback.Layers) != 4 {
		t.Fatalf("fallback explanation = %+v, want channel source", fallback)
	}
	if fallback.Layers[3].Selected != true || fallback.Layers[0].Present {
		t.Fatalf("fallback layers = %+v, want channel selected and org absent", fallback.Layers)
	}
}

func TestGetMatrixSortedCells(t *testing.T) {
	m := newMatrix(defaultPreferenceConfig())
	if err := m.SetCategoryDefault("news", true); err != nil {
		t.Fatalf("SetCategoryDefault failed: %v", err)
	}
	if err := m.SetChannelDefault("email", false); err != nil {
		t.Fatalf("SetChannelDefault failed: %v", err)
	}
	mustUserPreference(t, m, "u1", "promo", "sms", true)
	if err := m.LockCategory("u1", "news"); err != nil {
		t.Fatalf("LockCategory failed: %v", err)
	}

	cells, err := m.GetMatrix("u1")
	if err != nil {
		t.Fatalf("GetMatrix failed: %v", err)
	}
	if len(cells) != 4 {
		t.Fatalf("cell count = %d, want 4 (%+v)", len(cells), cells)
	}
	want := [][2]string{{"news", "email"}, {"news", "sms"}, {"promo", "email"}, {"promo", "sms"}}
	for i, cell := range cells {
		if cell.Category != want[i][0] || cell.Channel != want[i][1] {
			t.Fatalf("cell %d = %s/%s, want %s/%s", i, cell.Category, cell.Channel, want[i][0], want[i][1])
		}
	}
	if !cells[0].Enabled || cells[0].Source != impl.SourceCategory || !cells[0].Locked {
		t.Fatalf("news/email cell = %+v, want category value and lock", cells[0])
	}
	if cells[2].Enabled || cells[2].Source != impl.SourceChannel || cells[2].Locked {
		t.Fatalf("promo/email cell = %+v, want channel default and no lock", cells[2])
	}
	if !cells[3].Enabled || cells[3].Source != impl.SourceUser {
		t.Fatalf("promo/sms cell = %+v, want user value", cells[3])
	}
}

func TestUserCategoryLimit(t *testing.T) {
	m := newMatrix(impl.PreferenceConfig{MaxCategoriesPerUser: 2, MaxChannels: 5})
	mustUserPreference(t, m, "u1", "news", "email", true)
	mustUserPreference(t, m, "u1", "promo", "email", true)
	if err := m.SetUserPreference("u1", "sports", "email", true); !errors.Is(err, impl.ErrCategoryLimit) {
		t.Fatalf("third category error = %v, want ErrCategoryLimit", err)
	}
	mustUserPreference(t, m, "u1", "news", "sms", true)
	if resolution := mustResolve(t, m, "u1", "news", "sms"); !resolution.Enabled || resolution.Source != impl.SourceUser {
		t.Fatalf("second channel of existing category = %+v, want user value", resolution)
	}
	mustUserPreference(t, m, "u2", "sports", "email", true)
}

func TestChannelLimit(t *testing.T) {
	m := newMatrix(impl.PreferenceConfig{MaxCategoriesPerUser: 5, MaxChannels: 2})
	if err := m.SetChannelDefault("email", false); err != nil {
		t.Fatalf("SetChannelDefault(email) failed: %v", err)
	}
	mustUserPreference(t, m, "u1", "news", "sms", true)
	if err := m.SetChannelDefault("push", true); !errors.Is(err, impl.ErrChannelLimit) {
		t.Fatalf("third channel default error = %v, want ErrChannelLimit", err)
	}
	if err := m.SetUserPreference("u2", "promo", "push", true); !errors.Is(err, impl.ErrChannelLimit) {
		t.Fatalf("third channel through user write error = %v, want ErrChannelLimit", err)
	}
}

func TestPreferenceValidation(t *testing.T) {
	m := newMatrix(defaultPreferenceConfig())
	if err := m.SetUserPreference(" ", "news", "email", true); !errors.Is(err, impl.ErrInvalidPreference) {
		t.Fatalf("blank user error = %v, want ErrInvalidPreference", err)
	}
	if err := m.SetUserPreference("u1", " ", "email", true); !errors.Is(err, impl.ErrInvalidPreference) {
		t.Fatalf("blank category error = %v, want ErrInvalidPreference", err)
	}
	if err := m.SetUserPreference("u1", "news", " ", true); !errors.Is(err, impl.ErrInvalidPreference) {
		t.Fatalf("blank channel error = %v, want ErrInvalidPreference", err)
	}
	if err := m.SetOrgPolicy(" ", "email", true); !errors.Is(err, impl.ErrInvalidPreference) {
		t.Fatalf("blank org category error = %v, want ErrInvalidPreference", err)
	}
	if err := m.SetCategoryDefault(" ", true); !errors.Is(err, impl.ErrInvalidPreference) {
		t.Fatalf("blank category default error = %v, want ErrInvalidPreference", err)
	}
	if err := m.SetChannelDefault(" ", true); !errors.Is(err, impl.ErrInvalidPreference) {
		t.Fatalf("blank channel default error = %v, want ErrInvalidPreference", err)
	}
	if _, err := m.Resolve(" ", "news", "email"); !errors.Is(err, impl.ErrInvalidPreference) {
		t.Fatalf("blank resolve user error = %v, want ErrInvalidPreference", err)
	}
	if err := m.LockCategory("u1", " "); !errors.Is(err, impl.ErrInvalidPreference) {
		t.Fatalf("blank lock category error = %v, want ErrInvalidPreference", err)
	}
	if err := m.UnlockCategory(" ", "news"); !errors.Is(err, impl.ErrInvalidPreference) {
		t.Fatalf("blank unlock user error = %v, want ErrInvalidPreference", err)
	}
	if _, err := m.Explain("u1", " ", "email"); !errors.Is(err, impl.ErrInvalidPreference) {
		t.Fatalf("blank explain category error = %v, want ErrInvalidPreference", err)
	}
	if _, err := m.GetMatrix(" "); !errors.Is(err, impl.ErrInvalidPreference) {
		t.Fatalf("blank matrix user error = %v, want ErrInvalidPreference", err)
	}
}

func TestLockScopePerUserAndCategory(t *testing.T) {
	m := newMatrix(defaultPreferenceConfig())
	if err := m.LockCategory("u1", "news"); err != nil {
		t.Fatalf("LockCategory failed: %v", err)
	}
	if err := m.SetUserPreference("u1", "news", "email", true); !errors.Is(err, impl.ErrLocked) {
		t.Fatalf("locked cell write error = %v, want ErrLocked", err)
	}
	if !m.Locked("u1", "news") {
		t.Fatal("Locked(u1,news) = false, want true")
	}
	if m.Locked("u2", "news") || m.Locked("u1", "sports") {
		t.Fatal("lock leaked to another user or category")
	}
	mustUserPreference(t, m, "u1", "sports", "email", true)
	mustUserPreference(t, m, "u2", "news", "email", true)
	resolution := mustResolve(t, m, "u2", "news", "email")
	if !resolution.Enabled || resolution.Source != impl.SourceUser || resolution.Locked {
		t.Fatalf("second user resolution = %+v, want enabled user value", resolution)
	}
}

func TestConcurrentLockAndWriteStayConsistent(t *testing.T) {
	m := newMatrix(defaultPreferenceConfig())
	mustUserPreference(t, m, "u1", "news", "email", false)

	var wg sync.WaitGroup
	var lockErr error
	var writeErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		lockErr = m.LockCategory("u1", "news")
	}()
	go func() {
		defer wg.Done()
		writeErr = m.SetUserPreference("u1", "news", "email", true)
	}()
	wg.Wait()

	if lockErr != nil {
		t.Fatalf("concurrent LockCategory failed: %v", lockErr)
	}
	if writeErr != nil && !errors.Is(writeErr, impl.ErrLocked) {
		t.Fatalf("concurrent write error = %v, want nil or ErrLocked", writeErr)
	}
	resolution := mustResolve(t, m, "u1", "news", "email")
	if !resolution.Locked {
		t.Fatalf("resolution after concurrent lock = %+v, want locked", resolution)
	}
	wantEnabled := writeErr == nil
	if resolution.Enabled != wantEnabled {
		t.Fatalf("resolution enabled = %v, want %v (write error %v)", resolution.Enabled, wantEnabled, writeErr)
	}
	if resolution.Source != impl.SourceUser {
		t.Fatalf("resolution source = %q, want user", resolution.Source)
	}
}
