package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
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
	ChainStateRequeued   = "requeued"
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
	m.mu.Lock()
	defer m.mu.Unlock()

	if strings.TrimSpace(key) == "" {
		return MergeChain{}, ErrInvalidKey
	}
	if submitSeq == 0 || submitSeq <= m.lastSubmitSeq {
		return MergeChain{}, ErrInvalidSubmitSeq
	}

	chain, exists := m.open[key]
	if exists {
		record := m.chains[chain]
		if record.depth >= m.cfg.MaxMergeDepth {
			record = m.rolloverChain(record, value, submitSeq)
		} else {
			m.pendingBytes += int64(len(value)) - int64(len(record.value))
			record.value = cloneBytes(value)
			record.mergeCount++
			record.depth++
			record.lastSubmitSeq = submitSeq
		}
		return chainView(record), nil
	}

	if m.queuedChainCount() >= m.cfg.MaxBatchEntries {
		return MergeChain{}, ErrBatchFull
	}
	if m.pendingBytes+int64(len(value)) > m.cfg.MaxQueueBytes {
		return MergeChain{}, ErrQueueFull
	}

	record := m.newChain(key, value, submitSeq)
	m.pendingBytes += int64(len(value))
	m.lastSubmitSeq = submitSeq
	return chainView(record), nil
}

// Chain returns the open merge chain of one key.
func (m *CacheWritebackMerger) Chain(key string) (MergeChain, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	id, ok := m.open[key]
	if !ok {
		return MergeChain{}, false
	}
	return chainView(m.chains[id]), true
}

// MergeCount returns how many writes the open chain of a key has folded.
func (m *CacheWritebackMerger) MergeCount(key string) int {
	m.mu.Lock()
	defer m.mu.Unlock()

	id, ok := m.open[key]
	if !ok {
		return 0
	}
	return m.chains[id].mergeCount
}

// SealBatch closes every open chain into one ordered writeback batch.
func (m *CacheWritebackMerger) SealBatch() (WriteBatch, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	ids := m.collectableChainIDs()
	if len(ids) == 0 {
		return WriteBatch{}, ErrNothingToSeal
	}

	entries := make([]BatchEntry, 0, len(ids))
	for _, id := range ids {
		record := m.chains[id]
		record.state = ChainStateInBatch
		record.batchID = ""
		delete(m.open, record.key)
		entries = append(entries, entryView(record))
	}

	m.batchSeq++
	batchID := fmt.Sprintf("batch-%d", m.batchSeq)
	for _, id := range ids {
		m.chains[id].batchID = batchID
	}
	batch := &batchRecord{
		id:       batchID,
		entries:  entries,
		state:    BatchStateSealed,
		attempts: 0,
	}
	batch.entries = entries
	m.batches[batchID] = batch
	return batchView(batch), nil
}

// SendBatch hands a sealed batch to the writeback target.
func (m *CacheWritebackMerger) SendBatch(batchID string) (WriteBatch, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	batch, ok := m.batches[batchID]
	if !ok {
		return WriteBatch{}, ErrBatchNotFound
	}
	if batch.state != BatchStateSealed {
		return WriteBatch{}, ErrBatchState
	}

	batch.state = BatchStateSending
	batch.attempts++
	for i := range batch.entries {
		batch.entries[i].Attempts++
		batch.entries[i].State = EntryStateInBatch
		record := m.chains[batch.entries[i].ChainID]
		record.attempts = batch.entries[i].Attempts
		record.state = ChainStateInBatch
	}
	return batchView(batch), nil
}

// AcknowledgeBatch settles a sent batch and releases its queue bytes.
func (m *CacheWritebackMerger) AcknowledgeBatch(batchID string) (WriteBatch, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	batch, ok := m.batches[batchID]
	if !ok {
		return WriteBatch{}, ErrBatchNotFound
	}
	if batch.state != BatchStateSending {
		return WriteBatch{}, ErrBatchState
	}

	var released int64
	for i := range batch.entries {
		entry := &batch.entries[i]
		record := m.chains[entry.ChainID]
		released += int64(len(record.value))
		record.state = ChainStateClean
		record.batchID = batchID
		delete(m.open, record.key)
		entry.State = EntryStateClean
	}
	m.pendingBytes -= released
	if m.pendingBytes < 0 {
		m.pendingBytes = 0
	}
	batch.state = BatchStateAcknowledged
	return batchView(batch), nil
}

