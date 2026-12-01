package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch54-go-app-event-02"
)

var sseBaseTime = time.Date(2026, 4, 8, 14, 0, 0, 0, time.UTC)

func newSSEWriter(cfg impl.SSEConfig) *impl.EventSseFrameWriter {
	return impl.NewEventSseFrameWriter(cfg)
}

func defaultSSEWriter() *impl.EventSseFrameWriter {
	w := newSSEWriter(impl.SSEConfig{
		MaxBacklogFrames: 8,
		MaxBacklogBytes:  4096,
		BlockTimeout:     30 * time.Second,
		DrainTimeout:     5 * time.Second,
	})
	w.SetNow(sseBaseTime)
	return w
}

func mustOpenConnection(t *testing.T, w *impl.EventSseFrameWriter, connID string) impl.SSEConnection {
	t.Helper()

	conn, err := w.OpenConnection(connID)
	if err != nil {
		t.Fatalf("OpenConnection(%q) failed: %v", connID, err)
	}
	return conn
}

func mustWriteEvent(t *testing.T, w *impl.EventSseFrameWriter, connID, event string, data []string) impl.SSEFrame {
	t.Helper()

	frame, err := w.WriteEvent(connID, event, data)
	if err != nil {
		t.Fatalf("WriteEvent(%q, %q) failed: %v", connID, event, err)
	}
	return frame
}

func mustTranscript(t *testing.T, w *impl.EventSseFrameWriter, connID string) []string {
	t.Helper()

	lines, err := w.Transcript(connID)
	if err != nil {
		t.Fatalf("Transcript(%q) failed: %v", connID, err)
	}
	return lines
}

func lineIndex(lines []string, target string) int {
	for i, line := range lines {
		if line == target {
			return i
		}
	}
	return -1
}

func mustLastComplete(t *testing.T, w *impl.EventSseFrameWriter, connID string) int64 {
	t.Helper()

	id, err := w.LastCompleteEventID(connID)
	if err != nil {
		t.Fatalf("LastCompleteEventID(%q) failed: %v", connID, err)
	}
	return id
}

func TestOpenAndCloseConnection(t *testing.T) {
	w := defaultSSEWriter()

	if _, err := w.OpenConnection("   "); !errors.Is(err, impl.ErrInvalidConnectionID) {
		t.Fatalf("blank connection error = %v, want ErrInvalidConnectionID", err)
	}
	conn := mustOpenConnection(t, w, "c1")
	if conn.State != impl.ConnStateOnline {
		t.Fatalf("new connection state = %q, want %q", conn.State, impl.ConnStateOnline)
	}
	if conn.LastEventID != 0 {
		t.Fatalf("new connection cursor = %d, want 0", conn.LastEventID)
	}
	if _, err := w.OpenConnection("c1"); !errors.Is(err, impl.ErrConnectionExists) {
		t.Fatalf("duplicate connection error = %v, want ErrConnectionExists", err)
	}
	if _, err := w.ConnectionState("missing"); !errors.Is(err, impl.ErrConnectionNotFound) {
		t.Fatalf("unknown connection state error = %v, want ErrConnectionNotFound", err)
	}

	closed, err := w.CloseConnection("c1")
	if err != nil {
		t.Fatalf("CloseConnection failed: %v", err)
	}
	if closed.State != impl.ConnStateClosed {
		t.Fatalf("closed connection state = %q, want %q", closed.State, impl.ConnStateClosed)
	}
	if _, err := w.CloseConnection("c1"); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("second close error = %v, want ErrConnectionClosed", err)
	}
	if _, err := w.WriteEvent("c1", "created", []string{"x"}); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("write after close error = %v, want ErrConnectionClosed", err)
	}
}

