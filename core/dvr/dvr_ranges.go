package dvr

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/xswt442-cmd/muxshift/core/hls"
)

// Gap is a stretch of media time the buffer cannot replay.
type Gap struct {
	// Start and End are media times. End equals Start when the length is
	// unknown, for example after a download that failed with no playlist
	// timestamps on either side.
	Start time.Duration
	End   time.Duration
	// KnownLength reports whether End is a measured end rather than a marker.
	KnownLength bool
	// Reason says what is missing, for example "segment 7: 404 Not Found".
	Reason string
}

// String returns the spelling used in diagnostics.
func (g Gap) String() string {
	if !g.KnownLength {
		return fmt.Sprintf("gap at %s (%s)", g.Start.Round(time.Millisecond), g.Reason)
	}
	return fmt.Sprintf("gap %s..%s (%s)", g.Start.Round(time.Millisecond), g.End.Round(time.Millisecond), g.Reason)
}

// Range is one contiguous stretch of replayable media time.
type Range struct {
	// Start is the media time of the first stored segment's start.
	Start time.Duration
	// End is the media time where the last stored segment ends.
	End time.Duration
	// Segments are the stored segments making up the range, in order.
	Segments []Segment
	// Epoch is the media-clock epoch the whole range belongs to. A range is cut
	// where the clock was rebuilt, so every segment in it shares this epoch.
	Epoch uint64
}

// Contains reports whether a media time falls inside the range. The end is
// exclusive, so a time exactly at the boundary belongs to the next range.
func (r Range) Contains(at time.Duration) bool {
	return at >= r.Start && at < r.End
}

// String returns the spelling used in diagnostics.
func (r Range) String() string {
	return fmt.Sprintf("%s..%s (%d segments)", r.Start.Round(time.Millisecond), r.End.Round(time.Millisecond), len(r.Segments))
}

// noteGap records why a segment could not be stored. The gap's length is closed
// when the next playable segment arrives, because only then is the media time
// after it known.
func (b *Buffer) noteGap(segment hls.Segment, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || segment.Sequence < 0 || b.storedSequenceLocked(segment.Sequence) {
		return
	}
	b.recordSegmentGapLocked(segment.Sequence, fmt.Errorf("segment %d: %v", segment.Sequence, err))
}

// recordSegmentGapLocked appends or extends the open gap for one failed
// sequence. The caller holds the lock.
//
// The reason is kept, the address that produced it is not: a signed segment
// carries its token in the query, and an HTTP client quotes the address it could
// not fetch, so a stored reason would otherwise repeat the secret in every
// window that shows a gap and every log line that prints one.
func (b *Buffer) recordSegmentGapLocked(sequence int, err error) {
	reason := hls.Redact(err.Error())
	if b.pendingFailures == nil {
		b.pendingFailures = make(map[int]string)
	}
	if previous := b.pendingFailures[sequence]; previous != "" {
		reason = previous + "; " + reason
	}
	b.pendingFailures[sequence] = reason
	b.setPendingGapLocked()
}

// setPendingGapLocked places the open gap at the current clock and rebuilds its
// reason from the failed sequences still unresolved. The caller holds the lock.
func (b *Buffer) setPendingGapLocked() {
	reasons := make([]string, 0, len(b.pendingFailures))
	sequences := make([]int, 0, len(b.pendingFailures))
	for sequence := range b.pendingFailures {
		sequences = append(sequences, sequence)
	}
	sort.Ints(sequences)
	for _, sequence := range sequences {
		reasons = append(reasons, b.pendingFailures[sequence])
	}
	if b.pending == nil {
		gap := Gap{Start: b.next, End: b.next}
		b.gaps = append(b.gaps, gap)
		b.pending = &b.gaps[len(b.gaps)-1]
	}
	b.pending.Start = b.next
	b.pending.End = b.next
	b.pending.KnownLength = false
	b.pending.Reason = strings.Join(reasons, "; ")
}

// prepareIncomingLocked closes only the missing media before an incoming
// segment. Failures at later sequence numbers stay open and move after the
// incoming segment once it is stored. The caller holds the lock.
func (b *Buffer) prepareIncomingLocked(segment hls.Segment) bool {
	sequence := segment.Sequence
	delete(b.pendingFailures, sequence)
	earlier := b.takeEarlierFailuresLocked(sequence)
	if b.seen && uint64(sequence) > b.expected {
		earlier = append(earlier, fmt.Sprintf("playlist skipped from segment %d to %d", b.expected-1, sequence))
	}
	if len(earlier) == 0 {
		if len(b.pendingFailures) == 0 {
			b.discardPendingLocked()
		}
		return false
	}
	b.closeGapBeforeLocked(segment, strings.Join(earlier, "; "))
	return true
}

