package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidKey           = errors.New("invalid change key")
	ErrInvalidVersion       = errors.New("invalid key version")
	ErrInvalidEntry         = errors.New("invalid key entry")
	ErrStaleVersion         = errors.New("key version is not increasing")
	ErrSegmentLimit         = errors.New("segment entry limit reached")
	ErrNothingToSeal        = errors.New("no change to seal")
	ErrSegmentNotFound      = errors.New("export segment not found")
	ErrInvalidSegmentList   = errors.New("empty segment list")
	ErrInvalidConsumer      = errors.New("invalid consumer")
	ErrFullBaselineRequired = errors.New("full baseline required")
	ErrKeyNotFound          = errors.New("key not found")
	ErrBadSnapshot          = errors.New("malformed key version snapshot")
)

const (
	maxSegmentKeyLimit          = 5000
	tombstoneRetentionHardLimit = 7 * 24 * time.Hour
)

// FeedConfig carries the segment size and tombstone retention limits.
type FeedConfig struct {
	MaxSegmentEntries  int
	TombstoneRetention time.Duration
}

// KeyEntry is one keyed change, including deletion tombstones.
type KeyEntry struct {
	Key       string    `json:"key"`
	Version   uint64    `json:"version"`
	Value     []byte    `json:"value"`
	Deleted   bool      `json:"deleted"`
	ChangedAt time.Time `json:"changed_at"`
}

// ExportSegment is an immutable slice of the change log.
type ExportSegment struct {
	ID         string
	FromSeq    uint64
	ToSeq      uint64
	EntryCount int
	Entries    []KeyEntry
	Payload    []byte
}

// ConsumerView is the merged per-key view of one consumer.
type ConsumerView struct {
	ConsumerID    string
	Entries       map[string]KeyEntry
	NeedsBaseline bool
}

type seqRange struct {
	from uint64
	to   uint64
}

type consumerRecord struct {
	entries map[string]KeyEntry
	covered []seqRange
}

type segmentPayload struct {
	FromSeq uint64     `json:"from_seq"`
	ToSeq   uint64     `json:"to_seq"`
	Entries []KeyEntry `json:"entries"`
}

type consumerRangeSnapshot struct {
	From uint64 `json:"from"`
	To   uint64 `json:"to"`
}

type consumerSnapshot struct {
	ConsumerID string                  `json:"consumer_id"`
	Entries    []KeyEntry              `json:"entries"`
	Covered    []consumerRangeSnapshot `json:"covered"`
}

type segmentSnapshot struct {
	ID         string     `json:"id"`
	FromSeq    uint64     `json:"from_seq"`
	ToSeq      uint64     `json:"to_seq"`
	EntryCount int        `json:"entry_count"`
	Entries    []KeyEntry `json:"entries"`
	Payload    []byte     `json:"payload"`
}

type feedSnapshot struct {
	Entries      []KeyEntry         `json:"entries"`
	Segments     []segmentSnapshot  `json:"segments"`
	SegmentOrder []string           `json:"segment_order"`
	Consumers    []consumerSnapshot `json:"consumers"`
	Seq          uint64             `json:"seq"`
	SegmentSeq   int                `json:"segment_seq"`
	Versions     map[string]uint64  `json:"versions"`
	Compacted    map[string]bool    `json:"compacted"`
	Now          time.Time          `json:"now"`
	OpenEntries  []KeyEntry         `json:"open_entries,omitempty"`
	OpenFromSeq  uint64             `json:"open_from_seq,omitempty"`
}

// ImportExportKeyVersionFeed owns keyed changes, immutable segments and
// per-consumer merged views.
type ImportExportKeyVersionFeed struct {
	mu           sync.Mutex
	cfg          FeedConfig
	now          time.Time
	entries      map[string]KeyEntry
	versions     map[string]uint64
	segments     map[string]*ExportSegment
	segmentOrder []string
	consumers    map[string]*consumerRecord
	compacted    map[string]bool
	open         map[string]KeyEntry
	openFromSeq  uint64
	seq          uint64
	segmentSeq   int
}