func TestWriteEventAssignsMonotonicIDs(t *testing.T) {
	w := defaultSSEWriter()
	mustOpenConnection(t, w, "c1")

	first := mustWriteEvent(t, w, "c1", "created", []string{"a", "b"})
	if first.EventID != 1 || !first.Complete {
		t.Fatalf("first frame = %+v, want id 1 complete", first)
	}
	if first.Bytes <= 0 {
		t.Fatalf("first frame bytes = %d, want positive", first.Bytes)
	}
	second := mustWriteEvent(t, w, "c1", "created", []string{"c"})
	if second.EventID != 2 {
		t.Fatalf("second frame id = %d, want 2", second.EventID)
	}
	if got := mustLastComplete(t, w, "c1"); got != 2 {
		t.Fatalf("last complete id = %d, want 2", got)
	}
	if got := w.AllocateEventID(); got != 3 {
		t.Fatalf("next allocated id = %d, want 3", got)
	}

	lines := mustTranscript(t, w, "c1")
	want := []string{"id: 1", "event: created", "data: a", "data: b", "", "id: 2", "event: created", "data: c", ""}
	if len(lines) != len(want) {
		t.Fatalf("transcript lines = %v, want %v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("transcript[%d] = %q, want %q", i, lines[i], want[i])
		}
	}

	stats, err := w.Stats("c1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.EventsDelivered != 2 || stats.FramesWritten != 2 || stats.ResetMarkers != 0 {
		t.Fatalf("stats = %+v, want two events and no reset marker", stats)
	}
}

func TestHeartbeatDoesNotConsumeEventID(t *testing.T) {
	w := defaultSSEWriter()
	mustOpenConnection(t, w, "c1")
	mustWriteEvent(t, w, "c1", "created", []string{"a"})

	heartbeat, err := w.WriteHeartbeat("c1")
	if err != nil {
		t.Fatalf("WriteHeartbeat failed: %v", err)
	}
	if heartbeat.Kind != impl.FrameKindHeartbeat {
		t.Fatalf("heartbeat kind = %q, want %q", heartbeat.Kind, impl.FrameKindHeartbeat)
	}
	if heartbeat.EventID != 0 || !heartbeat.Complete {
		t.Fatalf("heartbeat frame = %+v, want id 0 complete", heartbeat)
	}
	if got := mustLastComplete(t, w, "c1"); got != 1 {
		t.Fatalf("last complete id after heartbeat = %d, want 1", got)
	}
	if got := w.AllocateEventID(); got != 2 {
		t.Fatalf("next id after heartbeat = %d, want 2", got)
	}
	if idx := lineIndex(mustTranscript(t, w, "c1"), ": heartbeat"); idx < 0 {
		t.Fatal("heartbeat comment line missing from transcript")
	}
	stats, err := w.Stats("c1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.EventsDelivered != 1 || stats.ControlFrames != 1 {
		t.Fatalf("stats after heartbeat = %+v, want one event and one control frame", stats)
	}
}

func TestRetryDirectiveIsControlFrame(t *testing.T) {
	w := defaultSSEWriter()
	mustOpenConnection(t, w, "c1")

	retry, err := w.WriteRetry("c1", 3000)
	if err != nil {
		t.Fatalf("WriteRetry failed: %v", err)
	}
	if retry.Kind != impl.FrameKindRetry || retry.RetryMS != 3000 || retry.EventID != 0 {
		t.Fatalf("retry frame = %+v, want kind retry with 3000ms and no event id", retry)
	}
	if got := mustLastComplete(t, w, "c1"); got != 0 {
		t.Fatalf("last complete id after retry = %d, want 0", got)
	}
	if got := w.AllocateEventID(); got != 1 {
		t.Fatalf("next id after retry = %d, want 1", got)
	}
	if idx := lineIndex(mustTranscript(t, w, "c1"), "retry: 3000"); idx < 0 {
		t.Fatal("retry directive line missing from transcript")
	}
	stats, err := w.Stats("c1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.ControlFrames != 1 || stats.EventsDelivered != 0 {
		t.Fatalf("stats after retry = %+v, want one control frame and no events", stats)
	}
}

