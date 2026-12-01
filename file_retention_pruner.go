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
	ErrInvalidFileID   = errors.New("invalid file id")
	ErrFileExists      = errors.New("file already exists")
	ErrFileNotFound    = errors.New("file not found")
	ErrInvalidContent  = errors.New("invalid version content")
	ErrVersionNotFound = errors.New("version not found")
	ErrVersionLimit    = errors.New("version limit reached")
	ErrInvalidPolicy   = errors.New("invalid retention policy")
	ErrNoPlan          = errors.New("no prune plan available")
	ErrVersionPruned   = errors.New("version already pruned")
	ErrAlreadyHeld     = errors.New("version already held")
	ErrNotHeld         = errors.New("version is not held")
	ErrInvalidReason   = errors.New("invalid hold reason")
	ErrBadSnapshot     = errors.New("malformed pruner snapshot")
)

// Version states maintained by the pruner.
const (
	VersionStateLive     = "live"
	VersionStatePrunable = "prunable"
	VersionStatePruned   = "pruned"
)

// RetentionConfig carries the hard budgets of the pruner.
type RetentionConfig struct {
	MaxVersionsPerFile int
	DefaultPolicy      RetentionPolicy
}

// RetentionPolicy protects versions by recency and by minimum age.
type RetentionPolicy struct {
	KeepRecent       int
	MinRetentionDays int
}

// FileVersion is one immutable content version of a file.
type FileVersion struct {
	FileID      string
	Version     int
	State       string
	Content     string
	Size        int
	CreatedAt   time.Time
	Held        bool
	HoldReason  string
	PrunedAt    time.Time
	DerivedFrom int
}

// FileRecord is the retention view of one file.
type FileRecord struct {
	FileID       string
	HeadVersion  int
	VersionCount int
	Policy       RetentionPolicy
}

// PrunePlan is the candidate list produced before one prune run.
type PrunePlan struct {
	FileID      string
	Policy      RetentionPolicy
	Candidates  []int
	Protected   []int
	GeneratedAt time.Time
}

// PruneSkip explains why one planned candidate was not pruned.
type PruneSkip struct {
	Version int
	Reason  string
}

// PruneResult is the outcome of one prune run.
type PruneResult struct {
	FileID     string
	Pruned     []int
	Skipped    []PruneSkip
	ExecutedAt time.Time
}

// RestoreRecord is a new version derived from a readable old version.
type RestoreRecord struct {
	FileID        string
	NewVersion    int
	SourceVersion int
	DerivedAt     time.Time
}

const (
	snapshotMagic  = "gsb/batch54-go-app-file-05/retention-pruner"
	snapshotFormat = 1
)

// prunerFile is the mutable aggregate owned by one file identifier.
type prunerFile struct {
	record   FileRecord
	versions map[int]*FileVersion
	plan     *PrunePlan
}

// snapshotEnvelope is the on-disk/bytes recovery format.
type snapshotEnvelope struct {
	Magic  string               `json:"magic"`
	Format int                  `json:"format"`
	Now    time.Time            `json:"now"`
	Files  []snapshotFileRecord `json:"files"`
}

type snapshotFileRecord struct {
	FileID       string          `json:"file_id"`
	HeadVersion  int             `json:"head_version"`
	VersionCount int             `json:"version_count"`
	Policy       RetentionPolicy `json:"policy"`
	Versions     []FileVersion   `json:"versions"`
	Plan         *PrunePlan      `json:"plan,omitempty"`
}

// FileRetentionPruner owns retention policies, prune plans and restores.
//
// Every public operation takes the same mutex for its whole duration, so
// candidate generation, the execute-time recheck and the actual pruning run
// inside one critical section and observers can never see a half-pruned file.
type FileRetentionPruner struct {
	mu    sync.Mutex
	now   time.Time
	cfg   RetentionConfig
	files map[string]*prunerFile
}

