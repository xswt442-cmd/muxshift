package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xswt442-cmd/muxshift/core/dvr"
)

// TestMeasureAnchorKeepsTheEpochOfItsSegment runs the race the epoch check has
// to survive: the playlist declares a discontinuity while the segment is being
// measured. The anchor belongs to the media it measured, so it has to name the
// clock that media was stored in, and asking for a window afterwards has to be
// refused instead of silently pairing old media with the new clock.
func TestMeasureAnchorKeepsTheEpochOfItsSegment(t *testing.T) {
	buffer, add := fixtureBuffer(t)
	point, err := buffer.OldestSegment()
	if err != nil {
		t.Fatalf("oldest segment: %v", err)
	}
	jumped := false
	stubProbe(t, 55*time.Second, func() {
		if !jumped {
			jumped = true
			add(2, true)
		}
	})

	runner := &dvrRunner{buffer: buffer, source: "fixture"}
	anchor, err := runner.measureAnchor(point)
	if err != nil {
		t.Fatalf("measure the anchor: %v", err)
	}
	if anchor.Epoch != 1 {
		t.Fatalf("the anchor names epoch %d, want the epoch of the segment it measured (1)", anchor.Epoch)
	}
	if got := buffer.Epoch(); got != 2 {
		t.Fatalf("the buffer's epoch is %d, want 2 after the jump", got)
	}
	// The pair measured at the old point describes a clock the buffer has left,
	// so it must not be handed out for the new one; a fresh measurement of the
	// new point is what restores a usable anchor.
	if anchor, err := runner.bufferAnchor(dvr.Range{Start: 0, End: 2 * time.Second}); err == nil {
		t.Fatalf("the anchor measured in epoch 1 was used for the new clock: %+v", anchor)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	fresh, err := runner.waitBufferAnchor(ctx, dvr.Range{Start: 2 * time.Second, End: 4 * time.Second})
	if err != nil {
		t.Fatalf("measuring the new clock: %v", err)
	}
	if fresh.Epoch != 2 {
		t.Fatalf("the new anchor names epoch %d, want 2", fresh.Epoch)
	}
}

// TestFailedAnchorRetriesAfterNextSegmentInSameEpoch pins the retry trigger. The
// point an anchor describes does not move while a range grows, so "the buffer
// stored another segment" is a different question from "which point is
// measured". A failed measurement must be retried once new media arrives, must
// not be retried on every poll, and a measurement that succeeded must stand.
func TestFailedAnchorRetriesAfterNextSegmentInSameEpoch(t *testing.T) {
	buffer, add := fixtureBuffer(t)
	refused := errors.New("ffprobe could not read the segment")

	var mu sync.Mutex
	calls := 0
	original := probeFirstMediaTime
	t.Cleanup(func() { probeFirstMediaTime = original })
	probeFirstMediaTime = func(ctx context.Context, path string) (time.Duration, error) {
		mu.Lock()
		calls++
		first := calls == 1
		mu.Unlock()
		if first {
			return 0, refused
		}
		return 100 * time.Second, nil
	}
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		return calls
	}

	runner := &dvrRunner{buffer: buffer, source: "fixture"}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	runner.refreshAnchor()
	if _, err := runner.waitAnchor(ctx); !errors.Is(err, refused) {
		t.Fatalf("waiting on a failed measurement reports %v, want the probe's error", err)
	}
	if anchor, err := runner.bufferAnchor(dvr.Range{Start: 0, End: 2 * time.Second}); err == nil {
		t.Fatalf("a failed measurement produced an anchor: %+v", anchor)
	}

	// Nothing new has arrived, so nothing new can be learned: polling must not
	// start another measurement.
	after := count()
	for i := 0; i < 5; i++ {
		runner.refreshAnchor()
	}
	time.Sleep(50 * time.Millisecond)
	if got := count(); got != after {
		t.Fatalf("the buffer measured %d times without a new segment, want %d", got, after)
	}

	// A second segment in the same epoch is the trigger.
	add(2, false)
	anchor, err := runner.waitBufferAnchor(ctx, dvr.Range{Start: 0, End: 2 * time.Second})
	if err != nil {
		t.Fatalf("the retry after new media did not produce an anchor: %v", err)
	}
	if anchor.Epoch != 1 {
		t.Fatalf("the retried anchor names epoch %d, want 1", anchor.Epoch)
	}
	if anchor.BufferStart != 0 {
		t.Fatalf("the retried anchor starts at buffer %s, want the measured segment's 0s", anchor.BufferStart)
	}
	if got := count(); got != after+1 {
		t.Fatalf("the retry measured %d times, want one more than %d", got, after)
	}

	// A measurement that succeeded stands: growing the range does not make it
	// stale, and re-measuring would only cost another ffprobe.
	add(3, false)
	runner.refreshAnchor()
	time.Sleep(50 * time.Millisecond)
	if got := count(); got != after+1 {
		t.Fatalf("a successful acquisition was measured again (%d calls, want %d)", got, after+1)
	}
}

