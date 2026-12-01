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
	ErrInvalidUpload    = errors.New("invalid upload request")
	ErrDigestNotFound   = errors.New("digest entry not found")
	ErrDigestInUse      = errors.New("digest still has upload references")
	ErrDigestInfected   = errors.New("digest is infected")
	ErrVersionMismatch  = errors.New("scanner version mismatch")
	ErrScanTaskNotFound = errors.New("scan task not found")
	ErrRefNotFound      = errors.New("upload reference not found")
	ErrBadSnapshot      = errors.New("malformed registry snapshot")
)

// Digest entry states.
const (
	DigestStateUnscanned = "unscanned"
	DigestStateScanning  = "scanning"
	DigestStateClean     = "clean"
	DigestStateInfected  = "infected"
	DigestStateStale     = "stale"
	DigestStateEvictable = "evictable"
)

// Scan task states.
const (
	ScanTaskPending = "pending"
	ScanTaskRunning = "running"
	ScanTaskDone    = "done"
)

// Risk levels derived from declared types.
const (
	RiskLow  = "low"
	RiskHigh = "high"
)

// Verdict kinds.
const (
	VerdictClean    = "clean"
	VerdictInfected = "infected"
)

const (
	snapshotMagic   = "gsb/batch54-go-app-file-01:file-digest-scan-registry"
	snapshotFormat  = 1
	highRiskKeyword = "exec"
)

var highRiskTypeExact = map[string]struct{}{
	"executable":  {},
	"exec":        {},
	"exe":         {},
	"binary":      {},
	"bin":         {},
	"script":      {},
	"shell":       {},
	"bash":        {},
	"sh":          {},
	"bat":         {},
	"cmd":         {},
	"powershell":  {},
	"ps1":         {},
	"application": {},
	"app":         {},
	"installer":   {},
	"msi":         {},
	"dmg":         {},
	"pkg":         {},
	"deb":         {},
	"rpm":         {},
	"apk":         {},
	"jar":         {},
	"elf":         {},
	"mach-o":      {},
}

var highRiskSuffixes = []string{
	".exe", ".exec", ".bin", ".sh", ".bash", ".bat", ".cmd", ".ps1",
	".msi", ".dmg", ".pkg", ".deb", ".rpm", ".apk", ".jar", ".elf",
}

// ScanConfig carries the registry limits.
type ScanConfig struct {
	MaxQuarantineBytes int64
	ScannerVersion     int
}

// UploadRequest is one tenant upload of a content digest.
type UploadRequest struct {
	Digest       string
	TenantID     string
	DeclaredType string
	SizeBytes    int64
}

// UploadRef is one tenant reference attached to a digest entry.
type UploadRef struct {
	Digest       string
	TenantID     string
	DeclaredType string
}

