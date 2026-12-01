package task

import (
	"errors"
	"testing"

	impl "gsb/batch54-go-app-cache-09"
)

func newAccounting(cfg impl.AccountingConfig) *impl.CacheEntryAccounting {
	if cfg.MaxEntryBytes == 0 {
		cfg.MaxEntryBytes = 1024
	}
	if cfg.MaxTotalBytes == 0 {
		cfg.MaxTotalBytes = 4096
	}
	if cfg.MaxEntries == 0 {
		cfg.MaxEntries = 16
	}
	return impl.NewCacheEntryAccounting(cfg)
}

func mustBeginWrite(t *testing.T, a *impl.CacheEntryAccounting, key string, size int64) impl.EntryReservation {
	t.Helper()
	res, err := a.BeginWrite(key, size)
	if err != nil {
		t.Fatalf("BeginWrite(%q,%d) failed: %v", key, size, err)
	}
	return res
}

func mustCommitWrite(t *testing.T, a *impl.CacheEntryAccounting, key string, writeSeq uint64) impl.EntryRecord {
	t.Helper()
	rec, err := a.CommitWrite(key, writeSeq)
	if err != nil {
		t.Fatalf("CommitWrite(%q,%d) failed: %v", key, writeSeq, err)
	}
	return rec
}

func mustActiveEntry(t *testing.T, a *impl.CacheEntryAccounting, key string, size int64) impl.EntryRecord {
	t.Helper()
	res := mustBeginWrite(t, a, key, size)
	return mustCommitWrite(t, a, key, res.WriteSeq)
}

func TestBeginWriteReservesCapacity(t *testing.T) {
	a := newAccounting(impl.AccountingConfig{})

	res, err := a.BeginWrite("k-1", 100)
	if err != nil {
		t.Fatalf("BeginWrite(k-1,100) failed: %v", err)
	}
	if res.WriteSeq != 1 {
		t.Fatalf("first write sequence = %d, want 1", res.WriteSeq)
	}
	if res.Key != "k-1" || res.Size != 100 {
		t.Fatalf("reservation = %+v, want k-1/100", res)
	}
	usage := a.Usage()
	if usage.Entries != 0 || usage.Bytes != 0 || usage.Reserved != 100 || usage.Releases != 0 {
		t.Fatalf("usage after reserve = %+v, want 0 entries / 0 bytes / 100 reserved", usage)
	}
	if next := mustBeginWrite(t, a, "k-1", 50); next.WriteSeq != 2 {
		t.Fatalf("second write sequence = %d, want 2", next.WriteSeq)
	}
	if _, err := a.BeginWrite("   ", 10); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank key error = %v, want ErrInvalidKey", err)
	}
	if _, err := a.BeginWrite("k-2", 0); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("zero size error = %v, want ErrInvalidSize", err)
	}
	if _, err := a.BeginWrite("k-2", -3); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("negative size error = %v, want ErrInvalidSize", err)
	}
	if _, err := a.BeginWrite("k-2", 2000); !errors.Is(err, impl.ErrEntryTooLarge) {
		t.Fatalf("oversize entry error = %v, want ErrEntryTooLarge", err)
	}
}

func TestCommitWriteActivatesEntry(t *testing.T) {
	a := newAccounting(impl.AccountingConfig{})
	res := mustBeginWrite(t, a, "k-1", 100)

	rec := mustCommitWrite(t, a, "k-1", res.WriteSeq)
	if rec.State != impl.EntryStateActive {
		t.Fatalf("committed state = %q, want %q", rec.State, impl.EntryStateActive)
	}
	if rec.Size != 100 || rec.WriteSeq != 1 {
		t.Fatalf("committed record = %+v, want size 100 seq 1", rec)
	}
	usage := a.Usage()
	if usage.Entries != 1 || usage.Bytes != 100 || usage.Reserved != 0 {
		t.Fatalf("usage after commit = %+v, want 1 entry / 100 bytes / 0 reserved", usage)
	}
	if _, err := a.CommitWrite("k-1", 1); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second commit error = %v, want ErrStateConflict", err)
	}
}

