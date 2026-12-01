package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-collab-06"
)

var localeBaseTime = time.Date(2026, 7, 13, 8, 0, 0, 0, time.UTC)

func newLocalePipeline() *impl.CollabLocalePipeline {
	return impl.NewCollabLocalePipeline(impl.LocaleConfig{
		MaxLocalesPerContent: 3,
		MaxVersionsPerLocale: 4,
	})
}

func startDraft(t *testing.T, p *impl.CollabLocalePipeline, content, locale string, sourceVersion int, text string) impl.TranslationRecord {
	t.Helper()
	record, err := p.StartTranslation(content, locale, sourceVersion, text)
	if err != nil {
		t.Fatalf("StartTranslation(%q,%q,v%d) failed: %v", content, locale, sourceVersion, err)
	}
	return record
}

func publishLocale(t *testing.T, p *impl.CollabLocalePipeline, content, locale string, sourceVersion int, text string) impl.TranslationRecord {
	t.Helper()
	draft := startDraft(t, p, content, locale, sourceVersion, text)
	if _, err := p.SubmitTranslation(content, locale, draft.Version); err != nil {
		t.Fatalf("SubmitTranslation(%q,%q,v%d) failed: %v", content, locale, draft.Version, err)
	}
	if _, err := p.Approve(content, locale, draft.Version); err != nil {
		t.Fatalf("Approve(%q,%q,v%d) failed: %v", content, locale, draft.Version, err)
	}
	published, err := p.PublishLocale(content, locale, draft.Version)
	if err != nil {
		t.Fatalf("PublishLocale(%q,%q,v%d) failed: %v", content, locale, draft.Version, err)
	}
	return published
}

func findVersion(versions []impl.TranslationRecord, version int) (impl.TranslationRecord, bool) {
	for _, record := range versions {
		if record.Version == version {
			return record, true
		}
	}
	return impl.TranslationRecord{}, false
}

func TestRegisterSourceAdvancesVersion(t *testing.T) {
	p := newLocalePipeline()
	p.SetNow(localeBaseTime)

	if _, err := p.RegisterSource("   "); !errors.Is(err, impl.ErrInvalidContent) {
		t.Fatalf("blank RegisterSource error = %v, want ErrInvalidContent", err)
	}
	first, err := p.RegisterSource("c-1")
	if err != nil {
		t.Fatalf("first RegisterSource failed: %v", err)
	}
	if first.Version != 1 {
		t.Fatalf("first source version = %d, want 1", first.Version)
	}
	if !first.UpdatedAt.Equal(localeBaseTime) {
		t.Fatalf("first source updated at = %v, want %v", first.UpdatedAt, localeBaseTime)
	}

	later := localeBaseTime.Add(time.Minute)
	p.SetNow(later)
	second, err := p.RegisterSource("c-1")
	if err != nil {
		t.Fatalf("second RegisterSource failed: %v", err)
	}
	if second.Version != 2 || !second.UpdatedAt.Equal(later) {
		t.Fatalf("second source record = %+v, want version 2 at %v", second, later)
	}
	current, err := p.SourceVersion("c-1")
	if err != nil || current.Version != 2 {
		t.Fatalf("SourceVersion(c-1) = %+v, %v, want version 2", current, err)
	}
	if _, err := p.SourceVersion("c-missing"); !errors.Is(err, impl.ErrContentNotFound) {
		t.Fatalf("SourceVersion(unknown) error = %v, want ErrContentNotFound", err)
	}
}