// DigestEntry is the shared record for one content digest.
type DigestEntry struct {
	Digest         string
	State          string
	Risk           string
	Verdict        string
	VerdictVersion int
	SizeBytes      int64
	RefCount       int
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// ScanTask is the single scan job for one digest at one scanner version.
type ScanTask struct {
	TaskID      string
	Digest      string
	Version     int
	State       string
	RequestedAt time.Time
}

// DigestVerdict is the answer to a download admission question.
type DigestVerdict struct {
	Digest  string
	State   string
	Verdict string
	Version int
	Risk    string
	Reason  string
}

// digestRecord is the mutable state behind one unique content digest.
type digestRecord struct {
	entry DigestEntry
	refs  map[string]UploadRef // tenant ID -> reference (one per tenant)
	tasks map[int]*ScanTask    // scanner version -> merged scan task
}

type snapshotEnvelope struct {
	Magic          string       `json:"magic"`
	Format         int          `json:"format"`
	ScannerVersion int          `json:"scanner_version"`
	TaskSeq        int64        `json:"task_seq"`
	Records        []snapRecord `json:"records"`
}

type snapRecord struct {
	Entry DigestEntry `json:"entry"`
	Refs  []UploadRef `json:"refs"`
	Tasks []ScanTask  `json:"tasks"`
}

type parsedSnapshot struct {
	scannerVersion int
	taskSeq        int64
	records        map[string]*digestRecord
}

// FileDigestScanRegistry owns digest entries, shared scan tasks and tenant references.
type FileDigestScanRegistry struct {
	mu             sync.Mutex
	cfg            ScanConfig
	now            time.Time
	clockSet       bool
	scannerVersion int
	taskSeq        int64
	quarantine     int64
	records        map[string]*digestRecord
}

// NewFileDigestScanRegistry builds an empty registry with the given limits.
func NewFileDigestScanRegistry(cfg ScanConfig) *FileDigestScanRegistry {
	if cfg.ScannerVersion <= 0 {
		cfg.ScannerVersion = 1
	}
	return &FileDigestScanRegistry{
		cfg:            cfg,
		scannerVersion: cfg.ScannerVersion,
		records:        make(map[string]*digestRecord),
	}
}

// Config returns the limits the registry was built with.
func (r *FileDigestScanRegistry) Config() ScanConfig {
	return r.cfg
}

// SetNow moves the registry clock used for entry timestamps.
func (r *FileDigestScanRegistry) SetNow(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = now
	r.clockSet = true
}

func (r *FileDigestScanRegistry) clockLocked() time.Time {
	if r.clockSet {
		return r.now
	}
	return time.Now()
}

// riskForDeclaredType maps a declared content category to its risk tier.
// Executable / script / installer categories are high risk; everything else
// is treated as low risk.
func riskForDeclaredType(declaredType string) string {
	normalized := strings.ToLower(strings.TrimSpace(declaredType))
	if _, ok := highRiskTypeExact[normalized]; ok {
		return RiskHigh
	}
	for _, suffix := range highRiskSuffixes {
		if strings.HasSuffix(normalized, suffix) {
			return RiskHigh
		}
	}
	if strings.Contains(normalized, highRiskKeyword) {
		return RiskHigh
	}
	return RiskLow
}

// strictestRisk returns the strictest risk tier across all tenant declarations.
func strictestRisk(refs map[string]UploadRef) string {
	for _, ref := range refs {
		if riskForDeclaredType(ref.DeclaredType) == RiskHigh {
			return RiskHigh
		}
	}
	return RiskLow
}

// reconcileLocked recomputes the derived ref count and lifecycle state of a
// record from its references, scan tasks and verdict policy. The caller holds
// r.mu; reference changes, task merge, verdict landing and capacity return all
// happen inside that same critical section.
func (r *FileDigestScanRegistry) reconcileLocked(rec *digestRecord) {
	entry := &rec.entry
	entry.RefCount = len(rec.refs)

	if entry.RefCount == 0 {
		entry.State = DigestStateEvictable
		return
	}

	if current := rec.tasks[r.scannerVersion]; current != nil && current.State != ScanTaskDone {
		entry.State = DigestStateScanning
		return
	}

	switch entry.Verdict {
	case VerdictInfected:
		entry.State = DigestStateInfected
	case VerdictClean:
		if entry.Risk == RiskHigh && entry.VerdictVersion < r.scannerVersion {
			entry.State = DigestStateStale
		} else {
			entry.State = DigestStateClean
		}
	default:
		entry.State = DigestStateUnscanned
	}
}

// RegisterUpload registers one tenant upload and attaches its reference.
// The digest owns one shared entry and one unique byte accounting slot;
// repeated uploads only add tenant references.
func (r *FileDigestScanRegistry) RegisterUpload(req UploadRequest) (DigestEntry, error) {
	if req.Digest == "" || req.TenantID == "" || req.DeclaredType == "" || req.SizeBytes < 0 {
		return DigestEntry{}, ErrInvalidUpload
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	now := r.clockLocked()
	rec := r.records[req.Digest]
	if rec == nil {
		rec = &digestRecord{
			entry: DigestEntry{
				Digest:    req.Digest,
				State:     DigestStateUnscanned,
				Risk:      riskForDeclaredType(req.DeclaredType),
				SizeBytes: req.SizeBytes,
				CreatedAt: now,
				UpdatedAt: now,
			},
			refs:  make(map[string]UploadRef),
			tasks: make(map[int]*ScanTask),
		}
		r.records[req.Digest] = rec
	} else if rec.entry.Verdict == VerdictInfected || rec.entry.State == DigestStateInfected {
		return DigestEntry{}, ErrDigestInfected
	}

	// The first reference for a digest occupies unique quarantine capacity.
	// A digest whose last reference was released had its capacity returned and
	// re-occupies it when a new reference is attached before eviction.
	if len(rec.refs) == 0 {
		r.quarantine += rec.entry.SizeBytes
	}

	rec.refs[req.TenantID] = UploadRef{
		Digest:       req.Digest,
		TenantID:     req.TenantID,
		DeclaredType: req.DeclaredType,
	}
	rec.entry.Risk = strictestRisk(rec.refs)
	rec.entry.UpdatedAt = now
	r.reconcileLocked(rec)

	return rec.entry, nil
}

// StartScan returns the single scan task for the digest at the current scanner
// version. Repeated calls for the same digest and version merge into one task.
func (r *FileDigestScanRegistry) StartScan(digest string) (ScanTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec := r.records[digest]
	if rec == nil {
		return ScanTask{}, ErrDigestNotFound
	}
	if rec.entry.Verdict == VerdictInfected || rec.entry.State == DigestStateInfected {
		return ScanTask{}, ErrDigestInfected
	}

	version := r.scannerVersion
	if task, ok := rec.tasks[version]; ok && task != nil {
		return *task, nil
	}

	r.taskSeq++
	task := &ScanTask{
		TaskID:      fmt.Sprintf("scan-task-%d", r.taskSeq),
		Digest:      digest,
		Version:     version,
		State:       ScanTaskRunning,
		RequestedAt: r.clockLocked(),
	}
	rec.tasks[version] = task
	r.reconcileLocked(rec)

	return *task, nil
}

// ScanTaskFor returns the scan task of one digest at one scanner version.
func (r *FileDigestScanRegistry) ScanTaskFor(digest string, version int) (ScanTask, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec := r.records[digest]
	if rec == nil {
		return ScanTask{}, false
	}
	task, ok := rec.tasks[version]
	if !ok || task == nil {
		return ScanTask{}, false
	}
	return *task, true
}

// AdvanceScannerVersion moves the registry to the next scanner version.
// High-risk clean verdicts produced by an older version become stale and must
// be rescanned; low-risk verdicts remain usable but keep their version.
func (r *FileDigestScanRegistry) AdvanceScannerVersion() (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.scannerVersion++
	for _, rec := range r.records {
		r.reconcileLocked(rec)
	}
	return r.scannerVersion, nil
}

// ReportVerdict records a scan conclusion for the digest at the given version.
func (r *FileDigestScanRegistry) ReportVerdict(digest string, version int, kind string) (DigestEntry, error) {
	if kind != VerdictClean && kind != VerdictInfected {
		return DigestEntry{}, ErrInvalidUpload
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	rec := r.records[digest]
	if rec == nil {
		return DigestEntry{}, ErrDigestNotFound
	}
	if version != r.scannerVersion {
		return DigestEntry{}, ErrVersionMismatch
	}
	task := rec.tasks[version]
	if task == nil {
		return DigestEntry{}, ErrScanTaskNotFound
	}

	task.State = ScanTaskDone
	rec.entry.Verdict = kind
	rec.entry.VerdictVersion = version
	rec.entry.Risk = strictestRisk(rec.refs)
	rec.entry.UpdatedAt = r.clockLocked()
	r.reconcileLocked(rec)

	return rec.entry, nil
}

// VerdictFor returns the admission verdict and the scanner version behind it.
// A stale high-risk verdict keeps its old conclusion/version for traceability
// but its state signals that a rescan is required.
func (r *FileDigestScanRegistry) VerdictFor(digest string) (DigestVerdict, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec := r.records[digest]
	if rec == nil {
		return DigestVerdict{}, ErrDigestNotFound
	}

	entry := rec.entry
	verdict := DigestVerdict{
		Digest:  entry.Digest,
		State:   entry.State,
		Verdict: entry.Verdict,
		Version: entry.VerdictVersion,
		Risk:    entry.Risk,
	}
	if entry.State == DigestStateStale {
		verdict.Reason = fmt.Sprintf(
			"high-risk verdict from scanner v%d is not valid at scanner v%d; rescan required",
			entry.VerdictVersion, r.scannerVersion,
		)
	}
	return verdict, nil
}

// ReleaseUpload detaches one tenant reference from the digest entry. When the
// last reference goes away the digest becomes evictable and its unique bytes
// are returned to quarantine capacity.
func (r *FileDigestScanRegistry) ReleaseUpload(digest, tenantID string) (DigestEntry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec := r.records[digest]
	if rec == nil {
		return DigestEntry{}, ErrDigestNotFound
	}
	if _, ok := rec.refs[tenantID]; !ok {
		return DigestEntry{}, ErrRefNotFound
	}

	delete(rec.refs, tenantID)
	rec.entry.UpdatedAt = r.clockLocked()
	if len(rec.refs) == 0 {
		r.quarantine -= rec.entry.SizeBytes
	}
	r.reconcileLocked(rec)

	return rec.entry, nil
}

// QuarantineBytes returns the bytes occupied by unique referenced digests.
func (r *FileDigestScanRegistry) QuarantineBytes() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.quarantine
}

// Evict removes a digest entry that has no remaining references.
func (r *FileDigestScanRegistry) Evict(digest string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec := r.records[digest]
	if rec == nil {
		return ErrDigestNotFound
	}
	if len(rec.refs) > 0 {
		return ErrDigestInUse
	}
	delete(r.records, digest)
	return nil
}

// EntryState returns a copy of the digest entry.
func (r *FileDigestScanRegistry) EntryState(digest string) (DigestEntry, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec := r.records[digest]
	if rec == nil {
		return DigestEntry{}, false
	}
	return rec.entry, true
}

// Refs returns the tenant references of one digest, ordered by tenant ID.
func (r *FileDigestScanRegistry) Refs(digest string) []UploadRef {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec := r.records[digest]
	if rec == nil || len(rec.refs) == 0 {
		return nil
	}
	refs := make([]UploadRef, 0, len(rec.refs))
	for _, ref := range rec.refs {
		refs = append(refs, ref)
	}
	sort.Slice(refs, func(i, j int) bool {
		return refs[i].TenantID < refs[j].TenantID
	})
	return refs
}

// Snapshot serialises the registry for recovery.
func (r *FileDigestScanRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	envelope := snapshotEnvelope{
		Magic:          snapshotMagic,
		Format:         snapshotFormat,
		ScannerVersion: r.scannerVersion,
		TaskSeq:        r.taskSeq,
		Records:        make([]snapRecord, 0, len(r.records)),
	}

	for _, rec := range r.records {
		record := snapRecord{
			Entry: rec.entry,
			Refs:  make([]UploadRef, 0, len(rec.refs)),
			Tasks: make([]ScanTask, 0, len(rec.tasks)),
		}
		for _, ref := range rec.refs {
			record.Refs = append(record.Refs, ref)
		}
		for _, task := range rec.tasks {
			record.Tasks = append(record.Tasks, *task)
		}
		sort.Slice(record.Refs, func(i, j int) bool {
			return record.Refs[i].TenantID < record.Refs[j].TenantID
		})
		sort.Slice(record.Tasks, func(i, j int) bool {
			return record.Tasks[i].Version < record.Tasks[j].Version
		})
		envelope.Records = append(envelope.Records, record)
	}
	sort.Slice(envelope.Records, func(i, j int) bool {
		return envelope.Records[i].Entry.Digest < envelope.Records[j].Entry.Digest
	})

	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("encode registry snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the registry content with a validated snapshot payload.
// The payload is fully decoded and validated before the live state is touched,
// so a corrupt snapshot leaves the existing registry unchanged.
func (r *FileDigestScanRegistry) Restore(data []byte) error {
	parsed, err := parseSnapshot(data)
	if err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.records = parsed.records
	r.scannerVersion = parsed.scannerVersion
	r.taskSeq = parsed.taskSeq
	r.quarantine = 0
	for _, rec := range r.records {
		if len(rec.refs) > 0 {
			r.quarantine += rec.entry.SizeBytes
		}
	}
	return nil
}

// parseSnapshot decodes and validates a snapshot envelope into fresh records.
func parseSnapshot(data []byte) (*parsedSnapshot, error) {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Format != snapshotFormat || envelope.ScannerVersion < 1 {
		return nil, ErrBadSnapshot
	}

	parsed := &parsedSnapshot{
		scannerVersion: envelope.ScannerVersion,
		taskSeq:        envelope.TaskSeq,
		records:        make(map[string]*digestRecord),
	}

	for _, record := range envelope.Records {
		entry := record.Entry
		if entry.Digest == "" || entry.SizeBytes < 0 {
			return nil, ErrBadSnapshot
		}
		if _, exists := parsed.records[entry.Digest]; exists {
			return nil, ErrBadSnapshot
		}
		if entry.RefCount != len(record.Refs) {
			return nil, ErrBadSnapshot
		}

		rec := &digestRecord{
			entry: entry,
			refs:  make(map[string]UploadRef, len(record.Refs)),
			tasks: make(map[int]*ScanTask, len(record.Tasks)),
		}

		for _, ref := range record.Refs {
			if ref.Digest != entry.Digest || ref.TenantID == "" {
				return nil, ErrBadSnapshot
			}
			if _, exists := rec.refs[ref.TenantID]; exists {
				return nil, ErrBadSnapshot
			}
			rec.refs[ref.TenantID] = ref
		}

		for i := range record.Tasks {
			task := record.Tasks[i]
			if task.Digest != entry.Digest || task.Version < 1 || task.TaskID == "" {
				return nil, ErrBadSnapshot
			}
			if _, exists := rec.tasks[task.Version]; exists {
				return nil, ErrBadSnapshot
			}
			taskCopy := task
			rec.tasks[task.Version] = &taskCopy
		}

		parsed.records[entry.Digest] = rec
	}

	return parsed, nil
}