func TestCommitWriteRejectsUnknownIdentity(t *testing.T) {
	a := newAccounting(impl.AccountingConfig{})
	mustBeginWrite(t, a, "k-1", 40)

	if _, err := a.CommitWrite("k-1", 99); !errors.Is(err, impl.ErrWriteNotFound) {
		t.Fatalf("unknown sequence error = %v, want ErrWriteNotFound", err)
	}
	if _, err := a.CommitWrite("k-other", 1); !errors.Is(err, impl.ErrWriteNotFound) {
		t.Fatalf("mismatched key error = %v, want ErrWriteNotFound", err)
	}
	if err := a.AbortWrite("k-1", 77); !errors.Is(err, impl.ErrWriteNotFound) {
		t.Fatalf("abort unknown sequence error = %v, want ErrWriteNotFound", err)
	}
}

func TestAbortWriteRollsBackReservation(t *testing.T) {
	a := newAccounting(impl.AccountingConfig{})
	res := mustBeginWrite(t, a, "k-1", 100)

	if err := a.AbortWrite("k-1", res.WriteSeq); err != nil {
		t.Fatalf("AbortWrite failed: %v", err)
	}
	usage := a.Usage()
	if usage.Reserved != 0 || usage.Bytes != 0 || usage.Entries != 0 {
		t.Fatalf("usage after abort = %+v, want empty", usage)
	}
	rec, ok := a.EntryState("k-1", res.WriteSeq)
	if !ok {
		t.Fatal("aborted record not found")
	}
	if rec.State != impl.EntryStateReleased || rec.Reason != impl.ReasonAborted {
		t.Fatalf("aborted record = %+v, want released/aborted", rec)
	}
	if err := a.AbortWrite("k-1", res.WriteSeq); !errors.Is(err, impl.ErrStateConflict) {
		t.Fatalf("second abort error = %v, want ErrStateConflict", err)
	}
}

func TestOverwriteShrinksOccupancy(t *testing.T) {
	a := newAccounting(impl.AccountingConfig{})
	first := mustActiveEntry(t, a, "k-1", 10)
	if first.WriteSeq != 1 {
		t.Fatalf("first active sequence = %d, want 1", first.WriteSeq)
	}

	res, err := a.Overwrite("k-1", 4)
	if err != nil {
		t.Fatalf("Overwrite(k-1,4) failed: %v", err)
	}
	if res.NewWriteSeq != 2 || res.ReleasedWriteSeq != 1 {
		t.Fatalf("overwrite sequences = %d/%d, want 2/1", res.NewWriteSeq, res.ReleasedWriteSeq)
	}
	if res.BytesBefore != 10 || res.BytesAfter != 4 {
		t.Fatalf("overwrite bytes = %d->%d, want 10->4", res.BytesBefore, res.BytesAfter)
	}
	usage := a.Usage()
	if usage.Bytes != 4 || usage.Entries != 1 {
		t.Fatalf("usage after overwrite = %+v, want 1 entry / 4 bytes", usage)
	}
	old, ok := a.EntryState("k-1", 1)
	if !ok {
		t.Fatal("overwritten record not found")
	}
	if old.State != impl.EntryStateReleased || old.Reason != impl.ReasonOverwritten || old.Size != 10 {
		t.Fatalf("overwritten record = %+v, want released/overwritten size 10", old)
	}
}

