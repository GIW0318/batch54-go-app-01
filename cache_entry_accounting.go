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
	ErrInvalidKey       = errors.New("invalid cache key")
	ErrInvalidSize      = errors.New("invalid entry size")
	ErrEntryTooLarge    = errors.New("entry exceeds single entry limit")
	ErrCapacityExceeded = errors.New("total occupancy limit exceeded")
	ErrEntryLimit       = errors.New("entry count limit exceeded")
	ErrWriteNotFound    = errors.New("entry identity not found")
	ErrStateConflict    = errors.New("entry state conflict")
	ErrBadSnapshot      = errors.New("malformed accounting snapshot")
)

// Entry lifecycle states.
const (
	EntryStateWriting  = "writing"
	EntryStateActive   = "active"
	EntryStateReleased = "released"
)

// Release reasons recorded on a released entry.
const (
	ReasonOverwritten = "overwritten"
	ReasonExpired     = "expired"
	ReasonDeleted     = "deleted"
	ReasonAborted     = "aborted"
)

// snapshotVersion is the on-disk snapshot format version.
const snapshotVersion = 1

// AccountingConfig carries the hard limits of the accounting table.
type AccountingConfig struct {
	MaxEntryBytes int64
	MaxTotalBytes int64
	MaxEntries    int
}

// EntryReservation is the receipt of a started write.
type EntryReservation struct {
	Key      string
	WriteSeq uint64
	Size     int64
}