// takeEarlierFailuresLocked removes and returns failures for sequences before
// the incoming segment. Later failures remain in the open set.
func (b *Buffer) takeEarlierFailuresLocked(sequence int) []string {
	type failedReason struct {
		sequence int
		reason   string
	}
	var earlier []failedReason
	for failed, reason := range b.pendingFailures {
		if failed < sequence {
			earlier = append(earlier, failedReason{sequence: failed, reason: reason})
			delete(b.pendingFailures, failed)
		}
	}
	sort.Slice(earlier, func(i, j int) bool {
		return earlier[i].sequence < earlier[j].sequence
	})
	reasons := make([]string, 0, len(earlier))
	for _, failed := range earlier {
		reasons = append(reasons, failed.reason)
	}
	return reasons
}

// closeGapBeforeLocked measures and closes the gap in front of next. It leaves
// later failed sequences in pendingFailures. The caller holds the lock.
func (b *Buffer) closeGapBeforeLocked(next hls.Segment, reason string) {
	hadFailure := b.pending != nil
	if b.pending == nil {
		gap := Gap{Start: b.next, End: b.next}
		b.gaps = append(b.gaps, gap)
		b.pending = &b.gaps[len(b.gaps)-1]
	}
	b.pending.Reason = reason
	if last := b.last(); last != nil && last.HasProgramDateTime && next.HasProgramDateTime {
		if length, ok := subTime(next.ProgramDateTime.Sub(last.ProgramDateTime), last.Duration); ok && (length > 0 || length == 0 && !hadFailure) {
			if end, ok := addTime(b.next, length); ok {
				b.pending.End = end
				b.pending.KnownLength = true
				b.next = end
			}
		}
	}
	b.pending = nil
}

// discardPendingLocked withdraws an open gap when the exact segment that failed
// is stored on retry. The caller holds the lock.
func (b *Buffer) discardPendingLocked() {
	if b.pending == nil {
		return
	}
	if len(b.gaps) > 0 && &b.gaps[len(b.gaps)-1] == b.pending {
		b.gaps = b.gaps[:len(b.gaps)-1]
	}
	b.pending = nil
	b.pendingFailures = nil
}

// last returns the newest stored segment, or nil. The caller holds the lock.
func (b *Buffer) last() *Segment {
	if len(b.segments) == 0 {
		return nil
	}
	return &b.segments[len(b.segments)-1]
}

// BufferState is what one buffer holds at one moment. It is read under one
// lock, so the instance, the epoch and the ranges cannot come from three
// different moments: a decision that names them has to name one state, not a
// mixture of two.
type BufferState struct {
	Instance string
	Epoch    uint64
	Ranges   []Range
}

// State reads the buffer's identity and ranges together.
func (b *Buffer) State() BufferState {
	b.mu.Lock()
	defer b.mu.Unlock()
	return BufferState{Instance: b.instance, Epoch: b.epoch, Ranges: b.ranges()}
}

// Containing returns the one contiguous range that holds at, if there is one.
func (s BufferState) Containing(at time.Duration) (Range, bool) {
	for _, span := range s.Ranges {
		if span.Start <= at && at < span.End {
			return span, true
		}
	}
	return Range{}, false
}

// Ranges returns every contiguous stretch of stored media time, oldest first.
func (b *Buffer) Ranges() []Range {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ranges()
}

// ranges computes the ranges. The caller holds the lock.
func (b *Buffer) ranges() []Range {
	if len(b.segments) == 0 {
		return nil
	}
	out := make([]Range, 0, 1)
	current := Range{Start: b.segments[0].Start, Epoch: b.segments[0].epoch}
	for _, segment := range b.segments {
		if len(current.Segments) > 0 && (segment.split || segment.Start != current.End) {
			out = append(out, current)
			current = Range{Start: segment.Start, Epoch: segment.epoch}
		}
		current.Segments = append(current.Segments, segment)
		current.End = segment.End
	}
	return append(out, current)
}

// Available returns the newest contiguous range and where it ends. That is the
// part of the window a player can keep replaying while the source runs on; the
// older ranges stay listed by Ranges even when a gap separates them.
func (b *Buffer) Available() (Range, bool) {
	ranges := b.Ranges()
	if len(ranges) == 0 {
		return Range{}, false
	}
	return ranges[len(ranges)-1], true
}

// RangeContaining reports the one contiguous range that holds every buffer time
// in [from, to). It answers a different question than Ranges does: Ranges lists
// what is stored, while this says whether a stretch a caller is about to use is
// in one piece. A gap, a skipped segment or a discontinuity splits the stored
// media, and a caller that extrapolates across that split would claim replayable
// time the buffer cannot produce. Both readings happen under one lock, so a
// caller cannot validate a window against ranges that moved in between.
func (b *Buffer) RangeContaining(from, to time.Duration) (Range, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if to <= from {
		return Range{}, false
	}
	for _, span := range b.ranges() {
		if span.Start <= from && to <= span.End {
			return span, true
		}
	}
	return Range{}, false
}

