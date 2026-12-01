package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch54-go-app-cache-03"
)

func newMerger(depth, entries int, maxBytes int64) *impl.CacheWritebackMerger {
	return impl.NewCacheWritebackMerger(impl.MergerConfig{
		MaxMergeDepth:   depth,
		MaxBatchEntries: entries,
		MaxQueueBytes:   maxBytes,
	})
}

func mustMarkDirty(t *testing.T, m *impl.CacheWritebackMerger, key, value string, seq uint64) impl.MergeChain {
	t.Helper()
	chain, err := m.MarkDirty(key, []byte(value), seq)
	if err != nil {
		t.Fatalf("MarkDirty(%q, %q, %d) failed: %v", key, value, seq, err)
	}
	return chain
}

func entryKeys(entries []impl.BatchEntry) []string {
	keys := make([]string, len(entries))
	for i, e := range entries {
		keys[i] = e.Key
	}
	return keys
}

func TestMarkDirtyValidatesKeyAndSequence(t *testing.T) {
	m := newMerger(8, 256, 1<<20)
	if _, err := m.MarkDirty("  ", []byte("v"), 1); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank key error = %v, want ErrInvalidKey", err)
	}
	if _, err := m.MarkDirty("k", []byte("v"), 0); !errors.Is(err, impl.ErrInvalidSubmitSeq) {
		t.Fatalf("zero sequence error = %v, want ErrInvalidSubmitSeq", err)
	}
	chain := mustMarkDirty(t, m, "k", "v1", 1)
	if chain.MergeCount != 1 || chain.Depth != 1 || string(chain.Value) != "v1" {
		t.Fatalf("first chain = %+v, want one write with v1", chain)
	}
	if chain.State != impl.ChainStateCollecting {
		t.Fatalf("first chain state = %q, want %q", chain.State, impl.ChainStateCollecting)
	}
	if _, err := m.MarkDirty("other", []byte("v"), 1); !errors.Is(err, impl.ErrInvalidSubmitSeq) {
		t.Fatalf("duplicate sequence error = %v, want ErrInvalidSubmitSeq", err)
	}
}

func TestSameKeyMergeKeepsLatestValueAndCount(t *testing.T) {
	m := newMerger(8, 256, 1<<20)
	for i, value := range []string{"v1", "v2", "v3", "v4", "v5"} {
		mustMarkDirty(t, m, "k", value, uint64(i+1))
	}
	chain, ok := m.Chain("k")
	if !ok {
		t.Fatal("Chain(k) missing")
	}
	if chain.MergeCount != 5 || chain.Depth != 5 {
		t.Fatalf("chain counts = merge %d depth %d, want 5 and 5", chain.MergeCount, chain.Depth)
	}
	if string(chain.Value) != "v5" {
		t.Fatalf("chain value = %q, want v5", chain.Value)
	}
	if got := m.MergeCount("k"); got != 5 {
		t.Fatalf("MergeCount(k) = %d, want 5", got)
	}
	entries := m.PendingEntries()
	if len(entries) != 1 {
		t.Fatalf("pending entries = %v, want exactly one", entryKeys(entries))
	}
	if entries[0].MergeCount != 5 || string(entries[0].Value) != "v5" || entries[0].SubmitSeq != 1 {
		t.Fatalf("pending entry = %+v, want five merges anchored at sequence 1", entries[0])
	}
}

func TestMergeDepthLimitSealsAndStartsNewChain(t *testing.T) {
	m := newMerger(3, 256, 1<<20)
	for i, value := range []string{"v1", "v2", "v3", "v4"} {
		mustMarkDirty(t, m, "k", value, uint64(i+1))
	}
	chain, ok := m.Chain("k")
	if !ok {
		t.Fatal("Chain(k) missing after depth seal")
	}
	if chain.MergeCount != 1 || string(chain.Value) != "v4" {
		t.Fatalf("new chain = %+v, want one write with v4", chain)
	}
	entries := m.PendingEntries()
	if len(entries) != 2 {
		t.Fatalf("pending entries = %v, want sealed chain plus open chain", entryKeys(entries))
	}
	if string(entries[0].Value) != "v3" || entries[0].MergeCount != 3 || entries[0].State != impl.EntryStateReady {
		t.Fatalf("sealed entry = %+v, want v3 with three merges and ready state", entries[0])
	}
	if string(entries[1].Value) != "v4" || entries[1].MergeCount != 1 || entries[1].State != impl.EntryStatePending {
		t.Fatalf("open entry = %+v, want v4 with one merge and pending state", entries[1])
	}
	stats := m.QueueStats()
	if stats.OpenChains != 1 || stats.PendingEntries != 2 {
		t.Fatalf("queue stats = %+v, want one open chain and two pending entries", stats)
	}
}

