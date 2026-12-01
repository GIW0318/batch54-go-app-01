package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidResource    = errors.New("invalid resource")
	ErrInvalidShare       = errors.New("invalid share")
	ErrResourceNotFound   = errors.New("resource not found")
	ErrResourceArchived   = errors.New("resource is archived")
	ErrResourceDeleted    = errors.New("resource is deleted")
	ErrShareNotFound      = errors.New("share not found")
	ErrShareExists        = errors.New("share already exists")
	ErrShareLimit         = errors.New("share limit reached")
	ErrShareNotRedeemable = errors.New("share is not redeemable")
	ErrStateConflict      = errors.New("resource or share state conflict")
	ErrArchiveExpired     = errors.New("archive retention expired")
	ErrBadSnapshot        = errors.New("malformed share snapshot")
)

// Resource states.
const (
	ResourceActive   = "active"
	ResourceArchived = "archived"
	ResourceDeleted  = "deleted"
)

// Share states.
const (
	ShareEffective = "effective"
	ShareSuspended = "suspended"
	ShareRevoked   = "revoked"
	ShareVoided    = "voided"
)

// ShareConfig carries the hard limits of one shared resource.
type ShareConfig struct {
	MaxSharesPerResource int
	MaxArchiveDuration   time.Duration
}

// Resource is the archived or active owner of a share set.
type Resource struct {
	ID         string
	State      string
	Generation int
	ArchivedAt time.Time
	RestoredAt time.Time
}

// ShareRecord is one link granted on a resource.
type ShareRecord struct {
	ID                   string
	ResourceID           string
	OwnerID              string
	State                string
	SuspendedGen         int
	SuspendedAt          time.Time
	RevokedAt            time.Time
	RevokedDuringArchive bool
	RestoredAt           time.Time
	CreatedAt            time.Time
}

// SuspensionSet is the frozen share list captured when a resource is archived.
type SuspensionSet struct {
	ResourceID string
	Generation int
	ArchivedAt time.Time
	Shares     []ShareRecord
}

// RestoreReport describes which suspended shares came back.
type RestoreReport struct {
	ResourceID    string
	Generation    int
	Restored      []string
	StillRevoked  []string
	Skipped       []string
	RestoredCount int
}

// ShareArchiveSuspension owns resources, shares and archive suspension sets.
type ShareArchiveSuspension struct {
	mu        sync.Mutex
	cfg       ShareConfig
	now       time.Time
	resources map[string]*Resource
	shares    map[string]map[string]*ShareRecord
	order     map[string][]string
}

type shareResourceSnapshot struct {
	Resource Resource      `json:"resource"`
	Shares   []ShareRecord `json:"shares"`
}

type shareSnapshot struct {
	Now       time.Time               `json:"now"`
	Resources []shareResourceSnapshot `json:"resources"`
}

// NewShareArchiveSuspension builds an empty share registry.
func NewShareArchiveSuspension(cfg ShareConfig) *ShareArchiveSuspension {
	return &ShareArchiveSuspension{
		cfg:       cfg,
		now:       time.Now().UTC(),
		resources: make(map[string]*Resource),
		shares:    make(map[string]map[string]*ShareRecord),
		order:     make(map[string][]string),
	}
}

// Config returns the limits the registry was built with.
func (g *ShareArchiveSuspension) Config() ShareConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetNow moves the share clock.
func (g *ShareArchiveSuspension) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

func isBlankIdentifier(value string) bool {
	return strings.TrimSpace(value) == ""
}

func (g *ShareArchiveSuspension) currentTimeLocked() time.Time {
	if g.now.IsZero() {
		return time.Now().UTC()
	}
	return g.now
}

func (g *ShareArchiveSuspension) shareViewsLocked(resourceID string) []ShareRecord {
	ids := g.order[resourceID]
	views := make([]ShareRecord, 0, len(ids))
	for _, shareID := range ids {
		record := g.shares[resourceID][shareID]
		if record == nil {
			continue
		}
		views = append(views, *record)
	}
	return views
}

func validResourceState(state string) bool {
	switch state {
	case ResourceActive, ResourceArchived, ResourceDeleted:
		return true
	default:
		return false
	}
}

func validShareState(state string) bool {
	switch state {
	case ShareEffective, ShareSuspended, ShareRevoked, ShareVoided:
		return true
	default:
		return false
	}
}