// NewFileRetentionPruner builds an empty pruner with the given budgets.
func NewFileRetentionPruner(cfg RetentionConfig) *FileRetentionPruner {
	return &FileRetentionPruner{
		cfg:   cfg,
		now:   time.Now(),
		files: make(map[string]*prunerFile),
	}
}

// Config returns the budgets the pruner was built with.
func (p *FileRetentionPruner) Config() RetentionConfig {
	return p.cfg
}

// SetNow moves the pruner clock used for age and restore timestamps.
func (p *FileRetentionPruner) SetNow(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.now = now
}

func validPolicy(policy RetentionPolicy) bool {
	return policy.KeepRecent >= 1 && policy.MinRetentionDays >= 0
}

func sortedVersionNumbers(versions map[int]*FileVersion) []int {
	numbers := make([]int, 0, len(versions))
	for number := range versions {
		numbers = append(numbers, number)
	}
	sort.Ints(numbers)
	return numbers
}

func clonePlan(plan PrunePlan) PrunePlan {
	clone := plan
	clone.Candidates = append([]int(nil), plan.Candidates...)
	clone.Protected = append([]int(nil), plan.Protected...)
	return clone
}

// derivedSourceSet reports every source version referenced by a derived
// version of the file.
func derivedSourceSet(file *prunerFile) map[int]bool {
	sources := make(map[int]bool)
	for _, version := range file.versions {
		if version.DerivedFrom != 0 {
			sources[version.DerivedFrom] = true
		}
	}
	return sources
}

// CreateFile registers a file with the default retention policy.
func (p *FileRetentionPruner) CreateFile(fileID string) (FileRecord, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if strings.TrimSpace(fileID) == "" {
		return FileRecord{}, ErrInvalidFileID
	}
	if _, exists := p.files[fileID]; exists {
		return FileRecord{}, ErrFileExists
	}
	record := FileRecord{
		FileID: fileID,
		Policy: p.cfg.DefaultPolicy,
	}
	p.files[fileID] = &prunerFile{
		record:   record,
		versions: make(map[int]*FileVersion),
	}
	return record, nil
}

// SetPolicy replaces the retention policy of one file. The new policy only
// affects plans generated afterwards; existing version states are untouched.
func (p *FileRetentionPruner) SetPolicy(fileID string, policy RetentionPolicy) (FileRecord, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	file, ok := p.files[fileID]
	if !ok {
		return FileRecord{}, ErrFileNotFound
	}
	if !validPolicy(policy) {
		return FileRecord{}, ErrInvalidPolicy
	}
	file.record.Policy = policy
	return file.record, nil
}

// AddVersion appends a new live version and makes it the head.
func (p *FileRetentionPruner) AddVersion(fileID, content string) (FileVersion, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	file, ok := p.files[fileID]
	if !ok {
		return FileVersion{}, ErrFileNotFound
	}
	if strings.TrimSpace(content) == "" {
		return FileVersion{}, ErrInvalidContent
	}
	if file.record.VersionCount >= p.cfg.MaxVersionsPerFile {
		return FileVersion{}, ErrVersionLimit
	}
	number := file.record.VersionCount + 1
	version := &FileVersion{
		FileID:    fileID,
		Version:   number,
		State:     VersionStateLive,
		Content:   content,
		Size:      len(content),
		CreatedAt: p.now,
	}
	file.versions[number] = version
	file.record.VersionCount = number
	file.record.HeadVersion = number
	return *version, nil
}

// HoldVersion protects one readable version from pruning.
func (p *FileRetentionPruner) HoldVersion(fileID string, version int, reason string) (FileVersion, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	file, ok := p.files[fileID]
	if !ok {
		return FileVersion{}, ErrFileNotFound
	}
	record, ok := file.versions[version]
	if !ok {
		return FileVersion{}, ErrVersionNotFound
	}
	if record.State == VersionStatePruned {
		return FileVersion{}, ErrVersionPruned
	}
	if strings.TrimSpace(reason) == "" {
		return FileVersion{}, ErrInvalidReason
	}
	if record.Held {
		return FileVersion{}, ErrAlreadyHeld
	}
	record.Held = true
	record.HoldReason = reason
	return *record, nil
}

