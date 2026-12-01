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
	errNotImplemented = errors.New("not implemented")

	ErrInvalidVersion   = errors.New("invalid version arguments")
	ErrInvalidComplaint = errors.New("invalid complaint arguments")
	ErrInvalidReason    = errors.New("invalid reason")
	ErrInvalidChannel   = errors.New("invalid notice channel")
	ErrVersionExists    = errors.New("version already exists")
	ErrVersionNotFound  = errors.New("version not found")
	ErrFileNotFound     = errors.New("file not found")
	ErrVersionState     = errors.New("version state conflict")
	ErrVersionLimit     = errors.New("version limit reached")
	ErrComplaintExists  = errors.New("complaint already recorded")
	ErrDerivedExists    = errors.New("derived version already pending")
	ErrDerivedSource    = errors.New("derived source must be isolated")
	ErrNoticeRequired   = errors.New("stakeholder notice required")
	ErrNoticeExists     = errors.New("notice already sent on channel")
	ErrInvalidReviewer  = errors.New("invalid reviewer")
	ErrReviewLimit      = errors.New("pending review limit reached")
	ErrNoVisibleVersion = errors.New("no visible version")
	ErrBadSnapshot      = errors.New("malformed version snapshot")
)

// Version visibility states.
const (
	VersionStateVisible   = "visible"
	VersionStateIsolated  = "isolated"
	VersionStateDerived   = "derived"
	VersionStateInReview  = "in_review"
	VersionStateTakenDown = "taken_down"
)

// Isolation sources recorded on a version.
const (
	IsolationScrub     = "scrub"
	IsolationComplaint = "complaint"
	IsolationOperator  = "operator"
)

// TakedownConfig carries the hard tops of the version guard.
type TakedownConfig struct {
	MaxVersionsPerFile int
	MaxPendingReviews  int
}

// FileVersion is one registered version of a file with its visibility state.
type FileVersion struct {
	FileID       string
	VersionID    string
	Digest       string
	State        string
	Reason       string
	IsolatedBy   string
	DerivedFrom  string
	Transform    string
	Reviewer     string
	NoticeCount  int
	RegisteredAt time.Time
	DecidedAt    time.Time
	Order        int
}

// InspectionResult is the outcome of one digest inspection.
type InspectionResult struct {
	FileID    string
	VersionID string
	Matched   bool
	Isolated  bool
	Version   FileVersion
}

// Notice is one stakeholder notification for a version case.
type Notice struct {
	FileID    string
	VersionID string
	Channel   string
	Count     int
	SentAt    time.Time
}

type fileRecord struct {
	fileID     string
	versions   map[string]*FileVersion
	order      []string
	complaints map[string]bool
	notices    map[string]map[string]bool
	seq        int
}

// FileVersionTakedownGuard isolates tampered or complained versions and gates derived ones.
type FileVersionTakedownGuard struct {
	mu    sync.Mutex
	cfg   TakedownConfig
	now   time.Time
	files map[string]*fileRecord
}

// NewFileVersionTakedownGuard builds an empty guard with the given budgets.
func NewFileVersionTakedownGuard(cfg TakedownConfig) *FileVersionTakedownGuard {
	if cfg.MaxVersionsPerFile <= 0 {
		cfg.MaxVersionsPerFile = 8
	}
	if cfg.MaxPendingReviews <= 0 {
		cfg.MaxPendingReviews = 4
	}
	return &FileVersionTakedownGuard{cfg: cfg, files: make(map[string]*fileRecord)}
}

// Config returns the effective guard budgets.
func (g *FileVersionTakedownGuard) Config() TakedownConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// SetNow moves the guard clock used for version timestamps.
func (g *FileVersionTakedownGuard) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// RegisterVersion adds a publicly visible version to a file.
func (g *FileVersionTakedownGuard) RegisterVersion(fileID, versionID, digest string) (FileVersion, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if strings.TrimSpace(fileID) == "" || strings.TrimSpace(versionID) == "" || strings.TrimSpace(digest) == "" {
		return FileVersion{}, ErrInvalidVersion
	}
	file := g.fileLocked(fileID)
	if _, ok := file.versions[versionID]; ok {
		return FileVersion{}, ErrVersionExists
	}
	if len(file.versions) >= g.cfg.MaxVersionsPerFile {
		return FileVersion{}, ErrVersionLimit
	}
	file.seq++
	version := &FileVersion{
		FileID:       fileID,
		VersionID:    versionID,
		Digest:       digest,
		State:        VersionStateVisible,
		RegisteredAt: g.now,
		Order:        file.seq,
	}
	file.versions[versionID] = version
	file.order = append(file.order, versionID)
	return *version, nil
}