// TestFailedAnchorFallsBackToTheNewestSegment runs the other half of the retry
// policy: after the same segment fails twice, the runner stops insisting on it
// and measures what the buffer has, because the older media may simply be
// unreadable. The replacement anchor starts where that segment started, so every
// window before it has to be refused instead of extrapolated backwards.
func TestFailedAnchorFallsBackToTheNewestSegment(t *testing.T) {
	buffer, add := fixtureBuffer(t)
	original := probeFirstMediaTime
	t.Cleanup(func() { probeFirstMediaTime = original })
	probeFirstMediaTime = func(ctx context.Context, path string) (time.Duration, error) {
		if strings.HasSuffix(path, "seg-00000003.ts") {
			return 100 * time.Second, nil
		}
		return 0, errors.New("ffprobe could not read the segment")
	}

	runner := &dvrRunner{buffer: buffer, source: "fixture"}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	runner.refreshAnchor()
	if _, err := runner.waitAnchor(ctx); err == nil {
		t.Fatal("the first measurement reported no error, want the probe's")
	}
	add(2, false)
	runner.refreshAnchor()
	if _, err := runner.waitAnchor(ctx); err == nil {
		t.Fatal("the retry reported no error, want the probe's")
	}

	// Third attempt: the first segment could not be read twice, so the newest
	// segment becomes the measurement point.
	add(3, false)
	runner.refreshAnchor()
	anchor, err := runner.waitAnchor(ctx)
	if err != nil {
		t.Fatalf("falling back to the newest segment: %v", err)
	}
	if anchor.BufferStart != 4*time.Second {
		t.Fatalf("the replacement anchor starts at buffer %s, want the newest segment's 4s", anchor.BufferStart)
	}
	if anchor.MediaStart != 100*time.Second {
		t.Fatalf("the replacement anchor measured %s, want 100s", anchor.MediaStart)
	}
	if got, err := runner.bufferAnchor(dvr.Range{Start: 0, End: 4 * time.Second}); err == nil {
		t.Fatalf("a window before the replacement anchor was authorised: %+v", got)
	}
	if _, err := runner.bufferAnchor(dvr.Range{Start: 4 * time.Second, End: 6 * time.Second}); err != nil {
		t.Fatalf("a window at the replacement anchor: %v", err)
	}
}

