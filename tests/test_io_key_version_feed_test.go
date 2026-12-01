package task

import (
	"bytes"
	"errors"
	"reflect"
	"testing"
	"time"

	impl "gsb/batch54-go-app-io-03"
)

var feedBase = time.Date(2026, 1, 12, 8, 0, 0, 0, time.UTC)

func newFeed(maxEntries int, retention time.Duration) *impl.ImportExportKeyVersionFeed {
	f := impl.NewImportExportKeyVersionFeed(impl.FeedConfig{
		MaxSegmentEntries:  maxEntries,
		TombstoneRetention: retention,
	})
	f.SetNow(feedBase)
	return f
}

func mustRegisterChange(t *testing.T, f *impl.ImportExportKeyVersionFeed, key string, version uint64, value string, deleted bool) impl.KeyEntry {
	t.Helper()
	var payload []byte
	if value != "" || !deleted {
		payload = []byte(value)
	}
	entry, err := f.RegisterChange(key, version, payload, deleted)
	if err != nil {
		t.Fatalf("RegisterChange(%q, %d, %q, %v) failed: %v", key, version, value, deleted, err)
	}
	return entry
}

func mustSealFeed(t *testing.T, f *impl.ImportExportKeyVersionFeed) impl.ExportSegment {
	t.Helper()
	segment, err := f.SealSegment()
	if err != nil {
		t.Fatalf("SealSegment failed: %v", err)
	}
	return segment
}

func segmentEntry(t *testing.T, segment impl.ExportSegment, key string) impl.KeyEntry {
	t.Helper()
	for _, entry := range segment.Entries {
		if entry.Key == key {
			return entry
		}
	}
	t.Fatalf("key %q not present in segment %s", key, segment.ID)
	return impl.KeyEntry{}
}

func TestRegisterChangeValidations(t *testing.T) {
	f := newFeed(8, 7*24*time.Hour)
	if _, err := f.RegisterChange("  ", 1, []byte("v"), false); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("blank key error = %v, want ErrInvalidKey", err)
	}
	if _, err := f.RegisterChange("k", 0, []byte("v"), false); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("zero version error = %v, want ErrInvalidVersion", err)
	}
	if _, err := f.RegisterChange("k", 1, []byte("v"), true); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("tombstone with value error = %v, want ErrInvalidEntry", err)
	}
	mustRegisterChange(t, f, "k", 2, "v2", false)
	if _, err := f.RegisterChange("k", 2, []byte("again"), false); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("equal version error = %v, want ErrStaleVersion", err)
	}
	if _, err := f.RegisterChange("k", 1, []byte("old"), false); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("lower version error = %v, want ErrStaleVersion", err)
	}
	entry, ok := f.CurrentEntry("k")
	if !ok || entry.Version != 2 || string(entry.Value) != "v2" || entry.Deleted {
		t.Fatalf("current entry = %+v (ok=%v), want v2 live", entry, ok)
	}
}

func TestRegisterChangeUpdatesCurrentEntry(t *testing.T) {
	f := newFeed(8, 7*24*time.Hour)
	mustRegisterChange(t, f, "k", 1, "first", false)
	mustRegisterChange(t, f, "k", 2, "second", false)
	entry, ok := f.CurrentEntry("k")
	if !ok {
		t.Fatal("CurrentEntry(k) missing")
	}
	if entry.Version != 2 || string(entry.Value) != "second" || entry.Deleted {
		t.Fatalf("current entry = %+v, want version 2 second", entry)
	}
	if !entry.ChangedAt.Equal(feedBase) {
		t.Fatalf("changed at = %v, want %v", entry.ChangedAt, feedBase)
	}
}

func TestTombstoneMarksDeleted(t *testing.T) {
	f := newFeed(8, 7*24*time.Hour)
	mustRegisterChange(t, f, "k", 1, "value", false)
	mustRegisterChange(t, f, "k", 3, "", true)
	entry, ok := f.CurrentEntry("k")
	if !ok {
		t.Fatal("CurrentEntry(k) missing after deletion")
	}
	if !entry.Deleted || entry.Version != 3 {
		t.Fatalf("tombstone = %+v, want deleted at version 3", entry)
	}
	if len(entry.Value) != 0 {
		t.Fatalf("tombstone value = %q, want empty", entry.Value)
	}
}

