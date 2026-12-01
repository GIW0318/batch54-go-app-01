package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

var (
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

type contentState struct {
	record  SourceRecord
	locales map[string]*localeState
	order   []string
}

type localeState struct {
	nextVersion       int
	versions          []TranslationRecord
	publishedVersion  int
	previousPublished int
	stale             bool
}

type snapshotDocument struct {
	SchemaVersion int               `json:"schema_version"`
	Contents      []snapshotContent `json:"contents"`
}

type snapshotContent struct {
	ContentID string           `json:"content_id"`
	Version   int              `json:"version"`
	UpdatedAt time.Time        `json:"updated_at"`
	Locales   []snapshotLocale `json:"locales"`
}

type snapshotLocale struct {
	Locale            string              `json:"locale"`
	NextVersion       int                 `json:"next_version"`
	Versions          []TranslationRecord `json:"versions"`
	PublishedVersion  int                 `json:"published_version"`
	PreviousPublished int                 `json:"previous_published"`
	Stale             bool                `json:"stale"`
}

// CollabLocalePipeline owns source versions and per-locale translations.
type CollabLocalePipeline struct {
	mu       sync.Mutex
	cfg      LocaleConfig
	now      time.Time
	contents map[string]*contentState
	order    []string
}

// NewCollabLocalePipeline builds an empty pipeline with the given budgets.
func NewCollabLocalePipeline(cfg LocaleConfig) *CollabLocalePipeline {
	return &CollabLocalePipeline{
		cfg:      cfg,
		contents: make(map[string]*contentState),
	}
}

// Config returns the budgets the pipeline was built with.
func (p *CollabLocalePipeline) Config() LocaleConfig {
	return p.cfg
}

// SetNow moves the pipeline clock used for version timestamps.
func (p *CollabLocalePipeline) SetNow(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.now = now
}

// RegisterSource creates or advances the source version of one content.
func (p *CollabLocalePipeline) RegisterSource(contentID string) (SourceRecord, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if isBlankIdentifier(contentID) {
		return SourceRecord{}, ErrInvalidContent
	}

	now := p.currentTimeLocked()
	content, exists := p.contents[contentID]
	if !exists {
		content = &contentState{
			record: SourceRecord{
				ContentID: contentID,
				Version:   1,
				UpdatedAt: now,
			},
			locales: make(map[string]*localeState),
		}
		p.contents[contentID] = content
		p.order = append(p.order, contentID)
		return content.record, nil
	}

	content.record.Version++
	content.record.UpdatedAt = now
	p.advanceSourceLocked(content, content.record.Version, now)
	return content.record, nil
}

// SourceVersion returns the current source version of one content.
func (p *CollabLocalePipeline) SourceVersion(contentID string) (SourceRecord, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	content, exists := p.contents[contentID]
	if !exists {
		return SourceRecord{}, ErrContentNotFound
	}
	return content.record, nil
}

// RollbackSource moves the source version back to an earlier version.
func (p *CollabLocalePipeline) RollbackSource(contentID string, version int) (SourceRecord, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	content, exists := p.contents[contentID]
	if !exists {
		return SourceRecord{}, ErrContentNotFound
	}
	if version <= 0 || version >= content.record.Version {
		return SourceRecord{}, ErrInvalidSourceVersion
	}

	now := p.currentTimeLocked()
	content.record.Version = version
	content.record.UpdatedAt = now
	for _, localeID := range content.order {
		p.restoreLocaleAfterRollbackLocked(content.locales[localeID], version, now)
	}
	return content.record, nil
}

// StartTranslation opens a draft bound to one source version.
func (p *CollabLocalePipeline) StartTranslation(contentID, locale string, sourceVersion int, text string) (TranslationRecord, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	content, exists := p.contents[contentID]
	if !exists {
		return TranslationRecord{}, ErrContentNotFound
	}
	if isBlankIdentifier(locale) {
		return TranslationRecord{}, ErrInvalidLocale
	}
	if sourceVersion <= 0 {
		return TranslationRecord{}, ErrInvalidSourceVersion
	}
	if sourceVersion != content.record.Version {
		return TranslationRecord{}, ErrStaleSource
	}
	if p.cfg.MaxVersionsPerLocale <= 0 {
		return TranslationRecord{}, ErrVersionLimit
	}

	localeStateValue, exists := content.locales[locale]
	if !exists {
		if p.cfg.MaxLocalesPerContent <= 0 || len(content.order) >= p.cfg.MaxLocalesPerContent {
			return TranslationRecord{}, ErrLocaleLimit
		}
		localeStateValue = &localeState{}
		content.locales[locale] = localeStateValue
		content.order = append(content.order, locale)
	}

	if err := p.makeRoomForDraftLocked(localeStateValue); err != nil {
		return TranslationRecord{}, err
	}

	newVersion := localeStateValue.nextVersion + 1
	now := p.currentTimeLocked()
	record := TranslationRecord{
		ContentID:     contentID,
		Locale:        locale,
		Version:       newVersion,
		SourceVersion: sourceVersion,
		Text:          text,
		State:         VersionStateDraft,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	localeStateValue.nextVersion = newVersion
	localeStateValue.versions = append(localeStateValue.versions, record)
	return record, nil
}

// SubmitTranslation sends a draft to review.
func (p *CollabLocalePipeline) SubmitTranslation(contentID, locale string, version int) (TranslationRecord, error) {
	return p.transitionTranslation(contentID, locale, version, VersionStateDraft, VersionStatePending)
}

// Approve marks a pending translation as reviewed.
func (p *CollabLocalePipeline) Approve(contentID, locale string, version int) (TranslationRecord, error) {
	return p.transitionTranslation(contentID, locale, version, VersionStatePending, VersionStateApproved)
}

// PublishLocale moves only this locale's published pointer.
func (p *CollabLocalePipeline) PublishLocale(contentID, locale string, version int) (TranslationRecord, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, localeStateValue, err := p.findTranslationLocked(contentID, locale, version)
	if err != nil {
		return TranslationRecord{}, err
	}
	if record.State != VersionStateApproved {
		return TranslationRecord{}, ErrStateConflict
	}

	content := p.contents[contentID]
	if record.SourceVersion != content.record.Version {
		return TranslationRecord{}, ErrSourceAdvanced
	}

	now := p.currentTimeLocked()
	if localeStateValue.publishedVersion != 0 && localeStateValue.publishedVersion != record.Version {
		localeStateValue.previousPublished = localeStateValue.publishedVersion
	}
	record.State = VersionStatePublished
	record.UpdatedAt = now
	if record.PublishedAt.IsZero() {
		record.PublishedAt = now
	}
	localeStateValue.publishedVersion = record.Version
	localeStateValue.stale = false
	return *record, nil
}

// MarkStale marks a locale's published translation as outdated.
func (p *CollabLocalePipeline) MarkStale(contentID, locale string) (LocaleStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	content, exists := p.contents[contentID]
	if !exists {
		return LocaleStatus{}, ErrContentNotFound
	}
	localeStateValue, exists := content.locales[locale]
	if !exists || localeStateValue.publishedVersion == 0 {
		return LocaleStatus{}, ErrNoPublished
	}

	record, index := findVersionLocked(localeStateValue, localeStateValue.publishedVersion)
	if record == nil {
		return LocaleStatus{}, ErrNoPublished
	}

	now := p.currentTimeLocked()
	record.State = VersionStateStale
	record.UpdatedAt = now
	localeStateValue.versions[index] = *record
	localeStateValue.stale = true
	return p.localeStatusLocked(content, locale), nil
}

// Fallback returns the last published translation of a locale.
func (p *CollabLocalePipeline) Fallback(contentID, locale string) (TranslationRecord, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	content, exists := p.contents[contentID]
	if !exists {
		return TranslationRecord{}, ErrNoPublished
	}
	localeStateValue, exists := content.locales[locale]
	if !exists || localeStateValue.publishedVersion == 0 {
		return TranslationRecord{}, ErrNoPublished
	}
	record, _ := findVersionLocked(localeStateValue, localeStateValue.publishedVersion)
	if record == nil {
		return TranslationRecord{}, ErrNoPublished
	}
	return *record, nil
}

// LocaleStatus returns the pointers of one locale.
func (p *CollabLocalePipeline) LocaleStatus(contentID, locale string) (LocaleStatus, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	content, exists := p.contents[contentID]
	if !exists {
		return LocaleStatus{}, false
	}
	status := p.localeStatusLocked(content, locale)
	return status, status.Locale != ""
}

// Locales lists the locales known for one content.
func (p *CollabLocalePipeline) Locales(contentID string) []LocaleStatus {
	p.mu.Lock()
	defer p.mu.Unlock()

	content, exists := p.contents[contentID]
	if !exists {
		return nil
	}
	result := make([]LocaleStatus, 0, len(content.order))
	for _, locale := range content.order {
		result = append(result, p.localeStatusLocked(content, locale))
	}
	return result
}

// Versions lists the translation versions of one locale.
func (p *CollabLocalePipeline) Versions(contentID, locale string) []TranslationRecord {
	p.mu.Lock()
	defer p.mu.Unlock()

	content, exists := p.contents[contentID]
	if !exists {
		return nil
	}
	localeStateValue, exists := content.locales[locale]
	if !exists {
		return nil
	}
	result := make([]TranslationRecord, len(localeStateValue.versions))
	copy(result, localeStateValue.versions)
	return result
}

// Snapshot serialises the pipeline for recovery.
func (p *CollabLocalePipeline) Snapshot() ([]byte, error) {
	p.mu.Lock()
	document := p.snapshotDocumentLocked()
	p.mu.Unlock()

	data, err := json.Marshal(document)
	if err != nil {
		return nil, fmt.Errorf("encode locale pipeline snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the pipeline content with a snapshot payload.
func (p *CollabLocalePipeline) Restore(data []byte) error {
	var document snapshotDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshotDocument(&document); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	contents := make(map[string]*contentState, len(document.Contents))
	contentOrder := make([]string, 0, len(document.Contents))
	for _, contentSnapshot := range document.Contents {
		content := &contentState{
			record: SourceRecord{
				ContentID: contentSnapshot.ContentID,
				Version:   contentSnapshot.Version,
				UpdatedAt: contentSnapshot.UpdatedAt,
			},
			locales: make(map[string]*localeState, len(contentSnapshot.Locales)),
			order:   make([]string, 0, len(contentSnapshot.Locales)),
		}
		for _, localeSnapshot := range contentSnapshot.Locales {
			versions := append([]TranslationRecord(nil), localeSnapshot.Versions...)
			content.locales[localeSnapshot.Locale] = &localeState{
				nextVersion:       localeSnapshot.NextVersion,
				versions:          versions,
				publishedVersion:  localeSnapshot.PublishedVersion,
				previousPublished: localeSnapshot.PreviousPublished,
				stale:             localeSnapshot.Stale,
			}
			content.order = append(content.order, localeSnapshot.Locale)
		}
		contents[contentSnapshot.ContentID] = content
		contentOrder = append(contentOrder, contentSnapshot.ContentID)
	}

	p.contents = contents
	p.order = contentOrder
	return nil
}

func (p *CollabLocalePipeline) transitionTranslation(contentID, locale string, version int, wantState, nextState string) (TranslationRecord, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	record, localeStateValue, err := p.findTranslationLocked(contentID, locale, version)
	if err != nil {
		return TranslationRecord{}, err
	}
	if record.State != wantState {
		return TranslationRecord{}, ErrStateConflict
	}

	now := p.currentTimeLocked()
	record.State = nextState
	record.UpdatedAt = now
	index := indexOfVersion(localeStateValue.versions, version)
	localeStateValue.versions[index] = *record
	return *record, nil
}

func (p *CollabLocalePipeline) findTranslationLocked(contentID, locale string, version int) (*TranslationRecord, *localeState, error) {
	content, exists := p.contents[contentID]
	if !exists {
		return nil, nil, ErrContentNotFound
	}
	localeStateValue, exists := content.locales[locale]
	if !exists {
		return nil, nil, ErrVersionNotFound
	}
	record, index := findVersionLocked(localeStateValue, version)
	if record == nil {
		return nil, nil, ErrVersionNotFound
	}
	_ = index
	return record, localeStateValue, nil
}

func (p *CollabLocalePipeline) currentTimeLocked() time.Time {
	if p.now.IsZero() {
		return time.Now().UTC()
	}
	return p.now
}

func (p *CollabLocalePipeline) advanceSourceLocked(content *contentState, newVersion int, now time.Time) {
	for _, localeID := range content.order {
		localeStateValue := content.locales[localeID]
		pointer, _ := findVersionLocked(localeStateValue, localeStateValue.publishedVersion)
		if pointer != nil && pointer.SourceVersion < newVersion {
			localeStateValue.stale = true
		}
		for index := range localeStateValue.versions {
			record := &localeStateValue.versions[index]
			if record.State == VersionStatePublished && record.SourceVersion < newVersion {
				record.State = VersionStateStale
				record.UpdatedAt = now
			}
		}
	}
}

func (p *CollabLocalePipeline) restoreLocaleAfterRollbackLocked(localeStateValue *localeState, targetVersion int, now time.Time) {
	currentPointer, currentIndex := findVersionLocked(localeStateValue, localeStateValue.publishedVersion)
	chosen := -1
	if currentPointer != nil && currentPointer.SourceVersion == targetVersion &&
		(currentPointer.State == VersionStatePublished || currentPointer.State == VersionStateStale) {
		chosen = currentIndex
	}

	if chosen == -1 {
		latestMatching := -1
		for index := range localeStateValue.versions {
			record := &localeStateValue.versions[index]
			if record.SourceVersion != targetVersion {
				continue
			}
			if record.State != VersionStatePublished && record.State != VersionStateStale {
				continue
			}
			if latestMatching == -1 || record.Version > localeStateValue.versions[latestMatching].Version {
				latestMatching = index
			}
		}
		chosen = latestMatching
	}

	if chosen == -1 {
		if currentPointer != nil && currentPointer.State == VersionStatePublished {
			localeStateValue.versions[currentIndex].State = VersionStateStale
			localeStateValue.versions[currentIndex].UpdatedAt = now
		}
		if localeStateValue.publishedVersion != 0 {
			localeStateValue.stale = true
		}
		return
	}

	chosenRecord := &localeStateValue.versions[chosen]
	oldPointer := localeStateValue.publishedVersion
	if oldPointer != 0 && oldPointer != chosenRecord.Version {
		localeStateValue.previousPublished = oldPointer
		localeStateValue.publishedVersion = chosenRecord.Version
	}
	localeStateValue.stale = false

	for index := range localeStateValue.versions {
		record := &localeStateValue.versions[index]
		if record.SourceVersion == targetVersion &&
			(record.State == VersionStatePublished || record.State == VersionStateStale) {
			record.State = VersionStatePublished
			record.UpdatedAt = now
			continue
		}
		if record.State == VersionStatePublished && record.SourceVersion != targetVersion {
			record.State = VersionStateStale
			record.UpdatedAt = now
		}
	}
}

func (p *CollabLocalePipeline) makeRoomForDraftLocked(localeStateValue *localeState) error {
	maxVersions := p.cfg.MaxVersionsPerLocale
	for len(localeStateValue.versions) >= maxVersions {
		oldestDraft := -1
		for index := range localeStateValue.versions {
			if localeStateValue.versions[index].State == VersionStateDraft {
				oldestDraft = index
				break
			}
		}
		if oldestDraft == -1 {
			return ErrVersionLimit
		}
		localeStateValue.versions = append(
			localeStateValue.versions[:oldestDraft],
			localeStateValue.versions[oldestDraft+1:]...,
		)
	}
	return nil
}

func (p *CollabLocalePipeline) localeStatusLocked(content *contentState, locale string) LocaleStatus {
	status := LocaleStatus{
		ContentID:     content.record.ContentID,
		Locale:        locale,
		SourceVersion: content.record.Version,
	}
	localeStateValue := content.locales[locale]
	if localeStateValue == nil {
		status.State = LocaleStateMissing
		return status
	}

	status.PublishedVersion = localeStateValue.publishedVersion
	status.PreviousPublished = localeStateValue.previousPublished

	for index := range localeStateValue.versions {
		record := &localeStateValue.versions[index]
		switch record.State {
		case VersionStateDraft:
			if record.Version > status.DraftVersion {
				status.DraftVersion = record.Version
			}
		case VersionStatePending, VersionStateApproved:
			if record.Version > status.PendingVersion {
				status.PendingVersion = record.Version
			}
		}
	}

	publishedRecord, _ := findVersionLocked(localeStateValue, localeStateValue.publishedVersion)
	if publishedRecord != nil {
		status.PublishedSourceVersion = publishedRecord.SourceVersion
	}
	status.Stale = localeStateValue.stale ||
		(publishedRecord != nil && publishedRecord.State == VersionStateStale)

	switch {
	case status.Stale:
		status.State = LocaleStateStale
	case status.PublishedVersion != 0:
		status.State = LocaleStatePublished
	case status.PendingVersion != 0:
		status.State = LocaleStatePendingReview
	case status.DraftVersion != 0:
		status.State = LocaleStateTranslating
	default:
		status.State = LocaleStateMissing
	}
	return status
}

func (p *CollabLocalePipeline) snapshotDocumentLocked() snapshotDocument {
	document := snapshotDocument{SchemaVersion: 1}
	for _, contentID := range p.order {
		content := p.contents[contentID]
		if content == nil {
			continue
		}
		contentSnapshot := snapshotContent{
			ContentID: content.record.ContentID,
			Version:   content.record.Version,
			UpdatedAt: content.record.UpdatedAt,
			Locales:   make([]snapshotLocale, 0, len(content.order)),
		}
		for _, localeID := range content.order {
			localeStateValue := content.locales[localeID]
			localeSnapshot := snapshotLocale{
				Locale:            localeID,
				NextVersion:       localeStateValue.nextVersion,
				Versions:          append([]TranslationRecord(nil), localeStateValue.versions...),
				PublishedVersion:  localeStateValue.publishedVersion,
				PreviousPublished: localeStateValue.previousPublished,
				Stale:             localeStateValue.stale,
			}
			contentSnapshot.Locales = append(contentSnapshot.Locales, localeSnapshot)
		}
		document.Contents = append(document.Contents, contentSnapshot)
	}
	return document
}

func findVersionLocked(localeStateValue *localeState, version int) (*TranslationRecord, int) {
	for index := range localeStateValue.versions {
		if localeStateValue.versions[index].Version == version {
			return &localeStateValue.versions[index], index
		}
	}
	return nil, -1
}

func indexOfVersion(versions []TranslationRecord, version int) int {
	for index := range versions {
		if versions[index].Version == version {
			return index
		}
	}
	return -1
}

func isBlankIdentifier(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validTranslationState(state string) bool {
	switch state {
	case VersionStateDraft,
		VersionStatePending,
		VersionStateApproved,
		VersionStatePublished,
		VersionStateStale:
		return true
	default:
		return false
	}
}

func validateSnapshotDocument(document *snapshotDocument) error {
	contentIDs := make(map[string]struct{}, len(document.Contents))
	for _, content := range document.Contents {
		if isBlankIdentifier(content.ContentID) || content.Version <= 0 {
			return fmt.Errorf("invalid source content")
		}
		if _, exists := contentIDs[content.ContentID]; exists {
			return fmt.Errorf("duplicate content %q", content.ContentID)
		}
		contentIDs[content.ContentID] = struct{}{}

		localeIDs := make(map[string]struct{}, len(content.Locales))
		for _, locale := range content.Locales {
			if isBlankIdentifier(locale.Locale) {
				return fmt.Errorf("invalid locale")
			}
			if _, exists := localeIDs[locale.Locale]; exists {
				return fmt.Errorf("duplicate locale %q", locale.Locale)
			}
			localeIDs[locale.Locale] = struct{}{}

			versionIDs := make(map[int]struct{}, len(locale.Versions))
			maxVersion := 0
			for _, record := range locale.Versions {
				if record.Version <= 0 || record.SourceVersion <= 0 || !validTranslationState(record.State) {
					return fmt.Errorf("invalid translation version")
				}
				if record.ContentID != content.ContentID || record.Locale != locale.Locale {
					return fmt.Errorf("translation identity mismatch")
				}
				if _, exists := versionIDs[record.Version]; exists {
					return fmt.Errorf("duplicate translation version %d", record.Version)
				}
				versionIDs[record.Version] = struct{}{}
				if record.Version > maxVersion {
					maxVersion = record.Version
				}
			}
			if locale.NextVersion < maxVersion {
				return fmt.Errorf("invalid translation version counter")
			}
			if locale.Stale && locale.PublishedVersion == 0 {
				return fmt.Errorf("stale locale without published pointer")
			}

			publishedRecord := findRecordInSlice(locale.Versions, locale.PublishedVersion)
			if locale.PublishedVersion != 0 {
				if publishedRecord == nil {
					return fmt.Errorf("missing published pointer target")
				}
				if publishedRecord.State != VersionStatePublished && publishedRecord.State != VersionStateStale {
					return fmt.Errorf("published pointer targets non-published version")
				}
				if locale.Stale != (publishedRecord.State == VersionStateStale) {
					return fmt.Errorf("stale marker disagrees with published version state")
				}
			}
			if locale.PreviousPublished != 0 {
				previousRecord := findRecordInSlice(locale.Versions, locale.PreviousPublished)
				if previousRecord == nil {
					return fmt.Errorf("missing previous published pointer target")
				}
				if previousRecord.State != VersionStatePublished && previousRecord.State != VersionStateStale {
					return fmt.Errorf("previous published pointer targets non-published version")
				}
			}
		}
	}
	return nil
}

func findRecordInSlice(versions []TranslationRecord, version int) *TranslationRecord {
	for index := range versions {
		if versions[index].Version == version {
			return &versions[index]
		}
	}
	return nil
}