// TestBufferAnchorRefusesAWindowAcrossASkippedSegment is the same-epoch hazard:
// the playlist skips segments, the buffer splits into two ranges, and the epoch
// does not move. A window that reaches across the hole can only be authorised if
// one continuous range holds all of it, which is exactly what the split denies.
func TestBufferAnchorRefusesAWindowAcrossASkippedSegment(t *testing.T) {
	buffer, add := fixtureBuffer(t)
	// Segment 1 fills 0s..2s; segment 4 skips 2 and 3, which ends that range and
	// starts the next one where the skipped media would have been.
	add(4, false)
	ranges := buffer.Ranges()
	if len(ranges) != 2 {
		t.Fatalf("ranges = %v, want two after the skipped segments", ranges)
	}
	stubProbe(t, 50*time.Second, nil)

	runner := &dvrRunner{buffer: buffer, source: "fixture"}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// The measurement follows the buffer's current range, so the anchor belongs
	// to the media after the skipped segment.
	anchor, err := runner.waitBufferAnchor(ctx, dvr.Range{Start: 2 * time.Second, End: 4 * time.Second})
	if err != nil {
		t.Fatalf("the current range: %v", err)
	}
	if anchor.BufferStart != 2*time.Second {
		t.Fatalf("the anchor starts at buffer %s, want the current range's 2s", anchor.BufferStart)
	}

	// Nothing measured before the gap can explain the hole, so a window that
	// spans it is refused rather than extended over it.
	crossed, err := runner.bufferAnchor(dvr.Range{Start: 0, End: 4 * time.Second})
	if err == nil {
		t.Fatalf("a window across the skipped segments was authorised: %+v", crossed)
	}
	if !strings.Contains(err.Error(), "before the measured segment") &&
		!strings.Contains(err.Error(), "continuous range") {
		t.Fatalf("the refusal reads %q, want it to point at the range", err)
	}
	if anchor, err := runner.bufferAnchor(dvr.Range{Start: 2 * time.Second, End: 4 * time.Second}); err != nil {
		t.Fatalf("a window inside the measured range: %v (anchor %+v)", err, anchor)
	}
}

// TestMeasuredRangeStopsAuthorisingWhenEvicted keeps an old measurement from
// outliving the media it measured. Once the measured range is gone the window it
// used to explain has no media behind it, so it must be refused — the anchor is a
// statement about stored segments, not a licence to keep replaying their times.
func TestMeasuredRangeStopsAuthorisingWhenEvicted(t *testing.T) {
	buffer, add := fixtureBufferOptions(t, dvr.Options{Retention: 3 * time.Second})
	stubProbe(t, 100*time.Second, nil)
	runner := &dvrRunner{buffer: buffer, source: "fixture"}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := runner.waitAnchor(ctx); err != nil {
		t.Fatalf("measuring the first range: %v", err)
	}

	add(2, false)
	if removed := buffer.Evict(nil); len(removed) != 1 || removed[0] != 1 {
		t.Fatalf("evicted %v, want the measured segment 1", removed)
	}
	if ranges := buffer.Ranges(); len(ranges) != 1 || ranges[0].Start != 2*time.Second {
		t.Fatalf("ranges after eviction = %v, want just 2s..4s", ranges)
	}

	if anchor, err := runner.bufferAnchor(dvr.Range{Start: 0, End: 2 * time.Second}); err == nil {
		t.Fatalf("an evicted range was still authorised: %+v", anchor)
	}
	if anchor, err := runner.bufferAnchor(dvr.Range{Start: 2 * time.Second, End: 4 * time.Second}); err == nil && anchor.BufferStart != 2*time.Second {
		t.Fatalf("the new range used the anchor of the evicted one: %+v", anchor)
	}
	if anchor, err := runner.waitBufferAnchor(ctx, dvr.Range{Start: 2 * time.Second, End: 4 * time.Second}); err != nil || anchor.BufferStart != 2*time.Second {
		t.Fatalf("new range measurement = %+v, %v, want an anchor at 2s", anchor, err)
	}
}

// TestOldRangeReplaysUnderItsOwnIdentity keeps history usable without letting it
// borrow a newer clock: a recording cut before the discontinuity stays replayable
// through the anchor measured on its own media, and the anchor measured after the
// jump must not be used for it.
func TestOldRangeReplaysUnderItsOwnIdentity(t *testing.T) {
	buffer, add := fixtureBuffer(t)
	add(2, false)
	stubProbe(t, 100*time.Second, nil)
	runner := &dvrRunner{buffer: buffer, source: "fixture"}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	before, err := runner.waitBufferAnchor(ctx, dvr.Range{Start: 0, End: 4 * time.Second})
	if err != nil {
		t.Fatalf("measuring before the jump: %v", err)
	}
	recording, err := buffer.Record(0)
	if err != nil {
		t.Fatalf("cut a recording: %v", err)
	}
	if _, err := replayFileFor(recording, before); err != nil {
		t.Fatalf("the recording does not replay under its own anchor: %v", err)
	}

	// The playlist declares a discontinuity: the epoch moves and a new anchor is
	// measured for the media after it.
	add(3, true)
	after, err := runner.waitBufferAnchor(ctx, dvr.Range{Start: 4 * time.Second, End: 6 * time.Second})
	if err != nil {
		t.Fatalf("measuring after the jump: %v", err)
	}
	if after.Epoch == before.Epoch {
		t.Fatalf("both anchors name epoch %d, want different clocks", after.Epoch)
	}
	if _, err := replayFileFor(recording, after); err == nil {
		t.Fatal("the recording accepted the anchor measured after the discontinuity")
	}
}