// EntryRecord is one occupancy record addressed by key plus write sequence.
type EntryRecord struct {
	Key       string
	WriteSeq  uint64
	Size      int64
	State     string
	Reason    string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// UsageStats is the current occupancy summary.
type UsageStats struct {
	Entries  int
	Bytes    int64
	Reserved int64
	Releases int
}

// ReleaseResult reports one release attempt addressed by entry identity.
type ReleaseResult struct {
	Key             string
	WriteSeq        uint64
	Released        bool
	AlreadyReleased bool
	BytesBefore     int64
	BytesAfter      int64
}

// OverwriteResult reports the swap performed by one overwrite.
type OverwriteResult struct {
	Key              string
	NewWriteSeq      uint64
	ReleasedWriteSeq uint64
	BytesBefore      int64
	BytesAfter       int64
}

// entryIdentity addresses one record by its key and monotonic write sequence.
type entryIdentity struct {
	key      string
	writeSeq uint64
}

// snapshotPayload is the serialised accounting table.
type snapshotPayload struct {
	Version int              `json:"version"`
	NextSeq uint64           `json:"next_seq"`
	Records []snapshotRecord `json:"records"`
}

// snapshotRecord is the persisted form of one EntryRecord.
type snapshotRecord struct {
	Key       string    `json:"key"`
	WriteSeq  uint64    `json:"write_seq"`
	Size      int64     `json:"size"`
	State     string    `json:"state"`
	Reason    string    `json:"reason,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// CacheEntryAccounting tracks occupancy per entry identity.
type CacheEntryAccounting struct {
	mu      sync.Mutex
	cfg     AccountingConfig
	now     time.Time
	nextSeq uint64
	records []*EntryRecord

	byIdentity    map[entryIdentity]*EntryRecord
	activeEntries int
	activeBytes   int64
	reservedBytes int64
	writingCount  int
	releasedCount int
}

// NewCacheEntryAccounting builds an empty accounting table.
func NewCacheEntryAccounting(cfg AccountingConfig) *CacheEntryAccounting {
	if cfg.MaxEntryBytes == 0 {
		cfg.MaxEntryBytes = 1 << 20
	}
	if cfg.MaxTotalBytes == 0 {
		cfg.MaxTotalBytes = 1 << 30
	}
	if cfg.MaxEntries == 0 {
		cfg.MaxEntries = 1000000
	}
	return &CacheEntryAccounting{
		cfg:        cfg,
		byIdentity: make(map[entryIdentity]*EntryRecord),
	}
}

// Config returns the limits the accounting table was built with.
func (a *CacheEntryAccounting) Config() AccountingConfig {
	return a.cfg
}

// clockNow returns the clock used for record timestamps. The unexported now
// field exists for deterministic setups; production callers use wall time.
func (a *CacheEntryAccounting) clockNow() time.Time {
	if !a.now.IsZero() {
		return a.now
	}
	return time.Now()
}

// identity builds the map key for one record address.
func identity(key string, writeSeq uint64) entryIdentity {
	return entryIdentity{key: key, writeSeq: writeSeq}
}

// findLocked returns the record addressed by key and write sequence.
// The caller must hold a.mu.
func (a *CacheEntryAccounting) findLocked(key string, writeSeq uint64) *EntryRecord {
	return a.byIdentity[identity(key, writeSeq)]
}

// currentActiveLocked returns the newest active record for key (the entry an
// overwrite swaps out). The caller must hold a.mu.
func (a *CacheEntryAccounting) currentActiveLocked(key string) *EntryRecord {
	var current *EntryRecord
	for _, rec := range a.records {
		if rec.Key != key || rec.State != EntryStateActive {
			continue
		}
		if current == nil || rec.WriteSeq > current.WriteSeq {
			current = rec
		}
	}
	return current
}

// sortedCopiesLocked returns value copies of the records ordered by key and
// then write sequence. The caller must hold a.mu.
func (a *CacheEntryAccounting) sortedCopiesLocked(predicate func(*EntryRecord) bool) []EntryRecord {
	out := make([]EntryRecord, 0, len(a.records))
	for _, rec := range a.records {
		if predicate == nil || predicate(rec) {
			out = append(out, *rec)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Key != out[j].Key {
			return out[i].Key < out[j].Key
		}
		return out[i].WriteSeq < out[j].WriteSeq
	})
	return out
}

// Usage returns the current occupancy summary.
func (a *CacheEntryAccounting) Usage() UsageStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return UsageStats{
		Entries:  a.activeEntries,
		Bytes:    a.activeBytes,
		Reserved: a.reservedBytes,
		Releases: a.releasedCount,
	}
}

// BeginWrite reserves capacity for one entry write.
func (a *CacheEntryAccounting) BeginWrite(key string, size int64) (EntryReservation, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if strings.TrimSpace(key) == "" {
		return EntryReservation{}, ErrInvalidKey
	}
	if size <= 0 {
		return EntryReservation{}, ErrInvalidSize
	}
	if size > a.cfg.MaxEntryBytes {
		return EntryReservation{}, ErrEntryTooLarge
	}
	if a.activeBytes+a.reservedBytes+size > a.cfg.MaxTotalBytes {
		return EntryReservation{}, ErrCapacityExceeded
	}
	if a.activeEntries+a.writingCount >= a.cfg.MaxEntries {
		return EntryReservation{}, ErrEntryLimit
	}

	writeSeq := a.nextSeq + 1
	a.nextSeq = writeSeq

	now := a.clockNow()
	rec := &EntryRecord{
		Key:       key,
		WriteSeq:  writeSeq,
		Size:      size,
		State:     EntryStateWriting,
		CreatedAt: now,
		UpdatedAt: now,
	}
	a.records = append(a.records, rec)
	a.byIdentity[identity(key, writeSeq)] = rec
	a.reservedBytes += size
	a.writingCount++

	return EntryReservation{Key: key, WriteSeq: writeSeq, Size: size}, nil
}

// CommitWrite turns a reserved write into an active occupancy.
func (a *CacheEntryAccounting) CommitWrite(key string, writeSeq uint64) (EntryRecord, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec := a.findLocked(key, writeSeq)
	if rec == nil {
		return EntryRecord{}, ErrWriteNotFound
	}
	if rec.State != EntryStateWriting {
		return EntryRecord{}, ErrStateConflict
	}

	rec.State = EntryStateActive
	rec.UpdatedAt = a.clockNow()
	a.reservedBytes -= rec.Size
	a.writingCount--
	a.activeEntries++
	a.activeBytes += rec.Size

	return *rec, nil
}

// AbortWrite drops a reserved write and returns its bytes.
func (a *CacheEntryAccounting) AbortWrite(key string, writeSeq uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec := a.findLocked(key, writeSeq)
	if rec == nil {
		return ErrWriteNotFound
	}
	if rec.State != EntryStateWriting {
		return ErrStateConflict
	}

	rec.State = EntryStateReleased
	rec.Reason = ReasonAborted
	rec.UpdatedAt = a.clockNow()
	a.reservedBytes -= rec.Size
	a.writingCount--
	a.releasedCount++
	return nil
}

// Overwrite registers a new entry and releases the previous one.
func (a *CacheEntryAccounting) Overwrite(key string, size int64) (OverwriteResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if strings.TrimSpace(key) == "" {
		return OverwriteResult{}, ErrInvalidKey
	}
	if size <= 0 {
		return OverwriteResult{}, ErrInvalidSize
	}
	if size > a.cfg.MaxEntryBytes {
		return OverwriteResult{}, ErrEntryTooLarge
	}

	old := a.currentActiveLocked(key)
	if old == nil {
		return OverwriteResult{}, ErrWriteNotFound
	}
	if a.activeBytes+a.reservedBytes-old.Size+size > a.cfg.MaxTotalBytes {
		return OverwriteResult{}, ErrCapacityExceeded
	}

	bytesBefore := a.activeBytes
	now := a.clockNow()

	// Register the new identity first. The whole swap stays inside this
	// critical section, so no concurrent release can observe a half swap.
	newSeq := a.nextSeq + 1
	a.nextSeq = newSeq
	newRec := &EntryRecord{
		Key:       key,
		WriteSeq:  newSeq,
		Size:      size,
		State:     EntryStateActive,
		CreatedAt: now,
		UpdatedAt: now,
	}
	a.records = append(a.records, newRec)
	a.byIdentity[identity(key, newSeq)] = newRec
	a.activeEntries++
	a.activeBytes += size

	// Release the old identity exactly once and book the delta.
	old.State = EntryStateReleased
	old.Reason = ReasonOverwritten
	old.UpdatedAt = now
	a.activeEntries--
	a.activeBytes -= old.Size
	a.releasedCount++

	return OverwriteResult{
		Key:              key,
		NewWriteSeq:      newSeq,
		ReleasedWriteSeq: old.WriteSeq,
		BytesBefore:      bytesBefore,
		BytesAfter:       a.activeBytes,
	}, nil
}

// Expire releases an entry because its lifetime ended.
func (a *CacheEntryAccounting) Expire(key string, writeSeq uint64) (ReleaseResult, error) {
	return a.releaseIdentity(key, writeSeq, ReasonExpired)
}

// Delete releases an entry because it was deleted explicitly.
func (a *CacheEntryAccounting) Delete(key string, writeSeq uint64) (ReleaseResult, error) {
	return a.releaseIdentity(key, writeSeq, ReasonDeleted)
}

// releaseIdentity is the shared identity-based release path for expire and
// delete. A released identity is reported as already released and never
// deducted twice.
func (a *CacheEntryAccounting) releaseIdentity(key string, writeSeq uint64, reason string) (ReleaseResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	result := ReleaseResult{Key: key, WriteSeq: writeSeq}
	rec := a.findLocked(key, writeSeq)
	if rec == nil {
		return result, ErrWriteNotFound
	}

	result.BytesBefore = a.activeBytes
	if rec.State == EntryStateReleased {
		result.Released = false
		result.AlreadyReleased = true
		result.BytesAfter = a.activeBytes
		return result, nil
	}

	switch rec.State {
	case EntryStateActive:
		a.activeEntries--
		a.activeBytes -= rec.Size
	case EntryStateWriting:
		// A reserved but uncommitted identity holds reserved bytes, not
		// active bytes; release it from the reservation ledger.
		a.writingCount--
		a.reservedBytes -= rec.Size
	}

	rec.State = EntryStateReleased
	rec.Reason = reason
	rec.UpdatedAt = a.clockNow()
	a.releasedCount++

	result.Released = true
	result.AlreadyReleased = false
	result.BytesAfter = a.activeBytes
	return result, nil
}

// EntryState returns one record addressed by key and write sequence.
func (a *CacheEntryAccounting) EntryState(key string, writeSeq uint64) (EntryRecord, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec := a.findLocked(key, writeSeq)
	if rec == nil {
		return EntryRecord{}, false
	}
	return *rec, true
}

// Records lists every record ordered by key and write sequence.
func (a *CacheEntryAccounting) Records() []EntryRecord {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sortedCopiesLocked(nil)
}

// Leaks lists writes that were reserved but never committed or aborted.
func (a *CacheEntryAccounting) Leaks() []EntryRecord {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sortedCopiesLocked(func(rec *EntryRecord) bool {
		return rec.State == EntryStateWriting
	})
}

// ScanUncommitted clears writes left behind by a previous process.
func (a *CacheEntryAccounting) ScanUncommitted() int {
	a.mu.Lock()
	defer a.mu.Unlock()

	cleared := 0
	now := a.clockNow()
	for _, rec := range a.records {
		if rec.State != EntryStateWriting {
			continue
		}
		rec.State = EntryStateReleased
		rec.Reason = ReasonAborted
		rec.UpdatedAt = now
		a.reservedBytes -= rec.Size
		a.writingCount--
		a.releasedCount++
		cleared++
	}
	return cleared
}

// Snapshot serialises the accounting table for recovery.
func (a *CacheEntryAccounting) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	payload := snapshotPayload{
		Version: snapshotVersion,
		NextSeq: a.nextSeq,
		Records: make([]snapshotRecord, 0, len(a.records)),
	}
	for _, rec := range a.records {
		payload.Records = append(payload.Records, snapshotRecord{
			Key:       rec.Key,
			WriteSeq:  rec.WriteSeq,
			Size:      rec.Size,
			State:     rec.State,
			Reason:    rec.Reason,
			CreatedAt: rec.CreatedAt,
			UpdatedAt: rec.UpdatedAt,
		})
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode accounting snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the accounting table with a snapshot payload. The payload
// is fully decoded and validated before any live state is touched, so a
// corrupt snapshot leaves the existing table unchanged.
func (a *CacheEntryAccounting) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	payload, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	records := make([]*EntryRecord, 0, len(payload.Records))
	index := make(map[entryIdentity]*EntryRecord, len(payload.Records))
	var activeEntries int
	var activeBytes int64
	var reservedBytes int64
	var writingCount int
	var releasedCount int

	for _, item := range payload.Records {
		rec := &EntryRecord{
			Key:       item.Key,
			WriteSeq:  item.WriteSeq,
			Size:      item.Size,
			State:     item.State,
			Reason:    item.Reason,
			CreatedAt: item.CreatedAt,
			UpdatedAt: item.UpdatedAt,
		}
		id := identity(rec.Key, rec.WriteSeq)
		if _, exists := index[id]; exists {
			return fmt.Errorf("%w: duplicate record identity", ErrBadSnapshot)
		}
		index[id] = rec
		records = append(records, rec)

		switch rec.State {
		case EntryStateActive:
			activeEntries++
			activeBytes += rec.Size
		case EntryStateWriting:
			writingCount++
			reservedBytes += rec.Size
		case EntryStateReleased:
			releasedCount++
		}
	}

	nextSeq := payload.NextSeq
	for _, rec := range records {
		if rec.WriteSeq > nextSeq {
			nextSeq = rec.WriteSeq
		}
	}

	a.records = records
	a.byIdentity = index
	a.nextSeq = nextSeq
	a.activeEntries = activeEntries
	a.activeBytes = activeBytes
	a.reservedBytes = reservedBytes
	a.writingCount = writingCount
	a.releasedCount = releasedCount
	return nil
}

// decodeSnapshot parses and validates a snapshot payload.
func decodeSnapshot(data []byte) (snapshotPayload, error) {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return snapshotPayload{}, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if payload.Version != snapshotVersion {
		return snapshotPayload{}, fmt.Errorf("%w: unsupported snapshot version %d", ErrBadSnapshot, payload.Version)
	}

	seen := make(map[entryIdentity]struct{}, len(payload.Records))
	for _, rec := range payload.Records {
		if strings.TrimSpace(rec.Key) == "" {
			return snapshotPayload{}, fmt.Errorf("%w: empty record key", ErrBadSnapshot)
		}
		if rec.WriteSeq == 0 {
			return snapshotPayload{}, fmt.Errorf("%w: zero write sequence", ErrBadSnapshot)
		}
		if rec.Size <= 0 {
			return snapshotPayload{}, fmt.Errorf("%w: invalid record size", ErrBadSnapshot)
		}
		switch rec.State {
		case EntryStateWriting, EntryStateActive, EntryStateReleased:
		default:
			return snapshotPayload{}, fmt.Errorf("%w: unknown record state %q", ErrBadSnapshot, rec.State)
		}
		if rec.State == EntryStateReleased {
			switch rec.Reason {
			case ReasonOverwritten, ReasonExpired, ReasonDeleted, ReasonAborted:
			default:
				return snapshotPayload{}, fmt.Errorf("%w: unknown release reason %q", ErrBadSnapshot, rec.Reason)
			}
		}

		id := identity(rec.Key, rec.WriteSeq)
		if _, ok := seen[id]; ok {
			return snapshotPayload{}, fmt.Errorf("%w: duplicate record identity", ErrBadSnapshot)
		}
		seen[id] = struct{}{}
	}
	return payload, nil
}
