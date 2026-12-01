package task

import (
	"errors"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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

// NewShareArchiveSuspension builds an empty share registry.
func NewShareArchiveSuspension(cfg ShareConfig) *ShareArchiveSuspension {
	return &ShareArchiveSuspension{
		cfg:       cfg,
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
}

// CreateShare grants a new share on an active resource.
func (g *ShareArchiveSuspension) CreateShare(resourceID, shareID, ownerID string) (ShareRecord, error) {
	return ShareRecord{}, errNotImplemented
}

// ArchiveResource suspends every effective share of a resource.
func (g *ShareArchiveSuspension) ArchiveResource(resourceID string) (SuspensionSet, error) {
	return SuspensionSet{}, errNotImplemented
}

// Suspension returns the frozen suspension set of an archived resource.
func (g *ShareArchiveSuspension) Suspension(resourceID string) (SuspensionSet, bool) {
	return SuspensionSet{}, false
}

// RestoreEligible lists the suspended shares that may be revived.
func (g *ShareArchiveSuspension) RestoreEligible(resourceID string) []ShareRecord {
	return nil
}

// RestoreResource revives the eligible shares of an archived resource.
func (g *ShareArchiveSuspension) RestoreResource(resourceID string) (RestoreReport, error) {
	return RestoreReport{}, errNotImplemented
}

// RevokeShare permanently revokes one share, including during archive.
func (g *ShareArchiveSuspension) RevokeShare(resourceID, shareID string) (ShareRecord, error) {
	return ShareRecord{}, errNotImplemented
}

// DeleteResource deletes a resource and voids every suspended share.
func (g *ShareArchiveSuspension) DeleteResource(resourceID string) (int, error) {
	return 0, errNotImplemented
}

// RedeemShare checks whether a share link can be used right now.
func (g *ShareArchiveSuspension) RedeemShare(resourceID, shareID string) (ShareRecord, error) {
	return ShareRecord{}, errNotImplemented
}

// ShareState returns a copy of one share record.
func (g *ShareArchiveSuspension) ShareState(resourceID, shareID string) (ShareRecord, bool) {
	return ShareRecord{}, false
}

// Shares returns every share of one resource in creation order.
func (g *ShareArchiveSuspension) Shares(resourceID string) []ShareRecord {
	return nil
}

// ResourceState returns a copy of the resource record.
func (g *ShareArchiveSuspension) ResourceState(resourceID string) (Resource, bool) {
	return Resource{}, false
}

type shareResourceSnapshot struct {
	Resource Resource      `json:"resource"`
	Shares   []ShareRecord `json:"shares"`
}

type shareSnapshot struct {
	Now       time.Time               `json:"now"`
	Resources []shareResourceSnapshot `json:"resources"`
}

// Snapshot serialises resources, shares and suspension generations.
func (g *ShareArchiveSuspension) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the share registry with a snapshot payload.
func (g *ShareArchiveSuspension) Restore(data []byte) error {
	return errNotImplemented
}
