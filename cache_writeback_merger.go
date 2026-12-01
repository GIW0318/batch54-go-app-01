package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	ErrInvalidKey       = errors.New("invalid cache key")
	ErrInvalidSubmitSeq = errors.New("submit sequence is not increasing")
	ErrQueueFull        = errors.New("writeback queue capacity reached")
	ErrBatchFull        = errors.New("batch entry limit reached")
	ErrNothingToSeal    = errors.New("no merge chain to seal")
	ErrBatchNotFound    = errors.New("writeback batch not found")
	ErrBatchState       = errors.New("writeback batch state conflict")
	ErrUnknownRetryKey  = errors.New("retry key is not part of the batch")
	ErrBadSnapshot      = errors.New("malformed writeback snapshot")
)

// Merge chain states.
const (
	ChainStateCollecting = "collecting"
	ChainStateReady      = "ready"
	ChainStateInBatch    = "in_batch"
	ChainStateClean      = "clean"
)

// Batch states.
const (
	BatchStateSealed       = "sealed"
	BatchStateSending      = "sending"
	BatchStateAcknowledged = "acknowledged"
	BatchStateRejected     = "rejected"
)

// Entry states as reported to callers.
const (
	EntryStatePending = "pending"
	EntryStateReady   = "ready"
	EntryStateInBatch = "in_batch"
	EntryStateClean   = "clean"
)

// MergerConfig carries the merge depth, batch size and queue byte limits.
type MergerConfig struct {
	MaxMergeDepth   int
	MaxBatchEntries int
	MaxQueueBytes   int64
}

// MergeChain is the current merge state of one key.
type MergeChain struct {
	ID             int
	Key            string
	Value          []byte
	MergeCount     int
	Depth          int
	FirstSubmitSeq uint64
	LastSubmitSeq  uint64
	State          string
	BatchID        string
}

// BatchEntry is one chain inside a writeback batch.
type BatchEntry struct {
	ChainID    int
	Key        string
	Value      []byte
	SubmitSeq  uint64
	MergeCount int
	Attempts   int
	State      string
}

// WriteBatch is a sealed group of merge chains sent to the writeback target.
type WriteBatch struct {
	ID       string
	Entries  []BatchEntry
	State    string
	Attempts int
}

// BatchRollback reports how a rejected batch was returned to the queue.
type BatchRollback struct {
	BatchID     string
	Requeued    []string
	RetrySubset []string
	Deferred    []string
}

// QueueStats is a point in time view of the writeback queue.
type QueueStats struct {
	PendingEntries int
	PendingBytes   int64
	OpenChains     int
	SealedBatches  int
}

type chainRecord struct {
	id             int
	key            string
	value          []byte
	mergeCount     int
	depth          int
	firstSubmitSeq uint64
	lastSubmitSeq  uint64
	state          string
	batchID        string
	attempts       int
}

type batchRecord struct {
	id       string
	entries  []BatchEntry
	state    string
	attempts int
}

type chainSnapshot struct {
	ID             int    `json:"id"`
	Key            string `json:"key"`
	Value          []byte `json:"value"`
	MergeCount     int    `json:"merge_count"`
	Depth          int    `json:"depth"`
	FirstSubmitSeq uint64 `json:"first_submit_seq"`
	LastSubmitSeq  uint64 `json:"last_submit_seq"`
	State          string `json:"state"`
	BatchID        string `json:"batch_id"`
	Attempts       int    `json:"attempts"`
}

type batchSnapshot struct {
	ID       string       `json:"id"`
	Entries  []BatchEntry `json:"entries"`
	State    string       `json:"state"`
	Attempts int          `json:"attempts"`
}

type mergerSnapshot struct {
	Chains        []chainSnapshot `json:"chains"`
	Batches       []batchSnapshot `json:"batches"`
	Open          map[string]int  `json:"open"`
	ChainSeq      int             `json:"chain_seq"`
	BatchSeq      int             `json:"batch_seq"`
	LastSubmitSeq uint64          `json:"last_submit_seq"`
	PendingBytes  int64           `json:"pending_bytes"`
}

// CacheWritebackMerger merges same-key dirty writes and settles writeback batches.
type CacheWritebackMerger struct {
	mu            sync.Mutex
	cfg           MergerConfig
	chains        map[int]*chainRecord
	open          map[string]int
	batches       map[string]*batchRecord
	chainSeq      int
	batchSeq      int
	lastSubmitSeq uint64
	pendingBytes  int64
}

