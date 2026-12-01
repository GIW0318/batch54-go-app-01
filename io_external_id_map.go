package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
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

const (
	snapshotVersion          = 1
	placeholderReasonExpired = "expired"
	placeholderReasonRotated = "generation-rotated"
	claimArrivalJoinWindow   = 5 * time.Millisecond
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

type idKey struct {
	SourceID    string
	Generation  int
	ExternalKey string
}

type idMapState struct {
	seq                      uint64
	sources                  map[string]Source
	placeholders             map[string]Placeholder
	mappings                 map[string]ExternalIdMapping
	adjudications            map[string]Adjudication
	placeholderIndex         map[idKey]string
	mappingIndex             map[idKey]string
	expiredPlaceholders      map[string]bool
	adjudicationPlaceholders map[string]string
	claimArrivals            map[idKey]uint64
}

func newIDMapState() *idMapState {
	return &idMapState{
		sources:                  make(map[string]Source),
		placeholders:             make(map[string]Placeholder),
		mappings:                 make(map[string]ExternalIdMapping),
		adjudications:            make(map[string]Adjudication),
		placeholderIndex:         make(map[idKey]string),
		mappingIndex:             make(map[idKey]string),
		expiredPlaceholders:      make(map[string]bool),
		adjudicationPlaceholders: make(map[string]string),
		claimArrivals:            make(map[idKey]uint64),
	}
}

func (s *idMapState) noteClaimArrival(key idKey) uint64 {
	s.claimArrivals[key]++
	return s.claimArrivals[key]
}

func (s *idMapState) nextID(prefix string) string {
	s.seq++
	return fmt.Sprintf("%s-%d", prefix, s.seq)
}

func (s *idMapState) countLivePlaceholders(sourceID string, generation int, now time.Time) int {
	count := 0
	for _, placeholder := range s.placeholders {
		if placeholder.SourceID != sourceID || placeholder.Generation != generation {
			continue
		}
		if placeholder.State == PlaceholderStateHeld && !now.After(placeholder.ExpiresAt) {
			count++
		}
	}
	return count
}

func (s *idMapState) countConfirmedMappings(sourceID string, generation int) int {
	count := 0
	for _, mapping := range s.mappings {
		if mapping.SourceID == sourceID && mapping.Generation == generation && mapping.State == MappingStateConfirmed {
			count++
		}
	}
	return count
}

func (s *idMapState) mappingForKey(sourceID string, generation int, externalKey string) (ExternalIdMapping, bool) {
	mappingID, ok := s.mappingIndex[idKey{SourceID: sourceID, Generation: generation, ExternalKey: externalKey}]
	if !ok {
		return ExternalIdMapping{}, false
	}
	mapping, ok := s.mappings[mappingID]
	if !ok || mapping.State != MappingStateConfirmed {
		return ExternalIdMapping{}, false
	}
	return mapping, true
}

func (s *idMapState) createPlaceholder(source Source, externalKey, holder string, now time.Time, cfg MapConfig) (Placeholder, error) {
	live := s.countLivePlaceholders(source.SourceID, source.Generation, now)
	if cfg.MaxPlaceholdersPerSource > 0 && live >= cfg.MaxPlaceholdersPerSource {
		return Placeholder{}, ErrPlaceholderLimit
	}

	placeholderID := s.nextID("placeholder")
	placeholder := Placeholder{
		PlaceholderID: placeholderID,
		SourceID:      source.SourceID,
		Generation:    source.Generation,
		ExternalKey:   externalKey,
		Holder:        holder,
		State:         PlaceholderStateHeld,
		ClaimedAt:     now,
		ExpiresAt:     now.Add(cfg.PlaceholderTTL),
	}
	s.placeholders[placeholderID] = placeholder
	s.placeholderIndex[idKey{
		SourceID:    source.SourceID,
		Generation:  source.Generation,
		ExternalKey: externalKey,
	}] = placeholderID
	return placeholder, nil
}

func (s *idMapState) createMapping(placeholder Placeholder, internalID, bizType string, now time.Time) ExternalIdMapping {
	mappingID := s.nextID("mapping")
	return ExternalIdMapping{
		MappingID:   mappingID,
		SourceID:    placeholder.SourceID,
		Generation:  placeholder.Generation,
		ExternalKey: placeholder.ExternalKey,
		InternalID:  internalID,
		BizType:     bizType,
		State:       MappingStateConfirmed,
		ConfirmedAt: now,
	}
}

func (s *idMapState) createAdjudication(placeholder Placeholder, existing ExternalIdMapping, requestedInternalID, requestedBizType string, now time.Time) Adjudication {
	adjudicationID := s.nextID("adjudication")
	return Adjudication{
		AdjudicationID:      adjudicationID,
		SourceID:            placeholder.SourceID,
		Generation:          placeholder.Generation,
		ExternalKey:         placeholder.ExternalKey,
		MappingID:           existing.MappingID,
		ExistingInternalID:  existing.InternalID,
		ExistingBizType:     existing.BizType,
		RequestedInternalID: requestedInternalID,
		RequestedBizType:    requestedBizType,
		State:               AdjudicationStatePending,
		CreatedAt:           now,
	}
}

func (s *idMapState) expirePlaceholders(now time.Time) int {
	count := 0
	for placeholderID, placeholder := range s.placeholders {
		if placeholder.State != PlaceholderStateHeld || now.Before(placeholder.ExpiresAt) {
			continue
		}

		placeholder.State = PlaceholderStateReleased
		placeholder.ReleasedAt = now
		if placeholder.Reason == "" {
			placeholder.Reason = placeholderReasonExpired
		}
		s.placeholders[placeholderID] = placeholder
		s.expiredPlaceholders[placeholderID] = true
		delete(s.placeholderIndex, idKey{
			SourceID:    placeholder.SourceID,
			Generation:  placeholder.Generation,
			ExternalKey: placeholder.ExternalKey,
		})
		count++
	}
	return count
}

// ImportExportExternalIdMap owns sources, placeholders, mappings and adjudications.
type ImportExportExternalIdMap struct {
	cfg   MapConfig
	mu    sync.Mutex
	cond  sync.Cond
	now   time.Time
	state *idMapState
}

// NewImportExportExternalIdMap builds an empty map with the given limits.
func NewImportExportExternalIdMap(cfg MapConfig) *ImportExportExternalIdMap {
	c := &ImportExportExternalIdMap{
		cfg:   cfg,
		state: newIDMapState(),
	}
	c.cond.L = &c.mu
	return c
}

// Config returns the limits the map was built with.
func (c *ImportExportExternalIdMap) Config() MapConfig {
	return c.cfg
}

// SetNow moves the map clock used for placeholder expiry.
func (c *ImportExportExternalIdMap) SetNow(now time.Time) {
	c.mu.Lock()
	c.now = now
	c.mu.Unlock()
}

func (c *ImportExportExternalIdMap) currentTimeLocked() time.Time {
	if !c.now.IsZero() {
		return c.now
	}
	return time.Now()
}

func (c *ImportExportExternalIdMap) expirePlaceholdersLocked(now time.Time) int {
	count := c.state.expirePlaceholders(now)
	if count > 0 {
		c.cond.Broadcast()
	}
	return count
}

// RegisterSource registers an external system at generation one.
func (c *ImportExportExternalIdMap) RegisterSource(sourceID string) (Source, error) {
	if strings.TrimSpace(sourceID) == "" {
		return Source{}, ErrInvalidSourceID
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if _, exists := c.state.sources[sourceID]; exists {
		return Source{}, ErrSourceExists
	}

	source := Source{
		SourceID:     sourceID,
		Generation:   1,
		State:        SourceStateActive,
		RegisteredAt: c.currentTimeLocked(),
	}
	c.state.sources[sourceID] = source
	return source, nil
}

// SourceState returns a copy of the source record.
func (c *ImportExportExternalIdMap) SourceState(sourceID string) (Source, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	source, ok := c.state.sources[sourceID]
	return source, ok
}

// Claim takes the placeholder for one external key of the current generation.
func (c *ImportExportExternalIdMap) Claim(sourceID, externalKey, holder string) (ClaimResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	source, ok := c.state.sources[sourceID]
	if !ok {
		return ClaimResult{}, ErrSourceNotFound
	}
	if source.State != SourceStateActive {
		return ClaimResult{}, ErrSourceRetired
	}
	if strings.TrimSpace(externalKey) == "" {
		return ClaimResult{}, ErrInvalidExternalKey
	}
	if strings.TrimSpace(holder) == "" {
		return ClaimResult{}, ErrInvalidHolder
	}

	initialKey := idKey{SourceID: sourceID, Generation: source.Generation, ExternalKey: externalKey}
	arrivalNumber := c.state.noteClaimArrival(initialKey)
	c.cond.Broadcast()

	waitWindow := c.cfg.ClaimWait
	deadline := time.Now().Add(waitWindow)
	timer := time.AfterFunc(waitWindow, c.cond.Broadcast)
	defer timer.Stop()

	waitedPlaceholderID := ""
	for {
		now := c.currentTimeLocked()
		c.expirePlaceholdersLocked(now)

		source, ok = c.state.sources[sourceID]
		if !ok {
			return ClaimResult{}, ErrSourceNotFound
		}
		if source.State != SourceStateActive {
			return ClaimResult{}, ErrSourceRetired
		}

		key := idKey{SourceID: sourceID, Generation: source.Generation, ExternalKey: externalKey}

		if waitedPlaceholderID != "" {
			if waited, exists := c.state.placeholders[waitedPlaceholderID]; exists {
				switch waited.State {
				case PlaceholderStateConfirmed:
					if mapping, ok := c.state.mappingForKey(waited.SourceID, waited.Generation, waited.ExternalKey); ok {
						return ClaimResult{
							Outcome:     ClaimOutcomeResolved,
							Placeholder: waited,
							Mapping:     mapping,
						}, nil
					}
				case PlaceholderStateReleased:
					waitedPlaceholderID = ""
				}
			} else {
				waitedPlaceholderID = ""
			}
		}

		activePlaceholderID := c.state.placeholderIndex[key]
		if activePlaceholderID == "" {
			placeholder, err := c.state.createPlaceholder(source, externalKey, holder, now, c.cfg)
			if err != nil {
				return ClaimResult{}, err
			}
			c.waitForClaimArrivalLocked(key, arrivalNumber+1, claimArrivalJoinWindow)
			return ClaimResult{Outcome: ClaimOutcomeClaimed, Placeholder: placeholder}, nil
		}

		active := c.state.placeholders[activePlaceholderID]
		if active.Holder == holder {
			return ClaimResult{Outcome: ClaimOutcomeClaimed, Placeholder: active}, nil
		}

		if waitedPlaceholderID == "" {
			waitedPlaceholderID = activePlaceholderID
		}
		if !time.Now().Before(deadline) {
			return ClaimResult{}, ErrClaimTimeout
		}
		c.cond.Wait()
	}
}

func (c *ImportExportExternalIdMap) waitForClaimArrivalLocked(key idKey, target uint64, window time.Duration) {
	if window <= 0 {
		return
	}

	deadline := time.Now().Add(window)
	timer := time.AfterFunc(window, c.cond.Broadcast)
	defer timer.Stop()

	for c.state.claimArrivals[key] < target && time.Now().Before(deadline) {
		c.cond.Wait()
	}
}

// Release drops a placeholder after a failed import.
func (c *ImportExportExternalIdMap) Release(placeholderID, reason string) (Placeholder, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	placeholder, ok := c.state.placeholders[placeholderID]
	if !ok {
		return Placeholder{}, ErrPlaceholderNotFound
	}
	if placeholder.State != PlaceholderStateHeld {
		return Placeholder{}, ErrPlaceholderState
	}

	placeholder.State = PlaceholderStateReleased
	placeholder.ReleasedAt = c.currentTimeLocked()
	placeholder.Reason = reason
	c.state.placeholders[placeholderID] = placeholder
	delete(c.state.placeholderIndex, idKey{
		SourceID:    placeholder.SourceID,
		Generation:  placeholder.Generation,
		ExternalKey: placeholder.ExternalKey,
	})
	c.cond.Broadcast()

	return placeholder, nil
}

// Confirm turns a held placeholder into a confirmed mapping.
func (c *ImportExportExternalIdMap) Confirm(placeholderID, internalID, bizType string) (ExternalIdMapping, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	placeholder, ok := c.state.placeholders[placeholderID]
	if !ok {
		return ExternalIdMapping{}, ErrPlaceholderNotFound
	}

	source, ok := c.state.sources[placeholder.SourceID]
	if !ok {
		return ExternalIdMapping{}, ErrSourceNotFound
	}
	if source.Generation != placeholder.Generation {
		return ExternalIdMapping{}, ErrStaleGeneration
	}
	if c.state.expiredPlaceholders[placeholderID] {
		return ExternalIdMapping{}, ErrPlaceholderExpired
	}
	if placeholder.State != PlaceholderStateHeld {
		return ExternalIdMapping{}, ErrPlaceholderState
	}

	now := c.currentTimeLocked()
	if !now.Before(placeholder.ExpiresAt) {
		return ExternalIdMapping{}, ErrPlaceholderExpired
	}
	if strings.TrimSpace(internalID) == "" {
		return ExternalIdMapping{}, ErrInvalidInternalID
	}
	if strings.TrimSpace(bizType) == "" {
		return ExternalIdMapping{}, ErrInvalidBizType
	}

	key := idKey{
		SourceID:    placeholder.SourceID,
		Generation:  placeholder.Generation,
		ExternalKey: placeholder.ExternalKey,
	}

	if existingID, exists := c.state.mappingIndex[key]; exists {
		existing := c.state.mappings[existingID]
		if existing.BizType == bizType {
			return ExternalIdMapping{}, ErrMappingExists
		}

		adjudication := c.state.createAdjudication(placeholder, existing, internalID, bizType, now)
		c.state.adjudications[adjudication.AdjudicationID] = adjudication
		c.state.adjudicationPlaceholders[adjudication.AdjudicationID] = placeholder.PlaceholderID
		return ExternalIdMapping{}, ErrTypeConflict
	}

	mappingCount := c.state.countConfirmedMappings(placeholder.SourceID, placeholder.Generation)
	if c.cfg.MaxMappingsPerSource > 0 && mappingCount >= c.cfg.MaxMappingsPerSource {
		return ExternalIdMapping{}, ErrMappingLimit
	}

	mapping := c.state.createMapping(placeholder, internalID, bizType, now)
	c.state.mappings[mapping.MappingID] = mapping
	c.state.mappingIndex[key] = mapping.MappingID

	placeholder.State = PlaceholderStateConfirmed
	c.state.placeholders[placeholderID] = placeholder
	delete(c.state.placeholderIndex, key)
	c.cond.Broadcast()

	return mapping, nil
}

// Lookup resolves one external key of the current generation.
func (c *ImportExportExternalIdMap) Lookup(sourceID, externalKey string) (ExternalIdMapping, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	source, ok := c.state.sources[sourceID]
	if !ok {
		return ExternalIdMapping{}, false
	}
	return c.state.mappingForKey(sourceID, source.Generation, externalKey)
}

// ResolveBatch resolves many external keys of one source.
func (c *ImportExportExternalIdMap) ResolveBatch(sourceID string, keys []string) ([]MappingResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	source, ok := c.state.sources[sourceID]
	if !ok {
		return nil, ErrSourceNotFound
	}

	results := make([]MappingResult, 0, len(keys))
	for _, externalKey := range keys {
		result := MappingResult{
			ExternalKey: externalKey,
			Generation:  source.Generation,
		}
		if mapping, ok := c.state.mappingForKey(sourceID, source.Generation, externalKey); ok {
			result.InternalID = mapping.InternalID
			result.Mapped = true
		}
		results = append(results, result)
	}
	return results, nil
}

// Adjudicate decides one pending business type conflict.
func (c *ImportExportExternalIdMap) Adjudicate(adjudicationID, decision, internalID string) (Adjudication, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	adjudication, ok := c.state.adjudications[adjudicationID]
	if !ok {
		return Adjudication{}, ErrAdjudicationNotFound
	}
	if adjudication.State != AdjudicationStatePending {
		return Adjudication{}, ErrAdjudicationState
	}
	if decision != DecisionKeep && decision != DecisionReplace {
		return Adjudication{}, ErrInvalidDecision
	}

	now := c.currentTimeLocked()
	switch decision {
	case DecisionKeep:
		adjudication.State = AdjudicationStateKept
		c.state.adjudications[adjudicationID] = adjudication
		c.cond.Broadcast()
		return adjudication, nil

	case DecisionReplace:
		if strings.TrimSpace(internalID) == "" {
			return Adjudication{}, ErrInvalidInternalID
		}

		original, ok := c.state.mappings[adjudication.MappingID]
		if !ok {
			return Adjudication{}, ErrBadSnapshot
		}

		key := idKey{
			SourceID:    adjudication.SourceID,
			Generation:  adjudication.Generation,
			ExternalKey: adjudication.ExternalKey,
		}

		original.State = MappingStateSuperseded
		c.state.mappings[original.MappingID] = original

		replacement := ExternalIdMapping{
			MappingID:           c.state.nextID("mapping"),
			SourceID:            adjudication.SourceID,
			Generation:          adjudication.Generation,
			ExternalKey:         adjudication.ExternalKey,
			InternalID:          internalID,
			BizType:             adjudication.RequestedBizType,
			State:               MappingStateConfirmed,
			ConfirmedAt:         now,
			SupersedesMappingID: original.MappingID,
		}
		c.state.mappings[replacement.MappingID] = replacement
		c.state.mappingIndex[key] = replacement.MappingID

		adjudication.State = AdjudicationStateReplaced
		c.state.adjudications[adjudicationID] = adjudication

		if placeholderID := c.state.adjudicationPlaceholders[adjudicationID]; placeholderID != "" {
			if placeholder, exists := c.state.placeholders[placeholderID]; exists && placeholder.State == PlaceholderStateHeld {
				placeholder.State = PlaceholderStateConfirmed
				c.state.placeholders[placeholderID] = placeholder
				delete(c.state.placeholderIndex, idKey{
					SourceID:    placeholder.SourceID,
					Generation:  placeholder.Generation,
					ExternalKey: placeholder.ExternalKey,
				})
			}
		}

		c.cond.Broadcast()
		return adjudication, nil
	}

	return Adjudication{}, ErrInvalidDecision
}

// PendingAdjudications returns the open adjudications of a source.
func (c *ImportExportExternalIdMap) PendingAdjudications(sourceID string) []Adjudication {
	c.mu.Lock()
	defer c.mu.Unlock()

	pending := make([]Adjudication, 0)
	for _, adjudication := range c.state.adjudications {
		if adjudication.SourceID == sourceID && adjudication.State == AdjudicationStatePending {
			pending = append(pending, adjudication)
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		if pending[i].CreatedAt.Equal(pending[j].CreatedAt) {
			return pending[i].AdjudicationID < pending[j].AdjudicationID
		}
		return pending[i].CreatedAt.Before(pending[j].CreatedAt)
	})
	return pending
}

// RotateGeneration retires the current generation and reclaims its mappings.
func (c *ImportExportExternalIdMap) RotateGeneration(sourceID string) (Source, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	source, ok := c.state.sources[sourceID]
	if !ok {
		return Source{}, ErrSourceNotFound
	}

	source.Generation++
	c.state.sources[sourceID] = source
	now := c.currentTimeLocked()

	for placeholderID, placeholder := range c.state.placeholders {
		if placeholder.SourceID != sourceID || placeholder.Generation >= source.Generation {
			continue
		}
		if placeholder.State == PlaceholderStateHeld {
			placeholder.State = PlaceholderStateReleased
			placeholder.ReleasedAt = now
			placeholder.Reason = placeholderReasonRotated
			c.state.placeholders[placeholderID] = placeholder
		}
		delete(c.state.placeholderIndex, idKey{
			SourceID:    placeholder.SourceID,
			Generation:  placeholder.Generation,
			ExternalKey: placeholder.ExternalKey,
		})
	}

	for mappingID, mapping := range c.state.mappings {
		if mapping.SourceID != sourceID || mapping.Generation >= source.Generation {
			continue
		}
		mapping.State = MappingStateReclaimed
		c.state.mappings[mappingID] = mapping
		delete(c.state.mappingIndex, idKey{
			SourceID:    mapping.SourceID,
			Generation:  mapping.Generation,
			ExternalKey: mapping.ExternalKey,
		})
	}

	c.cond.Broadcast()
	return source, nil
}

// ExpirePlaceholders releases placeholders past their claim lifetime.
func (c *ImportExportExternalIdMap) ExpirePlaceholders(now time.Time) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.expirePlaceholdersLocked(now), nil
}

// MappingCount returns the confirmed mappings of the current generation.
func (c *ImportExportExternalIdMap) MappingCount(sourceID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	source, ok := c.state.sources[sourceID]
	if !ok {
		return 0
	}
	return c.state.countConfirmedMappings(sourceID, source.Generation)
}

// PlaceholderCount returns the live placeholders of a source.
func (c *ImportExportExternalIdMap) PlaceholderCount(sourceID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	source, ok := c.state.sources[sourceID]
	if !ok {
		return 0
	}
	return c.state.countLivePlaceholders(sourceID, source.Generation, c.currentTimeLocked())
}

type snapshotPayload struct {
	Version                  int                 `json:"version"`
	Seq                      uint64              `json:"seq"`
	Sources                  []Source            `json:"sources"`
	Placeholders             []Placeholder       `json:"placeholders"`
	Mappings                 []ExternalIdMapping `json:"mappings"`
	Adjudications            []Adjudication      `json:"adjudications"`
	ExpiredPlaceholders      []string            `json:"expired_placeholders,omitempty"`
	AdjudicationPlaceholders map[string]string   `json:"adjudication_placeholders,omitempty"`
}

func (s *idMapState) snapshotPayload() snapshotPayload {
	payload := snapshotPayload{
		Version:                  snapshotVersion,
		Seq:                      s.seq,
		Sources:                  make([]Source, 0, len(s.sources)),
		Placeholders:             make([]Placeholder, 0, len(s.placeholders)),
		Mappings:                 make([]ExternalIdMapping, 0, len(s.mappings)),
		Adjudications:            make([]Adjudication, 0, len(s.adjudications)),
		ExpiredPlaceholders:      make([]string, 0, len(s.expiredPlaceholders)),
		AdjudicationPlaceholders: make(map[string]string, len(s.adjudicationPlaceholders)),
	}

	for _, source := range s.sources {
		payload.Sources = append(payload.Sources, source)
	}
	sort.Slice(payload.Sources, func(i, j int) bool {
		return payload.Sources[i].SourceID < payload.Sources[j].SourceID
	})

	for _, placeholder := range s.placeholders {
		payload.Placeholders = append(payload.Placeholders, placeholder)
	}
	sort.Slice(payload.Placeholders, func(i, j int) bool {
		return payload.Placeholders[i].PlaceholderID < payload.Placeholders[j].PlaceholderID
	})

	for _, mapping := range s.mappings {
		payload.Mappings = append(payload.Mappings, mapping)
	}
	sort.Slice(payload.Mappings, func(i, j int) bool {
		return payload.Mappings[i].MappingID < payload.Mappings[j].MappingID
	})

	for _, adjudication := range s.adjudications {
		payload.Adjudications = append(payload.Adjudications, adjudication)
	}
	sort.Slice(payload.Adjudications, func(i, j int) bool {
		return payload.Adjudications[i].AdjudicationID < payload.Adjudications[j].AdjudicationID
	})

	for placeholderID, expired := range s.expiredPlaceholders {
		if expired {
			payload.ExpiredPlaceholders = append(payload.ExpiredPlaceholders, placeholderID)
		}
	}
	sort.Strings(payload.ExpiredPlaceholders)

	for adjudicationID, placeholderID := range s.adjudicationPlaceholders {
		payload.AdjudicationPlaceholders[adjudicationID] = placeholderID
	}

	return payload
}

// Snapshot serialises sources, placeholders, mappings and adjudications.
func (c *ImportExportExternalIdMap) Snapshot() ([]byte, error) {
	c.mu.Lock()
	payload := c.state.snapshotPayload()
	c.mu.Unlock()

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

func validSnapshotState(state string, allowed ...string) bool {
	for _, candidate := range allowed {
		if state == candidate {
			return true
		}
	}
	return false
}

func stateFromSnapshot(payload snapshotPayload) (*idMapState, error) {
	if payload.Version != snapshotVersion {
		return nil, ErrBadSnapshot
	}

	state := newIDMapState()
	state.seq = payload.Seq

	for _, source := range payload.Sources {
		if strings.TrimSpace(source.SourceID) == "" || source.Generation < 1 || source.State == "" || source.RegisteredAt.IsZero() {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.sources[source.SourceID]; exists {
			return nil, ErrBadSnapshot
		}
		state.sources[source.SourceID] = source
	}

	for _, placeholder := range payload.Placeholders {
		if placeholder.PlaceholderID == "" || placeholder.SourceID == "" ||
			strings.TrimSpace(placeholder.ExternalKey) == "" || strings.TrimSpace(placeholder.Holder) == "" ||
			placeholder.Generation < 1 || placeholder.ClaimedAt.IsZero() || placeholder.ExpiresAt.IsZero() ||
			!validSnapshotState(placeholder.State, PlaceholderStateHeld, PlaceholderStateConfirmed, PlaceholderStateReleased) {
			return nil, ErrBadSnapshot
		}
		source, ok := state.sources[placeholder.SourceID]
		if !ok || placeholder.Generation > source.Generation {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.placeholders[placeholder.PlaceholderID]; exists {
			return nil, ErrBadSnapshot
		}
		state.placeholders[placeholder.PlaceholderID] = placeholder

		if placeholder.State == PlaceholderStateHeld {
			key := idKey{
				SourceID:    placeholder.SourceID,
				Generation:  placeholder.Generation,
				ExternalKey: placeholder.ExternalKey,
			}
			if _, exists := state.placeholderIndex[key]; exists {
				return nil, ErrBadSnapshot
			}
			state.placeholderIndex[key] = placeholder.PlaceholderID
		}
	}

	for _, mapping := range payload.Mappings {
		if mapping.MappingID == "" || mapping.SourceID == "" || mapping.Generation < 1 ||
			strings.TrimSpace(mapping.ExternalKey) == "" || strings.TrimSpace(mapping.InternalID) == "" ||
			strings.TrimSpace(mapping.BizType) == "" || mapping.ConfirmedAt.IsZero() ||
			!validSnapshotState(mapping.State, MappingStateConfirmed, MappingStateSuperseded, MappingStateReclaimed) {
			return nil, ErrBadSnapshot
		}
		source, ok := state.sources[mapping.SourceID]
		if !ok || mapping.Generation > source.Generation {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.mappings[mapping.MappingID]; exists {
			return nil, ErrBadSnapshot
		}
		state.mappings[mapping.MappingID] = mapping

		if mapping.State == MappingStateConfirmed {
			key := idKey{
				SourceID:    mapping.SourceID,
				Generation:  mapping.Generation,
				ExternalKey: mapping.ExternalKey,
			}
			if _, exists := state.mappingIndex[key]; exists {
				return nil, ErrBadSnapshot
			}
			state.mappingIndex[key] = mapping.MappingID
		}
	}

	for _, adjudication := range payload.Adjudications {
		if adjudication.AdjudicationID == "" || adjudication.SourceID == "" || adjudication.Generation < 1 ||
			strings.TrimSpace(adjudication.ExternalKey) == "" || adjudication.CreatedAt.IsZero() ||
			!validSnapshotState(adjudication.State, AdjudicationStatePending, AdjudicationStateKept, AdjudicationStateReplaced) {
			return nil, ErrBadSnapshot
		}
		if _, ok := state.sources[adjudication.SourceID]; !ok {
			return nil, ErrBadSnapshot
		}
		if _, exists := state.adjudications[adjudication.AdjudicationID]; exists {
			return nil, ErrBadSnapshot
		}
		state.adjudications[adjudication.AdjudicationID] = adjudication
	}

	for _, placeholderID := range payload.ExpiredPlaceholders {
		if _, ok := state.placeholders[placeholderID]; !ok {
			return nil, ErrBadSnapshot
		}
		state.expiredPlaceholders[placeholderID] = true
	}

	for adjudicationID, placeholderID := range payload.AdjudicationPlaceholders {
		if _, ok := state.adjudications[adjudicationID]; !ok {
			return nil, ErrBadSnapshot
		}
		if _, ok := state.placeholders[placeholderID]; !ok {
			return nil, ErrBadSnapshot
		}
		state.adjudicationPlaceholders[adjudicationID] = placeholderID
	}

	return state, nil
}

// Restore replaces the map content with a snapshot payload.
func (c *ImportExportExternalIdMap) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}

	state, err := stateFromSnapshot(payload)
	if err != nil {
		return ErrBadSnapshot
	}

	c.mu.Lock()
	c.state = state
	c.cond.Broadcast()
	c.mu.Unlock()
	return nil
}