func TestMergeDepthAtLimitStaysCollecting(t *testing.T) {
	m := newMerger(3, 256, 1<<20)
	for i, value := range []string{"v1", "v2", "v3"} {
		mustMarkDirty(t, m, "k", value, uint64(i+1))
	}
	chain, ok := m.Chain("k")
	if !ok || chain.MergeCount != 3 || string(chain.Value) != "v3" {
		t.Fatalf("chain at limit = %+v (ok=%v), want three merges with v3", chain, ok)
	}
	entries := m.PendingEntries()
	if len(entries) != 1 || entries[0].State != impl.EntryStatePending {
		t.Fatalf("pending entries = %+v, want one collecting entry", entries)
	}
	if entries[0].MergeCount != 3 {
		t.Fatalf("collecting entry merge count = %d, want 3", entries[0].MergeCount)
	}
}

func TestSealBatchOrdersEntriesBySubmitSequence(t *testing.T) {
	m := newMerger(8, 256, 1<<20)
	mustMarkDirty(t, m, "b", "vb", 1)
	mustMarkDirty(t, m, "a", "va", 2)
	mustMarkDirty(t, m, "c", "vc", 3)

	batch, err := m.SealBatch()
	if err != nil {
		t.Fatalf("SealBatch failed: %v", err)
	}
	if len(batch.Entries) != 3 {
		t.Fatalf("batch entries = %v, want three", entryKeys(batch.Entries))
	}
	want := []string{"b", "a", "c"}
	if got := entryKeys(batch.Entries); !reflect.DeepEqual(got, want) {
		t.Fatalf("batch order = %v, want %v", got, want)
	}
	if batch.State != impl.BatchStateSealed {
		t.Fatalf("batch state = %q, want %q", batch.State, impl.BatchStateSealed)
	}
	for _, entry := range batch.Entries {
		if entry.State != impl.EntryStateInBatch {
			t.Fatalf("entry %q state = %q, want %q", entry.Key, entry.State, impl.EntryStateInBatch)
		}
	}
	if _, again := m.SealBatch(); !errors.Is(again, impl.ErrNothingToSeal) {
		t.Fatalf("second SealBatch error = %v, want ErrNothingToSeal", again)
	}
	if _, empty := newMerger(8, 256, 1<<20).SealBatch(); !errors.Is(empty, impl.ErrNothingToSeal) {
		t.Fatalf("empty SealBatch error = %v, want ErrNothingToSeal", empty)
	}
}

func TestBatchEntryLimitRejectsNewKey(t *testing.T) {
	m := newMerger(8, 2, 1<<20)
	mustMarkDirty(t, m, "a", "va", 1)
	mustMarkDirty(t, m, "b", "vb", 2)
	if _, err := m.MarkDirty("c", []byte("vc"), 3); !errors.Is(err, impl.ErrBatchFull) {
		t.Fatalf("third key error = %v, want ErrBatchFull", err)
	}
	if _, ok := m.Chain("c"); ok {
		t.Fatal("rejected key c unexpectedly has a chain")
	}
	batch, err := m.SealBatch()
	if err != nil {
		t.Fatalf("SealBatch failed: %v", err)
	}
	if len(batch.Entries) != 2 {
		t.Fatalf("batch entries = %v, want two", entryKeys(batch.Entries))
	}
}