func TestStartTranslationCreatesDraftAtCurrentSource(t *testing.T) {
	p := newLocalePipeline()
	p.SetNow(localeBaseTime)
	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("RegisterSource failed: %v", err)
	}

	if _, err := p.StartTranslation("c-1", "  ", 1, "hello"); !errors.Is(err, impl.ErrInvalidLocale) {
		t.Fatalf("blank locale error = %v, want ErrInvalidLocale", err)
	}
	if _, err := p.StartTranslation("c-missing", "en", 1, "hello"); !errors.Is(err, impl.ErrContentNotFound) {
		t.Fatalf("unknown content error = %v, want ErrContentNotFound", err)
	}
	draft := startDraft(t, p, "c-1", "en", 1, "hello")
	if draft.Version != 1 || draft.SourceVersion != 1 {
		t.Fatalf("draft versions = %+v, want version 1 from source 1", draft)
	}
	if draft.State != impl.VersionStateDraft || draft.Text != "hello" {
		t.Fatalf("draft = %+v, want draft hello", draft)
	}
	if !draft.PublishedAt.IsZero() {
		t.Fatalf("draft published at = %v, want zero", draft.PublishedAt)
	}
	status, ok := p.LocaleStatus("c-1", "en")
	if !ok {
		t.Fatal("LocaleStatus(c-1,en) not found")
	}
	if status.State != impl.LocaleStateTranslating || status.DraftVersion != 1 || status.PublishedVersion != 0 {
		t.Fatalf("locale status = %+v, want translating with draft 1 and no published version", status)
	}
	if got := len(p.Locales("c-1")); got != 1 {
		t.Fatalf("Locales(c-1) = %d, want 1", got)
	}
}

func TestStartTranslationRejectsStaleSource(t *testing.T) {
	p := newLocalePipeline()
	p.SetNow(localeBaseTime)
	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("RegisterSource failed: %v", err)
	}

	if _, err := p.StartTranslation("c-1", "en", 0, "hello"); !errors.Is(err, impl.ErrInvalidSourceVersion) {
		t.Fatalf("zero source version error = %v, want ErrInvalidSourceVersion", err)
	}
	if _, err := p.StartTranslation("c-1", "en", 2, "hello"); !errors.Is(err, impl.ErrStaleSource) {
		t.Fatalf("future source version error = %v, want ErrStaleSource", err)
	}
	if got := len(p.Versions("c-1", "en")); got != 0 {
		t.Fatalf("versions after rejected starts = %d, want 0", got)
	}

	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("second RegisterSource failed: %v", err)
	}
	draft := startDraft(t, p, "c-1", "en", 2, "hello again")
	if draft.SourceVersion != 2 {
		t.Fatalf("draft source version = %d, want 2", draft.SourceVersion)
	}
}

func TestSubmitTranslationMovesDraftToPending(t *testing.T) {
	p := newLocalePipeline()
	p.SetNow(localeBaseTime)
	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("RegisterSource failed: %v", err)
	}
	if _, err := p.StartTranslation("c-1", "en", 1, "hello"); err != nil {
		t.Fatalf("StartTranslation failed: %v", err)
	}

	if _, err := p.SubmitTranslation("c-1", "en", 99); !errors.Is(err, impl.ErrVersionNotFound) {
		t.Fatalf("submit unknown version error = %v, want ErrVersionNotFound", err)
	}
	submitted, err := p.SubmitTranslation("c-1", "en", 1)
	if err != nil {
		t.Fatalf("SubmitTranslation failed: %v", err)
	}
	if submitted.State != impl.VersionStatePending {
		t.Fatalf("submitted state = %q, want %q", submitted.State, impl.VersionStatePending)
	}
	status, ok := p.LocaleStatus("c-1", "en")
	if !ok || status.State != impl.LocaleStatePendingReview || status.PendingVersion != 1 {
		t.Fatalf("locale status after submit = %+v, want pending review version 1", status)
	}
	if _, err := p.SubmitTranslation("c-1", "en", 1); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("repeated submit error = %v, want ErrStateConflict", err)
	}
}