// TestCurrentSegmentFollowsTheClock guards the choice of measurement point: after
// a jump the oldest segment is old media, so the buffer has to offer the first
// segment of the range it is filling now.
func TestCurrentSegmentFollowsTheClock(t *testing.T) {
	buffer, add := fixtureBuffer(t)
	add(2, true)
	current, err := buffer.CurrentSegment()
	if err != nil {
		t.Fatalf("current segment: %v", err)
	}
	if current.Epoch != 2 {
		t.Fatalf("the current point is in epoch %d, want 2", current.Epoch)
	}
	oldest, err := buffer.OldestSegment()
	if err != nil {
		t.Fatalf("oldest segment: %v", err)
	}
	if oldest.Epoch != 1 {
		t.Fatalf("the oldest point is in epoch %d, want 1", oldest.Epoch)
	}
}

// TestBufferAnchorDoesNotWaitForTheMeasurement keeps ffprobe off the drawing
// thread: a caller asking while the measurement runs is told to come back, and
// the answer arrives once it is done.
func TestBufferAnchorDoesNotWaitForTheMeasurement(t *testing.T) {
	buffer, _ := fixtureBuffer(t)
	release := make(chan struct{})
	original := probeFirstMediaTime
	t.Cleanup(func() { probeFirstMediaTime = original })
	probeFirstMediaTime = func(ctx context.Context, path string) (time.Duration, error) {
		<-release
		return 100 * time.Second, nil
	}

	runner := &dvrRunner{buffer: buffer, source: "fixture"}
	runner.refreshAnchor()
	if _, err := runner.bufferAnchor(dvr.Range{Start: 0, End: 2 * time.Second}); err == nil ||
		!strings.Contains(err.Error(), "still measuring") {
		t.Fatalf("an unfinished measurement reports %v, want a come-back-later error", err)
	}
	close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	anchor, err := runner.waitBufferAnchor(ctx, dvr.Range{Start: 0, End: 2 * time.Second})
	if err != nil {
		t.Fatalf("waiting for the measurement: %v", err)
	}
	if anchor.MediaStart != 100*time.Second || anchor.Interval.End != 2*time.Second {
		t.Fatalf("the anchor measures %s and covers to %s", anchor.MediaStart, anchor.Interval.End)
	}
}

const aPlaylistOverOneSegment = `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-TARGETDURATION:2
#EXT-X-MEDIA-SEQUENCE:0
#EXTINF:2.000000,
#EXT-X-PROGRAM-DATE-TIME:2026-01-01T00:00:00.000Z
seg0.ts
#EXT-X-ENDLIST
`