// RejectBatch returns a whole rejected batch to the queue and splits the
// retry subset from the deferred subset.
func (m *CacheWritebackMerger) RejectBatch(batchID string, retryKeys []string) (BatchRollback, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	batch, ok := m.batches[batchID]
	if !ok {
		return BatchRollback{}, ErrBatchNotFound
	}
	if batch.state != BatchStateSending {
		return BatchRollback{}, ErrBatchState
	}

	retrySet := make(map[string]bool, len(retryKeys))
	for _, key := range retryKeys {
		if retrySet[key] {
			continue
		}
		found := false
		for _, entry := range batch.entries {
			if entry.Key == key {
				found = true
				break
			}
		}
		if !found {
			return BatchRollback{}, ErrUnknownRetryKey
		}
		retrySet[key] = true
	}

	requeued := make([]string, 0, len(batch.entries))
	retrySubset := make([]string, 0, len(retryKeys))
	deferred := make([]string, 0)
	for i := range batch.entries {
		entry := &batch.entries[i]
		record := m.chains[entry.ChainID]
		record.state = ChainStateRequeued
		record.batchID = ""
		delete(m.open, record.key)
		entry.State = EntryStatePending
		requeued = append(requeued, entry.Key)
		if retrySet[entry.Key] {
			retrySubset = append(retrySubset, entry.Key)
		} else {
			deferred = append(deferred, entry.Key)
		}
	}
	batch.state = BatchStateRejected

	return BatchRollback{
		BatchID:     batchID,
		Requeued:    requeued,
		RetrySubset: retrySubset,
		Deferred:    deferred,
	}, nil
}

// PendingEntries returns every chain that is not yet acknowledged.
func (m *CacheWritebackMerger) PendingEntries() []BatchEntry {
	m.mu.Lock()
	defer m.mu.Unlock()

	ids := m.pendingChainIDs()
	entries := make([]BatchEntry, 0, len(ids))
	for _, id := range ids {
		entries = append(entries, entryView(m.chains[id]))
	}
	return entries
}

// BatchState returns one batch record.
func (m *CacheWritebackMerger) BatchState(batchID string) (WriteBatch, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	batch, ok := m.batches[batchID]
	if !ok {
		return WriteBatch{}, false
	}
	return batchView(batch), true
}

// QueueStats returns the current queue counters.
func (m *CacheWritebackMerger) QueueStats() QueueStats {
	m.mu.Lock()
	defer m.mu.Unlock()

	stats := QueueStats{
		OpenChains:     len(m.open),
		PendingBytes:   m.pendingBytes,
		SealedBatches:  0,
		PendingEntries: 0,
	}
	for _, record := range m.chains {
		if record.state != ChainStateClean {
			stats.PendingEntries++
		}
	}
	for _, batch := range m.batches {
		if batch.state == BatchStateSealed {
			stats.SealedBatches++
		}
	}
	return stats
}

// Snapshot serialises chains, batches and queue counters.
func (m *CacheWritebackMerger) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	snapshot := mergerSnapshot{
		Chains:        make([]chainSnapshot, 0, len(m.chains)),
		Batches:       make([]batchSnapshot, 0, len(m.batches)),
		Open:          make(map[string]int, len(m.open)),
		ChainSeq:      m.chainSeq,
		BatchSeq:      m.batchSeq,
		LastSubmitSeq: m.lastSubmitSeq,
		PendingBytes:  m.pendingBytes,
	}
	chainIDs := make([]int, 0, len(m.chains))
	for id := range m.chains {
		chainIDs = append(chainIDs, id)
	}
	sort.Ints(chainIDs)
	for _, id := range chainIDs {
		record := m.chains[id]
		snapshot.Chains = append(snapshot.Chains, chainSnapshot{
			ID:             record.id,
			Key:            record.key,
			Value:          cloneBytes(record.value),
			MergeCount:     record.mergeCount,
			Depth:          record.depth,
			FirstSubmitSeq: record.firstSubmitSeq,
			LastSubmitSeq:  record.lastSubmitSeq,
			State:          record.state,
			BatchID:        record.batchID,
			Attempts:       record.attempts,
		})
	}
	batchIDs := make([]string, 0, len(m.batches))
	for id := range m.batches {
		batchIDs = append(batchIDs, id)
	}
	sort.Strings(batchIDs)
	for _, id := range batchIDs {
		batch := m.batches[id]
		entries := make([]BatchEntry, len(batch.entries))
		for i, entry := range batch.entries {
			entry.Value = cloneBytes(entry.Value)
			entries[i] = entry
		}
		snapshot.Batches = append(snapshot.Batches, batchSnapshot{
			ID:       batch.id,
			Entries:  entries,
			State:    batch.state,
			Attempts: batch.attempts,
		})
	}
	for key, id := range m.open {
		snapshot.Open[key] = id
	}
	return json.Marshal(snapshot)
}