// InspectVersion compares an observed digest with the registered digest.
func (g *FileVersionTakedownGuard) InspectVersion(fileID, versionID, observedDigest string) (InspectionResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if strings.TrimSpace(observedDigest) == "" {
		return InspectionResult{}, ErrInvalidVersion
	}
	version, err := g.versionLocked(fileID, versionID)
	if err != nil {
		return InspectionResult{}, err
	}
	if version.State != VersionStateVisible {
		return InspectionResult{}, ErrVersionState
	}
	result := InspectionResult{FileID: fileID, VersionID: versionID}
	if observedDigest == version.Digest {
		result.Matched = true
		result.Version = *version
		return result, nil
	}
	g.isolateLocked(version, "digest_mismatch", IsolationScrub)
	result.Matched = false
	result.Isolated = true
	result.Version = *version
	return result, nil
}

// FileComplaint isolates a visible version after a compliance complaint.
func (g *FileVersionTakedownGuard) FileComplaint(fileID, versionID, complaintID, reason string) (FileVersion, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if strings.TrimSpace(complaintID) == "" || strings.TrimSpace(reason) == "" {
		return FileVersion{}, ErrInvalidComplaint
	}
	version, err := g.versionLocked(fileID, versionID)
	if err != nil {
		return FileVersion{}, err
	}
	file := g.files[fileID]
	if file.complaints[complaintID] {
		return FileVersion{}, ErrComplaintExists
	}
	if version.State != VersionStateVisible {
		return FileVersion{}, ErrVersionState
	}
	if reason == "" {
		return FileVersion{}, ErrInvalidComplaint
	}
	file.complaints[complaintID] = true
	g.isolateLocked(version, reason, IsolationComplaint)
	return *version, nil
}

// CreateDerivedVersion builds a redacted or corrected candidate from an isolated version.
func (g *FileVersionTakedownGuard) CreateDerivedVersion(fileID, sourceVersion, derivedVersion, transform, digest string) (FileVersion, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if strings.TrimSpace(derivedVersion) == "" || strings.TrimSpace(transform) == "" || strings.TrimSpace(digest) == "" {
		return FileVersion{}, ErrInvalidVersion
	}
	source, err := g.versionLocked(fileID, sourceVersion)
	if err != nil {
		return FileVersion{}, err
	}
	if source.State != VersionStateIsolated {
		return FileVersion{}, ErrDerivedSource
	}
	if derivedVersion == sourceVersion {
		return FileVersion{}, ErrInvalidVersion
	}
	file := g.files[fileID]
	if _, ok := file.versions[derivedVersion]; ok {
		return FileVersion{}, ErrVersionExists
	}
	for _, existing := range file.versions {
		if existing.DerivedFrom == sourceVersion && (existing.State == VersionStateDerived || existing.State == VersionStateInReview) {
			return FileVersion{}, ErrDerivedExists
		}
	}
	if len(file.versions) >= g.cfg.MaxVersionsPerFile {
		return FileVersion{}, ErrVersionLimit
	}
	file.seq++
	version := &FileVersion{
		FileID:       fileID,
		VersionID:    derivedVersion,
		Digest:       digest,
		State:        VersionStateDerived,
		DerivedFrom:  sourceVersion,
		Transform:    transform,
		RegisteredAt: g.now,
		Order:        file.seq,
	}
	file.versions[derivedVersion] = version
	file.order = append(file.order, derivedVersion)
	return *version, nil
}

// StartReview moves a derived candidate into review after the source was noticed.
func (g *FileVersionTakedownGuard) StartReview(fileID, versionID, reviewer string) (FileVersion, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	version, err := g.versionLocked(fileID, versionID)
	if err != nil {
		return FileVersion{}, err
	}
	if version.State != VersionStateDerived {
		return FileVersion{}, ErrVersionState
	}
	if strings.TrimSpace(reviewer) == "" {
		return FileVersion{}, ErrInvalidReviewer
	}
	source, ok := g.files[fileID].versions[version.DerivedFrom]
	if !ok || source.NoticeCount == 0 {
		return FileVersion{}, ErrNoticeRequired
	}
	if g.pendingReviewsLocked() >= g.cfg.MaxPendingReviews {
		return FileVersion{}, ErrReviewLimit
	}
	version.State = VersionStateInReview
	version.Reviewer = reviewer
	return *version, nil
}