func TestApproveRequiresPendingVersion(t *testing.T) {
	p := newLocalePipeline()
	p.SetNow(localeBaseTime)
	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("RegisterSource failed: %v", err)
	}
	if _, err := p.StartTranslation("c-1", "en", 1, "hello"); err != nil {
		t.Fatalf("StartTranslation failed: %v", err)
	}

	if _, err := p.Approve("c-1", "en", 1); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("approve draft error = %v, want ErrStateConflict", err)
	}
	if _, err := p.SubmitTranslation("c-1", "en", 1); err != nil {
		t.Fatalf("SubmitTranslation failed: %v", err)
	}
	approved, err := p.Approve("c-1", "en", 1)
	if err != nil {
		t.Fatalf("Approve failed: %v", err)
	}
	if approved.State != impl.VersionStateApproved {
		t.Fatalf("approved state = %q, want %q", approved.State, impl.VersionStateApproved)
	}
	if _, err := p.Approve("c-1", "en", 1); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("repeated approve error = %v, want ErrStateConflict", err)
	}
	if _, err := p.Approve("c-1", "en", 99); !errors.Is(err, impl.ErrVersionNotFound) {
		t.Fatalf("approve unknown version error = %v, want ErrVersionNotFound", err)
	}
}

func TestPublishMovesOnlyOneLocale(t *testing.T) {
	p := newLocalePipeline()
	p.SetNow(localeBaseTime)
	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("RegisterSource failed: %v", err)
	}
	en, fr := publishTwoLocales(t, p)

	enStatus, ok := p.LocaleStatus("c-1", "en")
	if !ok || enStatus.State != impl.LocaleStatePublished || enStatus.PublishedVersion != en.Version {
		t.Fatalf("en status = %+v, want published version %d", enStatus, en.Version)
	}
	frStatus, ok := p.LocaleStatus("c-1", "fr")
	if !ok || frStatus.State != impl.LocaleStatePendingReview || frStatus.PublishedVersion != 0 {
		t.Fatalf("fr status = %+v, want still pending without a published pointer", frStatus)
	}
	frVersions := p.Versions("c-1", "fr")
	if len(frVersions) != 1 || frVersions[0].State != impl.VersionStateApproved {
		t.Fatalf("fr versions = %+v, want one approved version", frVersions)
	}
	if got := len(p.Locales("c-1")); got != 2 {
		t.Fatalf("Locales(c-1) = %d, want 2", got)
	}
	if _, err := p.PublishLocale("c-1", "fr", fr.Version); err != nil {
		t.Fatalf("PublishLocale(fr) failed: %v", err)
	}
	enAfter, ok := p.LocaleStatus("c-1", "en")
	if !ok || enAfter.PublishedVersion != en.Version {
		t.Fatalf("en status after fr publish = %+v, want published version %d unchanged", enAfter, en.Version)
	}
}

func publishTwoLocales(t *testing.T, p *impl.CollabLocalePipeline) (impl.TranslationRecord, impl.TranslationRecord) {
	t.Helper()
	en := publishLocale(t, p, "c-1", "en", 1, "hello")
	frDraft := startDraft(t, p, "c-1", "fr", 1, "bonjour")
	if _, err := p.SubmitTranslation("c-1", "fr", frDraft.Version); err != nil {
		t.Fatalf("SubmitTranslation(fr) failed: %v", err)
	}
	if _, err := p.Approve("c-1", "fr", frDraft.Version); err != nil {
		t.Fatalf("Approve(fr) failed: %v", err)
	}
	return en, frDraft
}

func TestPublishRejectsStaleSourceVersion(t *testing.T) {
	p := newLocalePipeline()
	p.SetNow(localeBaseTime)
	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("RegisterSource failed: %v", err)
	}
	draft := startDraft(t, p, "c-1", "en", 1, "hello")
	if _, err := p.SubmitTranslation("c-1", "en", draft.Version); err != nil {
		t.Fatalf("SubmitTranslation failed: %v", err)
	}
	if _, err := p.Approve("c-1", "en", draft.Version); err != nil {
		t.Fatalf("Approve failed: %v", err)
	}
	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("source advance failed: %v", err)
	}

	if _, err := p.PublishLocale("c-1", "en", draft.Version); !errors.Is(err, impl.ErrSourceAdvanced) {
		t.Fatalf("publish after source advance error = %v, want ErrSourceAdvanced", err)
	}
	status, ok := p.LocaleStatus("c-1", "en")
	if !ok || status.PublishedVersion != 0 || status.State != impl.LocaleStatePendingReview {
		t.Fatalf("locale status after rejected publish = %+v, want nothing published", status)
	}
	versions := p.Versions("c-1", "en")
	if len(versions) != 1 || versions[0].State != impl.VersionStateApproved {
		t.Fatalf("versions after rejected publish = %+v, want approved version kept", versions)
	}
}

