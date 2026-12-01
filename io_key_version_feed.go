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
	if cfg.TombstoneRetention <= 0 {
		cfg.TombstoneRetention = 7 * 24 * time.Hour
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
	return KeyEntry{}, errNotImplemented
}

// CurrentEntry returns the latest entry of a key, including a tombstone.
func (f *ImportExportKeyVersionFeed) CurrentEntry(key string) (KeyEntry, bool) {
	return KeyEntry{}, false
}

// SealSegment closes the open changes into one immutable export segment.
func (f *ImportExportKeyVersionFeed) SealSegment() (ExportSegment, error) {
	return ExportSegment{}, errNotImplemented
}

// ReadSegment returns one sealed segment with byte-identical payload.
func (f *ImportExportKeyVersionFeed) ReadSegment(segmentID string) (ExportSegment, error) {
	return ExportSegment{}, errNotImplemented
}

// MergeSegments folds the supplied segments into a consumer view by key
// version, independent of arrival order.
func (f *ImportExportKeyVersionFeed) MergeSegments(consumerID string, segmentIDs []string) (ConsumerView, error) {
	return ConsumerView{}, errNotImplemented
}

// ConsumerState returns the stored view of one consumer.
func (f *ImportExportKeyVersionFeed) ConsumerState(consumerID string) (ConsumerView, bool) {
	return ConsumerView{}, false
}

// FullView returns every current key, including deletion tombstones.
func (f *ImportExportKeyVersionFeed) FullView() map[string]KeyEntry {
	return nil
}

// CompactTombstones removes deletion tombstones older than the retention.
func (f *ImportExportKeyVersionFeed) CompactTombstones(now time.Time) (int, error) {
	return 0, errNotImplemented
}

// CheckIncremental reports whether an incremental request for a key can be
// served by versions alone.
func (f *ImportExportKeyVersionFeed) CheckIncremental(key string) error {
	return errNotImplemented
}

// Snapshot serialises entries, segments and consumer views.
func (f *ImportExportKeyVersionFeed) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the feed content with a snapshot payload.
func (f *ImportExportKeyVersionFeed) Restore(data []byte) error {
	return errNotImplemented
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