func TestSendBatchTransitions(t *testing.T) {
	m := newMerger(8, 256, 1<<20)
	mustMarkDirty(t, m, "a", "va", 1)
	batch, err := m.SealBatch()
	if err != nil {
		t.Fatalf("SealBatch failed: %v", err)
	}
	sent, err := m.SendBatch(batch.ID)
	if err != nil {
		t.Fatalf("SendBatch failed: %v", err)
	}
	if sent.State != impl.BatchStateSending || sent.Attempts != 1 {
		t.Fatalf("sent batch = %+v, want sending with one attempt", sent)
	}
	if len(sent.Entries) != 1 || sent.Entries[0].Attempts != 1 {
		t.Fatalf("sent entries = %+v, want one attempt recorded", sent.Entries)
	}
	if _, err := m.SendBatch(batch.ID); !errors.Is(err, impl.ErrBatchState) {
		t.Fatalf("second SendBatch error = %v, want ErrBatchState", err)
	}
	if _, err := m.SendBatch("batch-missing"); !errors.Is(err, impl.ErrBatchNotFound) {
		t.Fatalf("unknown SendBatch error = %v, want ErrBatchNotFound", err)
	}
}

func TestAcknowledgeBatchReleasesQueue(t *testing.T) {
	m := newMerger(8, 256, 1<<20)
	mustMarkDirty(t, m, "a", "va", 1)
	mustMarkDirty(t, m, "b", "vb", 2)
	batch, err := m.SealBatch()
	if err != nil {
		t.Fatalf("SealBatch failed: %v", err)
	}
	if _, err := m.SendBatch(batch.ID); err != nil {
		t.Fatalf("SendBatch failed: %v", err)
	}
	acked, err := m.AcknowledgeBatch(batch.ID)
	if err != nil {
		t.Fatalf("AcknowledgeBatch failed: %v", err)
	}
	if acked.State != impl.BatchStateAcknowledged {
		t.Fatalf("acknowledged state = %q, want %q", acked.State, impl.BatchStateAcknowledged)
	}
	for _, entry := range acked.Entries {
		if entry.State != impl.EntryStateClean {
			t.Fatalf("entry %q state = %q, want clean", entry.Key, entry.State)
		}
	}
	if got := m.PendingEntries(); len(got) != 0 {
		t.Fatalf("pending entries after ack = %v, want none", entryKeys(got))
	}
	stats := m.QueueStats()
	if stats.PendingEntries != 0 || stats.PendingBytes != 0 {
		t.Fatalf("queue stats after ack = %+v, want empty", stats)
	}
	if _, err := m.AcknowledgeBatch(batch.ID); !errors.Is(err, impl.ErrBatchState) {
		t.Fatalf("second AcknowledgeBatch error = %v, want ErrBatchState", err)
	}
}

func TestRejectBatchRequeuesWholeBatchInOrder(t *testing.T) {
	m := newMerger(8, 256, 1<<20)
	mustMarkDirty(t, m, "b", "vb", 1)
	mustMarkDirty(t, m, "a", "va", 2)
	batch, err := m.SealBatch()
	if err != nil {
		t.Fatalf("SealBatch failed: %v", err)
	}
	if _, err := m.SendBatch(batch.ID); err != nil {
		t.Fatalf("SendBatch failed: %v", err)
	}
	rollback, err := m.RejectBatch(batch.ID, []string{"a", "b"})
	if err != nil {
		t.Fatalf("RejectBatch failed: %v", err)
	}
	wantOrder := []string{"b", "a"}
	if !reflect.DeepEqual(rollback.Requeued, wantOrder) {
		t.Fatalf("requeued order = %v, want %v", rollback.Requeued, wantOrder)
	}
	if !reflect.DeepEqual(rollback.RetrySubset, wantOrder) {
		t.Fatalf("retry subset = %v, want original order %v", rollback.RetrySubset, wantOrder)
	}
	if len(rollback.Deferred) != 0 {
		t.Fatalf("deferred subset = %v, want empty", rollback.Deferred)
	}
	state, ok := m.BatchState(batch.ID)
	if !ok || state.State != impl.BatchStateRejected {
		t.Fatalf("batch state = %+v (ok=%v), want rejected", state, ok)
	}
	entries := m.PendingEntries()
	if got := entryKeys(entries); !reflect.DeepEqual(got, wantOrder) {
		t.Fatalf("pending order after rejection = %v, want %v", got, wantOrder)
	}
	for _, entry := range entries {
		if entry.State != impl.EntryStatePending {
			t.Fatalf("entry %q state = %q, want pending", entry.Key, entry.State)
		}
	}
}