// ReleaseHold removes a retention hold from one version.
func (p *FileRetentionPruner) ReleaseHold(fileID string, version int) (FileVersion, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	file, ok := p.files[fileID]
	if !ok {
		return FileVersion{}, ErrFileNotFound
	}
	record, ok := file.versions[version]
	if !ok {
		return FileVersion{}, ErrVersionNotFound
	}
	if !record.Held {
		return FileVersion{}, ErrNotHeld
	}
	record.Held = false
	record.HoldReason = ""
	return *record, nil
}

// PlanPrune builds the candidate list for the current policy. Protection is a
// union: the head, held versions, restore sources, the newest KeepRecent
// readable versions and versions younger than MinRetentionDays are all
// protected; hitting any one rule is enough.
func (p *FileRetentionPruner) PlanPrune(fileID string) (PrunePlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	file, ok := p.files[fileID]
	if !ok {
		return PrunePlan{}, ErrFileNotFound
	}

	// Replace the previous manifest wholesale. Candidates that no longer
	// qualify return to the normal live state before recomputation.
	if file.plan != nil {
		for _, number := range file.plan.Candidates {
			if version := file.versions[number]; version != nil && version.State == VersionStatePrunable {
				version.State = VersionStateLive
			}
		}
		file.plan = nil
	}

	policy := file.record.Policy
	now := p.now
	sources := derivedSourceSet(file)

	// Pruned tombstones do not participate in retention calculations.
	readable := make([]*FileVersion, 0, len(file.versions))
	for _, version := range file.versions {
		if version.State != VersionStatePruned {
			readable = append(readable, version)
		}
	}
	sort.Slice(readable, func(i, j int) bool {
		return readable[i].Version < readable[j].Version
	})

	recent := make(map[int]bool)
	if policy.KeepRecent > 0 {
		start := len(readable) - policy.KeepRecent
		if start < 0 {
			start = 0
		}
		for _, version := range readable[start:] {
			recent[version.Version] = true
		}
	}

	minRetention := time.Duration(policy.MinRetentionDays) * 24 * time.Hour

	plan := PrunePlan{
		FileID:      fileID,
		Policy:      policy,
		GeneratedAt: now,
	}
	for _, version := range readable {
		protected := version.Version == file.record.HeadVersion ||
			version.Held ||
			sources[version.Version] ||
			recent[version.Version] ||
			(minRetention > 0 && now.Before(version.CreatedAt.Add(minRetention)))
		if protected {
			plan.Protected = append(plan.Protected, version.Version)
			continue
		}
		plan.Candidates = append(plan.Candidates, version.Version)
	}

	for _, number := range plan.Candidates {
		file.versions[number].State = VersionStatePrunable
	}
	file.plan = &plan
	return clonePlan(plan), nil
}

