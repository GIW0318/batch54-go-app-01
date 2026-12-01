package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidContent       = errors.New("invalid content id")
	ErrInvalidLocale        = errors.New("invalid locale")
	ErrInvalidSourceVersion = errors.New("invalid source version")
	ErrContentNotFound      = errors.New("content not found")
	ErrStaleSource          = errors.New("source version is stale")
	ErrLocaleLimit          = errors.New("locale limit reached")
	ErrVersionNotFound      = errors.New("translation version not found")
	ErrVersionLimit         = errors.New("translation version limit reached")
	ErrStateConflict        = errors.New("translation state conflict")
	ErrSourceAdvanced       = errors.New("translation is bound to an older source version")
	ErrNoPublished          = errors.New("no published translation")
	ErrBadSnapshot          = errors.New("malformed locale pipeline snapshot")
)

// Locale states reported by the pipeline.
const (
	LocaleStateMissing       = "missing"
	LocaleStateTranslating   = "translating"
	LocaleStatePendingReview = "pending_review"
	LocaleStatePublished     = "published"
	LocaleStateStale         = "stale"
)

// Translation version states.
const (
	VersionStateDraft     = "draft"
	VersionStatePending   = "pending_review"
	VersionStateApproved  = "approved"
	VersionStatePublished = "published"
	VersionStateStale     = "stale"
)

// LocaleConfig carries the per-content budgets.
type LocaleConfig struct {
	MaxLocalesPerContent int
	MaxVersionsPerLocale int
}

// SourceRecord is the current source version of one content.
type SourceRecord struct {
	ContentID string
	Version   int
	UpdatedAt time.Time
}

// TranslationRecord is one translation version of one locale.
type TranslationRecord struct {
	ContentID     string
	Locale        string
	Version       int
	SourceVersion int
	Text          string
	State         string
	CreatedAt     time.Time
	UpdatedAt     time.Time
	PublishedAt   time.Time
}

// LocaleStatus summarises the pointers of one locale.
type LocaleStatus struct {
	ContentID              string
	Locale                 string
	SourceVersion          int
	State                  string
	DraftVersion           int
	PendingVersion         int
	PublishedVersion       int
	PreviousPublished      int
	PublishedSourceVersion int
	Stale                  bool
}

// CollabLocalePipeline owns source versions and per-locale translations.
type CollabLocalePipeline struct {
	cfg LocaleConfig
}

// NewCollabLocalePipeline builds an empty pipeline with the given budgets.
func NewCollabLocalePipeline(cfg LocaleConfig) *CollabLocalePipeline {
	return &CollabLocalePipeline{cfg: cfg}
}

// Config returns the budgets the pipeline was built with.
func (p *CollabLocalePipeline) Config() LocaleConfig {
	return p.cfg
}

// SetNow moves the pipeline clock used for version timestamps.
func (p *CollabLocalePipeline) SetNow(now time.Time) {
}

// RegisterSource creates or advances the source version of one content.
func (p *CollabLocalePipeline) RegisterSource(contentID string) (SourceRecord, error) {
	return SourceRecord{}, errNotImplemented
}

// SourceVersion returns the current source version of one content.
func (p *CollabLocalePipeline) SourceVersion(contentID string) (SourceRecord, error) {
	return SourceRecord{}, errNotImplemented
}

// RollbackSource moves the source version back to an earlier version.
func (p *CollabLocalePipeline) RollbackSource(contentID string, version int) (SourceRecord, error) {
	return SourceRecord{}, errNotImplemented
}

// StartTranslation opens a draft bound to one source version.
func (p *CollabLocalePipeline) StartTranslation(contentID, locale string, sourceVersion int, text string) (TranslationRecord, error) {
	return TranslationRecord{}, errNotImplemented
}

// SubmitTranslation sends a draft to review.
func (p *CollabLocalePipeline) SubmitTranslation(contentID, locale string, version int) (TranslationRecord, error) {
	return TranslationRecord{}, errNotImplemented
}

// Approve marks a pending translation as reviewed.
func (p *CollabLocalePipeline) Approve(contentID, locale string, version int) (TranslationRecord, error) {
	return TranslationRecord{}, errNotImplemented
}

// PublishLocale moves only this locale's published pointer.
func (p *CollabLocalePipeline) PublishLocale(contentID, locale string, version int) (TranslationRecord, error) {
	return TranslationRecord{}, errNotImplemented
}

// MarkStale marks a locale's published translation as outdated.
func (p *CollabLocalePipeline) MarkStale(contentID, locale string) (LocaleStatus, error) {
	return LocaleStatus{}, errNotImplemented
}

// Fallback returns the last published translation of a locale.
func (p *CollabLocalePipeline) Fallback(contentID, locale string) (TranslationRecord, error) {
	return TranslationRecord{}, errNotImplemented
}

// LocaleStatus returns the pointers of one locale.
func (p *CollabLocalePipeline) LocaleStatus(contentID, locale string) (LocaleStatus, bool) {
	return LocaleStatus{}, false
}

// Locales lists the locales known for one content.
func (p *CollabLocalePipeline) Locales(contentID string) []LocaleStatus {
	return nil
}

// Versions lists the translation versions of one locale.
func (p *CollabLocalePipeline) Versions(contentID, locale string) []TranslationRecord {
	return nil
}

// Snapshot serialises the pipeline for recovery.
func (p *CollabLocalePipeline) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the pipeline content with a snapshot payload.
func (p *CollabLocalePipeline) Restore(data []byte) error {
	return errNotImplemented
}