func TestRejectedBatchCannotSendOrAcknowledge(t *testing.T) {
	m := newMerger(8, 256, 1<<20)
	mustMarkDirty(t, m, "a", "va", 1)
	batch, err := m.SealBatch()
	if err != nil {
		t.Fatalf("SealBatch failed: %v", err)
	}
	if _, err := m.SendBatch(batch.ID); err != nil {
		t.Fatalf("SendBatch failed: %v", err)
	}
	if _, err := m.RejectBatch(batch.ID, []string{"a"}); err != nil {
		t.Fatalf("RejectBatch failed: %v", err)
	}
	if _, err := m.SendBatch(batch.ID); !errors.Is(err, impl.ErrBatchState) {
		t.Fatalf("SendBatch after reject error = %v, want ErrBatchState", err)
	}
	if _, err := m.AcknowledgeBatch(batch.ID); !errors.Is(err, impl.ErrBatchState) {
		t.Fatalf("AcknowledgeBatch after reject error = %v, want ErrBatchState", err)
	}
}

func TestResealAfterRejectionKeepsSubmitOrder(t *testing.T) {
	m := newMerger(8, 256, 1<<20)
	mustMarkDirty(t, m, "a", "va", 1)
	mustMarkDirty(t, m, "b", "vb", 2)
	first, err := m.SealBatch()
	if err != nil {
		t.Fatalf("first SealBatch failed: %v", err)
	}
	if _, err := m.SendBatch(first.ID); err != nil {
		t.Fatalf("SendBatch failed: %v", err)
	}
	if _, err := m.RejectBatch(first.ID, []string{"a", "b"}); err != nil {
		t.Fatalf("RejectBatch failed: %v", err)
	}

	second, err := m.SealBatch()
	if err != nil {
		t.Fatalf("second SealBatch failed: %v", err)
	}
	if got, want := entryKeys(second.Entries), []string{"a", "b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("re-sealed order = %v, want %v", got, want)
	}
	if second.Entries[0].Attempts != 1 || second.Entries[1].Attempts != 1 {
		t.Fatalf("entry attempts = %d/%d, want 1/1 carried from the rejected send",
			second.Entries[0].Attempts, second.Entries[1].Attempts)
	}
	if second.Attempts != 0 {
		t.Fatalf("new batch attempts = %d, want 0 before send", second.Attempts)
	}
}

func TestNewWriteAfterRejectionStartsNewChain(t *testing.T) {
	m := newMerger(8, 256, 1<<20)
	mustMarkDirty(t, m, "k", "old", 1)
	batch, err := m.SealBatch()
	if err != nil {
		t.Fatalf("SealBatch failed: %v", err)
	}
	if _, err := m.SendBatch(batch.ID); err != nil {
		t.Fatalf("SendBatch failed: %v", err)
	}
	if _, err := m.RejectBatch(batch.ID, []string{"k"}); err != nil {
		t.Fatalf("RejectBatch failed: %v", err)
	}
	chain := mustMarkDirty(t, m, "k", "new", 2)
	if chain.MergeCount != 1 || string(chain.Value) != "new" {
		t.Fatalf("new chain = %+v, want a fresh chain with new", chain)
	}
	entries := m.PendingEntries()
	if len(entries) != 2 {
		t.Fatalf("pending entries = %v, want old requeued entry plus new chain", entryKeys(entries))
	}
	if string(entries[0].Value) != "old" || string(entries[1].Value) != "new" {
		t.Fatalf("pending values = %q/%q, want old then new", entries[0].Value, entries[1].Value)
	}
	if state, _ := m.BatchState(batch.ID); state.State != impl.BatchStateRejected {
		t.Fatalf("old batch state = %q, want rejected", state.State)
	}
}