// ExecutePrune rechecks every planned candidate inside the same critical
// section and prunes the ones that still qualify. The manifest is consumed
// once and invalidated, so a repeated call reports ErrNoPlan.
func (p *FileRetentionPruner) ExecutePrune(fileID string) (PruneResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	file, ok := p.files[fileID]
	if !ok {
		return PruneResult{}, ErrFileNotFound
	}
	plan := file.plan
	if plan == nil {
		return PruneResult{}, ErrNoPlan
	}

	// Invalidate the manifest before touching versions; the whole recheck
	// and prune sequence runs under the lock.
	file.plan = nil

	executedAt := p.now
	sources := derivedSourceSet(file)
	result := PruneResult{FileID: fileID, ExecutedAt: executedAt}

	for _, number := range plan.Candidates {
		version := file.versions[number]
		if version == nil {
			result.Skipped = append(result.Skipped, PruneSkip{
				Version: number,
				Reason:  "version record does not exist",
			})
			continue
		}
		switch {
		case version.State == VersionStatePruned:
			result.Skipped = append(result.Skipped, PruneSkip{
				Version: number,
				Reason:  "version was already pruned",
			})
		case number == file.record.HeadVersion:
			version.State = VersionStateLive
			result.Skipped = append(result.Skipped, PruneSkip{
				Version: number,
				Reason:  "version is the current head version",
			})
		case version.Held:
			version.State = VersionStateLive
			result.Skipped = append(result.Skipped, PruneSkip{
				Version: number,
				Reason:  "a retention hold was added after the plan was generated",
			})
		case sources[number]:
			version.State = VersionStateLive
			result.Skipped = append(result.Skipped, PruneSkip{
				Version: number,
				Reason:  "version is referenced as the source of a derived version",
			})
		default:
			version.Content = ""
			version.Size = 0
			version.State = VersionStatePruned
			version.PrunedAt = executedAt
			result.Pruned = append(result.Pruned, number)
		}
	}

	return result, nil
}

// VersionState returns a copy of one version record.
func (p *FileRetentionPruner) VersionState(fileID string, version int) (FileVersion, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	file, ok := p.files[fileID]
	if !ok {
		return FileVersion{}, false
	}
	record, ok := file.versions[version]
	if !ok {
		return FileVersion{}, false
	}
	return *record, true
}

// Versions returns the versions of a file in ascending version order,
// including pruned tombstones with their content cleared.
func (p *FileRetentionPruner) Versions(fileID string) []FileVersion {
	p.mu.Lock()
	defer p.mu.Unlock()
	file, ok := p.files[fileID]
	if !ok {
		return nil
	}
	numbers := sortedVersionNumbers(file.versions)
	versions := make([]FileVersion, 0, len(numbers))
	for _, number := range numbers {
		versions = append(versions, *file.versions[number])
	}
	return versions
}

// FileState returns a copy of the file retention record.
func (p *FileRetentionPruner) FileState(fileID string) (FileRecord, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	file, ok := p.files[fileID]
	if !ok {
		return FileRecord{}, false
	}
	return file.record, true
}

// RestoreVersion derives a new head version from a readable old version.
// The source is never mutated; the derived version starts with the current
// clock and therefore recomputes its own minimum retention period.
func (p *FileRetentionPruner) RestoreVersion(fileID string, version int) (RestoreRecord, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	file, ok := p.files[fileID]
	if !ok {
		return RestoreRecord{}, ErrFileNotFound
	}
	source, ok := file.versions[version]
	if !ok {
		return RestoreRecord{}, ErrVersionNotFound
	}
	if source.State == VersionStatePruned {
		return RestoreRecord{}, ErrVersionPruned
	}
	if file.record.VersionCount >= p.cfg.MaxVersionsPerFile {
		return RestoreRecord{}, ErrVersionLimit
	}

	derivedAt := p.now
	newNumber := file.record.VersionCount + 1
	derived := &FileVersion{
		FileID:      fileID,
		Version:     newNumber,
		State:       VersionStateLive,
		Content:     source.Content,
		Size:        len(source.Content),
		CreatedAt:   derivedAt,
		DerivedFrom: version,
	}
	file.versions[newNumber] = derived
	file.record.VersionCount = newNumber
	file.record.HeadVersion = newNumber
	return RestoreRecord{
		FileID:        fileID,
		NewVersion:    newNumber,
		SourceVersion: version,
		DerivedAt:     derivedAt,
	}, nil
}

// RestoreSource reports the source version of a derived version.
func (p *FileRetentionPruner) RestoreSource(fileID string, newVersion int) (int, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	file, ok := p.files[fileID]
	if !ok {
		return 0, false
	}
	record, ok := file.versions[newVersion]
	if !ok || record.DerivedFrom == 0 {
		return 0, false
	}
	return record.DerivedFrom, true
}