// ApproveReview publishes a reviewed derived version as visible.
func (g *FileVersionTakedownGuard) ApproveReview(fileID, versionID string) (FileVersion, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	version, err := g.versionLocked(fileID, versionID)
	if err != nil {
		return FileVersion{}, err
	}
	if version.State != VersionStateInReview {
		return FileVersion{}, ErrVersionState
	}
	version.State = VersionStateVisible
	version.DecidedAt = g.now
	return *version, nil
}

// RejectReview takes a reviewed derived version down for good.
func (g *FileVersionTakedownGuard) RejectReview(fileID, versionID, reason string) (FileVersion, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if strings.TrimSpace(reason) == "" {
		return FileVersion{}, ErrInvalidReason
	}
	version, err := g.versionLocked(fileID, versionID)
	if err != nil {
		return FileVersion{}, err
	}
	if version.State != VersionStateInReview {
		return FileVersion{}, ErrVersionState
	}
	version.State = VersionStateTakenDown
	version.Reason = reason
	version.DecidedAt = g.now
	return *version, nil
}

// TakeDownVersion permanently removes a version and voids derived candidates.
func (g *FileVersionTakedownGuard) TakeDownVersion(fileID, versionID, reason string) (FileVersion, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	version, err := g.versionLocked(fileID, versionID)
	if err != nil {
		return FileVersion{}, err
	}
	if version.State != VersionStateVisible && version.State != VersionStateIsolated {
		return FileVersion{}, ErrVersionState
	}
	if strings.TrimSpace(reason) != "" {
		version.Reason = reason
	}
	if version.IsolatedBy == "" {
		version.IsolatedBy = IsolationOperator
	}
	version.State = VersionStateTakenDown
	version.DecidedAt = g.now
	for _, candidate := range g.files[fileID].versions {
		if candidate.DerivedFrom != versionID {
			continue
		}
		if candidate.State == VersionStateDerived || candidate.State == VersionStateInReview {
			candidate.State = VersionStateTakenDown
			candidate.Reason = "source_taken_down"
			candidate.DecidedAt = g.now
		}
	}
	return *version, nil
}

// NotifyStakeholder records one notification channel for a version case.
func (g *FileVersionTakedownGuard) NotifyStakeholder(fileID, versionID, channel string) (Notice, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if strings.TrimSpace(channel) == "" {
		return Notice{}, ErrInvalidChannel
	}
	version, err := g.versionLocked(fileID, versionID)
	if err != nil {
		return Notice{}, err
	}
	switch version.State {
	case VersionStateIsolated, VersionStateDerived, VersionStateInReview:
	default:
		return Notice{}, ErrVersionState
	}
	file := g.files[fileID]
	if file.notices == nil {
		file.notices = make(map[string]map[string]bool)
	}
	sent := file.notices[versionID]
	if sent == nil {
		sent = make(map[string]bool)
		file.notices[versionID] = sent
	}
	if sent[channel] {
		return Notice{}, ErrNoticeExists
	}
	sent[channel] = true
	version.NoticeCount++
	return Notice{FileID: fileID, VersionID: versionID, Channel: channel, Count: version.NoticeCount, SentAt: g.now}, nil
}

// Downloadable reports whether a version may currently be served.
func (g *FileVersionTakedownGuard) Downloadable(fileID, versionID string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	version, err := g.versionLocked(fileID, versionID)
	if err != nil {
		return false, err
	}
	return version.State == VersionStateVisible, nil
}

// CurrentVersion returns the newest visible version of a file.
func (g *FileVersionTakedownGuard) CurrentVersion(fileID string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	file, ok := g.files[fileID]
	if !ok {
		return "", ErrFileNotFound
	}
	current := ""
	for _, versionID := range file.order {
		version := file.versions[versionID]
		if version.State == VersionStateVisible {
			current = versionID
		}
	}
	if current == "" {
		return "", ErrNoVisibleVersion
	}
	return current, nil
}

// VersionState returns a copy of one version record.
func (g *FileVersionTakedownGuard) VersionState(fileID, versionID string) (FileVersion, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	version, err := g.versionLocked(fileID, versionID)
	if err != nil {
		return FileVersion{}, false
	}
	return *version, true
}

type versionSnapshot struct {
	Config TakedownConfig `json:"config"`
	Files  []fileSnapshot `json:"files"`
}

type fileSnapshot struct {
	FileID     string              `json:"file_id"`
	Seq        int                 `json:"seq"`
	Order      []string            `json:"order"`
	Versions   []FileVersion       `json:"versions"`
	Complaints []string            `json:"complaints"`
	Notices    map[string][]string `json:"notices"`
}