// Restore replaces the merger content with a snapshot payload.
func (m *CacheWritebackMerger) Restore(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var snapshot mergerSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}

	chains := make(map[int]*chainRecord, len(snapshot.Chains))
	open := make(map[string]int, len(snapshot.Open))
	var queuedBytes int64
	for _, saved := range snapshot.Chains {
		if _, dup := chains[saved.ID]; dup {
			return ErrBadSnapshot
		}
		if !validChainState(saved.State) {
			return ErrBadSnapshot
		}
		record := &chainRecord{
			id:             saved.ID,
			key:            saved.Key,
			value:          cloneBytes(saved.Value),
			mergeCount:     saved.MergeCount,
			depth:          saved.Depth,
			firstSubmitSeq: saved.FirstSubmitSeq,
			lastSubmitSeq:  saved.LastSubmitSeq,
			state:          saved.State,
			batchID:        saved.BatchID,
			attempts:       saved.Attempts,
		}
		if record.mergeCount <= 0 || record.depth <= 0 || record.key == "" ||
			record.firstSubmitSeq == 0 || record.lastSubmitSeq < record.firstSubmitSeq {
			return ErrBadSnapshot
		}
		chains[saved.ID] = record
		if record.state != ChainStateClean {
			queuedBytes += int64(len(record.value))
		}
	}
	for key, id := range snapshot.Open {
		record, ok := chains[id]
		if !ok || record.key != key || record.state != ChainStateCollecting {
			return ErrBadSnapshot
		}
		if _, dup := open[key]; dup {
			return ErrBadSnapshot
		}
		open[key] = id
	}

	batches := make(map[string]*batchRecord, len(snapshot.Batches))
	for _, saved := range snapshot.Batches {
		if saved.ID == "" {
			return ErrBadSnapshot
		}
		if _, dup := batches[saved.ID]; dup {
			return ErrBadSnapshot
		}
		if !validBatchState(saved.State) || len(saved.Entries) == 0 {
			return ErrBadSnapshot
		}
		entries := make([]BatchEntry, len(saved.Entries))
		for i, savedEntry := range saved.Entries {
			record, ok := chains[savedEntry.ChainID]
			if !ok || record.key != savedEntry.Key {
				return ErrBadSnapshot
			}
			entry := savedEntry
			entry.Value = cloneBytes(savedEntry.Value)
			entries[i] = entry
		}
		batches[saved.ID] = &batchRecord{
			id:       saved.ID,
			entries:  entries,
			state:    saved.State,
			attempts: saved.Attempts,
		}
	}
	if snapshot.PendingBytes < 0 || snapshot.PendingBytes != queuedBytes {
		return ErrBadSnapshot
	}

	m.chains = chains
	m.open = open
	m.batches = batches
	m.chainSeq = snapshot.ChainSeq
	m.batchSeq = snapshot.BatchSeq
	m.lastSubmitSeq = snapshot.LastSubmitSeq
	m.pendingBytes = snapshot.PendingBytes
	return nil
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
	case ChainStateRequeued:
		state = EntryStatePending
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

// collectableChainIDs returns the chains SealBatch must gather: open
// collecting chains and entries waiting to be sent, ordered by their first
// submit sequence. Chains already inside a batch stay where they are.
func (m *CacheWritebackMerger) collectableChainIDs() []int {
	ids := make([]int, 0, len(m.chains))
	for id, record := range m.chains {
		if record.state == ChainStateCollecting || record.state == ChainStateReady ||
			record.state == ChainStateRequeued {
			ids = append(ids, id)
		}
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

// queuedChainCount counts the chains that still need a batch slot: open
// chains and entries waiting to be sent. In-flight and clean chains do not
// count because they already left or finished the queue.
func (m *CacheWritebackMerger) queuedChainCount() int {
	count := 0
	for _, record := range m.chains {
		if record.state == ChainStateCollecting || record.state == ChainStateReady ||
			record.state == ChainStateRequeued {
			count++
		}
	}
	return count
}

func (m *CacheWritebackMerger) newChain(key string, value []byte, submitSeq uint64) *chainRecord {
	m.chainSeq++
	record := &chainRecord{
		id:             m.chainSeq,
		key:            key,
		value:          cloneBytes(value),
		mergeCount:     1,
		depth:          1,
		firstSubmitSeq: submitSeq,
		lastSubmitSeq:  submitSeq,
		state:          ChainStateCollecting,
	}
	m.chains[record.id] = record
	m.open[key] = record.id
	return record
}

// rolloverChain seals a chain that reached the merge depth as a ready entry
// and opens a fresh chain for the same key with the newest value.
func (m *CacheWritebackMerger) rolloverChain(old *chainRecord, value []byte, submitSeq uint64) *chainRecord {
	old.state = ChainStateReady
	old.batchID = ""
	delete(m.open, old.key)

	record := m.newChain(old.key, value, submitSeq)
	m.pendingBytes += int64(len(value))
	m.lastSubmitSeq = submitSeq
	return record
}

func validChainState(state string) bool {
	switch state {
	case ChainStateCollecting, ChainStateReady, ChainStateInBatch,
		ChainStateRequeued, ChainStateClean:
		return true
	}
	return false
}

func validBatchState(state string) bool {
	switch state {
	case BatchStateSealed, BatchStateSending, BatchStateAcknowledged, BatchStateRejected:
		return true
	}
	return false
}
