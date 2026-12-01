package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidResource    = errors.New("invalid resource id")
	ErrResourceNotFound   = errors.New("resource not found")
	ErrStateConflict      = errors.New("publication state conflict")
	ErrNoChecks           = errors.New("no publication checks submitted")
	ErrTooManyChecks      = errors.New("too many publication checks")
	ErrChecksFailed       = errors.New("publication checks not passed")
	ErrIndexWriteFailed   = errors.New("public index write failed")
	ErrIndexExists        = errors.New("public index entry already exists")
	ErrIndexNotFound      = errors.New("public index entry not found")
	ErrIndexNotSearchable = errors.New("public index entry not searchable")
	ErrBadSnapshot        = errors.New("malformed publication snapshot")
)

// Resource visibility states.
const (
	VisibilityPrivate  = "private"
	VisibilityChecking = "checking"
	VisibilityPublic   = "public"
)

// Public index entry states.
const (
	IndexPending      = "pending"
	IndexSearchable   = "searchable"
	IndexRemoved      = "removed"
	IndexDeleteFailed = "delete_failed"
)

// Compensation task states.
const (
	CompensationPending = "pending"
	CompensationDone    = "done"
)

const (
	compensationActionDeleteIndex = "delete_index"
	publicationSnapshotVersion    = 1
)

// PublishConfig carries the publication limits.
type PublishConfig struct {
	MaxChecks    int
	MaxResources int
}

// CheckItem is one publication check result.
type CheckItem struct {
	Name   string
	Passed bool
}

// Publication is the visibility record of one resource.
type Publication struct {
	ResourceID     string
	State          string
	Checks         []CheckItem
	ChecksPassed   bool
	RequestedAt    time.Time
	PublicAt       time.Time
	CompensationID string
}

// IndexEntry is the public index entry of one resource.
type IndexEntry struct {
	ResourceID  string
	State       string
	Digest      string
	WrittenAt   time.Time
	ConfirmedAt time.Time
}

// ReadResult reports whether a resource is visible on one read path.
type ReadResult struct {
	ResourceID string
	ByID       bool
	Search     bool
}

// CompensationTask is a pending index cleanup that could not finish inline.
type CompensationTask struct {
	ID         string
	ResourceID string
	Action     string
	State      string
	Attempts   int
	CreatedAt  time.Time
}

// SharePublicationTwoPhase publishes resources through an index first protocol.
type SharePublicationTwoPhase struct {
	mu               sync.Mutex
	cfg              PublishConfig
	now              time.Time
	indexFault       bool
	publications     map[string]Publication
	indexes          map[string]IndexEntry
	compensations    map[string]CompensationTask
	nextCompensation int
}

// NewSharePublicationTwoPhase builds an empty publication store with the given limits.
func NewSharePublicationTwoPhase(cfg PublishConfig) *SharePublicationTwoPhase {
	return &SharePublicationTwoPhase{
		cfg:           cfg,
		publications:  make(map[string]Publication),
		indexes:       make(map[string]IndexEntry),
		compensations: make(map[string]CompensationTask),
	}
}