// NewImportExportKeyVersionFeed builds an empty feed with the given limits.
func NewImportExportKeyVersionFeed(cfg FeedConfig) *ImportExportKeyVersionFeed {
	if cfg.MaxSegmentEntries <= 0 {
		cfg.MaxSegmentEntries = 5000
	}
	if cfg.MaxSegmentEntries > maxSegmentKeyLimit {
		cfg.MaxSegmentEntries = maxSegmentKeyLimit
	}
	if cfg.TombstoneRetention <= 0 {
		cfg.TombstoneRetention = 7 * 24 * time.Hour
	}
	if cfg.TombstoneRetention > tombstoneRetentionHardLimit {
		cfg.TombstoneRetention = tombstoneRetentionHardLimit
	}
	return &ImportExportKeyVersionFeed{
		cfg:       cfg,
		entries:   make(map[string]KeyEntry),
		versions:  make(map[string]uint64),
		segments:  make(map[string]*ExportSegment),
		consumers: make(map[string]*consumerRecord),
		compacted: make(map[string]bool),
		open:      make(map[string]KeyEntry),
	}
}

// Config returns the segment size and tombstone retention limits.
func (f *ImportExportKeyVersionFeed) Config() FeedConfig {
	return f.cfg
}

// SetNow pins the feed clock used for change timestamps and retention.
func (f *ImportExportKeyVersionFeed) SetNow(now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = now
}

