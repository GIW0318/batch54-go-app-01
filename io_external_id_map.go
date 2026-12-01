package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidSourceID = errors.New("invalid source id")
	ErrSourceExists    = errors.New("source already registered")
	ErrSourceNotFound  = errors.New("source not found")
	ErrSourceRetired   = errors.New("source generation has been retired")

	ErrInvalidExternalKey = errors.New("invalid external key")
	ErrInvalidHolder      = errors.New("invalid placeholder holder")
	ErrInvalidInternalID  = errors.New("invalid internal id")
	ErrInvalidBizType     = errors.New("invalid business type")

	ErrClaimTimeout        = errors.New("claim wait window elapsed")
	ErrPlaceholderNotFound = errors.New("placeholder not found")
	ErrPlaceholderState    = errors.New("placeholder state conflict")
	ErrPlaceholderExpired  = errors.New("placeholder has expired")
	ErrPlaceholderLimit    = errors.New("placeholder count limit reached")

	ErrMappingExists   = errors.New("mapping already confirmed for this external key")
	ErrMappingLimit    = errors.New("mapping count limit reached")
	ErrStaleGeneration = errors.New("placeholder belongs to an older source generation")
	ErrTypeConflict    = errors.New("business type differs from the confirmed mapping")

	ErrAdjudicationNotFound = errors.New("adjudication not found")
	ErrAdjudicationState    = errors.New("adjudication state conflict")
	ErrInvalidDecision      = errors.New("invalid adjudication decision")

	ErrBadSnapshot = errors.New("malformed external id map snapshot")
)

// Source states.
const (
	SourceStateActive  = "active"
	SourceStateRetired = "retired"
)

// Mapping states.
const (
	MappingStateConfirmed  = "confirmed"
	MappingStateSuperseded = "superseded"
	MappingStateReclaimed  = "reclaimed"
)

// Placeholder states.
const (
	PlaceholderStateHeld      = "held"
	PlaceholderStateConfirmed = "confirmed"
	PlaceholderStateReleased  = "released"
)

// Adjudication states and decisions.
const (
	AdjudicationStatePending  = "pending"
	AdjudicationStateKept     = "kept"
	AdjudicationStateReplaced = "replaced"

	DecisionKeep    = "keep"
	DecisionReplace = "replace"
)

// Claim outcomes.
const (
	ClaimOutcomeClaimed  = "claimed"
	ClaimOutcomeResolved = "resolved"
)

// MapConfig carries the limits of the external id map.
type MapConfig struct {
	PlaceholderTTL           time.Duration
	ClaimWait                time.Duration
	MaxMappingsPerSource     int
	MaxPlaceholdersPerSource int
}

// Source is one external system with a monotonically growing generation.
type Source struct {
	SourceID     string
	Generation   int
	State        string
	RegisteredAt time.Time
}

// Placeholder is the exclusive claim on one external key of a generation.
type Placeholder struct {
	PlaceholderID string
	SourceID      string
	Generation    int
	ExternalKey   string
	Holder        string
	State         string
	ClaimedAt     time.Time
	ExpiresAt     time.Time
	ReleasedAt    time.Time
	Reason        string
}

// ExternalIdMapping binds one external key of a generation to an internal id.
type ExternalIdMapping struct {
	MappingID           string
	SourceID            string
	Generation          int
	ExternalKey         string
	InternalID          string
	BizType             string
	State               string
	ConfirmedAt         time.Time
	SupersedesMappingID string
}

// Adjudication is a pending decision about a business type conflict.
type Adjudication struct {
	AdjudicationID      string
	SourceID            string
	Generation          int
	ExternalKey         string
	MappingID           string
	ExistingInternalID  string
	ExistingBizType     string
	RequestedInternalID string
	RequestedBizType    string
	State               string
	CreatedAt           time.Time
}

// ClaimResult reports whether the caller took the placeholder or resolved a mapping.
type ClaimResult struct {
	Placeholder Placeholder
	Mapping     ExternalIdMapping
	Outcome     string
}

// MappingResult is one entry of a batch resolution.
type MappingResult struct {
	ExternalKey string
	InternalID  string
	Mapped      bool
	Generation  int
}

// ImportExportExternalIdMap owns sources, placeholders, mappings and adjudications.
type ImportExportExternalIdMap struct {
	cfg MapConfig
}

// NewImportExportExternalIdMap builds an empty map with the given limits.
func NewImportExportExternalIdMap(cfg MapConfig) *ImportExportExternalIdMap {
	return &ImportExportExternalIdMap{cfg: cfg}
}

// Config returns the limits the map was built with.
func (c *ImportExportExternalIdMap) Config() MapConfig {
	return c.cfg
}

// SetNow moves the map clock used for placeholder expiry.
func (c *ImportExportExternalIdMap) SetNow(now time.Time) {
}

// RegisterSource registers an external system at generation one.
func (c *ImportExportExternalIdMap) RegisterSource(sourceID string) (Source, error) {
	return Source{}, errNotImplemented
}

// SourceState returns a copy of the source record.
func (c *ImportExportExternalIdMap) SourceState(sourceID string) (Source, bool) {
	return Source{}, false
}

// Claim takes the placeholder for one external key of the current generation.
func (c *ImportExportExternalIdMap) Claim(sourceID, externalKey, holder string) (ClaimResult, error) {
	return ClaimResult{}, errNotImplemented
}

// Release drops a placeholder after a failed import.
func (c *ImportExportExternalIdMap) Release(placeholderID, reason string) (Placeholder, error) {
	return Placeholder{}, errNotImplemented
}

// Confirm turns a held placeholder into a confirmed mapping.
func (c *ImportExportExternalIdMap) Confirm(placeholderID, internalID, bizType string) (ExternalIdMapping, error) {
	return ExternalIdMapping{}, errNotImplemented
}

// Lookup resolves one external key of the current generation.
func (c *ImportExportExternalIdMap) Lookup(sourceID, externalKey string) (ExternalIdMapping, bool) {
	return ExternalIdMapping{}, false
}

// ResolveBatch resolves many external keys of one source.
func (c *ImportExportExternalIdMap) ResolveBatch(sourceID string, keys []string) ([]MappingResult, error) {
	return nil, errNotImplemented
}

// Adjudicate decides one pending business type conflict.
func (c *ImportExportExternalIdMap) Adjudicate(adjudicationID, decision, internalID string) (Adjudication, error) {
	return Adjudication{}, errNotImplemented
}

// PendingAdjudications returns the open adjudications of a source.
func (c *ImportExportExternalIdMap) PendingAdjudications(sourceID string) []Adjudication {
	return nil
}

// RotateGeneration retires the current generation and reclaims its mappings.
func (c *ImportExportExternalIdMap) RotateGeneration(sourceID string) (Source, error) {
	return Source{}, errNotImplemented
}

// ExpirePlaceholders releases placeholders past their claim lifetime.
func (c *ImportExportExternalIdMap) ExpirePlaceholders(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// MappingCount returns the confirmed mappings of the current generation.
func (c *ImportExportExternalIdMap) MappingCount(sourceID string) int {
	return 0
}

// PlaceholderCount returns the live placeholders of a source.
func (c *ImportExportExternalIdMap) PlaceholderCount(sourceID string) int {
	return 0
}

// Snapshot serialises sources, placeholders, mappings and adjudications.
func (c *ImportExportExternalIdMap) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the map content with a snapshot payload.
func (c *ImportExportExternalIdMap) Restore(data []byte) error {
	return errNotImplemented
}