// TestAFailedSegmentReadIsNamedAndClearsItself keeps an outage visible when the
// playlist is fine but the segment is not. The page used to clear the failure as
// soon as the playlist parsed, so a source whose segments were refused read as
// healthy; the row now keeps the failure until a segment is actually stored.
func TestAFailedSegmentReadIsNamedAndClearsItself(t *testing.T) {
	body, err := os.ReadFile("../core/hls/testdata/vod/seg0.ts")
	if err != nil {
		t.Fatalf("read the segment fixture: %v", err)
	}
	var serving atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte(aPlaylistOverOneSegment))
		case "/seg0.ts":
			if !serving.Load() {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "video/mp2t")
			_, _ = w.Write(body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	runner, err := startDVR(server.URL+"/index.m3u8", dvr.Options{
		Dir:         t.TempDir(),
		Source:      "fixture",
		SourceEpoch: 1,
	})
	if err != nil {
		t.Fatalf("start the buffer: %v", err)
	}
	defer func() { _ = runner.Close() }()

	// The playlist reads; the segment does not. The outage must be named.
	usage := waitForUsage(t, runner, 10*time.Second, func(u dvrUsage) bool { return u.readErr != "" })
	if !strings.Contains(usage.readErr, "404") {
		t.Fatalf("the failure reads %q, want the refused segment", usage.readErr)
	}
	if usage.segments != 0 {
		t.Fatalf("a refused segment was counted as stored: %d segment(s)", usage.segments)
	}
	if !strings.Contains(runner.usageLine("fixture/index.m3u8"), "cannot be read") {
		t.Fatalf("the row does not name the failure: %q", runner.usageLine("fixture/index.m3u8"))
	}

	// The same segment starts working: the failure clears only now.
	serving.Store(true)
	served := waitForUsage(t, runner, 10*time.Second, func(u dvrUsage) bool {
		return u.readErr == "" && u.segments == 1
	})
	if served.segments != 1 {
		t.Fatalf("the segment landed %d times, want once", served.segments)
	}
	if strings.Contains(runner.usageLine("fixture/index.m3u8"), "cannot be read") {
		t.Fatalf("the row still names a failure after a segment landed: %q",
			runner.usageLine("fixture/index.m3u8"))
	}
}