func TestBeginAndCompleteFrame(t *testing.T) {
	w := defaultSSEWriter()
	mustOpenConnection(t, w, "c1")

	opened, err := w.BeginFrame("c1", "updated")
	if err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	if opened.EventID != 1 || opened.Complete {
		t.Fatalf("open frame = %+v, want id 1 incomplete", opened)
	}
	if got := mustLastComplete(t, w, "c1"); got != 0 {
		t.Fatalf("last complete id during open frame = %d, want 0", got)
	}
	state, err := w.ConnectionState("c1")
	if err != nil {
		t.Fatalf("ConnectionState failed: %v", err)
	}
	if state.State != impl.ConnStateWriting || state.OpenEventID != 1 {
		t.Fatalf("connection during open frame = %+v, want writing with open id 1", state)
	}

	for _, data := range []string{"x", "y"} {
		if _, err := w.AppendData("c1", data); err != nil {
			t.Fatalf("AppendData(%q) failed: %v", data, err)
		}
	}
	completed, err := w.CompleteFrame("c1")
	if err != nil {
		t.Fatalf("CompleteFrame failed: %v", err)
	}
	if completed.EventID != 1 || !completed.Complete {
		t.Fatalf("completed frame = %+v, want id 1 complete", completed)
	}
	if got := mustLastComplete(t, w, "c1"); got != 1 {
		t.Fatalf("last complete id after completion = %d, want 1", got)
	}
	state, err = w.ConnectionState("c1")
	if err != nil {
		t.Fatalf("ConnectionState failed: %v", err)
	}
	if state.State != impl.ConnStateOnline || state.OpenEventID != 0 {
		t.Fatalf("connection after completion = %+v, want online and idle", state)
	}

	lines := mustTranscript(t, w, "c1")
	want := []string{"id: 1", "event: updated", "data: x", "data: y", ""}
	if len(lines) != len(want) {
		t.Fatalf("transcript lines = %v, want %v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("transcript[%d] = %q, want %q", i, lines[i], want[i])
		}
	}
}

func TestAbortFrameEmitsResetBeforeNextEvent(t *testing.T) {
	w := defaultSSEWriter()
	mustOpenConnection(t, w, "c1")

	if _, err := w.BeginFrame("c1", "half"); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	if _, err := w.AppendData("c1", "partial"); err != nil {
		t.Fatalf("AppendData failed: %v", err)
	}
	aborted, err := w.AbortFrame("c1", "stalled")
	if err != nil {
		t.Fatalf("AbortFrame failed: %v", err)
	}
	if aborted.Complete {
		t.Fatalf("aborted frame = %+v, want incomplete", aborted)
	}
	if got := mustLastComplete(t, w, "c1"); got != 0 {
		t.Fatalf("last complete id after abort = %d, want 0", got)
	}
	stats, err := w.Stats("c1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.EventsDelivered != 0 || stats.ResetMarkers != 0 {
		t.Fatalf("stats after abort = %+v, want zero deliveries", stats)
	}

	frame := mustWriteEvent(t, w, "c1", "after", []string{"z"})
	if frame.EventID != 2 {
		t.Fatalf("event after abort id = %d, want 2", frame.EventID)
	}
	if got := mustLastComplete(t, w, "c1"); got != 2 {
		t.Fatalf("last complete id after recovery = %d, want 2", got)
	}
	if got := w.AllocateEventID(); got != 3 {
		t.Fatalf("allocator after abort recovery = %d, want 3", got)
	}

	lines := mustTranscript(t, w, "c1")
	resetID := lineIndex(lines, "id: 0")
	resetEvent := lineIndex(lines, "event: reset")
	afterEvent := lineIndex(lines, "event: after")
	if resetID < 0 || resetEvent < 0 {
		t.Fatalf("reset marker lines missing from transcript: %v", lines)
	}
	if !(resetID < resetEvent && resetEvent < afterEvent) {
		t.Fatalf("reset marker must precede the recovered event: %v", lines)
	}
	stats, err = w.Stats("c1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.EventsDelivered != 1 || stats.ResetMarkers != 1 {
		t.Fatalf("stats after recovery = %+v, want one event and one reset marker", stats)
	}
}

