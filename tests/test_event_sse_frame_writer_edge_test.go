package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-event-02"
)

func TestLatePollClosesDrainedWriterWithoutRollingBackAllocator(t *testing.T) {
	w := defaultSSEWriter()
	mustOpenConnection(t, w, "c1")

	if _, err := w.BeginFrame("c1", "stuck"); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	mustWriteEvent(t, w, "c1", "queued-b", []string{"b"})
	mustWriteEvent(t, w, "c1", "queued-c", []string{"c"})

	// The frame blocked at t0. A poll at t40 must account for the whole
	// block window plus drain window, not restart the drain clock at t40.
	w.SetNow(sseBaseTime.Add(40 * time.Second))
	state, err := w.ConnectionState("c1")
	if err != nil {
		t.Fatalf("ConnectionState failed: %v", err)
	}
	if state.State != impl.ConnStateClosed {
		t.Fatalf("state after late poll = %q, want %q", state.State, impl.ConnStateClosed)
	}
	if got := mustLastComplete(t, w, "c1"); got != 0 {
		t.Fatalf("cursor after drain = %d, want 0", got)
	}
	if got := w.AllocateEventID(); got != 4 {
		t.Fatalf("allocator after drain = %d, want 4 (open and queued ids stay consumed)", got)
	}
}

func TestCloseDropsQueuedEventsButKeepsAllocatorMonotonic(t *testing.T) {
	w := defaultSSEWriter()
	mustOpenConnection(t, w, "c1")

	if _, err := w.BeginFrame("c1", "a"); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	mustWriteEvent(t, w, "c1", "b", []string{"b"})
	mustWriteEvent(t, w, "c1", "c", []string{"c"})

	closed, err := w.CloseConnection("c1")
	if err != nil {
		t.Fatalf("CloseConnection failed: %v", err)
	}
	if closed.BacklogFrames != 0 || closed.BacklogBytes != 0 || closed.LastEventID != 0 {
		t.Fatalf("closed connection = %+v, want empty backlog and unchanged cursor", closed)
	}
	stats, err := w.Stats("c1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.EventsDelivered != 0 || stats.FramesWritten != 0 {
		t.Fatalf("stats after close = %+v, want no delivered frames", stats)
	}
	if got := w.AllocateEventID(); got != 4 {
		t.Fatalf("allocator after close = %d, want 4", got)
	}
}

func TestControlFramesDoNotInterleaveWithOpenFrame(t *testing.T) {
	w := defaultSSEWriter()
	mustOpenConnection(t, w, "c1")

	if _, err := w.BeginFrame("c1", "open"); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	if _, err := w.WriteHeartbeat("c1"); !errors.Is(err, impl.ErrWriterBusy) {
		t.Fatalf("heartbeat while writing error = %v, want ErrWriterBusy", err)
	}
	if _, err := w.WriteRetry("c1", 1000); !errors.Is(err, impl.ErrWriterBusy) {
		t.Fatalf("retry while writing error = %v, want ErrWriterBusy", err)
	}
	if got := mustTranscript(t, w, "c1"); len(got) != 0 {
		t.Fatalf("transcript during open frame = %v, want no partial frame lines", got)
	}
	if _, err := w.CompleteFrame("c1"); err != nil {
		t.Fatalf("CompleteFrame failed: %v", err)
	}
	stats, err := w.Stats("c1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.ControlFrames != 0 {
		t.Fatalf("control frames = %d, want 0", stats.ControlFrames)
	}
}

func TestSnapshotRestoresOpenFrameAndBacklog(t *testing.T) {
	w := defaultSSEWriter()
	mustOpenConnection(t, w, "c1")

	if _, err := w.BeginFrame("c1", "a"); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	if _, err := w.AppendData("c1", "partial"); err != nil {
		t.Fatalf("AppendData failed: %v", err)
	}
	mustWriteEvent(t, w, "c1", "b", []string{"b"})
	mustWriteEvent(t, w, "c1", "c", []string{"c"})

	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := defaultSSEWriter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, err := restored.ConnectionState("c1")
	if err != nil {
		t.Fatalf("ConnectionState failed: %v", err)
	}
	if state.State != impl.ConnStateWriting || state.OpenEventID != 1 || state.BacklogFrames != 2 {
		t.Fatalf("restored state = %+v, want writing id 1 with two queued frames", state)
	}
	if got := mustLastComplete(t, restored, "c1"); got != 0 {
		t.Fatalf("restored cursor during open frame = %d, want 0", got)
	}
	if _, err := restored.CompleteFrame("c1"); err != nil {
		t.Fatalf("CompleteFrame after restore failed: %v", err)
	}
	if got := mustLastComplete(t, restored, "c1"); got != 3 {
		t.Fatalf("cursor after restore and flush = %d, want 3", got)
	}
	backlog, err := restored.Backlog("c1")
	if err != nil {
		t.Fatalf("Backlog failed: %v", err)
	}
	if backlog.Frames != 0 || backlog.Bytes != 0 {
		t.Fatalf("restored backlog after flush = %+v, want empty", backlog)
	}
}
