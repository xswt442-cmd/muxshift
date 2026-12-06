package dvr

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xswt442-cmd/muxshift/core"
	"github.com/xswt442-cmd/muxshift/core/hls"
)

func TestConcurrentAddSameSequencePublishesOnce(t *testing.T) {
	body := make([]byte, 32*tsPacket)
	for offset := 0; offset < len(body); offset += tsPacket {
		body[offset] = syncByte
	}
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		arrived <- struct{}{}
		<-release
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)

	dir := filepath.Join(t.TempDir(), "buffer")
	buffer, err := New(Options{Dir: dir})
	if err != nil {
		t.Fatalf("new buffer: %v", err)
	}
	t.Cleanup(func() { _ = buffer.Close() })
	segment := hls.Segment{
		Sequence: 7,
		Duration: 2 * time.Second,
		URI:      server.URL + "/segment.ts",
	}

	type result struct {
		stored Segment
		err    error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			stored, err := buffer.Add(context.Background(), server.Client(), segment)
			results <- result{stored: stored, err: err}
		}()
	}
	close(start)
	for range 2 {
		select {
		case <-arrived:
		case <-time.After(5 * time.Second):
			t.Fatal("both concurrent adds did not reach the origin")
		}
	}
	close(release)

	var succeeded int
	var duplicateRefused int
	for range 2 {
		got := <-results
		switch {
		case got.err == nil:
			succeeded++
		case errors.Is(got.err, core.ErrInvalid):
			duplicateRefused++
		default:
			t.Fatalf("concurrent add = %v", got.err)
		}
	}
	if requests.Load() != 2 {
		t.Fatalf("origin requests = %d, want 2", requests.Load())
	}
	if succeeded != 1 || duplicateRefused != 1 {
		t.Fatalf("outcomes = %d success, %d duplicate, want one of each", succeeded, duplicateRefused)
	}
	segments := buffer.Segments()
	if len(segments) != 1 {
		t.Fatalf("stored segments = %d, want 1", len(segments))
	}
	if got := readFile(t, segments[0].Path); !bytes.Equal(got, body) {
		t.Fatalf("published segment has %d bytes, want %d", len(got), len(body))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read buffer directory: %v", err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".part") {
			t.Fatalf("concurrent duplicate left %q behind", entry.Name())
		}
	}
}

func TestConcurrentRecordAndEvictWithStreamingIO(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "buffer")
	buffer, err := New(Options{Dir: dir, MaxBytes: 1})
	if err != nil {
		t.Fatalf("new buffer: %v", err)
	}
	t.Cleanup(func() { _ = buffer.Close() })
	addFixture(t, buffer)

	plan, err := buffer.prepareRecording(2 * time.Second)
	if err != nil {
		t.Fatalf("prepare recording: %v", err)
	}
	start := make(chan struct{})
	var writeErr error
	var removed []int
	var wait sync.WaitGroup
	wait.Add(2)
	go func() {
		defer wait.Done()
		<-start
		writeErr = buffer.writeRecording(plan)
	}()
	go func() {
		defer wait.Done()
		<-start
		removed = buffer.Evict(func(Segment) bool { return false })
	}()
	close(start)
	wait.Wait()
	if writeErr != nil {
		t.Fatalf("stream pinned recording: %v", writeErr)
	}
	if len(removed) != 1 || removed[0] != 0 {
		t.Fatalf("evicted = %v, want only the unpinned segment", removed)
	}
	recording, err := buffer.publishRecording(plan, false)
	if err != nil {
		t.Fatalf("publish recording: %v", err)
	}
	if recording.FirstSequence != 1 || recording.LastSequence != 1 {
		t.Fatalf("recording sequences = %d..%d, want 1..1", recording.FirstSequence, recording.LastSequence)
	}
	if err := recording.Valid(); err != nil {
		t.Fatalf("recording did not survive concurrent eviction: %v", err)
	}
}