func TestSourceAdvanceMarksPublishedStale(t *testing.T) {
	p := newLocalePipeline()
	p.SetNow(localeBaseTime)
	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("RegisterSource failed: %v", err)
	}
	published := publishLocale(t, p, "c-1", "en", 1, "hello")
	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("source advance failed: %v", err)
	}

	status, ok := p.LocaleStatus("c-1", "en")
	if !ok || status.State != impl.LocaleStateStale || !status.Stale {
		t.Fatalf("locale status after source advance = %+v, want stale", status)
	}
	if status.PublishedVersion != published.Version || status.PublishedSourceVersion != 1 {
		t.Fatalf("published pointers = %+v, want version %d from source 1", status, published.Version)
	}
	record, ok := findVersion(p.Versions("c-1", "en"), published.Version)
	if !ok || record.State != impl.VersionStateStale {
		t.Fatalf("published version record = %+v, want stale without deletion", record)
	}
	fallback, err := p.Fallback("c-1", "en")
	if err != nil {
		t.Fatalf("Fallback after source advance failed: %v", err)
	}
	if fallback.Text != "hello" || fallback.Version != published.Version {
		t.Fatalf("fallback = %+v, want the last published text", fallback)
	}
	if fallback.State != impl.VersionStateStale {
		t.Fatalf("fallback state = %q, want %q", fallback.State, impl.VersionStateStale)
	}
}

func TestMarkStaleKeepsPublishedPointer(t *testing.T) {
	p := newLocalePipeline()
	p.SetNow(localeBaseTime)
	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("RegisterSource failed: %v", err)
	}
	published := publishLocale(t, p, "c-1", "en", 1, "hello")

	status, err := p.MarkStale("c-1", "en")
	if err != nil {
		t.Fatalf("MarkStale failed: %v", err)
	}
	if status.State != impl.LocaleStateStale || status.PublishedVersion != published.Version || !status.Stale {
		t.Fatalf("status after MarkStale = %+v, want stale with published pointer %d", status, published.Version)
	}
	fallback, err := p.Fallback("c-1", "en")
	if err != nil || fallback.Text != "hello" {
		t.Fatalf("Fallback after MarkStale = %+v, %v, want hello", fallback, err)
	}
	if _, err := p.MarkStale("c-1", "de"); !errors.Is(err, impl.ErrNoPublished) {
		t.Fatalf("MarkStale without publication error = %v, want ErrNoPublished", err)
	}
}

func TestFallbackReturnsLastPublishedVersion(t *testing.T) {
	p := newLocalePipeline()
	p.SetNow(localeBaseTime)
	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("RegisterSource failed: %v", err)
	}
	if _, err := p.Fallback("c-1", "en"); !errors.Is(err, impl.ErrNoPublished) {
		t.Fatalf("Fallback without publication error = %v, want ErrNoPublished", err)
	}
	published := publishLocale(t, p, "c-1", "en", 1, "hello")
	draft := startDraft(t, p, "c-1", "en", 1, "hello draft two")
	if draft.Version == published.Version {
		t.Fatalf("second draft reused version %d", draft.Version)
	}
	fallback, err := p.Fallback("c-1", "en")
	if err != nil {
		t.Fatalf("Fallback failed: %v", err)
	}
	if fallback.Version != published.Version || fallback.Text != "hello" {
		t.Fatalf("fallback = %+v, want published version %d hello", fallback, published.Version)
	}
	if fallback.State != impl.VersionStatePublished {
		t.Fatalf("fallback state = %q, want %q", fallback.State, impl.VersionStatePublished)
	}
}