func TestSegmentFoldsRepeatedKeyChanges(t *testing.T) {
	f := newFeed(8, 7*24*time.Hour)
	mustRegisterChange(t, f, "k", 1, "k1", false)
	mustRegisterChange(t, f, "k", 2, "k2", false)
	mustRegisterChange(t, f, "k", 3, "k3", false)
	mustRegisterChange(t, f, "x", 1, "x1", false)

	segment := mustSealFeed(t, f)
	if segment.ID != "seg-1" {
		t.Fatalf("segment id = %q, want seg-1", segment.ID)
	}
	if segment.EntryCount != 2 || len(segment.Entries) != 2 {
		t.Fatalf("segment entries = %d/%d, want two distinct keys", segment.EntryCount, len(segment.Entries))
	}
	if segment.FromSeq != 1 || segment.ToSeq != 4 {
		t.Fatalf("segment sequence range = %d..%d, want 1..4", segment.FromSeq, segment.ToSeq)
	}
	k := segmentEntry(t, segment, "k")
	if k.Version != 3 || string(k.Value) != "k3" {
		t.Fatalf("folded key entry = %+v, want version 3 k3", k)
	}
	if len(segment.Payload) == 0 {
		t.Fatal("segment payload is empty")
	}
	if segment.Entries[0].Key != "k" || segment.Entries[1].Key != "x" {
		t.Fatalf("segment entry order = %q/%q, want k then x", segment.Entries[0].Key, segment.Entries[1].Key)
	}
}

func TestSegmentReadIsByteIdentical(t *testing.T) {
	f := newFeed(8, 7*24*time.Hour)
	mustRegisterChange(t, f, "a", 1, "alpha", false)
	sealed := mustSealFeed(t, f)

	first, err := f.ReadSegment(sealed.ID)
	if err != nil {
		t.Fatalf("first ReadSegment failed: %v", err)
	}
	second, err := f.ReadSegment(sealed.ID)
	if err != nil {
		t.Fatalf("second ReadSegment failed: %v", err)
	}
	if !bytes.Equal(first.Payload, second.Payload) {
		t.Fatal("repeated ReadSegment returned different payload bytes")
	}
	if !bytes.Equal(first.Payload, sealed.Payload) {
		t.Fatal("ReadSegment payload differs from the sealed payload")
	}
	if first.EntryCount != 1 || first.FromSeq != 1 || first.ToSeq != 1 {
		t.Fatalf("read segment header = %+v, want one entry over sequence 1..1", first)
	}
	mustRegisterChange(t, f, "b", 1, "beta", false)
	mustSealFeed(t, f)
	reloaded, err := f.ReadSegment(sealed.ID)
	if err != nil {
		t.Fatalf("ReadSegment after later seal failed: %v", err)
	}
	if !bytes.Equal(reloaded.Payload, sealed.Payload) {
		t.Fatal("sealed segment changed after a later segment was created")
	}
}

func TestUnknownSegmentErrors(t *testing.T) {
	f := newFeed(8, 7*24*time.Hour)
	if _, err := f.ReadSegment("seg-missing"); !errors.Is(err, impl.ErrSegmentNotFound) {
		t.Fatalf("ReadSegment unknown error = %v, want ErrSegmentNotFound", err)
	}
	if _, err := f.MergeSegments("consumer-1", []string{"seg-missing"}); !errors.Is(err, impl.ErrSegmentNotFound) {
		t.Fatalf("MergeSegments unknown error = %v, want ErrSegmentNotFound", err)
	}
	if _, ok := f.ConsumerState("consumer-1"); ok {
		t.Fatal("consumer state exists after failed merge")
	}
}

func TestSegmentEntryLimitRejectsNewKey(t *testing.T) {
	f := newFeed(2, 7*24*time.Hour)
	mustRegisterChange(t, f, "a", 1, "a1", false)
	mustRegisterChange(t, f, "b", 1, "b1", false)
	if _, err := f.RegisterChange("c", 1, []byte("c1"), false); !errors.Is(err, impl.ErrSegmentLimit) {
		t.Fatalf("overflow key error = %v, want ErrSegmentLimit", err)
	}
	if _, ok := f.CurrentEntry("c"); ok {
		t.Fatal("rejected key c unexpectedly exists")
	}
	mustRegisterChange(t, f, "a", 2, "a2", false)
	segment := mustSealFeed(t, f)
	if segment.EntryCount != 2 {
		t.Fatalf("segment entry count = %d, want 2", segment.EntryCount)
	}
	mustRegisterChange(t, f, "c", 1, "c1", false)
	next := mustSealFeed(t, f)
	if next.EntryCount != 1 || next.Entries[0].Key != "c" {
		t.Fatalf("next segment = %+v, want only c", next)
	}
}