func TestConcurrentRecordingBudgetReservation(t *testing.T) {
	buffer, err := New(Options{Dir: filepath.Join(t.TempDir(), "buffer")})
	if err != nil {
		t.Fatalf("new buffer: %v", err)
	}
	t.Cleanup(func() { _ = buffer.Close() })
	addFixture(t, buffer)
	budget := int64(0)
	for _, segment := range buffer.Segments() {
		budget += segment.Bytes
	}
	buffer.opts.RecordingBytes = budget

	type result struct {
		recording Recording
		lease     *Lease
		err       error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			recording, lease, err := buffer.RecordAndLease(0)
			results <- result{recording: recording, lease: lease, err: err}
		}()
	}
	close(start)

	var succeeded result
	var refused int
	for range 2 {
		got := <-results
		switch {
		case got.err == nil:
			if succeeded.lease != nil {
				t.Fatal("both concurrent cuts fit a one-recording budget")
			}
			succeeded = got
		case errors.Is(got.err, ErrNoSpace):
			refused++
		default:
			t.Fatalf("concurrent cut = %v", got.err)
		}
	}
	if succeeded.lease == nil || refused != 1 {
		t.Fatalf("outcomes = success %v, refused %d, want one success and one refusal", succeeded.lease != nil, refused)
	}
	defer func() {
		if err := succeeded.lease.Release(); err != nil {
			t.Errorf("release: %v", err)
		}
	}()
	if got := buffer.RecordingBytes(); got != budget {
		t.Fatalf("recording bytes = %d, want the %d-byte budget", got, budget)
	}
	if err := succeeded.recording.Valid(); err != nil {
		t.Fatalf("published recording is not valid: %v", err)
	}
}

func TestCloseKeepsPinnedRecordingInputsUntilStreamingEnds(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "buffer")
	buffer, err := New(Options{Dir: dir})
	if err != nil {
		t.Fatalf("new buffer: %v", err)
	}
	addFixture(t, buffer)
	plan, err := buffer.prepareRecording(0)
	if err != nil {
		t.Fatalf("prepare recording: %v", err)
	}
	if err := buffer.Close(); err != nil {
		t.Fatalf("close with a streaming recording: %v", err)
	}
	for _, segment := range plan.segments {
		if _, err := os.Stat(segment.Path); err != nil {
			t.Fatalf("close removed pinned segment %d: %v", segment.Sequence, err)
		}
	}
	if err := buffer.writeRecording(plan); err != nil {
		t.Fatalf("stream after close: %v", err)
	}
	if _, err := buffer.publishRecording(plan, false); !errors.Is(err, core.ErrClosed) {
		t.Fatalf("publish after close = %v, want ErrClosed", err)
	}
	buffer.abandonRecording(plan)
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("directory remains after the last pin released: %v", err)
	}
}

func TestCloseKeepsInFlightSegmentTempUntilCleanup(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "buffer")
	buffer, err := New(Options{Dir: dir})
	if err != nil {
		t.Fatalf("new buffer: %v", err)
	}
	temp, err := buffer.beginSegmentTemp(4)
	if err != nil {
		t.Fatalf("begin segment temp: %v", err)
	}
	if err := os.WriteFile(temp, []byte("partial"), 0o644); err != nil {
		t.Fatalf("write segment temp: %v", err)
	}
	if err := buffer.Close(); err != nil {
		t.Fatalf("close with an in-flight segment: %v", err)
	}
	if _, err := os.Stat(temp); err != nil {
		t.Fatalf("close removed the in-flight temporary file: %v", err)
	}
	if _, err := buffer.failSegmentTemp(hls.Segment{Sequence: 4}, temp, io.ErrShortWrite); !errors.Is(err, ErrNoSpace) {
		t.Fatalf("failed segment cleanup = %v, want ErrNoSpace", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("directory remains after temporary-file cleanup: %v", err)
	}
}