func TestRollbackSourceRestoresMatchingTranslation(t *testing.T) {
	p := newLocalePipeline()
	p.SetNow(localeBaseTime)
	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("RegisterSource failed: %v", err)
	}
	first := publishLocale(t, p, "c-1", "en", 1, "one")
	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("source advance to 2 failed: %v", err)
	}
	second := publishLocale(t, p, "c-1", "en", 2, "two")
	if second.Version == first.Version {
		t.Fatalf("second translation reused version %d", first.Version)
	}
	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("source advance to 3 failed: %v", err)
	}

	if _, err := p.RollbackSource("c-1", 0); !errors.Is(err, impl.ErrInvalidSourceVersion) {
		t.Fatalf("rollback to zero error = %v, want ErrInvalidSourceVersion", err)
	}
	if _, err := p.RollbackSource("c-1", 4); !errors.Is(err, impl.ErrInvalidSourceVersion) {
		t.Fatalf("rollback forward error = %v, want ErrInvalidSourceVersion", err)
	}
	record, err := p.RollbackSource("c-1", 1)
	if err != nil {
		t.Fatalf("RollbackSource failed: %v", err)
	}
	if record.Version != 1 {
		t.Fatalf("source version after rollback = %d, want 1", record.Version)
	}
	status, ok := p.LocaleStatus("c-1", "en")
	if !ok || status.State != impl.LocaleStatePublished || status.PublishedVersion != first.Version || status.Stale {
		t.Fatalf("locale status after rollback = %+v, want published version %d", status, first.Version)
	}
	fallback, err := p.Fallback("c-1", "en")
	if err != nil || fallback.Text != "one" {
		t.Fatalf("Fallback after rollback = %+v, %v, want one", fallback, err)
	}
	if versions := p.Versions("c-1", "en"); len(versions) != 2 {
		t.Fatalf("version count after rollback = %d, want 2", len(versions))
	}
}

func TestVersionRetentionEvictsOldestDraft(t *testing.T) {
	p := impl.NewCollabLocalePipeline(impl.LocaleConfig{
		MaxLocalesPerContent: 3,
		MaxVersionsPerLocale: 3,
	})
	p.SetNow(localeBaseTime)
	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("RegisterSource failed: %v", err)
	}
	published := publishLocale(t, p, "c-1", "en", 1, "one")
	second := startDraft(t, p, "c-1", "en", 1, "two")
	third := startDraft(t, p, "c-1", "en", 1, "three")
	if got := len(p.Versions("c-1", "en")); got != 3 {
		t.Fatalf("version count = %d, want 3 before eviction", got)
	}
	fourth := startDraft(t, p, "c-1", "en", 1, "four")
	if fourth.Version <= third.Version {
		t.Fatalf("new draft version = %d, want more than %d", fourth.Version, third.Version)
	}
	versions := p.Versions("c-1", "en")
	if len(versions) != 3 {
		t.Fatalf("version count after retention = %d, want 3", len(versions))
	}
	if _, ok := findVersion(versions, second.Version); ok {
		t.Fatalf("oldest draft %d was not evicted", second.Version)
	}
	kept, ok := findVersion(versions, published.Version)
	if !ok || kept.State != impl.VersionStatePublished {
		t.Fatalf("published version %d not retained: %+v", published.Version, kept)
	}
	if _, ok := findVersion(versions, fourth.Version); !ok {
		t.Fatalf("newest draft %d missing after retention", fourth.Version)
	}
	status, ok := p.LocaleStatus("c-1", "en")
	if !ok || status.PublishedVersion != published.Version || status.DraftVersion != fourth.Version {
		t.Fatalf("locale status after retention = %+v, want published %d and draft %d", status, published.Version, fourth.Version)
	}
}