func TestQueueByteLimitRejectsNewEntry(t *testing.T) {
	m := newMerger(8, 256, 8)
	mustMarkDirty(t, m, "a", "12345", 1)
	mustMarkDirty(t, m, "a", "1234", 2)
	if _, err := m.MarkDirty("b", []byte("12345"), 3); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("overflow key error = %v, want ErrQueueFull", err)
	}
	if _, ok := m.Chain("b"); ok {
		t.Fatal("rejected key b unexpectedly has a chain")
	}
	stats := m.QueueStats()
	if stats.PendingEntries != 1 || stats.PendingBytes != 4 {
		t.Fatalf("queue stats after rejection = %+v, want one entry and four bytes", stats)
	}
	mustMarkDirty(t, m, "b", "1234", 4)
	stats = m.QueueStats()
	if stats.PendingEntries != 2 || stats.PendingBytes != 8 {
		t.Fatalf("queue stats at limit = %+v, want two entries and eight bytes", stats)
	}
}

func TestSnapshotRestoreChainsBatchesAndQueue(t *testing.T) {
	m := newMerger(8, 256, 1<<20)
	mustMarkDirty(t, m, "a", "va", 1)
	mustMarkDirty(t, m, "b", "vb", 2)
	batch, err := m.SealBatch()
	if err != nil {
		t.Fatalf("SealBatch failed: %v", err)
	}
	if _, err := m.SendBatch(batch.ID); err != nil {
		t.Fatalf("SendBatch failed: %v", err)
	}
	mustMarkDirty(t, m, "c", "vc", 3)
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newMerger(8, 256, 1<<20)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := restored.BatchState(batch.ID)
	if !ok || state.State != impl.BatchStateSending || state.Attempts != 1 {
		t.Fatalf("restored batch = %+v (ok=%v), want sending with one attempt", state, ok)
	}
	chain, ok := restored.Chain("c")
	if !ok || string(chain.Value) != "vc" || chain.MergeCount != 1 {
		t.Fatalf("restored chain c = %+v (ok=%v), want vc with one merge", chain, ok)
	}
	entries := restored.PendingEntries()
	if got, want := entryKeys(entries), []string{"a", "b", "c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("restored pending order = %v, want %v", got, want)
	}
	if _, err := restored.AcknowledgeBatch(batch.ID); err != nil {
		t.Fatalf("AcknowledgeBatch after restore failed: %v", err)
	}
	if got := entryKeys(restored.PendingEntries()); !reflect.DeepEqual(got, []string{"c"}) {
		t.Fatalf("pending after restored ack = %v, want [c]", got)
	}
	if err := restored.Restore([]byte(`{"chains":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if chain, ok := restored.Chain("c"); !ok || string(chain.Value) != "vc" {
		t.Fatalf("chain c after malformed restore = %+v (ok=%v), want intact", chain, ok)
	}
}

func TestRejectedQueueResealsAndAcknowledges(t *testing.T) {
	m := newMerger(8, 256, 1<<20)
	mustMarkDirty(t, m, "a", "va", 1)
	first, err := m.SealBatch()
	if err != nil {
		t.Fatalf("first SealBatch failed: %v", err)
	}
	if _, err := m.SendBatch(first.ID); err != nil {
		t.Fatalf("SendBatch failed: %v", err)
	}
	if _, err := m.RejectBatch(first.ID, []string{"a"}); err != nil {
		t.Fatalf("RejectBatch failed: %v", err)
	}
	second, err := m.SealBatch()
	if err != nil {
		t.Fatalf("second SealBatch failed: %v", err)
	}
	if _, err := m.SendBatch(second.ID); err != nil {
		t.Fatalf("second SendBatch failed: %v", err)
	}
	acked, err := m.AcknowledgeBatch(second.ID)
	if err != nil {
		t.Fatalf("AcknowledgeBatch failed: %v", err)
	}
	if acked.State != impl.BatchStateAcknowledged {
		t.Fatalf("final batch state = %q, want acknowledged", acked.State)
	}
	if got := m.PendingEntries(); len(got) != 0 {
		t.Fatalf("pending entries = %v, want empty", entryKeys(got))
	}
	stats := m.QueueStats()
	if stats.PendingEntries != 0 || stats.PendingBytes != 0 || stats.OpenChains != 0 {
		t.Fatalf("final queue stats = %+v, want all zero", stats)
	}
}