// Config returns the limits the store was built with.
func (s *SharePublicationTwoPhase) Config() PublishConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// SetNow moves the clock used for publication and index timestamps.
func (s *SharePublicationTwoPhase) SetNow(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

// SetIndexFault forces public index writes and deletes to fail.
func (s *SharePublicationTwoPhase) SetIndexFault(fail bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.indexFault = fail
}

// ApplyPublication opens the publication flow of one resource.
func (s *SharePublicationTwoPhase) ApplyPublication(resourceID string) (Publication, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(resourceID) == "" {
		return Publication{}, ErrInvalidResource
	}

	if pub, ok := s.publications[resourceID]; ok {
		switch pub.State {
		case VisibilityPublic:
			return clonePublication(pub), nil
		case VisibilityChecking:
			return Publication{}, ErrStateConflict
		}
		pub.State = VisibilityChecking
		pub.Checks = nil
		pub.ChecksPassed = false
		pub.RequestedAt = s.now
		pub.PublicAt = time.Time{}
		pub.CompensationID = ""
		s.publications[resourceID] = pub
		return clonePublication(pub), nil
	}

	pub := Publication{
		ResourceID:  resourceID,
		State:       VisibilityChecking,
		RequestedAt: s.now,
	}
	s.publications[resourceID] = pub
	return clonePublication(pub), nil
}

// RunChecks records the publication checks of a resource.
func (s *SharePublicationTwoPhase) RunChecks(resourceID string, checks []CheckItem) (Publication, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	pub, ok := s.publications[resourceID]
	if !ok {
		return Publication{}, ErrResourceNotFound
	}
	if pub.State != VisibilityChecking && pub.State != VisibilityPublic {
		return Publication{}, ErrStateConflict
	}
	if len(checks) == 0 {
		return Publication{}, ErrNoChecks
	}
	if len(checks) > s.maxChecks() {
		return Publication{}, ErrTooManyChecks
	}

	pub.Checks = append([]CheckItem(nil), checks...)
	pub.ChecksPassed = checksPassed(pub.Checks)
	s.publications[resourceID] = pub
	return clonePublication(pub), nil
}

// WriteIndex writes the public index entry in pending state.
func (s *SharePublicationTwoPhase) WriteIndex(resourceID string) (IndexEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	pub, ok := s.publications[resourceID]
	if !ok {
		return IndexEntry{}, ErrResourceNotFound
	}
	if !pub.ChecksPassed {
		return IndexEntry{}, ErrChecksFailed
	}
	if _, exists := s.indexes[resourceID]; exists {
		return IndexEntry{}, ErrIndexExists
	}
	if pub.State != VisibilityChecking {
		return IndexEntry{}, ErrStateConflict
	}
	if s.indexFault {
		return IndexEntry{}, ErrIndexWriteFailed
	}

	entry := IndexEntry{
		ResourceID: resourceID,
		State:      IndexPending,
		Digest:     digestResource(resourceID),
		WrittenAt:  s.now,
	}
	s.indexes[resourceID] = entry
	return entry, nil
}

// ConfirmIndexSearchable marks the pending index entry as searchable.
func (s *SharePublicationTwoPhase) ConfirmIndexSearchable(resourceID string) (IndexEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.indexes[resourceID]
	if !ok {
		return IndexEntry{}, ErrIndexNotFound
	}
	switch entry.State {
	case IndexPending:
		entry.State = IndexSearchable
		entry.ConfirmedAt = s.now
		s.indexes[resourceID] = entry
		return entry, nil
	case IndexSearchable:
		return entry, nil
	default:
		return IndexEntry{}, ErrIndexNotFound
	}
}

// CommitVisibility commits the public visibility after the index is searchable.
func (s *SharePublicationTwoPhase) CommitVisibility(resourceID string) (Publication, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	pub, ok := s.publications[resourceID]
	if !ok {
		return Publication{}, ErrResourceNotFound
	}
	if pub.State != VisibilityChecking && pub.State != VisibilityPublic {
		return Publication{}, ErrStateConflict
	}
	if !pub.ChecksPassed {
		return Publication{}, ErrChecksFailed
	}
	entry, ok := s.indexes[resourceID]
	if !ok || entry.State != IndexSearchable {
		return Publication{}, ErrIndexNotSearchable
	}
	if pub.State == VisibilityPublic {
		return clonePublication(pub), nil
	}

	pub.State = VisibilityPublic
	pub.PublicAt = s.now
	s.publications[resourceID] = pub
	return clonePublication(pub), nil
}

// Withdraw returns the resource to private and removes its index entry.
func (s *SharePublicationTwoPhase) Withdraw(resourceID string) (Publication, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	pub, ok := s.publications[resourceID]
	if !ok {
		return Publication{}, ErrResourceNotFound
	}
	if pub.State != VisibilityPublic {
		return Publication{}, ErrStateConflict
	}

	pub.State = VisibilityPrivate
	pub.CompensationID = ""
	s.publications[resourceID] = pub

	entry, hasEntry := s.indexes[resourceID]
	if !hasEntry {
		return clonePublication(pub), nil
	}
	if s.indexFault {
		entry.State = IndexDeleteFailed
		s.indexes[resourceID] = entry
		task := s.addCompensationLocked(resourceID)
		pub.CompensationID = task.ID
		s.publications[resourceID] = pub
		return clonePublication(pub), nil
	}

	delete(s.indexes, resourceID)
	return clonePublication(pub), nil
}

// ReadByID resolves the identifier read path of a resource.
func (s *SharePublicationTwoPhase) ReadByID(resourceID string) (ReadResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := ReadResult{ResourceID: resourceID}
	if pub, ok := s.publications[resourceID]; ok && pub.State == VisibilityPublic {
		result.ByID = true
	}
	return result, nil
}

// SearchRead resolves the search read path of a resource.
func (s *SharePublicationTwoPhase) SearchRead(resourceID string) (ReadResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	result := ReadResult{ResourceID: resourceID}
	pub, ok := s.publications[resourceID]
	if !ok || pub.State != VisibilityPublic {
		return result, nil
	}
	if entry, ok := s.indexes[resourceID]; ok && entry.State == IndexSearchable {
		result.Search = true
	}
	return result, nil
}

// IndexEntryOf returns the public index entry of a resource.
func (s *SharePublicationTwoPhase) IndexEntryOf(resourceID string) (IndexEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.indexes[resourceID]
	return entry, ok
}

// PublicationState returns a copy of the publication record of a resource.
func (s *SharePublicationTwoPhase) PublicationState(resourceID string) (Publication, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pub, ok := s.publications[resourceID]
	if !ok {
		return Publication{}, false
	}
	return clonePublication(pub), true
}

// CompensationTasks lists the pending index cleanup tasks.
func (s *SharePublicationTwoPhase) CompensationTasks() []CompensationTask {
	s.mu.Lock()
	defer s.mu.Unlock()

	ids := make([]string, 0, len(s.compensations))
	for id, task := range s.compensations {
		if task.State == CompensationPending {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	tasks := make([]CompensationTask, 0, len(ids))
	for _, id := range ids {
		tasks = append(tasks, s.compensations[id])
	}
	return tasks
}

// RetryCompensation retries one pending index cleanup task.
func (s *SharePublicationTwoPhase) RetryCompensation(taskID string) (CompensationTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	task, ok := s.compensations[taskID]
	if !ok {
		return CompensationTask{}, ErrResourceNotFound
	}
	if task.State == CompensationDone {
		return task, nil
	}
	if task.State != CompensationPending {
		return CompensationTask{}, ErrStateConflict
	}

	task.Attempts++
	if s.indexFault {
		if entry, ok := s.indexes[task.ResourceID]; ok {
			entry.State = IndexDeleteFailed
			s.indexes[task.ResourceID] = entry
		}
		s.compensations[taskID] = task
		return task, ErrIndexWriteFailed
	}

	delete(s.indexes, task.ResourceID)
	task.State = CompensationDone
	s.compensations[taskID] = task
	return task, nil
}

// Snapshot serialises the publication store for recovery.
func (s *SharePublicationTwoPhase) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	snap := publicationSnapshot{
		Version:          publicationSnapshotVersion,
		Now:              s.now,
		Publications:     []Publication{},
		Indexes:          []IndexEntry{},
		Compensations:    []CompensationTask{},
		NextCompensation: s.nextCompensation,
	}

	pubIDs := make([]string, 0, len(s.publications))
	for id := range s.publications {
		pubIDs = append(pubIDs, id)
	}
	sort.Strings(pubIDs)
	for _, id := range pubIDs {
		snap.Publications = append(snap.Publications, clonePublication(s.publications[id]))
	}

	indexIDs := make([]string, 0, len(s.indexes))
	for id := range s.indexes {
		indexIDs = append(indexIDs, id)
	}
	sort.Strings(indexIDs)
	for _, id := range indexIDs {
		snap.Indexes = append(snap.Indexes, s.indexes[id])
	}

	compIDs := make([]string, 0, len(s.compensations))
	for id := range s.compensations {
		compIDs = append(compIDs, id)
	}
	sort.Strings(compIDs)
	for _, id := range compIDs {
		snap.Compensations = append(snap.Compensations, s.compensations[id])
	}

	data, err := json.Marshal(snap)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the publication store with a snapshot payload.
func (s *SharePublicationTwoPhase) Restore(data []byte) error {
	var snap publicationSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != publicationSnapshotVersion {
		return ErrBadSnapshot
	}
	if snap.Publications == nil || snap.Indexes == nil || snap.Compensations == nil {
		return ErrBadSnapshot
	}
	if snap.NextCompensation < 0 {
		return ErrBadSnapshot
	}

	publications := make(map[string]Publication, len(snap.Publications))
	for _, pub := range snap.Publications {
		if strings.TrimSpace(pub.ResourceID) == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := publications[pub.ResourceID]; duplicate {
			return ErrBadSnapshot
		}
		if len(pub.Checks) > 10 {
			return ErrBadSnapshot
		}
		if pub.ChecksPassed != checksPassed(pub.Checks) {
			return ErrBadSnapshot
		}
		if pub.State == VisibilityPublic && len(pub.Checks) == 0 {
			return ErrBadSnapshot
		}
		switch pub.State {
		case VisibilityPrivate, VisibilityChecking, VisibilityPublic:
		default:
			return ErrBadSnapshot
		}
		publications[pub.ResourceID] = clonePublication(pub)
	}

	indexes := make(map[string]IndexEntry, len(snap.Indexes))
	for _, entry := range snap.Indexes {
		pub, ok := publications[entry.ResourceID]
		if !ok {
			return ErrBadSnapshot
		}
		if _, duplicate := indexes[entry.ResourceID]; duplicate {
			return ErrBadSnapshot
		}
		switch entry.State {
		case IndexPending:
			if pub.State != VisibilityChecking {
				return ErrBadSnapshot
			}
		case IndexSearchable:
			if pub.State != VisibilityChecking && pub.State != VisibilityPublic {
				return ErrBadSnapshot
			}
		case IndexDeleteFailed:
			if pub.State != VisibilityPrivate && pub.State != VisibilityChecking {
				return ErrBadSnapshot
			}
		case IndexRemoved:
			if pub.State != VisibilityPrivate && pub.State != VisibilityChecking {
				return ErrBadSnapshot
			}
		default:
			return ErrBadSnapshot
		}
		if entry.State != IndexRemoved && entry.Digest == "" {
			return ErrBadSnapshot
		}
		indexes[entry.ResourceID] = entry
	}

	for _, pub := range publications {
		if pub.State != VisibilityPublic {
			continue
		}
		entry, ok := indexes[pub.ResourceID]
		if !ok || entry.State != IndexSearchable {
			return ErrBadSnapshot
		}
	}

	compensations := make(map[string]CompensationTask, len(snap.Compensations))
	for _, task := range snap.Compensations {
		if task.ID == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := compensations[task.ID]; duplicate {
			return ErrBadSnapshot
		}
		if _, ok := publications[task.ResourceID]; !ok {
			return ErrBadSnapshot
		}
		if task.Action != compensationActionDeleteIndex {
			return ErrBadSnapshot
		}
		if task.State != CompensationPending && task.State != CompensationDone {
			return ErrBadSnapshot
		}
		if task.Attempts < 0 {
			return ErrBadSnapshot
		}
		if task.State == CompensationPending {
			pub := publications[task.ResourceID]
			entry, ok := indexes[task.ResourceID]
			if pub.State == VisibilityPublic || !ok || entry.State != IndexDeleteFailed {
				return ErrBadSnapshot
			}
		}
		compensations[task.ID] = task
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = snap.Now
	s.publications = publications
	s.indexes = indexes
	s.compensations = compensations
	s.nextCompensation = snap.NextCompensation
	return nil
}

type publicationSnapshot struct {
	Version          int                `json:"version"`
	Now              time.Time          `json:"now"`
	Publications     []Publication      `json:"publications"`
	Indexes          []IndexEntry       `json:"indexes"`
	Compensations    []CompensationTask `json:"compensations"`
	NextCompensation int                `json:"next_compensation"`
}

func clonePublication(pub Publication) Publication {
	pub.Checks = append([]CheckItem(nil), pub.Checks...)
	return pub
}

func checksPassed(checks []CheckItem) bool {
	if len(checks) == 0 {
		return false
	}
	for _, check := range checks {
		if !check.Passed {
			return false
		}
	}
	return true
}

func digestResource(resourceID string) string {
	sum := sha256.Sum256([]byte(resourceID))
	return hex.EncodeToString(sum[:])
}

func (s *SharePublicationTwoPhase) maxChecks() int {
	max := s.cfg.MaxChecks
	if max <= 0 || max > 10 {
		return 10
	}
	return max
}

func (s *SharePublicationTwoPhase) addCompensationLocked(resourceID string) CompensationTask {
	for {
		s.nextCompensation++
		id := "comp-" + strconv.Itoa(s.nextCompensation)
		if _, exists := s.compensations[id]; !exists {
			task := CompensationTask{
				ID:         id,
				ResourceID: resourceID,
				Action:     compensationActionDeleteIndex,
				State:      CompensationPending,
				CreatedAt:  s.now,
			}
			s.compensations[id] = task
			return task
		}
	}
}