// Snapshot serialises the pruner content for recovery. The lock is held for
// the whole encoding so the payload never reflects a partially pruned file.
func (p *FileRetentionPruner) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	snapshot := snapshotEnvelope{
		Magic:  snapshotMagic,
		Format: snapshotFormat,
		Now:    p.now,
	}
	fileIDs := make([]string, 0, len(p.files))
	for fileID := range p.files {
		fileIDs = append(fileIDs, fileID)
	}
	sort.Strings(fileIDs)

	for _, fileID := range fileIDs {
		file := p.files[fileID]
		record := snapshotFileRecord{
			FileID:       file.record.FileID,
			HeadVersion:  file.record.HeadVersion,
			VersionCount: file.record.VersionCount,
			Policy:       file.record.Policy,
		}
		for _, number := range sortedVersionNumbers(file.versions) {
			record.Versions = append(record.Versions, *file.versions[number])
		}
		if file.plan != nil {
			plan := clonePlan(*file.plan)
			record.Plan = &plan
		}
		snapshot.Files = append(snapshot.Files, record)
	}
	return json.MarshalIndent(snapshot, "", "  ")
}

// Restore replaces the pruner content with a snapshot payload. The payload is
// fully parsed and validated before any live state is touched, so a corrupt
// snapshot returns ErrBadSnapshot and leaves the current pruner unchanged.
func (p *FileRetentionPruner) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	var snapshot snapshotEnvelope
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Format != snapshotFormat {
		return ErrBadSnapshot
	}

	files := make(map[string]*prunerFile, len(snapshot.Files))
	for _, sf := range snapshot.Files {
		if strings.TrimSpace(sf.FileID) == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := files[sf.FileID]; duplicate {
			return ErrBadSnapshot
		}

		file := &prunerFile{
			record: FileRecord{
				FileID:       sf.FileID,
				HeadVersion:  sf.HeadVersion,
				VersionCount: sf.VersionCount,
				Policy:       sf.Policy,
			},
			versions: make(map[int]*FileVersion, len(sf.Versions)),
		}

		seen := make(map[int]bool, len(sf.Versions))
		maxNumber := 0
		for _, version := range sf.Versions {
			if version.Version <= 0 || seen[version.Version] {
				return ErrBadSnapshot
			}
			switch version.State {
			case VersionStateLive, VersionStatePrunable, VersionStatePruned:
			default:
				return ErrBadSnapshot
			}
			copied := version
			file.versions[version.Version] = &copied
			seen[version.Version] = true
			if version.Version > maxNumber {
				maxNumber = version.Version
			}
		}

		// Version numbers are contiguous and the head is always the newest.
		for number := 1; number <= len(sf.Versions); number++ {
			if !seen[number] {
				return ErrBadSnapshot
			}
		}
		if sf.HeadVersion != maxNumber || sf.VersionCount != len(sf.Versions) {
			return ErrBadSnapshot
		}
		for _, version := range sf.Versions {
			if version.DerivedFrom != 0 && !seen[version.DerivedFrom] {
				return ErrBadSnapshot
			}
		}

		if sf.Plan != nil {
			plan := sf.Plan
			if plan.FileID != sf.FileID {
				return ErrBadSnapshot
			}
			for _, number := range plan.Candidates {
				if !seen[number] || file.versions[number].State != VersionStatePrunable {
					return ErrBadSnapshot
				}
			}
			for _, number := range plan.Protected {
				if !seen[number] {
					return ErrBadSnapshot
				}
			}
			planCopy := clonePlan(*plan)
			file.plan = &planCopy
		}

		files[sf.FileID] = file
	}

	// Atomic swap: the whole payload was accepted or nothing is replaced.
	p.files = files
	if !snapshot.Now.IsZero() {
		p.now = snapshot.Now
	}
	return nil
}