func TestOverwriteKeepsBothIdentities(t *testing.T) {
	a := newAccounting(impl.AccountingConfig{})
	mustActiveEntry(t, a, "k-1", 8)
	if _, err := a.Overwrite("k-1", 3); err != nil {
		t.Fatalf("first Overwrite failed: %v", err)
	}
	res, err := a.Overwrite("k-1", 6)
	if err != nil {
		t.Fatalf("second Overwrite failed: %v", err)
	}
	if res.NewWriteSeq != 3 || res.BytesBefore != 3 || res.BytesAfter != 6 {
		t.Fatalf("second overwrite = %+v, want seq 3 / 3->6", res)
	}

	records := a.Records()
	if len(records) != 3 {
		t.Fatalf("records = %d, want 3", len(records))
	}
	for i, want := range []uint64{1, 2, 3} {
		if records[i].WriteSeq != want {
			t.Fatalf("records[%d].WriteSeq = %d, want %d", i, records[i].WriteSeq, want)
		}
	}
	if records[0].Reason != impl.ReasonOverwritten || records[1].Reason != impl.ReasonOverwritten {
		t.Fatalf("overwritten reasons = %q/%q, want overwritten twice", records[0].Reason, records[1].Reason)
	}
	if records[2].State != impl.EntryStateActive {
		t.Fatalf("latest record state = %q, want active", records[2].State)
	}
	if usage := a.Usage(); usage.Bytes != 6 {
		t.Fatalf("usage bytes = %d, want 6", usage.Bytes)
	}
}

func TestOverwriteRejectsOversizeEntry(t *testing.T) {
	a := newAccounting(impl.AccountingConfig{MaxEntryBytes: 32})
	mustActiveEntry(t, a, "k-1", 10)

	if _, err := a.Overwrite("k-1", 64); !errors.Is(err, impl.ErrEntryTooLarge) {
		t.Fatalf("oversize overwrite error = %v, want ErrEntryTooLarge", err)
	}
	rec, ok := a.EntryState("k-1", 1)
	if !ok || rec.State != impl.EntryStateActive || rec.Size != 10 {
		t.Fatalf("entry after refused overwrite = %+v, want active size 10", rec)
	}
	if usage := a.Usage(); usage.Bytes != 10 || usage.Entries != 1 {
		t.Fatalf("usage after refused overwrite = %+v, want 1 entry / 10 bytes", usage)
	}
	if _, err := a.Overwrite("k-missing", 4); !errors.Is(err, impl.ErrWriteNotFound) {
		t.Fatalf("overwrite without active entry error = %v, want ErrWriteNotFound", err)
	}
}

func TestTotalCapacityRejectsNewEntry(t *testing.T) {
	a := newAccounting(impl.AccountingConfig{MaxTotalBytes: 100})
	mustActiveEntry(t, a, "k-1", 100)

	if _, err := a.BeginWrite("k-2", 1); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("over capacity error = %v, want ErrCapacityExceeded", err)
	}
	if usage := a.Usage(); usage.Bytes != 100 || usage.Entries != 1 {
		t.Fatalf("usage after refused write = %+v, want 1 entry / 100 bytes", usage)
	}
	if _, err := a.Overwrite("k-1", 50); err != nil {
		t.Fatalf("shrinking overwrite failed: %v", err)
	}
	if usage := a.Usage(); usage.Bytes != 50 {
		t.Fatalf("usage after shrinking overwrite = %d, want 50", usage.Bytes)
	}
	if _, err := a.BeginWrite("k-2", 51); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("over capacity after shrink error = %v, want ErrCapacityExceeded", err)
	}
}

func TestEntryCountLimit(t *testing.T) {
	a := newAccounting(impl.AccountingConfig{MaxEntries: 2})
	mustActiveEntry(t, a, "k-1", 1)
	mustActiveEntry(t, a, "k-2", 1)

	if _, err := a.BeginWrite("k-3", 1); !errors.Is(err, impl.ErrEntryLimit) {
		t.Fatalf("over entry count error = %v, want ErrEntryLimit", err)
	}
	if _, err := a.Overwrite("k-1", 2); err != nil {
		t.Fatalf("overwrite at entry cap failed: %v", err)
	}
	if usage := a.Usage(); usage.Entries != 2 {
		t.Fatalf("entries at cap = %d, want 2", usage.Entries)
	}
}