// CreateShare grants a new share on an active resource.
func (g *ShareArchiveSuspension) CreateShare(resourceID, shareID, ownerID string) (ShareRecord, error) {
	if isBlankIdentifier(resourceID) || isBlankIdentifier(shareID) || isBlankIdentifier(ownerID) {
		return ShareRecord{}, ErrInvalidShare
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	resource, exists := g.resources[resourceID]
	if exists {
		switch resource.State {
		case ResourceActive:
		case ResourceArchived:
			return ShareRecord{}, ErrResourceArchived
		case ResourceDeleted:
			return ShareRecord{}, ErrResourceDeleted
		default:
			return ShareRecord{}, ErrStateConflict
		}

		if g.shares[resourceID] == nil {
			g.shares[resourceID] = make(map[string]*ShareRecord)
		}
		if _, duplicate := g.shares[resourceID][shareID]; duplicate {
			return ShareRecord{}, ErrShareExists
		}
		if len(g.shares[resourceID]) >= g.cfg.MaxSharesPerResource {
			return ShareRecord{}, ErrShareLimit
		}
	} else if g.cfg.MaxSharesPerResource <= 0 {
		return ShareRecord{}, ErrShareLimit
	}

	now := g.currentTimeLocked()
	if !exists {
		resource = &Resource{ID: resourceID, State: ResourceActive}
		g.resources[resourceID] = resource
		g.shares[resourceID] = make(map[string]*ShareRecord)
		g.order[resourceID] = make([]string, 0)
	}

	record := &ShareRecord{
		ID:         shareID,
		ResourceID: resourceID,
		OwnerID:    ownerID,
		State:      ShareEffective,
		CreatedAt:  now,
	}
	g.shares[resourceID][shareID] = record
	g.order[resourceID] = append(g.order[resourceID], shareID)

	return *record, nil
}

// ArchiveResource suspends every effective share of a resource.
func (g *ShareArchiveSuspension) ArchiveResource(resourceID string) (SuspensionSet, error) {
	if isBlankIdentifier(resourceID) {
		return SuspensionSet{}, ErrInvalidResource
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	resource, exists := g.resources[resourceID]
	if !exists {
		return SuspensionSet{}, ErrResourceNotFound
	}

	switch resource.State {
	case ResourceActive:
	case ResourceArchived:
		return SuspensionSet{}, ErrStateConflict
	case ResourceDeleted:
		return SuspensionSet{}, ErrResourceDeleted
	default:
		return SuspensionSet{}, ErrStateConflict
	}

	generation := resource.Generation + 1
	archivedAt := g.currentTimeLocked()

	for _, shareID := range g.order[resourceID] {
		record := g.shares[resourceID][shareID]
		if record == nil || record.State != ShareEffective {
			continue
		}
		record.State = ShareSuspended
		record.SuspendedGen = generation
		record.SuspendedAt = archivedAt
	}

	resource.State = ResourceArchived
	resource.Generation = generation
	resource.ArchivedAt = archivedAt

	return SuspensionSet{
		ResourceID: resourceID,
		Generation: generation,
		ArchivedAt: archivedAt,
		Shares:     g.shareViewsLocked(resourceID),
	}, nil
}

// Suspension returns the suspension set of an archived resource.
func (g *ShareArchiveSuspension) Suspension(resourceID string) (SuspensionSet, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	resource, exists := g.resources[resourceID]
	if !exists || resource.State != ResourceArchived {
		return SuspensionSet{}, false
	}

	return SuspensionSet{
		ResourceID: resourceID,
		Generation: resource.Generation,
		ArchivedAt: resource.ArchivedAt,
		Shares:     g.shareViewsLocked(resourceID),
	}, true
}

// RestoreEligible lists the suspended shares that may be revived.
func (g *ShareArchiveSuspension) RestoreEligible(resourceID string) []ShareRecord {
	g.mu.Lock()
	defer g.mu.Unlock()

	resource, exists := g.resources[resourceID]
	if !exists || resource.State != ResourceArchived {
		return nil
	}

	var eligible []ShareRecord
	for _, shareID := range g.order[resourceID] {
		record := g.shares[resourceID][shareID]
		if record == nil {
			continue
		}
		if record.State == ShareSuspended &&
			record.SuspendedGen == resource.Generation &&
			record.RevokedAt.IsZero() &&
			!record.RevokedDuringArchive {
			eligible = append(eligible, *record)
		}
	}
	return eligible
}

// RestoreResource revives the eligible shares of an archived resource.
func (g *ShareArchiveSuspension) RestoreResource(resourceID string) (RestoreReport, error) {
	if isBlankIdentifier(resourceID) {
		return RestoreReport{}, ErrInvalidResource
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	resource, exists := g.resources[resourceID]
	if !exists {
		return RestoreReport{}, ErrResourceNotFound
	}
	if resource.State == ResourceDeleted {
		return RestoreReport{}, ErrResourceDeleted
	}
	if resource.State != ResourceArchived {
		return RestoreReport{}, ErrStateConflict
	}

	now := g.currentTimeLocked()
	if g.cfg.MaxArchiveDuration > 0 && now.Sub(resource.ArchivedAt) > g.cfg.MaxArchiveDuration {
		return RestoreReport{ResourceID: resourceID, Generation: resource.Generation}, ErrArchiveExpired
	}

	report := RestoreReport{
		ResourceID: resourceID,
		Generation: resource.Generation,
	}

	for _, shareID := range g.order[resourceID] {
		record := g.shares[resourceID][shareID]
		if record == nil {
			continue
		}

		switch {
		case record.State == ShareRevoked:
			report.StillRevoked = append(report.StillRevoked, shareID)
		case record.State == ShareSuspended && record.SuspendedGen == resource.Generation:
			record.State = ShareEffective
			record.RestoredAt = now
			record.SuspendedGen = 0
			record.SuspendedAt = time.Time{}
			report.Restored = append(report.Restored, shareID)
			report.RestoredCount++
		case record.State == ShareSuspended:
			report.Skipped = append(report.Skipped, shareID)
		default:
			report.Skipped = append(report.Skipped, shareID)
		}
	}

	resource.State = ResourceActive
	resource.RestoredAt = now

	return report, nil
}

// RevokeShare permanently revokes one share, including during archive.
func (g *ShareArchiveSuspension) RevokeShare(resourceID, shareID string) (ShareRecord, error) {
	if isBlankIdentifier(resourceID) {
		return ShareRecord{}, ErrInvalidResource
	}
	if isBlankIdentifier(shareID) {
		return ShareRecord{}, ErrInvalidShare
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	resource, exists := g.resources[resourceID]
	if !exists {
		return ShareRecord{}, ErrResourceNotFound
	}
	if resource.State == ResourceDeleted {
		return ShareRecord{}, ErrResourceDeleted
	}

	record, exists := g.shares[resourceID][shareID]
	if !exists {
		return ShareRecord{}, ErrShareNotFound
	}

	if record.State == ShareRevoked {
		return *record, nil
	}

	wasSuspended := record.State == ShareSuspended
	switch record.State {
	case ShareEffective, ShareSuspended:
		record.State = ShareRevoked
		record.RevokedAt = g.currentTimeLocked()
		record.RevokedDuringArchive = resource.State == ResourceArchived && wasSuspended
	default:
		return ShareRecord{}, ErrStateConflict
	}

	return *record, nil
}

// DeleteResource deletes a resource and voids every effective or suspended share.
func (g *ShareArchiveSuspension) DeleteResource(resourceID string) (int, error) {
	if isBlankIdentifier(resourceID) {
		return 0, ErrInvalidResource
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	resource, exists := g.resources[resourceID]
	if !exists {
		return 0, ErrResourceNotFound
	}
	if resource.State == ResourceDeleted {
		return 0, ErrResourceDeleted
	}

	voidedCount := 0
	for _, shareID := range g.order[resourceID] {
		record := g.shares[resourceID][shareID]
		if record == nil {
			continue
		}
		if record.State == ShareEffective || record.State == ShareSuspended {
			record.State = ShareVoided
			voidedCount++
		}
	}

	resource.State = ResourceDeleted
	return voidedCount, nil
}

// RedeemShare checks whether a share link can be used right now.
func (g *ShareArchiveSuspension) RedeemShare(resourceID, shareID string) (ShareRecord, error) {
	if isBlankIdentifier(resourceID) {
		return ShareRecord{}, ErrInvalidResource
	}
	if isBlankIdentifier(shareID) {
		return ShareRecord{}, ErrInvalidShare
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	resource, exists := g.resources[resourceID]
	if !exists {
		return ShareRecord{}, ErrResourceNotFound
	}
	if resource.State == ResourceDeleted {
		return ShareRecord{}, ErrResourceDeleted
	}
	if resource.State == ResourceArchived {
		return ShareRecord{}, ErrResourceArchived
	}

	record, exists := g.shares[resourceID][shareID]
	if !exists {
		return ShareRecord{}, ErrShareNotFound
	}

	switch record.State {
	case ShareEffective:
		return *record, nil
	case ShareRevoked:
		return ShareRecord{}, ErrShareNotRedeemable
	case ShareSuspended, ShareVoided:
		return ShareRecord{}, ErrShareNotRedeemable
	default:
		return ShareRecord{}, ErrStateConflict
	}
}

// ShareState returns a copy of one share record.
func (g *ShareArchiveSuspension) ShareState(resourceID, shareID string) (ShareRecord, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, exists := g.shares[resourceID][shareID]
	if !exists {
		return ShareRecord{}, false
	}
	return *record, true
}

// Shares returns every share of one resource in creation order.
func (g *ShareArchiveSuspension) Shares(resourceID string) []ShareRecord {
	g.mu.Lock()
	defer g.mu.Unlock()

	ids := g.order[resourceID]
	if len(ids) == 0 {
		return nil
	}
	return g.shareViewsLocked(resourceID)
}

// ResourceState returns a copy of the resource record.
func (g *ShareArchiveSuspension) ResourceState(resourceID string) (Resource, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	resource, exists := g.resources[resourceID]
	if !exists {
		return Resource{}, false
	}
	return *resource, true
}

// Snapshot serialises resources, shares and suspension generations.
func (g *ShareArchiveSuspension) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	resourceIDs := make([]string, 0, len(g.resources))
	for resourceID := range g.resources {
		resourceIDs = append(resourceIDs, resourceID)
	}
	sort.Strings(resourceIDs)

	snapshot := shareSnapshot{
		Now:       g.now,
		Resources: make([]shareResourceSnapshot, 0, len(resourceIDs)),
	}
	for _, resourceID := range resourceIDs {
		resource := g.resources[resourceID]
		if resource == nil {
			continue
		}
		shares := g.shareViewsLocked(resourceID)
		if shares == nil {
			shares = make([]ShareRecord, 0)
		}
		snapshot.Resources = append(snapshot.Resources, shareResourceSnapshot{
			Resource: *resource,
			Shares:   shares,
		})
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the share registry with a snapshot payload.
func (g *ShareArchiveSuspension) Restore(data []byte) error {
	var snapshot shareSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := validateShareSnapshot(&snapshot); err != nil {
		return ErrBadSnapshot
	}

	resources := make(map[string]*Resource, len(snapshot.Resources))
	shares := make(map[string]map[string]*ShareRecord, len(snapshot.Resources))
	orders := make(map[string][]string, len(snapshot.Resources))

	for _, item := range snapshot.Resources {
		resourceCopy := item.Resource
		resources[resourceCopy.ID] = &resourceCopy

		resourceShares := make(map[string]*ShareRecord, len(item.Shares))
		order := make([]string, 0, len(item.Shares))
		for _, share := range item.Shares {
			shareCopy := share
			resourceShares[share.ID] = &shareCopy
			order = append(order, share.ID)
		}
		shares[resourceCopy.ID] = resourceShares
		orders[resourceCopy.ID] = order
	}

	g.mu.Lock()
	g.resources = resources
	g.shares = shares
	g.order = orders
	if !snapshot.Now.IsZero() {
		g.now = snapshot.Now
	}
	g.mu.Unlock()

	return nil
}

func validateShareSnapshot(snapshot *shareSnapshot) error {
	resourceIDs := make(map[string]struct{}, len(snapshot.Resources))
	for _, item := range snapshot.Resources {
		resource := item.Resource
		if isBlankIdentifier(resource.ID) || !validResourceState(resource.State) || resource.Generation < 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := resourceIDs[resource.ID]; duplicate {
			return ErrBadSnapshot
		}
		resourceIDs[resource.ID] = struct{}{}

		shareIDs := make(map[string]struct{}, len(item.Shares))
		for _, share := range item.Shares {
			if isBlankIdentifier(share.ID) || isBlankIdentifier(share.ResourceID) || share.ResourceID != resource.ID {
				return ErrBadSnapshot
			}
			if !validShareState(share.State) || share.SuspendedGen < 0 {
				return ErrBadSnapshot
			}
			if _, duplicate := shareIDs[share.ID]; duplicate {
				return ErrBadSnapshot
			}
			shareIDs[share.ID] = struct{}{}
		}
	}
	return nil
}