func TestQueuedFramesStayWholeFrames(t *testing.T) {
	w := defaultSSEWriter()
	mustOpenConnection(t, w, "c1")

	if _, err := w.BeginFrame("c1", "a"); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	if _, err := w.AppendData("c1", "first"); err != nil {
		t.Fatalf("AppendData failed: %v", err)
	}
	queuedB := mustWriteEvent(t, w, "c1", "b", []string{"second"})
	if queuedB.EventID != 2 || queuedB.Complete {
		t.Fatalf("queued frame b = %+v, want id 2 incomplete", queuedB)
	}
	queuedC := mustWriteEvent(t, w, "c1", "c", []string{"third"})
	if queuedC.EventID != 3 {
		t.Fatalf("queued frame c id = %d, want 3", queuedC.EventID)
	}
	backlog, err := w.Backlog("c1")
	if err != nil {
		t.Fatalf("Backlog failed: %v", err)
	}
	if backlog.Frames != 2 {
		t.Fatalf("backlog frames = %d, want 2", backlog.Frames)
	}

	if _, err := w.CompleteFrame("c1"); err != nil {
		t.Fatalf("CompleteFrame failed: %v", err)
	}
	if got := mustLastComplete(t, w, "c1"); got != 3 {
		t.Fatalf("last complete id after flush = %d, want 3", got)
	}
	backlog, err = w.Backlog("c1")
	if err != nil {
		t.Fatalf("Backlog failed: %v", err)
	}
	if backlog.Frames != 0 || backlog.Bytes != 0 {
		t.Fatalf("backlog after flush = %+v, want empty", backlog)
	}

	lines := mustTranscript(t, w, "c1")
	dataA := lineIndex(lines, "data: first")
	eventB := lineIndex(lines, "event: b")
	eventC := lineIndex(lines, "event: c")
	if dataA < 0 || eventB < 0 || eventC < 0 {
		t.Fatalf("expected frame lines missing: %v", lines)
	}
	blankAfterA := -1
	for i := dataA + 1; i < len(lines); i++ {
		if lines[i] == "" {
			blankAfterA = i
			break
		}
	}
	if blankAfterA < 0 {
		t.Fatalf("no terminating blank line after data of frame a: %v", lines)
	}
	if !(dataA < blankAfterA && blankAfterA < eventB && eventB < eventC) {
		t.Fatalf("frames interleaved: %v", lines)
	}
	stats, err := w.Stats("c1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.EventsDelivered != 3 {
		t.Fatalf("events delivered = %d, want 3", stats.EventsDelivered)
	}
}

func TestBacklogFrameLimitRejectsNewFrame(t *testing.T) {
	w := newSSEWriter(impl.SSEConfig{
		MaxBacklogFrames: 2,
		MaxBacklogBytes:  1 << 20,
		BlockTimeout:     30 * time.Second,
		DrainTimeout:     5 * time.Second,
	})
	w.SetNow(sseBaseTime)
	mustOpenConnection(t, w, "c1")

	if _, err := w.BeginFrame("c1", "a"); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	mustWriteEvent(t, w, "c1", "b", []string{"one"})
	mustWriteEvent(t, w, "c1", "c", []string{"two"})
	if _, err := w.WriteEvent("c1", "d", []string{"three"}); !errors.Is(err, impl.ErrBacklogFull) {
		t.Fatalf("third queued write error = %v, want ErrBacklogFull", err)
	}
	backlog, err := w.Backlog("c1")
	if err != nil {
		t.Fatalf("Backlog failed: %v", err)
	}
	if backlog.Frames != 2 {
		t.Fatalf("backlog frames after rejection = %d, want 2", backlog.Frames)
	}
	if _, err := w.CompleteFrame("c1"); err != nil {
		t.Fatalf("CompleteFrame failed: %v", err)
	}
	if got := mustLastComplete(t, w, "c1"); got != 3 {
		t.Fatalf("last complete id after flush = %d, want 3", got)
	}
	if got := w.AllocateEventID(); got != 4 {
		t.Fatalf("next id after rejected frame = %d, want 4", got)
	}
}

func TestBacklogByteLimitRejectsNewFrame(t *testing.T) {
	w := newSSEWriter(impl.SSEConfig{
		MaxBacklogFrames: 100,
		MaxBacklogBytes:  40,
		BlockTimeout:     30 * time.Second,
		DrainTimeout:     5 * time.Second,
	})
	w.SetNow(sseBaseTime)
	mustOpenConnection(t, w, "c1")

	if _, err := w.BeginFrame("c1", "a"); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	long := "0123456789012345678901234567890123456789"
	if _, err := w.WriteEvent("c1", "big", []string{long}); !errors.Is(err, impl.ErrBacklogFull) {
		t.Fatalf("oversized queued write error = %v, want ErrBacklogFull", err)
	}
	backlog, err := w.Backlog("c1")
	if err != nil {
		t.Fatalf("Backlog failed: %v", err)
	}
	if backlog.Frames != 0 || backlog.Bytes != 0 {
		t.Fatalf("backlog after byte rejection = %+v, want empty", backlog)
	}
	if _, err := w.CompleteFrame("c1"); err != nil {
		t.Fatalf("CompleteFrame failed: %v", err)
	}
	if got := mustLastComplete(t, w, "c1"); got != 1 {
		t.Fatalf("last complete id = %d, want 1", got)
	}
	if got := w.AllocateEventID(); got != 2 {
		t.Fatalf("next id after byte rejection = %d, want 2", got)
	}
}