func TestLocaleLimitPerContent(t *testing.T) {
	p := impl.NewCollabLocalePipeline(impl.LocaleConfig{
		MaxLocalesPerContent: 2,
		MaxVersionsPerLocale: 4,
	})
	p.SetNow(localeBaseTime)
	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("RegisterSource failed: %v", err)
	}
	if _, err := p.StartTranslation("c-1", "en", 1, "hello"); err != nil {
		t.Fatalf("StartTranslation(en) failed: %v", err)
	}
	if _, err := p.StartTranslation("c-1", "fr", 1, "bonjour"); err != nil {
		t.Fatalf("StartTranslation(fr) failed: %v", err)
	}
	if _, err := p.StartTranslation("c-1", "de", 1, "hallo"); !errors.Is(err, impl.ErrLocaleLimit) {
		t.Fatalf("third locale error = %v, want ErrLocaleLimit", err)
	}
	if got := len(p.Locales("c-1")); got != 2 {
		t.Fatalf("Locales(c-1) = %d, want 2", got)
	}
}

func TestPublishRequiresApprovedVersion(t *testing.T) {
	p := newLocalePipeline()
	p.SetNow(localeBaseTime)
	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("RegisterSource failed: %v", err)
	}
	draft := startDraft(t, p, "c-1", "en", 1, "hello")
	if _, err := p.PublishLocale("c-1", "en", draft.Version); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("publish draft error = %v, want ErrStateConflict", err)
	}
	if _, err := p.SubmitTranslation("c-1", "en", draft.Version); err != nil {
		t.Fatalf("SubmitTranslation failed: %v", err)
	}
	if _, err := p.PublishLocale("c-1", "en", draft.Version); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("publish pending error = %v, want ErrStateConflict", err)
	}
	if _, err := p.Approve("c-1", "en", draft.Version); err != nil {
		t.Fatalf("Approve failed: %v", err)
	}
	published, err := p.PublishLocale("c-1", "en", draft.Version)
	if err != nil {
		t.Fatalf("PublishLocale failed: %v", err)
	}
	if published.State != impl.VersionStatePublished {
		t.Fatalf("published state = %q, want %q", published.State, impl.VersionStatePublished)
	}
	if _, err := p.PublishLocale("c-1", "en", 99); !errors.Is(err, impl.ErrVersionNotFound) {
		t.Fatalf("publish unknown version error = %v, want ErrVersionNotFound", err)
	}
}

func TestSnapshotRestoreKeepsStaleState(t *testing.T) {
	p := newLocalePipeline()
	p.SetNow(localeBaseTime)
	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("RegisterSource failed: %v", err)
	}
	published := publishLocale(t, p, "c-1", "en", 1, "hello")
	if _, err := p.RegisterSource("c-1"); err != nil {
		t.Fatalf("source advance failed: %v", err)
	}

	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newLocalePipeline()
	restored.SetNow(localeBaseTime.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	source, err := restored.SourceVersion("c-1")
	if err != nil || source.Version != 2 {
		t.Fatalf("restored source = %+v, %v, want version 2", source, err)
	}
	status, ok := restored.LocaleStatus("c-1", "en")
	if !ok || status.State != impl.LocaleStateStale || status.PublishedVersion != published.Version {
		t.Fatalf("restored locale status = %+v, want stale with published version %d", status, published.Version)
	}
	fallback, err := restored.Fallback("c-1", "en")
	if err != nil || fallback.Text != "hello" {
		t.Fatalf("restored fallback = %+v, %v, want hello", fallback, err)
	}

	if err := restored.Restore([]byte(`{"sources":[{"content_id":"broken"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if status, ok := restored.LocaleStatus("c-1", "en"); !ok || status.State != impl.LocaleStateStale {
		t.Fatalf("locale status after malformed restore = %+v, want stale unchanged", status)
	}
}