func TestEvictStopsAtPinnedSegmentUnderRetention(t *testing.T) {
	server := vodServer(t)
	info := readPlaylist(t, server.URL+"/vod/index.m3u8")
	buffer, err := New(Options{Dir: filepath.Join(t.TempDir(), "buffer"), Retention: 4 * time.Second})
	if err != nil {
		t.Fatalf("new buffer: %v", err)
	}
	t.Cleanup(func() { _ = buffer.Close() })

	seg0 := info.Segments[0]
	seg0.Sequence = 0
	if _, err := buffer.Add(context.Background(), server.Client(), seg0); err != nil {
		t.Fatalf("add segment 0: %v", err)
	}
	plan, err := buffer.prepareRecording(0)
	if err != nil {
		t.Fatalf("prepare recording: %v", err)
	}

	for seq := 1; seq <= 2; seq++ {
		seg := info.Segments[1]
		seg.Sequence = seq
		if _, err := buffer.Add(context.Background(), server.Client(), seg); err != nil {
			t.Fatalf("add segment %d: %v", seq, err)
		}
	}

	if removed := buffer.Evict(nil); len(removed) != 0 {
		t.Fatalf("evicted while segment 0 pinned = %v, want none", removed)
	}
	segments := buffer.Segments()
	if len(segments) != 3 || segments[0].Sequence != 0 || segments[1].Sequence != 1 || segments[2].Sequence != 2 {
		t.Fatalf("segments while pinned = %+v, want sequences [0 1 2]", segments)
	}

	buffer.abandonRecording(plan)
	removed := buffer.Evict(nil)
	if len(removed) != 1 || removed[0] != 0 {
		t.Fatalf("evicted after unpin = %v, want [0]", removed)
	}
	segments = buffer.Segments()
	if len(segments) != 2 || segments[0].Sequence != 1 || segments[1].Sequence != 2 {
		t.Fatalf("remaining segments = %+v, want sequences [1 2]", segments)
	}
}

func TestEvictStopsAtPinnedSegmentUnderMaxBytes(t *testing.T) {
	server := vodServer(t)
	info := readPlaylist(t, server.URL+"/vod/index.m3u8")
	buffer, err := New(Options{Dir: filepath.Join(t.TempDir(), "buffer")})
	if err != nil {
		t.Fatalf("new buffer: %v", err)
	}
	t.Cleanup(func() { _ = buffer.Close() })

	seg0 := info.Segments[0]
	seg0.Sequence = 0
	stored0, err := buffer.Add(context.Background(), server.Client(), seg0)
	if err != nil {
		t.Fatalf("add segment 0: %v", err)
	}
	buffer.mu.Lock()
	buffer.opts.MaxBytes = stored0.Bytes
	buffer.mu.Unlock()

	plan, err := buffer.prepareRecording(0)
	if err != nil {
		t.Fatalf("prepare recording: %v", err)
	}

	for seq := 1; seq <= 2; seq++ {
		seg := info.Segments[0]
		seg.Sequence = seq
		if _, err := buffer.Add(context.Background(), server.Client(), seg); err != nil {
			t.Fatalf("add segment %d: %v", seq, err)
		}
	}

	if removed := buffer.Evict(nil); len(removed) != 0 {
		t.Fatalf("evicted while segment 0 pinned = %v, want none", removed)
	}
	if ranges := buffer.Ranges(); len(ranges) != 1 {
		t.Fatalf("ranges while pinned = %+v, want 1 contiguous range", ranges)
	}
	segments := buffer.Segments()
	if len(segments) != 3 || segments[0].Sequence != 0 || segments[1].Sequence != 1 || segments[2].Sequence != 2 {
		t.Fatalf("segments while pinned = %+v, want sequences [0 1 2]", segments)
	}

	buffer.abandonRecording(plan)
	removed := buffer.Evict(nil)
	if len(removed) != 2 || removed[0] != 0 || removed[1] != 1 {
		t.Fatalf("evicted after unpin = %v, want [0 1]", removed)
	}
	segments = buffer.Segments()
	if len(segments) != 1 || segments[0].Sequence != 2 {
		t.Fatalf("remaining segments = %+v, want sequence [2]", segments)
	}
}
