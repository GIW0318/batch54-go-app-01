package task

import (
	"errors"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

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

// FileDigestScanRegistry owns digest entries, shared scan tasks and tenant references.
type FileDigestScanRegistry struct {
	cfg ScanConfig
}

// NewFileDigestScanRegistry builds an empty registry with the given limits.
func NewFileDigestScanRegistry(cfg ScanConfig) *FileDigestScanRegistry {
	return &FileDigestScanRegistry{cfg: cfg}
}

// Config returns the limits the registry was built with.
func (r *FileDigestScanRegistry) Config() ScanConfig {
	return r.cfg
}

// SetNow moves the registry clock used for entry timestamps.
func (r *FileDigestScanRegistry) SetNow(now time.Time) {
}

// RegisterUpload registers one tenant upload and attaches its reference.
func (r *FileDigestScanRegistry) RegisterUpload(req UploadRequest) (DigestEntry, error) {
	return DigestEntry{}, errNotImplemented
}

// StartScan returns the single scan task for the digest at the current scanner version.
func (r *FileDigestScanRegistry) StartScan(digest string) (ScanTask, error) {
	return ScanTask{}, errNotImplemented
}

// ScanTaskFor returns the scan task of one digest at one scanner version.
func (r *FileDigestScanRegistry) ScanTaskFor(digest string, version int) (ScanTask, bool) {
	return ScanTask{}, false
}

// AdvanceScannerVersion moves the registry to the next scanner version.
func (r *FileDigestScanRegistry) AdvanceScannerVersion() (int, error) {
	return 0, errNotImplemented
}

// ReportVerdict records a scan conclusion for the digest at the given version.
func (r *FileDigestScanRegistry) ReportVerdict(digest string, version int, kind string) (DigestEntry, error) {
	return DigestEntry{}, errNotImplemented
}

// VerdictFor returns the admission verdict and the scanner version behind it.
func (r *FileDigestScanRegistry) VerdictFor(digest string) (DigestVerdict, error) {
	return DigestVerdict{}, errNotImplemented
}

// ReleaseUpload detaches one tenant reference from the digest entry.
func (r *FileDigestScanRegistry) ReleaseUpload(digest, tenantID string) (DigestEntry, error) {
	return DigestEntry{}, errNotImplemented
}

// QuarantineBytes returns the bytes occupied by unique referenced digests.
func (r *FileDigestScanRegistry) QuarantineBytes() int64 {
	return 0
}

// Evict removes a digest entry that has no remaining references.
func (r *FileDigestScanRegistry) Evict(digest string) error {
	return errNotImplemented
}

// EntryState returns a copy of the digest entry.
func (r *FileDigestScanRegistry) EntryState(digest string) (DigestEntry, bool) {
	return DigestEntry{}, false
}

// Refs returns the tenant references of one digest.
func (r *FileDigestScanRegistry) Refs(digest string) []UploadRef {
	return nil
}

// Snapshot serialises the registry for recovery.
func (r *FileDigestScanRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the registry content with a snapshot payload.
func (r *FileDigestScanRegistry) Restore(data []byte) error {
	return errNotImplemented
}