func TestExpireReleasesOnce(t *testing.T) {
	a := newAccounting(impl.AccountingConfig{})
	mustActiveEntry(t, a, "k-1", 12)

	res, err := a.Expire("k-1", 1)
	if err != nil {
		t.Fatalf("Expire(k-1,1) failed: %v", err)
	}
	if !res.Released || res.AlreadyReleased {
		t.Fatalf("first expire = %+v, want released and not already", res)
	}
	if res.BytesBefore != 12 || res.BytesAfter != 0 {
		t.Fatalf("first expire bytes = %d->%d, want 12->0", res.BytesBefore, res.BytesAfter)
	}
	if usage := a.Usage(); usage.Bytes != 0 || usage.Entries != 0 || usage.Releases != 1 {
		t.Fatalf("usage after expire = %+v, want empty with one release", usage)
	}

	again, err := a.Expire("k-1", 1)
	if err != nil {
		t.Fatalf("second Expire failed: %v", err)
	}
	if again.Released || !again.AlreadyReleased {
		t.Fatalf("second expire = %+v, want already released", again)
	}
	if again.BytesBefore != 0 || again.BytesAfter != 0 {
		t.Fatalf("second expire bytes = %d->%d, want 0->0", again.BytesBefore, again.BytesAfter)
	}
	if usage := a.Usage(); usage.Releases != 1 || usage.Bytes != 0 {
		t.Fatalf("usage after second expire = %+v, want one release and zero bytes", usage)
	}
}

func TestExpireThenDeleteDoesNotDoubleRelease(t *testing.T) {
	a := newAccounting(impl.AccountingConfig{})
	mustActiveEntry(t, a, "k-1", 12)

	if _, err := a.Expire("k-1", 1); err != nil {
		t.Fatalf("Expire(k-1,1) failed: %v", err)
	}
	res, err := a.Delete("k-1", 1)
	if err != nil {
		t.Fatalf("Delete(k-1,1) failed: %v", err)
	}
	if res.Released || !res.AlreadyReleased {
		t.Fatalf("delete after expire = %+v, want already released", res)
	}
	if usage := a.Usage(); usage.Releases != 1 || usage.Bytes != 0 || usage.Entries != 0 {
		t.Fatalf("usage after expire then delete = %+v, want one release", usage)
	}

	mustActiveEntry(t, a, "k-2", 5)
	del, err := a.Delete("k-2", 2)
	if err != nil {
		t.Fatalf("Delete(k-2,2) failed: %v", err)
	}
	if !del.Released || del.BytesBefore != 5 || del.BytesAfter != 0 {
		t.Fatalf("delete active entry = %+v, want released 5->0", del)
	}
	if usage := a.Usage(); usage.Releases != 2 {
		t.Fatalf("release count = %d, want 2", usage.Releases)
	}
}

func TestReleaseAddressesEntryIdentity(t *testing.T) {
	a := newAccounting(impl.AccountingConfig{})
	mustActiveEntry(t, a, "k-1", 10)
	if _, err := a.Overwrite("k-1", 4); err != nil {
		t.Fatalf("Overwrite(k-1,4) failed: %v", err)
	}

	res, err := a.Delete("k-1", 1)
	if err != nil {
		t.Fatalf("Delete(k-1,1) failed: %v", err)
	}
	if res.Released || !res.AlreadyReleased {
		t.Fatalf("delete released identity = %+v, want already released", res)
	}
	if usage := a.Usage(); usage.Bytes != 4 {
		t.Fatalf("bytes after deleting old identity = %d, want 4", usage.Bytes)
	}
	if rec, ok := a.EntryState("k-1", 2); !ok || rec.State != impl.EntryStateActive {
		t.Fatalf("current identity = %+v, want active", rec)
	}
	if _, err := a.Delete("k-1", 99); !errors.Is(err, impl.ErrWriteNotFound) {
		t.Fatalf("delete unknown identity error = %v, want ErrWriteNotFound", err)
	}
	cur, err := a.Delete("k-1", 2)
	if err != nil {
		t.Fatalf("Delete(k-1,2) failed: %v", err)
	}
	if !cur.Released || cur.BytesBefore != 4 || cur.BytesAfter != 0 {
		t.Fatalf("delete current identity = %+v, want released 4->0", cur)
	}
}