func TestSealEmptySegment(t *testing.T) {
	f := newFeed(8, 7*24*time.Hour)
	if _, err := f.SealSegment(); !errors.Is(err, impl.ErrNothingToSeal) {
		t.Fatalf("empty SealSegment error = %v, want ErrNothingToSeal", err)
	}
	mustRegisterChange(t, f, "a", 1, "a1", false)
	if _, err := f.SealSegment(); err != nil {
		t.Fatalf("SealSegment after change failed: %v", err)
	}
	if _, err := f.SealSegment(); !errors.Is(err, impl.ErrNothingToSeal) {
		t.Fatalf("second empty SealSegment error = %v, want ErrNothingToSeal", err)
	}
}

func TestMergeOutOfOrderMatchesFullView(t *testing.T) {
	f := newFeed(8, 7*24*time.Hour)
	mustRegisterChange(t, f, "a", 1, "a1", false)
	mustRegisterChange(t, f, "b", 1, "b1", false)
	segment1 := mustSealFeed(t, f)
	mustRegisterChange(t, f, "a", 2, "a2", false)
	mustRegisterChange(t, f, "c", 1, "c1", false)
	segment2 := mustSealFeed(t, f)
	mustRegisterChange(t, f, "b", 3, "b3", false)
	segment3 := mustSealFeed(t, f)

	view, err := f.MergeSegments("consumer-1", []string{segment3.ID, segment1.ID, segment2.ID})
	if err != nil {
		t.Fatalf("MergeSegments out of order failed: %v", err)
	}
	full := f.FullView()
	if !reflect.DeepEqual(view.Entries, full) {
		t.Fatalf("merged view = %+v, want full view %+v", view.Entries, full)
	}
	if view.NeedsBaseline {
		t.Fatal("merged view requires baseline although every segment was supplied")
	}
	if view.ConsumerID != "consumer-1" {
		t.Fatalf("consumer id = %q, want consumer-1", view.ConsumerID)
	}
	second, err := f.MergeSegments("consumer-2", []string{segment1.ID, segment2.ID, segment3.ID})
	if err != nil {
		t.Fatalf("MergeSegments in order failed: %v", err)
	}
	if !reflect.DeepEqual(second.Entries, full) {
		t.Fatalf("in-order view = %+v, want full view", second.Entries)
	}
}

func TestMergeTakesHighestVersionPerKey(t *testing.T) {
	f := newFeed(8, 7*24*time.Hour)
	mustRegisterChange(t, f, "a", 2, "a2", false)
	segment1 := mustSealFeed(t, f)
	mustRegisterChange(t, f, "a", 4, "a4", false)
	segment2 := mustSealFeed(t, f)

	reverse, err := f.MergeSegments("consumer-reverse", []string{segment2.ID, segment1.ID})
	if err != nil {
		t.Fatalf("reverse MergeSegments failed: %v", err)
	}
	if got := reverse.Entries["a"]; got.Version != 4 || string(got.Value) != "a4" {
		t.Fatalf("reverse merged entry = %+v, want version 4 a4", got)
	}
	forward, err := f.MergeSegments("consumer-forward", []string{segment1.ID, segment2.ID})
	if err != nil {
		t.Fatalf("forward MergeSegments failed: %v", err)
	}
	if got := forward.Entries["a"]; got.Version != 4 || string(got.Value) != "a4" {
		t.Fatalf("forward merged entry = %+v, want version 4 a4", got)
	}
}

func TestTombstoneBeatsOlderUpdateAcrossSegments(t *testing.T) {
	f := newFeed(8, 7*24*time.Hour)
	mustRegisterChange(t, f, "a", 1, "alive", false)
	segment1 := mustSealFeed(t, f)
	mustRegisterChange(t, f, "a", 5, "", true)
	segment2 := mustSealFeed(t, f)

	view, err := f.MergeSegments("consumer-late-tombstone", []string{segment2.ID, segment1.ID})
	if err != nil {
		t.Fatalf("MergeSegments failed: %v", err)
	}
	entry := view.Entries["a"]
	if !entry.Deleted || entry.Version != 5 {
		t.Fatalf("merged tombstone = %+v, want deleted at version 5", entry)
	}
	view, err = f.MergeSegments("consumer-early-tombstone", []string{segment1.ID, segment2.ID})
	if err != nil {
		t.Fatalf("second MergeSegments failed: %v", err)
	}
	if entry := view.Entries["a"]; !entry.Deleted || entry.Version != 5 {
		t.Fatalf("forward merged tombstone = %+v, want deleted at version 5", entry)
	}
}

