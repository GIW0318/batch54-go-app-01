package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidPackageID = errors.New("invalid package id")
	ErrPackageExists    = errors.New("archive package already exists")
	ErrPackageNotFound  = errors.New("archive package not found")
	ErrInvalidCategory  = errors.New("invalid event category")
	ErrInvalidEventID   = errors.New("invalid event id")
	ErrInvalidEventSize = errors.New("invalid event size")
	ErrEventOutOfOrder  = errors.New("event id out of order")
	ErrPackageSealed    = errors.New("archive package already sealed")
	ErrArchiveDestroyed = errors.New("archive package destroyed")
	ErrPackageEmpty     = errors.New("archive package has no events")
	ErrArchiveOverlap   = errors.New("event range overlaps a sealed package")
	ErrPackageSizeLimit = errors.New("archive package size limit reached")
	ErrDigestMismatch   = errors.New("archive digest mismatch")
	ErrRetentionActive  = errors.New("archive retention period still active")
	ErrRetentionExpired = errors.New("archive retention period expired")
	ErrArchiveState     = errors.New("archive package state conflict")
	ErrReplayLimit      = errors.New("concurrent replay limit reached")
	ErrReplayExists     = errors.New("replay handle already exists")
	ErrReplayNotFound   = errors.New("replay handle not found")
	ErrReplayState      = errors.New("replay handle state conflict")
	ErrReplayActive     = errors.New("archive still has active replays")
	ErrBadSnapshot      = errors.New("malformed archive snapshot")
)

// Archive package states.
const (
	ArchiveStateBuilding  = "building"
	ArchiveStateSealed    = "sealed"
	ArchiveStateDestroyed = "destroyed"
)

// Replay handle states.
const (
	ReplayStateExecuting = "executing"
	ReplayStateCompleted = "completed"
	ReplayStateAborted   = "aborted"
)

// ArchiveConfig carries the limits and retention table of the archive service.
type ArchiveConfig struct {
	MaxPackageBytes      int64
	MaxConcurrentReplays int
	RetentionDays        map[string]int
}

// ArchivePackage is one immutable range of business events.
type ArchivePackage struct {
	PackageID     string
	Category      string
	State         string
	FromEventID   int64
	ToEventID     int64
	EventCount    int
	TotalBytes    int64
	Digest        string
	SealedAt      time.Time
	RetentionDays int
	ExpiresAt     time.Time
	DestroyedAt   time.Time
}

// DigestReport is the result of recomputing and comparing an archive digest.
type DigestReport struct {
	PackageID   string
	Valid       bool
	Digest      string
	FromEventID int64
	ToEventID   int64
	EventCount  int
	Reason      string
}

// ReplayHandle is one read-only replay of a sealed archive.
type ReplayHandle struct {
	HandleID    string
	PackageID   string
	State       string
	RequestedAt time.Time
	StartedAt   time.Time
	FinishedAt  time.Time
	AbortReason string
}

// DestroyResult is the audit record of one destroy attempt.
type DestroyResult struct {
	PackageID     string
	Destroyed     bool
	Reason        string
	ActiveReplays int
	At            time.Time
}

// RetentionInfo describes the retention window of one archive package.
type RetentionInfo struct {
	PackageID     string
	Category      string
	RetentionDays int
	SealedAt      time.Time
	ExpiresAt     time.Time
	Expired       bool
	Remaining     time.Duration
}

// EventArchiveReplay owns archive packages, their digests and replay handles.
type EventArchiveReplay struct {
	mu          sync.Mutex
	cfg         ArchiveConfig
	now         time.Time
	packages    map[string]ArchivePackage
	order       []string
	handles     map[string]ReplayHandle
	handleOrder []string
	destroyLog  []DestroyResult
}

type archiveSnapshot struct {
	Version       int              `json:"version"`
	Packages      []ArchivePackage `json:"packages"`
	ReplayHandles []ReplayHandle   `json:"replay_handles"`
	DestroyLedger []DestroyResult  `json:"destroy_ledger"`
}

// NewEventArchiveReplay builds an empty archive service with the given limits.
func NewEventArchiveReplay(cfg ArchiveConfig) *EventArchiveReplay {
	return &EventArchiveReplay{
		cfg:      cfg,
		now:      time.Now(),
		packages: make(map[string]ArchivePackage),
		handles:  make(map[string]ReplayHandle),
	}
}