// RegisterChange records one live value or deletion tombstone for a key.
func (f *ImportExportKeyVersionFeed) RegisterChange(key string, version uint64, value []byte, deleted bool) (KeyEntry, error) {
	if !nonBlankKey(key) {
		return KeyEntry{}, ErrInvalidKey
	}
	if version == 0 {
		return KeyEntry{}, ErrInvalidVersion
	}
	if deleted && len(value) > 0 {
		return KeyEntry{}, ErrInvalidEntry
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if watermark, exists := f.versions[key]; exists && version <= watermark {
		return KeyEntry{}, ErrStaleVersion
	}
	if _, pending := f.open[key]; !pending && len(f.open) >= f.cfg.MaxSegmentEntries {
		return KeyEntry{}, ErrSegmentLimit
	}

	changedAt := f.currentClockLocked()
	entry := KeyEntry{
		Key:       key,
		Version:   version,
		Value:     cloneFeedBytes(value),
		Deleted:   deleted,
		ChangedAt: changedAt,
	}
	if deleted {
		entry.Value = nil
	}
	stored := cloneEntry(entry)

	f.seq++
	if len(f.open) == 0 {
		f.openFromSeq = f.seq
	}
	f.versions[key] = version
	f.entries[key] = cloneEntry(stored)
	f.open[key] = cloneEntry(stored)
	return cloneEntry(stored), nil
}

// CurrentEntry returns the latest entry of a key, including a tombstone.
func (f *ImportExportKeyVersionFeed) CurrentEntry(key string) (KeyEntry, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	entry, ok := f.entries[key]
	if !ok {
		return KeyEntry{}, false
	}
	return cloneEntry(entry), true
}

// SealSegment closes the open changes into one immutable export segment.
func (f *ImportExportKeyVersionFeed) SealSegment() (ExportSegment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if len(f.open) == 0 {
		return ExportSegment{}, ErrNothingToSeal
	}

	keys := make([]string, 0, len(f.open))
	for key := range f.open {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	entries := make([]KeyEntry, 0, len(keys))
	for _, key := range keys {
		entries = append(entries, cloneEntry(f.open[key]))
	}

	payload, err := json.Marshal(segmentPayload{
		FromSeq: f.openFromSeq,
		ToSeq:   f.seq,
		Entries: entries,
	})
	if err != nil {
		return ExportSegment{}, err
	}

	f.segmentSeq++
	segmentID := "seg-" + strconv.Itoa(f.segmentSeq)
	segment := &ExportSegment{
		ID:         segmentID,
		FromSeq:    f.openFromSeq,
		ToSeq:      f.seq,
		EntryCount: len(entries),
		Entries:    entries,
		Payload:    payload,
	}

	f.segments[segmentID] = segment
	f.segmentOrder = append(f.segmentOrder, segmentID)
	f.open = make(map[string]KeyEntry)
	f.openFromSeq = 0

	return cloneSegment(segment), nil
}

// ReadSegment returns one sealed segment with byte-identical payload.
func (f *ImportExportKeyVersionFeed) ReadSegment(segmentID string) (ExportSegment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	segment, ok := f.segments[segmentID]
	if !ok {
		return ExportSegment{}, ErrSegmentNotFound
	}
	return cloneSegment(segment), nil
}

// MergeSegments folds the supplied segments into a consumer view by key
// version, independent of arrival order.
func (f *ImportExportKeyVersionFeed) MergeSegments(consumerID string, segmentIDs []string) (ConsumerView, error) {
	if !nonBlankKey(consumerID) {
		return ConsumerView{}, ErrInvalidConsumer
	}
	if len(segmentIDs) == 0 {
		return ConsumerView{}, ErrInvalidSegmentList
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	resolved := make([]*ExportSegment, 0, len(segmentIDs))
	for _, segmentID := range segmentIDs {
		segment, ok := f.segments[segmentID]
		if !ok {
			return ConsumerView{}, ErrSegmentNotFound
		}
		resolved = append(resolved, segment)
	}

	record, exists := f.consumers[consumerID]
	if !exists {
		record = &consumerRecord{entries: make(map[string]KeyEntry)}
	}

	mergedEntries := cloneEntryMap(record.entries)
	ranges := make([]seqRange, 0, len(record.covered)+len(resolved))
	ranges = append(ranges, record.covered...)

	for _, segment := range resolved {
		ranges = append(ranges, seqRange{from: segment.FromSeq, to: segment.ToSeq})
		for _, entry := range segment.Entries {
			candidate := cloneEntry(entry)
			current, hasCurrent := mergedEntries[candidate.Key]
			if !hasCurrent || candidate.Version > current.Version {
				mergedEntries[candidate.Key] = candidate
			}
		}
	}

	covered := mergeCoverage(ranges)
	record.entries = mergedEntries
	record.covered = covered
	f.consumers[consumerID] = record

	return ConsumerView{
		ConsumerID:    consumerID,
		Entries:       cloneEntryMap(mergedEntries),
		NeedsBaseline: coverageHasGap(covered),
	}, nil
}

// ConsumerState returns the stored view of one consumer.
func (f *ImportExportKeyVersionFeed) ConsumerState(consumerID string) (ConsumerView, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	record, ok := f.consumers[consumerID]
	if !ok {
		return ConsumerView{}, false
	}
	return ConsumerView{
		ConsumerID:    consumerID,
		Entries:       cloneEntryMap(record.entries),
		NeedsBaseline: coverageHasGap(record.covered),
	}, true
}

// FullView returns every current key, including deletion tombstones.
func (f *ImportExportKeyVersionFeed) FullView() map[string]KeyEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	return cloneEntryMap(f.entries)
}

// CompactTombstones removes deletion tombstones older than the retention.
func (f *ImportExportKeyVersionFeed) CompactTombstones(now time.Time) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	removed := 0
	for key, entry := range f.entries {
		if !entry.Deleted {
			continue
		}
		if now.Sub(entry.ChangedAt) < f.cfg.TombstoneRetention {
			continue
		}
		delete(f.entries, key)
		f.compacted[key] = true
		removed++
	}
	return removed, nil
}

// CheckIncremental reports whether an incremental request for a key can be
// served by versions alone.
func (f *ImportExportKeyVersionFeed) CheckIncremental(key string) error {
	if !nonBlankKey(key) {
		return ErrInvalidKey
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if f.compacted[key] {
		return ErrFullBaselineRequired
	}
	if _, ok := f.entries[key]; !ok {
		return ErrKeyNotFound
	}
	return nil
}

// Snapshot serialises entries, segments and consumer views.
func (f *ImportExportKeyVersionFeed) Snapshot() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	snapshot := feedSnapshot{
		Entries:      sortedEntryList(f.entries),
		Segments:     make([]segmentSnapshot, 0, len(f.segmentOrder)),
		SegmentOrder: append([]string(nil), f.segmentOrder...),
		Consumers:    make([]consumerSnapshot, 0, len(f.consumers)),
		Seq:          f.seq,
		SegmentSeq:   f.segmentSeq,
		Versions:     cloneUint64Map(f.versions),
		Compacted:    cloneBoolMap(f.compacted),
		Now:          f.now,
		OpenEntries:  sortedEntryList(f.open),
		OpenFromSeq:  f.openFromSeq,
	}

	for _, segmentID := range f.segmentOrder {
		segment := f.segments[segmentID]
		snapshot.Segments = append(snapshot.Segments, segmentSnapshot{
			ID:         segment.ID,
			FromSeq:    segment.FromSeq,
			ToSeq:      segment.ToSeq,
			EntryCount: segment.EntryCount,
			Entries:    cloneEntries(segment.Entries),
			Payload:    cloneFeedBytes(segment.Payload),
		})
	}

	consumerIDs := make([]string, 0, len(f.consumers))
	for consumerID := range f.consumers {
		consumerIDs = append(consumerIDs, consumerID)
	}
	sort.Strings(consumerIDs)
	for _, consumerID := range consumerIDs {
		record := f.consumers[consumerID]
		covered := make([]consumerRangeSnapshot, 0, len(record.covered))
		for _, rangeValue := range record.covered {
			covered = append(covered, consumerRangeSnapshot{
				From: rangeValue.from,
				To:   rangeValue.to,
			})
		}
		snapshot.Consumers = append(snapshot.Consumers, consumerSnapshot{
			ConsumerID: consumerID,
			Entries:    sortedEntryList(record.entries),
			Covered:    covered,
		})
	}

	return encodeFeedSnapshot(snapshot)
}

// Restore replaces the feed content with a snapshot payload.
func (f *ImportExportKeyVersionFeed) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot feedSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	restored, err := newFeedFromSnapshot(f.cfg, &snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries = restored.entries
	f.versions = restored.versions
	f.segments = restored.segments
	f.segmentOrder = restored.segmentOrder
	f.consumers = restored.consumers
	f.compacted = restored.compacted
	f.open = restored.open
	f.openFromSeq = restored.openFromSeq
	f.seq = restored.seq
	f.segmentSeq = restored.segmentSeq
	f.now = restored.now
	return nil
}

func (f *ImportExportKeyVersionFeed) currentClockLocked() time.Time {
	if f.now.IsZero() {
		return time.Now()
	}
	return f.now
}

func cloneEntryMap(input map[string]KeyEntry) map[string]KeyEntry {
	output := make(map[string]KeyEntry, len(input))
	for key, entry := range input {
		output[key] = cloneEntry(entry)
	}
	return output
}

func sortedEntryList(input map[string]KeyEntry) []KeyEntry {
	output := make([]KeyEntry, 0, len(input))
	for _, entry := range input {
		output = append(output, cloneEntry(entry))
	}
	sortEntriesByKey(output)
	return output
}

func cloneUint64Map(input map[string]uint64) map[string]uint64 {
	output := make(map[string]uint64, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}

func cloneBoolMap(input map[string]bool) map[string]bool {
	output := make(map[string]bool, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}

func validSnapshotEntry(entry KeyEntry) bool {
	return nonBlankKey(entry.Key) && entry.Version > 0 && (!entry.Deleted || len(entry.Value) == 0)
}

func pendingEntriesFromCurrent(current map[string]KeyEntry, segmentMaxVersions map[string]uint64) map[string]KeyEntry {
	pending := make(map[string]KeyEntry)
	for key, entry := range current {
		if entry.Version > segmentMaxVersions[key] {
			pending[key] = cloneEntry(entry)
		}
	}
	return pending
}

func newFeedFromSnapshot(cfg FeedConfig, snapshot *feedSnapshot) (*ImportExportKeyVersionFeed, error) {
	if snapshot == nil {
		return nil, ErrBadSnapshot
	}

	feed := NewImportExportKeyVersionFeed(cfg)
	feed.now = snapshot.Now
	feed.seq = snapshot.Seq
	feed.segmentSeq = snapshot.SegmentSeq

	feed.versions = make(map[string]uint64, len(snapshot.Versions))
	for key, version := range snapshot.Versions {
		if key == "" || version == 0 {
			return nil, ErrBadSnapshot
		}
		feed.versions[key] = version
	}

	feed.compacted = make(map[string]bool, len(snapshot.Compacted))
	for key, compacted := range snapshot.Compacted {
		if key == "" {
			return nil, ErrBadSnapshot
		}
		feed.compacted[key] = compacted
	}

	feed.entries = make(map[string]KeyEntry, len(snapshot.Entries))
	for _, entry := range snapshot.Entries {
		if !validSnapshotEntry(entry) {
			return nil, ErrBadSnapshot
		}
		if _, exists := feed.entries[entry.Key]; exists {
			return nil, ErrBadSnapshot
		}
		feed.entries[entry.Key] = cloneEntry(entry)
		if feed.versions[entry.Key] < entry.Version {
			return nil, ErrBadSnapshot
		}
	}
	for key, entry := range feed.entries {
		if feed.versions[key] != entry.Version {
			return nil, ErrBadSnapshot
		}
	}
	for key := range feed.versions {
		if _, exists := feed.entries[key]; !exists && !feed.compacted[key] {
			return nil, ErrBadSnapshot
		}
	}

	feed.segments = make(map[string]*ExportSegment, len(snapshot.Segments))
	segmentMaxVersions := make(map[string]uint64)
	for _, segmentSnapshot := range snapshot.Segments {
		if segmentSnapshot.ID == "" || segmentSnapshot.FromSeq == 0 || segmentSnapshot.ToSeq < segmentSnapshot.FromSeq {
			return nil, ErrBadSnapshot
		}
		if segmentSnapshot.EntryCount != len(segmentSnapshot.Entries) || len(segmentSnapshot.Payload) == 0 {
			return nil, ErrBadSnapshot
		}
		for _, entry := range segmentSnapshot.Entries {
			if !validSnapshotEntry(entry) {
				return nil, ErrBadSnapshot
			}
			if feed.versions[entry.Key] < entry.Version {
				return nil, ErrBadSnapshot
			}
			if entry.Version > segmentMaxVersions[entry.Key] {
				segmentMaxVersions[entry.Key] = entry.Version
			}
		}

		expectedPayload, err := json.Marshal(segmentPayload{
			FromSeq: segmentSnapshot.FromSeq,
			ToSeq:   segmentSnapshot.ToSeq,
			Entries: segmentSnapshot.Entries,
		})
		if err != nil || !bytes.Equal(expectedPayload, segmentSnapshot.Payload) {
			return nil, ErrBadSnapshot
		}

		segment := &ExportSegment{
			ID:         segmentSnapshot.ID,
			FromSeq:    segmentSnapshot.FromSeq,
			ToSeq:      segmentSnapshot.ToSeq,
			EntryCount: segmentSnapshot.EntryCount,
			Entries:    cloneEntries(segmentSnapshot.Entries),
			Payload:    cloneFeedBytes(segmentSnapshot.Payload),
		}
		if _, exists := feed.segments[segment.ID]; exists {
			return nil, ErrBadSnapshot
		}
		feed.segments[segment.ID] = segment
	}

	if len(snapshot.Segments) != len(snapshot.SegmentOrder) {
		return nil, ErrBadSnapshot
	}
	feed.segmentOrder = make([]string, 0, len(snapshot.SegmentOrder))
	expectedFromSeq := uint64(1)
	for _, segmentID := range snapshot.SegmentOrder {
		segment, ok := feed.segments[segmentID]
		if !ok || segment.FromSeq != expectedFromSeq {
			return nil, ErrBadSnapshot
		}
		expectedFromSeq = segment.ToSeq + 1
		feed.segmentOrder = append(feed.segmentOrder, segmentID)
	}

	lastSegmentToSeq := expectedFromSeq - 1
	if len(feed.segmentOrder) != snapshot.SegmentSeq || snapshot.Seq < lastSegmentToSeq {
		return nil, ErrBadSnapshot
	}

	feed.consumers = make(map[string]*consumerRecord, len(snapshot.Consumers))
	for _, consumerSnapshot := range snapshot.Consumers {
		if consumerSnapshot.ConsumerID == "" {
			return nil, ErrBadSnapshot
		}
		record := &consumerRecord{
			entries: make(map[string]KeyEntry, len(consumerSnapshot.Entries)),
			covered: make([]seqRange, 0, len(consumerSnapshot.Covered)),
		}
		for _, entry := range consumerSnapshot.Entries {
			if !validSnapshotEntry(entry) {
				return nil, ErrBadSnapshot
			}
			if _, exists := record.entries[entry.Key]; exists {
				return nil, ErrBadSnapshot
			}
			record.entries[entry.Key] = cloneEntry(entry)
		}
		for _, rangeSnapshot := range consumerSnapshot.Covered {
			if rangeSnapshot.From == 0 || rangeSnapshot.To < rangeSnapshot.From {
				return nil, ErrBadSnapshot
			}
			record.covered = append(record.covered, seqRange{
				from: rangeSnapshot.From,
				to:   rangeSnapshot.To,
			})
		}
		record.covered = mergeCoverage(record.covered)
		if _, exists := feed.consumers[consumerSnapshot.ConsumerID]; exists {
			return nil, ErrBadSnapshot
		}
		feed.consumers[consumerSnapshot.ConsumerID] = record
	}

	if len(snapshot.OpenEntries) > 0 {
		if snapshot.OpenFromSeq == 0 || snapshot.OpenFromSeq > snapshot.Seq {
			return nil, ErrBadSnapshot
		}
		feed.open = make(map[string]KeyEntry, len(snapshot.OpenEntries))
		for _, entry := range snapshot.OpenEntries {
			if !validSnapshotEntry(entry) {
				return nil, ErrBadSnapshot
			}
			if _, exists := feed.open[entry.Key]; exists {
				return nil, ErrBadSnapshot
			}
			feed.open[entry.Key] = cloneEntry(entry)
		}
		feed.openFromSeq = snapshot.OpenFromSeq
	} else {
		feed.open = pendingEntriesFromCurrent(feed.entries, segmentMaxVersions)
		if len(feed.open) > 0 {
			feed.openFromSeq = lastSegmentToSeq + 1
		}
	}

	return feed, nil
}

func cloneEntry(entry KeyEntry) KeyEntry {
	entry.Value = cloneFeedBytes(entry.Value)
	return entry
}

func cloneFeedBytes(b []byte) []byte {
	if b == nil {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

func cloneEntries(entries []KeyEntry) []KeyEntry {
	if entries == nil {
		return nil
	}
	out := make([]KeyEntry, len(entries))
	for i, entry := range entries {
		out[i] = cloneEntry(entry)
	}
	return out
}

func cloneSegment(segment *ExportSegment) ExportSegment {
	return ExportSegment{
		ID:         segment.ID,
		FromSeq:    segment.FromSeq,
		ToSeq:      segment.ToSeq,
		EntryCount: segment.EntryCount,
		Entries:    cloneEntries(segment.Entries),
		Payload:    cloneFeedBytes(segment.Payload),
	}
}

func sortEntriesByKey(entries []KeyEntry) {
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Key < entries[j].Key
	})
}

func mergeCoverage(ranges []seqRange) []seqRange {
	if len(ranges) == 0 {
		return nil
	}
	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i].from != ranges[j].from {
			return ranges[i].from < ranges[j].from
		}
		return ranges[i].to < ranges[j].to
	})
	out := []seqRange{ranges[0]}
	for _, r := range ranges[1:] {
		last := &out[len(out)-1]
		if r.from <= last.to+1 {
			if r.to > last.to {
				last.to = r.to
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

func coverageHasGap(ranges []seqRange) bool {
	merged := mergeCoverage(ranges)
	if len(merged) == 0 {
		return true
	}
	if merged[0].from > 1 {
		return true
	}
	for i := 1; i < len(merged); i++ {
		if merged[i].from > merged[i-1].to+1 {
			return true
		}
	}
	return false
}

func encodeFeedSnapshot(s feedSnapshot) ([]byte, error) {
	return json.Marshal(s)
}

func nonBlankKey(key string) bool {
	return strings.TrimSpace(key) != ""
}