func TestCloseDiscardsPartialFrame(t *testing.T) {
	w := defaultSSEWriter()
	mustOpenConnection(t, w, "c1")

	if _, err := w.BeginFrame("c1", "half"); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	if _, err := w.AppendData("c1", "x"); err != nil {
		t.Fatalf("AppendData failed: %v", err)
	}
	closed, err := w.CloseConnection("c1")
	if err != nil {
		t.Fatalf("CloseConnection failed: %v", err)
	}
	if closed.State != impl.ConnStateClosed {
		t.Fatalf("closed state = %q, want %q", closed.State, impl.ConnStateClosed)
	}
	if got := mustLastComplete(t, w, "c1"); got != 0 {
		t.Fatalf("last complete id after closing partial frame = %d, want 0", got)
	}
	stats, err := w.Stats("c1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.EventsDelivered != 0 || stats.FramesWritten != 0 {
		t.Fatalf("stats after partial close = %+v, want nothing delivered", stats)
	}
	if _, err := w.WriteEvent("c1", "late", []string{"x"}); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("write after close error = %v, want ErrConnectionClosed", err)
	}
}

func TestResumeWithinVisibleRangeContinues(t *testing.T) {
	w := defaultSSEWriter()
	mustOpenConnection(t, w, "c1")
	for i := 0; i < 3; i++ {
		mustWriteEvent(t, w, "c1", "tick", []string{"x"})
	}

	result, err := w.Resume("c1", 2)
	if err != nil {
		t.Fatalf("Resume(2) failed: %v", err)
	}
	if result.Action != impl.ResumeActionContinue {
		t.Fatalf("resume action = %q, want %q", result.Action, impl.ResumeActionContinue)
	}
	if result.ResumeAfter != 2 {
		t.Fatalf("resume after = %d, want 2", result.ResumeAfter)
	}
	if result.HasMarker {
		t.Fatalf("resume result = %+v, want no reset marker", result)
	}
	stats, err := w.Stats("c1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.ResetMarkers != 0 || stats.EventsDelivered != 3 {
		t.Fatalf("stats after continue = %+v, want no reset marker", stats)
	}
	if got := mustLastComplete(t, w, "c1"); got != 3 {
		t.Fatalf("last complete id = %d, want 3", got)
	}
}

func TestResumeBeyondTailEmitsResetMarker(t *testing.T) {
	w := defaultSSEWriter()
	mustOpenConnection(t, w, "c1")
	for i := 0; i < 3; i++ {
		mustWriteEvent(t, w, "c1", "tick", []string{"x"})
	}

	result, err := w.Resume("c1", 9)
	if err != nil {
		t.Fatalf("Resume(9) failed: %v", err)
	}
	if result.Action != impl.ResumeActionReset {
		t.Fatalf("resume action = %q, want %q", result.Action, impl.ResumeActionReset)
	}
	if !result.HasMarker || result.ResetMarker.Kind != impl.FrameKindReset || result.ResetMarker.EventID != 0 {
		t.Fatalf("reset marker = %+v, want reserved id 0", result.ResetMarker)
	}
	if got := mustLastComplete(t, w, "c1"); got != 3 {
		t.Fatalf("last complete id after reset = %d, want 3", got)
	}
	if got := w.AllocateEventID(); got != 4 {
		t.Fatalf("allocator after reset = %d, want 4", got)
	}
	stats, err := w.Stats("c1")
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.ResetMarkers != 1 || stats.EventsDelivered != 3 {
		t.Fatalf("stats after reset = %+v, want one reset marker and three events", stats)
	}
}

func TestEpochStartRegistration(t *testing.T) {
	w := defaultSSEWriter()
	mustOpenConnection(t, w, "c1")
	mustWriteEvent(t, w, "c1", "one", []string{"a"})
	mustWriteEvent(t, w, "c1", "two", []string{"b"})

	if err := w.RegisterEpochStart(100); err != nil {
		t.Fatalf("RegisterEpochStart(100) failed: %v", err)
	}
	if got := w.AllocateEventID(); got != 100 {
		t.Fatalf("first id of new epoch = %d, want 100", got)
	}
	if err := w.RegisterEpochStart(99); !errors.Is(err, impl.ErrEpochOverlap) {
		t.Fatalf("overlapping epoch error = %v, want ErrEpochOverlap", err)
	}
	if err := w.RegisterEpochStart(100); !errors.Is(err, impl.ErrEpochOverlap) {
		t.Fatalf("repeated epoch error = %v, want ErrEpochOverlap", err)
	}

	stale, err := w.Resume("c1", 2)
	if err != nil {
		t.Fatalf("Resume(2) failed: %v", err)
	}
	if stale.Action != impl.ResumeActionReset {
		t.Fatalf("pre-epoch resume action = %q, want %q", stale.Action, impl.ResumeActionReset)
	}
	current, err := w.Resume("c1", 100)
	if err != nil {
		t.Fatalf("Resume(100) failed: %v", err)
	}
	if current.Action != impl.ResumeActionContinue {
		t.Fatalf("current epoch resume action = %q, want %q", current.Action, impl.ResumeActionContinue)
	}
}