func TestMergeUnknownSegmentIsAtomic(t *testing.T) {
	f := newFeed(8, 7*24*time.Hour)
	mustRegisterChange(t, f, "a", 1, "a1", false)
	segment1 := mustSealFeed(t, f)
	if _, err := f.MergeSegments("consumer-1", []string{segment1.ID}); err != nil {
		t.Fatalf("initial MergeSegments failed: %v", err)
	}
	if _, err := f.MergeSegments("consumer-1", []string{segment1.ID, "seg-missing"}); !errors.Is(err, impl.ErrSegmentNotFound) {
		t.Fatalf("MergeSegments with unknown error = %v, want ErrSegmentNotFound", err)
	}
	view, ok := f.ConsumerState("consumer-1")
	if !ok {
		t.Fatal("consumer state missing after failed merge")
	}
	if len(view.Entries) != 1 || view.Entries["a"].Version != 1 {
		t.Fatalf("consumer view after failed merge = %+v, want unchanged a@1", view.Entries)
	}
}

func TestFullViewIncludesTombstones(t *testing.T) {
	f := newFeed(8, 7*24*time.Hour)
	mustRegisterChange(t, f, "live", 1, "value", false)
	mustRegisterChange(t, f, "gone", 2, "", true)
	full := f.FullView()
	if len(full) != 2 {
		t.Fatalf("full view size = %d, want 2", len(full))
	}
	if !full["gone"].Deleted || full["gone"].Version != 2 {
		t.Fatalf("deleted key in full view = %+v, want tombstone version 2", full["gone"])
	}
	if full["live"].Deleted || string(full["live"].Value) != "value" {
		t.Fatalf("live key in full view = %+v, want live value", full["live"])
	}
}

func TestConsumerViewsAreIsolated(t *testing.T) {
	f := newFeed(8, 7*24*time.Hour)
	mustRegisterChange(t, f, "a", 1, "a1", false)
	segment1 := mustSealFeed(t, f)
	mustRegisterChange(t, f, "a", 2, "a2", false)
	mustRegisterChange(t, f, "b", 1, "b1", false)
	segment2 := mustSealFeed(t, f)

	first, err := f.MergeSegments("consumer-first", []string{segment1.ID})
	if err != nil {
		t.Fatalf("first consumer merge failed: %v", err)
	}
	second, err := f.MergeSegments("consumer-second", []string{segment1.ID, segment2.ID})
	if err != nil {
		t.Fatalf("second consumer merge failed: %v", err)
	}
	if got := first.Entries["a"]; got.Version != 1 || len(first.Entries) != 1 {
		t.Fatalf("first consumer view = %+v, want only a@1", first.Entries)
	}
	if got := second.Entries["a"]; got.Version != 2 {
		t.Fatalf("second consumer a = %+v, want a@2", got)
	}
	if got := second.Entries["b"]; got.Version != 1 {
		t.Fatalf("second consumer b = %+v, want b@1", got)
	}
	stored, ok := f.ConsumerState("consumer-first")
	if !ok || stored.Entries["a"].Version != 1 || len(stored.Entries) != 1 {
		t.Fatalf("stored first consumer view = %+v (ok=%v), want unchanged", stored.Entries, ok)
	}
}

func TestSnapshotRestoreFeedAndConsumers(t *testing.T) {
	f := newFeed(8, 7*24*time.Hour)
	mustRegisterChange(t, f, "a", 1, "a1", false)
	segment1 := mustSealFeed(t, f)
	mustRegisterChange(t, f, "b", 1, "b1", false)
	if _, err := f.MergeSegments("consumer-1", []string{segment1.ID}); err != nil {
		t.Fatalf("MergeSegments failed: %v", err)
	}
	data, err := f.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newFeed(8, 7*24*time.Hour)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	entry, ok := restored.CurrentEntry("b")
	if !ok || entry.Version != 1 || string(entry.Value) != "b1" {
		t.Fatalf("restored current entry b = %+v (ok=%v), want b1", entry, ok)
	}
	read, err := restored.ReadSegment(segment1.ID)
	if err != nil {
		t.Fatalf("restored ReadSegment failed: %v", err)
	}
	if !bytes.Equal(read.Payload, segment1.Payload) {
		t.Fatal("restored segment payload differs from the original")
	}
	view, ok := restored.ConsumerState("consumer-1")
	if !ok || view.Entries["a"].Version != 1 {
		t.Fatalf("restored consumer view = %+v (ok=%v), want a@1", view.Entries, ok)
	}
	next := mustSealFeed(t, restored)
	if next.EntryCount != 1 || next.Entries[0].Key != "b" || next.ID != "seg-2" {
		t.Fatalf("restored open segment seal = %+v, want seg-2 with b", next)
	}
	if err := restored.Restore([]byte(`{"entries":`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if entry, ok := restored.CurrentEntry("a"); !ok || entry.Version != 1 {
		t.Fatalf("entry a after malformed restore = %+v (ok=%v), want intact", entry, ok)
	}
}