// NewCacheWritebackMerger builds an empty merger with the given limits.
func NewCacheWritebackMerger(cfg MergerConfig) *CacheWritebackMerger {
	if cfg.MaxMergeDepth <= 0 {
		cfg.MaxMergeDepth = 8
	}
	if cfg.MaxBatchEntries <= 0 {
		cfg.MaxBatchEntries = 256
	}
	if cfg.MaxQueueBytes <= 0 {
		cfg.MaxQueueBytes = 64 << 20
	}
	return &CacheWritebackMerger{
		cfg:     cfg,
		chains:  make(map[int]*chainRecord),
		open:    make(map[string]int),
		batches: make(map[string]*batchRecord),
	}
}

// Config returns the limits the merger was built with.
func (m *CacheWritebackMerger) Config() MergerConfig {
	return m.cfg
}

// MarkDirty records one dirty write submitted with a global submit sequence.
func (m *CacheWritebackMerger) MarkDirty(key string, value []byte, submitSeq uint64) (MergeChain, error) {
	return MergeChain{}, errNotImplemented
}

// Chain returns the open merge chain of one key.
func (m *CacheWritebackMerger) Chain(key string) (MergeChain, bool) {
	return MergeChain{}, false
}

// MergeCount returns how many writes the open chain of a key has folded.
func (m *CacheWritebackMerger) MergeCount(key string) int {
	return 0
}

// SealBatch closes every open chain into one ordered writeback batch.
func (m *CacheWritebackMerger) SealBatch() (WriteBatch, error) {
	return WriteBatch{}, errNotImplemented
}

// SendBatch hands a sealed batch to the writeback target.
func (m *CacheWritebackMerger) SendBatch(batchID string) (WriteBatch, error) {
	return WriteBatch{}, errNotImplemented
}

// AcknowledgeBatch settles a sent batch and releases its queue bytes.
func (m *CacheWritebackMerger) AcknowledgeBatch(batchID string) (WriteBatch, error) {
	return WriteBatch{}, errNotImplemented
}

// RejectBatch returns a whole rejected batch to the queue and splits the
// retry subset from the deferred subset.
func (m *CacheWritebackMerger) RejectBatch(batchID string, retryKeys []string) (BatchRollback, error) {
	return BatchRollback{}, errNotImplemented
}

// PendingEntries returns every chain that is not yet acknowledged.
func (m *CacheWritebackMerger) PendingEntries() []BatchEntry {
	return nil
}

// BatchState returns one batch record.
func (m *CacheWritebackMerger) BatchState(batchID string) (WriteBatch, bool) {
	return WriteBatch{}, false
}

// QueueStats returns the current queue counters.
func (m *CacheWritebackMerger) QueueStats() QueueStats {
	return QueueStats{}
}

// Snapshot serialises chains, batches and queue counters.
func (m *CacheWritebackMerger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the merger content with a snapshot payload.
func (m *CacheWritebackMerger) Restore(data []byte) error {
	return errNotImplemented
}

func cloneBytes(b []byte) []byte {
	if b == nil {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

func chainView(c *chainRecord) MergeChain {
	return MergeChain{
		ID:             c.id,
		Key:            c.key,
		Value:          cloneBytes(c.value),
		MergeCount:     c.mergeCount,
		Depth:          c.depth,
		FirstSubmitSeq: c.firstSubmitSeq,
		LastSubmitSeq:  c.lastSubmitSeq,
		State:          c.state,
		BatchID:        c.batchID,
	}
}

func entryView(c *chainRecord) BatchEntry {
	state := EntryStatePending
	switch c.state {
	case ChainStateReady:
		state = EntryStateReady
	case ChainStateInBatch:
		state = EntryStateInBatch
	case ChainStateClean:
		state = EntryStateClean
	}
	return BatchEntry{
		ChainID:    c.id,
		Key:        c.key,
		Value:      cloneBytes(c.value),
		SubmitSeq:  c.firstSubmitSeq,
		MergeCount: c.mergeCount,
		Attempts:   c.attempts,
		State:      state,
	}
}

func batchView(b *batchRecord) WriteBatch {
	entries := make([]BatchEntry, len(b.entries))
	for i, e := range b.entries {
		e.Value = cloneBytes(e.Value)
		entries[i] = e
	}
	return WriteBatch{ID: b.id, Entries: entries, State: b.state, Attempts: b.attempts}
}

func (m *CacheWritebackMerger) pendingChainIDs() []int {
	ids := make([]int, 0, len(m.chains))
	for id, c := range m.chains {
		if c.state == ChainStateClean {
			continue
		}
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := m.chains[ids[i]], m.chains[ids[j]]
		if a.firstSubmitSeq != b.firstSubmitSeq {
			return a.firstSubmitSeq < b.firstSubmitSeq
		}
		return a.id < b.id
	})
	return ids
}

func jsonMerge(data any) ([]byte, error) {
	return json.Marshal(data)
}