func TestBlockedWriterDrainsAndCloses(t *testing.T) {
	w := defaultSSEWriter()
	mustOpenConnection(t, w, "c1")

	if _, err := w.BeginFrame("c1", "stuck"); err != nil {
		t.Fatalf("BeginFrame failed: %v", err)
	}
	if _, err := w.AppendData("c1", "x"); err != nil {
		t.Fatalf("AppendData failed: %v", err)
	}
	w.SetNow(sseBaseTime.Add(31 * time.Second))
	if _, err := w.WriteEvent("c1", "next", []string{"y"}); !errors.Is(err, impl.ErrConnectionDraining) {
		t.Fatalf("write during block error = %v, want ErrConnectionDraining", err)
	}
	state, err := w.ConnectionState("c1")
	if err != nil {
		t.Fatalf("ConnectionState failed: %v", err)
	}
	if state.State != impl.ConnStateDraining {
		t.Fatalf("state after block = %q, want %q", state.State, impl.ConnStateDraining)
	}
	backlog, err := w.Backlog("c1")
	if err != nil {
		t.Fatalf("Backlog failed: %v", err)
	}
	if backlog.Frames != 0 {
		t.Fatalf("backlog during drain = %d, want 0", backlog.Frames)
	}

	w.SetNow(sseBaseTime.Add(36 * time.Second))
	state, err = w.ConnectionState("c1")
	if err != nil {
		t.Fatalf("ConnectionState after drain failed: %v", err)
	}
	if state.State != impl.ConnStateClosed {
		t.Fatalf("state after drain deadline = %q, want %q", state.State, impl.ConnStateClosed)
	}
	if got := mustLastComplete(t, w, "c1"); got != 0 {
		t.Fatalf("cursor after drain = %d, want 0", got)
	}
	if _, err := w.WriteEvent("c1", "late", []string{"z"}); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("write after drain error = %v, want ErrConnectionClosed", err)
	}
}

func TestSnapshotRestoreKeepsCursorAndAllocator(t *testing.T) {
	w := defaultSSEWriter()
	mustOpenConnection(t, w, "c1")
	mustWriteEvent(t, w, "c1", "one", []string{"a"})
	mustWriteEvent(t, w, "c1", "two", []string{"b"})
	if _, err := w.WriteHeartbeat("c1"); err != nil {
		t.Fatalf("WriteHeartbeat failed: %v", err)
	}

	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := defaultSSEWriter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.AllocateEventID(); got != 3 {
		t.Fatalf("restored allocator = %d, want 3", got)
	}
	if got := mustLastComplete(t, restored, "c1"); got != 2 {
		t.Fatalf("restored cursor = %d, want 2", got)
	}
	result, err := restored.Resume("c1", 2)
	if err != nil {
		t.Fatalf("restored Resume failed: %v", err)
	}
	if result.Action != impl.ResumeActionContinue {
		t.Fatalf("restored resume action = %q, want %q", result.Action, impl.ResumeActionContinue)
	}
	stats, err := restored.Stats("c1")
	if err != nil {
		t.Fatalf("restored Stats failed: %v", err)
	}
	if stats.EventsDelivered != 2 || stats.ControlFrames != 1 {
		t.Fatalf("restored stats = %+v, want two events and one control frame", stats)
	}

	if err := restored.Restore([]byte(`{"connections":[{"id":"c1"`)); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed Restore error = %v, want ErrBadSnapshot", err)
	}
	if got := restored.AllocateEventID(); got != 4 {
		t.Fatalf("allocator after malformed restore = %d, want 4", got)
	}
	if got := mustLastComplete(t, restored, "c1"); got != 2 {
		t.Fatalf("cursor after malformed restore = %d, want 2", got)
	}
}