// waitForUsage polls the runner until want agrees, and fails the test with the
// last reading when the deadline passes first.
func waitForUsage(t *testing.T, runner *dvrRunner, within time.Duration, want func(dvrUsage) bool) dvrUsage {
	t.Helper()
	deadline := time.Now().Add(within)
	var usage dvrUsage
	for {
		usage = runner.usage()
		if want(usage) {
			return usage
		}
		if time.Now().After(deadline) {
			t.Fatalf("the buffer never got there: %+v", usage)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// aPlaylistOverTwoSegments offers a second segment after the first, so a poll
// that skips a refused segment can be told apart from one that stops there.
const aPlaylistOverTwoSegments = `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-TARGETDURATION:2
#EXT-X-MEDIA-SEQUENCE:0
#EXTINF:2.000000,
seg0.ts
#EXTINF:2.000000,
seg1.ts
#EXT-X-ENDLIST
`

// TestAMixedPlaylistDoesNotSkipTheSegmentItCouldNotRead is the counterexample the
// review found: the first segment was refused, the second was stored, and the
// cursor moved past the refused one, so it was never fetched again even after it
// became readable. A poll now stops at the first failure instead.
func TestAMixedPlaylistDoesNotSkipTheSegmentItCouldNotRead(t *testing.T) {
	body, err := os.ReadFile("../core/hls/testdata/vod/seg0.ts")
	if err != nil {
		t.Fatalf("read the segment fixture: %v", err)
	}
	var serving atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = w.Write([]byte(aPlaylistOverTwoSegments))
		case "/seg0.ts":
			if !serving.Load() {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(body)
		case "/seg1.ts":
			_, _ = w.Write(body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	runner, err := startDVR(server.URL+"/index.m3u8", dvr.Options{
		Dir:         t.TempDir(),
		Source:      "fixture",
		SourceEpoch: 1,
	})
	if err != nil {
		t.Fatalf("start the buffer: %v", err)
	}
	defer func() { _ = runner.Close() }()

	// The first segment is refused while the second is fine. Storing the second
	// would move the cursor past the first, so nothing may be stored at all.
	usage := waitForUsage(t, runner, 10*time.Second, func(u dvrUsage) bool { return u.readErr != "" })
	if !strings.Contains(usage.readErr, "404") {
		t.Fatalf("the failure reads %q, want the refused segment", usage.readErr)
	}
	if usage.segments != 0 {
		t.Fatalf("the poll stored %d segment(s) after a refusal, so the refused one was skipped", usage.segments)
	}

	// Once the first segment is readable again both land, in order.
	serving.Store(true)
	served := waitForUsage(t, runner, 10*time.Second, func(u dvrUsage) bool {
		return u.readErr == "" && u.segments == 2
	})
	if served.segments != 2 {
		t.Fatalf("the buffer holds %d segment(s), want both", served.segments)
	}
}

// TestAWindowThatMovedOnDoesNotStallTheBuffer follows the Core's gap rule: a
// segment that dropped out of the live window cannot be fetched again, so the
// buffer continues from what the window now offers instead of waiting forever.
func TestAWindowThatMovedOnDoesNotStallTheBuffer(t *testing.T) {
	body, err := os.ReadFile("../core/hls/testdata/vod/seg0.ts")
	if err != nil {
		t.Fatalf("read the segment fixture: %v", err)
	}
	var phase atomic.Int32
	first := `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-TARGETDURATION:2
#EXT-X-MEDIA-SEQUENCE:0
#EXTINF:2.000000,
seg0.ts
#EXTINF:2.000000,
seg1.ts
`
	later := `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-TARGETDURATION:2
#EXT-X-MEDIA-SEQUENCE:2
#EXTINF:2.000000,
seg2.ts
#EXTINF:2.000000,
seg3.ts
`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			if phase.Load() == 0 {
				_, _ = w.Write([]byte(first))
				return
			}
			_, _ = w.Write([]byte(later))
		case "/seg0.ts", "/seg2.ts", "/seg3.ts":
			_, _ = w.Write(body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	runner, err := startDVR(server.URL+"/index.m3u8", dvr.Options{
		Dir:         t.TempDir(),
		Source:      "fixture",
		SourceEpoch: 1,
	})
	if err != nil {
		t.Fatalf("start the buffer: %v", err)
	}
	defer func() { _ = runner.Close() }()

	// seg0 is stored, seg1 is refused: the cursor sits on seg1.
	waitForUsage(t, runner, 10*time.Second, func(u dvrUsage) bool {
		return u.readErr != "" && u.segments == 1
	})

	// The window moves on: seg1 is gone and seg2 is what the source offers now.
	phase.Store(1)
	served := waitForUsage(t, runner, 15*time.Second, func(u dvrUsage) bool {
		return u.readErr == "" && u.segments >= 3
	})
	if served.segments < 3 {
		t.Fatalf("the buffer holds %d segment(s), want the window to continue", served.segments)
	}
	if !strings.Contains(runner.state(), "gap") {
		t.Fatalf("the skipped segment left no gap behind: %q", runner.state())
	}
}

// TestASignedAddressIsNotWrittenOut is the security case: a signed address carries
// its token in the query, and the failure it produces quotes the whole address.
// The reason is kept, the token is not — not in the row, and not in the text that
// goes to the log.
func TestASignedAddressIsNotWrittenOut(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "what the server says", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	signed := server.URL + "/index.m3u8?token=TOP_SECRET_123#key"
	runner, err := startDVR(signed, dvr.Options{
		Dir:         t.TempDir(),
		Source:      "fixture",
		SourceEpoch: 1,
	})
	if err != nil {
		t.Fatalf("start the buffer: %v", err)
	}
	defer func() { _ = runner.Close() }()

	usage := waitForUsage(t, runner, 10*time.Second, func(u dvrUsage) bool { return u.readErr != "" })
	if strings.Contains(usage.readErr, "TOP_SECRET_123") || strings.Contains(usage.readErr, "key") {
		t.Fatalf("the failure repeats the secret: %q", usage.readErr)
	}
	if !strings.Contains(usage.readErr, "503") {
		t.Fatalf("the failure lost the reason: %q", usage.readErr)
	}

	line := runner.usageLine("fixture/index.m3u8")
	if strings.Contains(line, "TOP_SECRET_123") {
		t.Fatalf("the row repeats the secret: %q", line)
	}
	if strings.Contains(line, "token=") {
		t.Fatalf("the row repeats the query: %q", line)
	}
	if got := shortURI(signed); strings.Contains(got, "TOP_SECRET_123") || strings.Contains(got, "token=") {
		t.Fatalf("the short address repeats the secret: %q", got)
	}
	reason := redactSecrets(`Get "` + signed + `": dial tcp: refused`)
	if strings.Contains(reason, "TOP_SECRET_123") || strings.Contains(reason, "key") {
		t.Fatalf("redaction left the secret: %q", reason)
	}
	if !strings.Contains(reason, "refused") {
		t.Fatalf("redaction lost the reason: %q", reason)
	}
}

func TestByteLineMovesUnitsWhereTheyChange(t *testing.T) {
	for _, c := range []struct {
		bytes int64
		want  string
	}{
		{0, "0 bytes"},
		{512, "512 bytes"},
		{2048, "2.0 KiB"},
		{3 << 20, "3.0 MiB"},
		{2 << 30, "2.0 GiB"},
	} {
		if got := byteLine(c.bytes); got != c.want {
			t.Errorf("byteLine(%d) = %q, want %q", c.bytes, got, c.want)
		}
	}
}

// TestACleanupThatKeptAFileSaysWhy is the honesty requirement of the cleanup
// action: a pass that left a file on disk says which file and why, instead of
// reporting a clean sweep.
func TestACleanupThatKeptAFileSaysWhy(t *testing.T) {
	cleanup := dvrCleanup{kept: []string{"rec-1.ts: a player still holds it"}}
	line := cleanup.line()
	if !strings.Contains(line, "removed 0 recording(s)") {
		t.Fatalf("line = %q, want the removal count", line)
	}
	if !strings.Contains(line, "kept 1 (rec-1.ts: a player still holds it)") {
		t.Fatalf("line = %q, want the file and its reason", line)
	}
	if strings.Contains(line, "freed 3") {
		t.Fatalf("line = %q claims bytes it did not free", line)
	}
}

// TestTheBudgetLineIsStatedAsALimit keeps the page from presenting a limit as if
// it were the current usage.
func TestTheBudgetLineIsStatedAsALimit(t *testing.T) {
	a := &appState{replayState: replayState{
		budget:     builtinDVRBudget(),
		budgetFrom: "the built-in defaults",
	}}
	line := a.budgetLine()
	if !strings.Contains(line, "keeps 60s") {
		t.Fatalf("line = %q, want the retention it states", line)
	}
	if !strings.Contains(line, "a limit, not what is in use") {
		t.Fatalf("line = %q, want the caveat", line)
	}
	if !strings.Contains(line, "the built-in defaults") {
		t.Fatalf("line = %q, want where the limit came from", line)
	}
}

// TestTwoBuffersMadeInTheSameSecondReadApart keeps the page from claiming two
// buffers are one: instance ids carry a nanosecond stamp, and a short name that
// only keeps the head would cut them down to the same string.
func TestTwoBuffersMadeInTheSameSecondReadApart(t *testing.T) {
	// The counterexample the review named: the same prefix, two counters. The id
	// ends in the Core's per-process counter, so the name keeps it verbatim
	// instead of hoping a digest of the whole id never collides.
	first := "buf-1794510388264000000-265"
	second := "buf-1794510388491000000-492"
	if got, want := instanceName(first), "buf-1794510388-265"; got != want {
		t.Fatalf("the first instance reads %q, want %q", got, want)
	}
	if got, want := instanceName(second), "buf-1794510388-492"; got != want {
		t.Fatalf("the second instance reads %q, want %q", got, want)
	}
	if instanceName(first) == instanceName(second) {
		t.Fatalf("two instances read as one name: %q", instanceName(first))
	}
	// A buffer made in the same nanosecond differs only by that counter, and the
	// two must still be told apart.
	next := "buf-1794510388264000000-266"
	if instanceName(first) == instanceName(next) {
		t.Fatalf("two buffers made in the same nanosecond read as one name: %q", instanceName(first))
	}
	for _, instance := range []string{first, second, next} {
		if name := instanceName(instance); len(name) > 24 {
			t.Fatalf("the name is not short enough for a row: %q (%d characters)", name, len(name))
		}
	}
	if instanceName("") != "buffer" {
		t.Fatalf("an empty instance reads %q", instanceName(""))
	}
	if instanceName("noseparator") != "noseparator" {
		t.Fatalf("an id without a counter reads %q", instanceName("noseparator"))
	}
}