// Snapshot serialises files, versions, complaints and notice channels.
func (g *FileVersionTakedownGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	snap := versionSnapshot{Config: g.cfg}
	fileIDs := make([]string, 0, len(g.files))
	for fileID := range g.files {
		fileIDs = append(fileIDs, fileID)
	}
	sort.Strings(fileIDs)
	for _, fileID := range fileIDs {
		file := g.files[fileID]
		entry := fileSnapshot{FileID: fileID, Seq: file.seq, Order: append([]string(nil), file.order...)}
		for _, versionID := range file.order {
			entry.Versions = append(entry.Versions, *file.versions[versionID])
		}
		for complaintID := range file.complaints {
			entry.Complaints = append(entry.Complaints, complaintID)
		}
		sort.Strings(entry.Complaints)
		entry.Notices = make(map[string][]string, len(file.notices))
		for versionID, channels := range file.notices {
			list := make([]string, 0, len(channels))
			for channel := range channels {
				list = append(list, channel)
			}
			sort.Strings(list)
			entry.Notices[versionID] = list
		}
		snap.Files = append(snap.Files, entry)
	}
	return json.Marshal(snap)
}

// Restore replaces the guard content with a snapshot payload.
func (g *FileVersionTakedownGuard) Restore(data []byte) error {
	var snap versionSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Config.MaxVersionsPerFile <= 0 || snap.Config.MaxPendingReviews <= 0 {
		return ErrBadSnapshot
	}
	files := make(map[string]*fileRecord, len(snap.Files))
	for _, entry := range snap.Files {
		if strings.TrimSpace(entry.FileID) == "" {
			return ErrBadSnapshot
		}
		if _, dup := files[entry.FileID]; dup {
			return ErrBadSnapshot
		}
		file := &fileRecord{
			fileID:     entry.FileID,
			versions:   make(map[string]*FileVersion, len(entry.Versions)),
			complaints: make(map[string]bool, len(entry.Complaints)),
			notices:    make(map[string]map[string]bool, len(entry.Notices)),
			seq:        entry.Seq,
		}
		for i := range entry.Versions {
			version := entry.Versions[i]
			if version.FileID != entry.FileID || strings.TrimSpace(version.VersionID) == "" {
				return ErrBadSnapshot
			}
			if _, dup := file.versions[version.VersionID]; dup {
				return ErrBadSnapshot
			}
			switch version.State {
			case VersionStateVisible, VersionStateIsolated, VersionStateDerived, VersionStateInReview, VersionStateTakenDown:
			default:
				return ErrBadSnapshot
			}
			file.versions[version.VersionID] = &version
		}
		for _, versionID := range entry.Order {
			if _, ok := file.versions[versionID]; !ok {
				return ErrBadSnapshot
			}
			file.order = append(file.order, versionID)
		}
		if len(file.order) != len(file.versions) {
			return ErrBadSnapshot
		}
		for _, complaintID := range entry.Complaints {
			if strings.TrimSpace(complaintID) == "" {
				return ErrBadSnapshot
			}
			file.complaints[complaintID] = true
		}
		for versionID, channels := range entry.Notices {
			version, ok := file.versions[versionID]
			if !ok {
				return ErrBadSnapshot
			}
			sent := make(map[string]bool, len(channels))
			for _, channel := range channels {
				if strings.TrimSpace(channel) == "" {
					return ErrBadSnapshot
				}
				sent[channel] = true
			}
			file.notices[versionID] = sent
			if version.NoticeCount != len(channels) {
				return ErrBadSnapshot
			}
		}
		files[entry.FileID] = file
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snap.Config
	g.files = files
	return nil
}

func (g *FileVersionTakedownGuard) fileLocked(fileID string) *fileRecord {
	file, ok := g.files[fileID]
	if !ok {
		file = &fileRecord{
			fileID:     fileID,
			versions:   make(map[string]*FileVersion),
			complaints: make(map[string]bool),
			notices:    make(map[string]map[string]bool),
		}
		g.files[fileID] = file
	}
	return file
}

func (g *FileVersionTakedownGuard) versionLocked(fileID, versionID string) (*FileVersion, error) {
	file, ok := g.files[fileID]
	if !ok {
		return nil, ErrFileNotFound
	}
	version, ok := file.versions[versionID]
	if !ok {
		return nil, ErrVersionNotFound
	}
	return version, nil
}

func (g *FileVersionTakedownGuard) isolateLocked(version *FileVersion, reason, source string) {
	version.State = VersionStateIsolated
	version.Reason = reason
	version.IsolatedBy = source
	version.DecidedAt = g.now
}

func (g *FileVersionTakedownGuard) pendingReviewsLocked() int {
	pending := 0
	for _, file := range g.files {
		for _, version := range file.versions {
			if version.State == VersionStateInReview {
				pending++
			}
		}
	}
	return pending
}