// ClockPoint is the oldest stored segment together with the clock identity it
// belongs to. Measuring a segment and naming its epoch are two readings of the
// same state, so a caller that wants both has to take them under one lock: a
// discontinuity between the two reads would pair a segment with an epoch that
// arrived after it.
type ClockPoint struct {
	Segment Segment
	// Epoch is the media-clock epoch the segment belongs to.
	Epoch uint64
	// BufferInstance is the buffer that stored the segment.
	BufferInstance string
}

// OldestSegment returns the oldest stored segment and the clock it belongs to.
func (b *Buffer) OldestSegment() (ClockPoint, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, segment := range b.segments {
		return ClockPoint{Segment: segment, Epoch: segment.epoch, BufferInstance: b.instance}, nil
	}
	return ClockPoint{}, fmt.Errorf("%w: the buffer holds no segment", ErrNoRange)
}

// CurrentSegment returns the first segment of the range the buffer is filling
// now, with the clock it belongs to. That is the point an anchor has to be
// measured at to describe the clock the buffer is on: after a discontinuity, the
// oldest segment belongs to the clock that was replaced.
func (b *Buffer) CurrentSegment() (ClockPoint, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	ranges := b.ranges()
	if len(ranges) == 0 || len(ranges[len(ranges)-1].Segments) == 0 {
		return ClockPoint{}, fmt.Errorf("%w: the buffer holds no segment", ErrNoRange)
	}
	current := ranges[len(ranges)-1]
	segment := current.Segments[0]
	return ClockPoint{Segment: segment, Epoch: current.Epoch, BufferInstance: b.instance}, nil
}

// NewestSegment returns the last segment the buffer has stored, with its clock.
// It is the trigger for retrying a measurement that failed: the buffer's current
// point stays the same while a range grows, so "is there newer media than the
// segment that could not be read" is a different question from "which point does
// the anchor describe".
func (b *Buffer) NewestSegment() (ClockPoint, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	ranges := b.ranges()
	if len(ranges) == 0 || len(ranges[len(ranges)-1].Segments) == 0 {
		return ClockPoint{}, fmt.Errorf("%w: the buffer holds no segment", ErrNoRange)
	}
	current := ranges[len(ranges)-1]
	segment := current.Segments[len(current.Segments)-1]
	return ClockPoint{Segment: segment, Epoch: current.Epoch, BufferInstance: b.instance}, nil
}

// Locate returns the stored segment whose media time contains at, so a replay
// can start at the segment boundary at or before it.
func (b *Buffer) Locate(at time.Duration) (Segment, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, current := range b.ranges() {
		if !current.Contains(at) {
			continue
		}
		for _, segment := range current.Segments {
			if at >= segment.Start && at < segment.End {
				return segment, nil
			}
		}
		return current.Segments[len(current.Segments)-1], nil
	}
	for _, gap := range b.gaps {
		if at >= gap.Start && at <= gap.End {
			return Segment{}, fmt.Errorf("%w: %s", ErrNoRange, gap.String())
		}
	}
	return Segment{}, fmt.Errorf("%w: %s is outside %s", ErrNoRange, at.Round(time.Millisecond), b.describeLocked())
}

// rangeAtLocked returns the contiguous range that covers at. The caller holds
// the lock.
func (b *Buffer) rangeAtLocked(at time.Duration) (Range, error) {
	ranges := b.ranges()
	for _, current := range ranges {
		if current.Contains(at) {
			return current, nil
		}
	}
	for _, gap := range b.gaps {
		if at >= gap.Start && at <= gap.End {
			return Range{}, fmt.Errorf("%w: %s", ErrNoRange, gap.String())
		}
	}
	return Range{}, fmt.Errorf("%w: %s is outside %s", ErrNoRange, at.Round(time.Millisecond), b.describeLocked())
}

// describeLocked spells the buffered ranges for a refusal. The caller holds the
// lock.
func (b *Buffer) describeLocked() string {
	if len(b.segments) == 0 {
		return "an empty buffer"
	}
	parts := make([]string, 0, 2)
	for _, current := range b.ranges() {
		parts = append(parts, current.String())
	}
	return strings.Join(parts, ", ")
}

// Segments returns a copy of the stored segments in order.
func (b *Buffer) Segments() []Segment {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]Segment(nil), b.segments...)
}

// Gaps returns a copy of the recorded gaps in order.
func (b *Buffer) Gaps() []Gap {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]Gap(nil), b.gaps...)
}

// Bytes is how many segment bytes are stored.
func (b *Buffer) Bytes() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.bytes
}