// Config returns the limits the service was built with.
func (a *EventArchiveReplay) Config() ArchiveConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetNow moves the service clock used for sealing, retention and destroy checks.
func (a *EventArchiveReplay) SetNow(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

// CreateArchive starts a building package for one event category.
func (a *EventArchiveReplay) CreateArchive(packageID, category string) (ArchivePackage, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if strings.TrimSpace(packageID) == "" {
		return ArchivePackage{}, ErrInvalidPackageID
	}
	if _, ok := a.cfg.RetentionDays[category]; !ok {
		return ArchivePackage{}, ErrInvalidCategory
	}
	if _, ok := a.packages[packageID]; ok {
		return ArchivePackage{}, ErrPackageExists
	}

	pkg := ArchivePackage{
		PackageID: packageID,
		Category:  category,
		State:     ArchiveStateBuilding,
	}
	a.packages[packageID] = pkg
	a.order = append(a.order, packageID)
	return pkg, nil
}

// AppendEvent appends one event id and its stored size to a building package.
func (a *EventArchiveReplay) AppendEvent(packageID string, eventID, size int64) (ArchivePackage, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	pkg, ok := a.packages[packageID]
	if !ok {
		return ArchivePackage{}, ErrPackageNotFound
	}
	switch pkg.State {
	case ArchiveStateSealed:
		return pkg, ErrPackageSealed
	case ArchiveStateDestroyed:
		return pkg, ErrArchiveDestroyed
	case ArchiveStateBuilding:
	default:
		return pkg, ErrArchiveState
	}

	if eventID <= 0 || (pkg.EventCount > 0 && eventID <= pkg.ToEventID) {
		return pkg, ErrEventOutOfOrder
	}
	if size <= 0 {
		return pkg, ErrInvalidEventSize
	}
	if pkg.TotalBytes > a.cfg.MaxPackageBytes || size > a.cfg.MaxPackageBytes-pkg.TotalBytes {
		return pkg, ErrPackageSizeLimit
	}

	next := pkg
	if next.EventCount == 0 {
		next.FromEventID = eventID
	}
	next.ToEventID = eventID
	next.EventCount++
	next.TotalBytes += size
	a.packages[packageID] = next
	return next, nil
}

// SealArchive freezes a package, computes its digest and fixes its retention window.
func (a *EventArchiveReplay) SealArchive(packageID string) (ArchivePackage, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	pkg, ok := a.packages[packageID]
	if !ok {
		return ArchivePackage{}, ErrPackageNotFound
	}
	switch pkg.State {
	case ArchiveStateSealed:
		return pkg, ErrArchiveState
	case ArchiveStateDestroyed:
		return pkg, ErrArchiveDestroyed
	case ArchiveStateBuilding:
	default:
		return pkg, ErrArchiveState
	}
	if pkg.EventCount == 0 {
		return pkg, ErrPackageEmpty
	}

	// Overlap is tested against the sealed packages visible at this commit point.
	// Any non-empty intersection, including partial overlap and full containment,
	// is treated as the same conflict. Parallel building ranges are allowed until
	// one of them seals; the later seal then fails here.
	for _, otherID := range a.order {
		if otherID == packageID {
			continue
		}
		other := a.packages[otherID]
		if other.State == ArchiveStateSealed && rangesOverlap(pkg, other) {
			return pkg, ErrArchiveOverlap
		}
	}

	days, ok := a.cfg.RetentionDays[pkg.Category]
	if !ok {
		return pkg, ErrInvalidCategory
	}
	sealedAt := a.now
	next := pkg
	next.EventCount = pkg.EventCount
	next.Digest = computeArchiveDigest(next.FromEventID, next.ToEventID, next.EventCount)
	next.SealedAt = sealedAt
	next.RetentionDays = days
	next.ExpiresAt = sealedAt.Add(time.Duration(days) * 24 * time.Hour)
	next.State = ArchiveStateSealed
	a.packages[packageID] = next
	return next, nil
}

// VerifyDigest recomputes the range digest and compares it with the sealed value.
func (a *EventArchiveReplay) VerifyDigest(packageID string) (DigestReport, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	pkg, ok := a.packages[packageID]
	if !ok {
		return DigestReport{}, ErrPackageNotFound
	}
	switch pkg.State {
	case ArchiveStateSealed:
	case ArchiveStateBuilding:
		return DigestReport{}, ErrArchiveState
	case ArchiveStateDestroyed:
		return DigestReport{}, ErrArchiveDestroyed
	default:
		return DigestReport{}, ErrArchiveState
	}

	computed := computeArchiveDigest(pkg.FromEventID, pkg.ToEventID, pkg.EventCount)
	report := DigestReport{
		PackageID:   pkg.PackageID,
		Valid:       pkg.Digest != "" && pkg.Digest == computed,
		Digest:      pkg.Digest,
		FromEventID: pkg.FromEventID,
		ToEventID:   pkg.ToEventID,
		EventCount:  pkg.EventCount,
	}
	if !report.Valid {
		report.Reason = "archive range digest mismatch"
		return report, ErrDigestMismatch
	}
	return report, nil
}

// RequestReplay validates an archive and opens a read-only replay handle.
func (a *EventArchiveReplay) RequestReplay(packageID, handleID string) (ReplayHandle, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	pkg, ok := a.packages[packageID]
	if !ok {
		return ReplayHandle{}, ErrPackageNotFound
	}
	switch pkg.State {
	case ArchiveStateSealed:
	case ArchiveStateBuilding:
		return ReplayHandle{}, ErrArchiveState
	case ArchiveStateDestroyed:
		return ReplayHandle{}, ErrArchiveDestroyed
	default:
		return ReplayHandle{}, ErrArchiveState
	}
	if pkg.Digest == "" || pkg.Digest != computeArchiveDigest(pkg.FromEventID, pkg.ToEventID, pkg.EventCount) {
		return ReplayHandle{}, ErrDigestMismatch
	}
	if !a.now.Before(pkg.ExpiresAt) {
		return ReplayHandle{}, ErrRetentionExpired
	}
	if _, ok := a.handles[handleID]; ok {
		return ReplayHandle{}, ErrReplayExists
	}
	if a.activeReplayCount() >= a.cfg.MaxConcurrentReplays {
		return ReplayHandle{}, ErrReplayLimit
	}

	handle := ReplayHandle{
		HandleID:    handleID,
		PackageID:   packageID,
		State:       ReplayStateExecuting,
		RequestedAt: a.now,
		StartedAt:   a.now,
	}
	a.handles[handleID] = handle
	a.handleOrder = append(a.handleOrder, handleID)
	return handle, nil
}

// ReplayState returns a copy of one replay handle.
func (a *EventArchiveReplay) ReplayState(handleID string) (ReplayHandle, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	handle, ok := a.handles[handleID]
	return handle, ok
}

// ReleaseReplay completes a replay handle and frees its concurrency slot.
func (a *EventArchiveReplay) ReleaseReplay(handleID string) (ReplayHandle, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	handle, ok := a.handles[handleID]
	if !ok {
		return ReplayHandle{}, ErrReplayNotFound
	}
	if handle.State != ReplayStateExecuting {
		return handle, ErrReplayState
	}
	handle.State = ReplayStateCompleted
	handle.FinishedAt = a.now
	a.handles[handleID] = handle
	return handle, nil
}

// AbortReplay aborts a replay handle and frees its concurrency slot.
func (a *EventArchiveReplay) AbortReplay(handleID, reason string) (ReplayHandle, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	handle, ok := a.handles[handleID]
	if !ok {
		return ReplayHandle{}, ErrReplayNotFound
	}
	if handle.State != ReplayStateExecuting {
		return handle, ErrReplayState
	}
	handle.State = ReplayStateAborted
	handle.FinishedAt = a.now
	handle.AbortReason = reason
	a.handles[handleID] = handle
	return handle, nil
}

// DestroyArchive destroys an expired archive when no replay is active.
func (a *EventArchiveReplay) DestroyArchive(packageID string) (DestroyResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	pkg, ok := a.packages[packageID]
	if !ok {
		return DestroyResult{}, ErrPackageNotFound
	}
	result := DestroyResult{PackageID: packageID, At: a.now}
	switch pkg.State {
	case ArchiveStateBuilding:
		result.Reason = "archive package is not sealed"
		return result, ErrArchiveState
	case ArchiveStateDestroyed:
		result.Reason = "archive package already destroyed"
		return result, ErrArchiveDestroyed
	case ArchiveStateSealed:
	default:
		result.Reason = "archive package state conflict"
		return result, ErrArchiveState
	}
	if a.now.Before(pkg.ExpiresAt) {
		result.Reason = "retention period still active"
		return result, ErrRetentionActive
	}

	active, activeIDs := a.activeReplaysForPackage(packageID)
	result.ActiveReplays = active
	if active > 0 {
		result.Reason = fmt.Sprintf("active replay handles: %s", strings.Join(activeIDs, ", "))
		a.destroyLog = append(a.destroyLog, result)
		return result, ErrReplayActive
	}

	// Replay requests and this commit share the same lock. A request that commits
	// first is visible in the active-replay check above; a request that arrives
	// after this commit observes ArchiveStateDestroyed and cannot attach to the
	// destroyed package. There is no check/commit gap between the two operations.
	next := pkg
	next.State = ArchiveStateDestroyed
	next.DestroyedAt = a.now
	a.packages[packageID] = next
	result.Destroyed = true
	result.Reason = "archive package destroyed"
	a.destroyLog = append(a.destroyLog, result)
	return result, nil
}

// Retention returns the retention window of one archive package.
func (a *EventArchiveReplay) Retention(packageID string) (RetentionInfo, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	pkg, ok := a.packages[packageID]
	if !ok {
		return RetentionInfo{}, ErrPackageNotFound
	}
	info := RetentionInfo{
		PackageID:     pkg.PackageID,
		Category:      pkg.Category,
		RetentionDays: pkg.RetentionDays,
		SealedAt:      pkg.SealedAt,
		ExpiresAt:     pkg.ExpiresAt,
	}
	if pkg.State == ArchiveStateBuilding {
		return info, nil
	}
	if pkg.ExpiresAt.IsZero() || !a.now.Before(pkg.ExpiresAt) {
		info.Expired = true
	} else {
		info.Remaining = pkg.ExpiresAt.Sub(a.now)
	}
	return info, nil
}

// ArchiveState returns a copy of one archive package.
func (a *EventArchiveReplay) ArchiveState(packageID string) (ArchivePackage, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	pkg, ok := a.packages[packageID]
	return pkg, ok
}

// ListArchives returns archive packages of one category ordered by creation.
func (a *EventArchiveReplay) ListArchives(category string) []ArchivePackage {
	a.mu.Lock()
	defer a.mu.Unlock()

	archives := make([]ArchivePackage, 0)
	for _, packageID := range a.order {
		pkg, ok := a.packages[packageID]
		if ok && pkg.Category == category {
			archives = append(archives, pkg)
		}
	}
	return archives
}

// Snapshot serialises the archive service for recovery.
func (a *EventArchiveReplay) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	packages := make([]ArchivePackage, 0, len(a.packages))
	for _, packageID := range a.order {
		pkg, ok := a.packages[packageID]
		if ok {
			packages = append(packages, pkg)
		}
	}
	handles := make([]ReplayHandle, 0, len(a.handles))
	for _, handleID := range a.handleOrder {
		handle, ok := a.handles[handleID]
		if ok {
			handles = append(handles, handle)
		}
	}
	destroyLog := make([]DestroyResult, len(a.destroyLog))
	copy(destroyLog, a.destroyLog)

	payload := archiveSnapshot{
		Version:       1,
		Packages:      packages,
		ReplayHandles: handles,
		DestroyLedger: destroyLog,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the archive content with a snapshot payload.
func (a *EventArchiveReplay) Restore(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var payload archiveSnapshot
	if err := decoder.Decode(&payload); err != nil {
		return ErrBadSnapshot
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != 1 {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(payload); err != nil {
		return ErrBadSnapshot
	}

	packages := make(map[string]ArchivePackage, len(payload.Packages))
	order := make([]string, 0, len(payload.Packages))
	for _, pkg := range payload.Packages {
		if _, ok := packages[pkg.PackageID]; ok {
			return ErrBadSnapshot
		}
		packages[pkg.PackageID] = pkg
		order = append(order, pkg.PackageID)
	}
	handles := make(map[string]ReplayHandle, len(payload.ReplayHandles))
	handleOrder := make([]string, 0, len(payload.ReplayHandles))
	for _, handle := range payload.ReplayHandles {
		if _, ok := handles[handle.HandleID]; ok {
			return ErrBadSnapshot
		}
		handles[handle.HandleID] = handle
		handleOrder = append(handleOrder, handle.HandleID)
	}
	destroyLog := make([]DestroyResult, len(payload.DestroyLedger))
	copy(destroyLog, payload.DestroyLedger)

	// The new state is built and validated completely before the single swap.
	a.mu.Lock()
	defer a.mu.Unlock()
	a.packages = packages
	a.order = order
	a.handles = handles
	a.handleOrder = handleOrder
	a.destroyLog = destroyLog
	return nil
}

func computeArchiveDigest(fromEventID, toEventID int64, eventCount int) string {
	canonical := strconv.FormatInt(fromEventID, 10) + ":" +
		strconv.FormatInt(toEventID, 10) + ":" +
		strconv.Itoa(eventCount)
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

func rangesOverlap(left, right ArchivePackage) bool {
	return left.FromEventID <= right.ToEventID && right.FromEventID <= left.ToEventID
}

func (a *EventArchiveReplay) activeReplayCount() int {
	count := 0
	for _, handle := range a.handles {
		if handle.State == ReplayStateExecuting {
			count++
		}
	}
	return count
}

func (a *EventArchiveReplay) activeReplaysForPackage(packageID string) (int, []string) {
	ids := make([]string, 0)
	for _, handleID := range a.handleOrder {
		handle, ok := a.handles[handleID]
		if !ok || handle.State != ReplayStateExecuting || handle.PackageID != packageID {
			continue
		}
		ids = append(ids, handleID)
	}
	sort.Strings(ids)
	return len(ids), ids
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err == io.EOF {
		return nil
	} else if err != nil {
		return err
	}
	return errors.New("trailing snapshot data")
}

func validateSnapshot(payload archiveSnapshot) error {
	packageIDs := make(map[string]struct{}, len(payload.Packages))
	for _, pkg := range payload.Packages {
		if strings.TrimSpace(pkg.PackageID) == "" {
			return errors.New("blank package id")
		}
		if _, ok := packageIDs[pkg.PackageID]; ok {
			return errors.New("duplicate package id")
		}
		packageIDs[pkg.PackageID] = struct{}{}
		if err := validateSnapshotPackage(pkg); err != nil {
			return err
		}
	}

	handleIDs := make(map[string]struct{}, len(payload.ReplayHandles))
	for _, handle := range payload.ReplayHandles {
		if _, ok := handleIDs[handle.HandleID]; ok {
			return errors.New("duplicate replay handle id")
		}
		handleIDs[handle.HandleID] = struct{}{}
		pkg, ok := payload.packageByID(handle.PackageID)
		if !ok {
			return errors.New("replay handle references missing package")
		}
		if pkg.State == ArchiveStateBuilding {
			return errors.New("replay handle references building package")
		}
		switch handle.State {
		case ReplayStateExecuting:
			if pkg.State == ArchiveStateDestroyed {
				return errors.New("active replay references destroyed package")
			}
		case ReplayStateCompleted, ReplayStateAborted:
		default:
			return errors.New("invalid replay handle state")
		}
	}
	for _, record := range payload.DestroyLedger {
		if record.PackageID == "" || record.ActiveReplays < 0 {
			return errors.New("invalid destroy ledger record")
		}
		if _, ok := packageIDs[record.PackageID]; !ok {
			return errors.New("destroy ledger references missing package")
		}
		if record.Destroyed && payload.packageState(record.PackageID) != ArchiveStateDestroyed {
			return errors.New("destroy ledger conflicts with package state")
		}
	}
	return nil
}

func validateSnapshotPackage(pkg ArchivePackage) error {
	if pkg.EventCount < 0 || pkg.TotalBytes < 0 {
		return errors.New("negative package totals")
	}
	switch pkg.State {
	case ArchiveStateBuilding:
		if pkg.EventCount == 0 {
			if pkg.FromEventID != 0 || pkg.ToEventID != 0 || pkg.TotalBytes != 0 ||
				pkg.Digest != "" || !pkg.SealedAt.IsZero() || pkg.RetentionDays != 0 ||
				!pkg.ExpiresAt.IsZero() || !pkg.DestroyedAt.IsZero() {
				return errors.New("invalid empty building package")
			}
			return nil
		}
		if pkg.FromEventID <= 0 || pkg.ToEventID < pkg.FromEventID || pkg.TotalBytes <= 0 ||
			pkg.Digest != "" || !pkg.SealedAt.IsZero() || pkg.RetentionDays != 0 ||
			!pkg.ExpiresAt.IsZero() || !pkg.DestroyedAt.IsZero() {
			return errors.New("invalid building package")
		}
	case ArchiveStateSealed:
		if err := validateSealedSnapshotPackage(pkg); err != nil {
			return err
		}
		if !pkg.DestroyedAt.IsZero() {
			return errors.New("sealed package has destroy timestamp")
		}
	case ArchiveStateDestroyed:
		if err := validateSealedSnapshotPackage(pkg); err != nil {
			return err
		}
	default:
		return errors.New("invalid package state")
	}
	return nil
}

func validateSealedSnapshotPackage(pkg ArchivePackage) error {
	if pkg.EventCount <= 0 || pkg.FromEventID <= 0 || pkg.ToEventID < pkg.FromEventID ||
		pkg.TotalBytes <= 0 || pkg.Digest == "" {
		return errors.New("invalid sealed package")
	}
	return nil
}

func (payload archiveSnapshot) packageByID(packageID string) (ArchivePackage, bool) {
	for _, pkg := range payload.Packages {
		if pkg.PackageID == packageID {
			return pkg, true
		}
	}
	return ArchivePackage{}, false
}

func (payload archiveSnapshot) packageState(packageID string) string {
	pkg, _ := payload.packageByID(packageID)
	return pkg.State
}