func TestEntryStateReportsCommittedLifecycle(t *testing.T) {
	a := newAccounting(impl.AccountingConfig{})
	mustActiveEntry(t, a, "k-1", 10)

	rec, ok := a.EntryState("k-1", 1)
	if !ok || rec.State != impl.EntryStateActive || rec.Reason != "" {
		t.Fatalf("active record = %+v, want active without reason", rec)
	}
	if _, err := a.Expire("k-1", 1); err != nil {
		t.Fatalf("Expire(k-1,1) failed: %v", err)
	}
	rec, ok = a.EntryState("k-1", 1)
	if !ok || rec.State != impl.EntryStateReleased || rec.Reason != impl.ReasonExpired {
		t.Fatalf("released record = %+v, want released/expired", rec)
	}
	if rec.Key != "k-1" || rec.Size != 10 {
		t.Fatalf("released record identity = %+v, want k-1/10", rec)
	}
	if _, ok := a.EntryState("k-1", 2); ok {
		t.Fatal("EntryState(k-1,2) must not exist")
	}
	if _, ok := a.EntryState("k-missing", 1); ok {
		t.Fatal("EntryState(k-missing,1) must not exist")
	}
}

func TestScanUncommittedClearsAbandonedWrites(t *testing.T) {
	a := newAccounting(impl.AccountingConfig{})
	mustBeginWrite(t, a, "k-abandoned", 100)
	mustActiveEntry(t, a, "k-committed", 40)

	if usage := a.Usage(); usage.Reserved != 100 || usage.Bytes != 40 || usage.Entries != 1 {
		t.Fatalf("usage before scan = %+v, want 100 reserved / 40 bytes", usage)
	}
	if got := a.ScanUncommitted(); got != 1 {
		t.Fatalf("ScanUncommitted = %d, want 1", got)
	}
	usage := a.Usage()
	if usage.Reserved != 0 || usage.Bytes != 40 || usage.Entries != 1 {
		t.Fatalf("usage after scan = %+v, want 0 reserved / 40 bytes / 1 entry", usage)
	}
	rec, ok := a.EntryState("k-abandoned", 1)
	if !ok {
		t.Fatal("abandoned record not found after scan")
	}
	if rec.State != impl.EntryStateReleased || rec.Reason != impl.ReasonAborted {
		t.Fatalf("abandoned record = %+v, want released/aborted", rec)
	}
	if got := a.ScanUncommitted(); got != 0 {
		t.Fatalf("second ScanUncommitted = %d, want 0", got)
	}
}

func TestSnapshotRestoreKeepsIdentityAndUsage(t *testing.T) {
	a := newAccounting(impl.AccountingConfig{})
	mustActiveEntry(t, a, "k-1", 10)
	if _, err := a.Overwrite("k-1", 4); err != nil {
		t.Fatalf("Overwrite(k-1,4) failed: %v", err)
	}
	mustBeginWrite(t, a, "k-pending", 30)
	before := a.Usage()

	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newAccounting(impl.AccountingConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after := restored.Usage()
	if after != before {
		t.Fatalf("restored usage = %+v, want %+v", after, before)
	}
	old, ok := restored.EntryState("k-1", 1)
	if !ok || old.State != impl.EntryStateReleased || old.Reason != impl.ReasonOverwritten {
		t.Fatalf("restored old identity = %+v, want released/overwritten", old)
	}
	cur, ok := restored.EntryState("k-1", 2)
	if !ok || cur.State != impl.EntryStateActive || cur.Size != 4 {
		t.Fatalf("restored current identity = %+v, want active size 4", cur)
	}
	res, err := restored.Overwrite("k-1", 9)
	if err != nil {
		t.Fatalf("overwrite after restore failed: %v", err)
	}
	if res.NewWriteSeq != 4 {
		t.Fatalf("sequence after restore = %d, want 4", res.NewWriteSeq)
	}

	if err := restored.Restore([]byte(`{"records":[{"key":"broken"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(malformed) error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.Usage(); got.Bytes != 9 {
		t.Fatalf("usage after malformed restore = %d, want 9", got.Bytes)
	}
}
