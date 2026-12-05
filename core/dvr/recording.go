package dvr

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/xswt442-cmd/muxshift/core"
)

// Recording is one immutable joined file and the map from a position inside it
// back to the buffer's clock.
//
// A caller asks for a time and gets a file whose first frame is not necessarily
// that time: a transport stream segment cannot be cut, so the file begins at the
// segment that holds the request. The times below make that difference explicit:
//
//	BufferTime = RecordingPosition + StartBufferTime
//
// where RecordingPosition is the position in the file (zero at its first frame).
// RequestedBufferTime is only what was asked for; StartBufferTime is where the
// file really begins.
//
// The buffer's clock is its own: it starts at the first segment the buffer
// stored, so it is not the source's media clock. Reaching the source's clock and
// then shared event time needs an Anchor that was measured for this source, and
// a track offset whose sign follows the Core timeline (event = media - offset).
type Recording struct {
	// ID names this recording and never changes: two requests in the same
	// second get different files, and a published file is never overwritten.
	ID string
	// Path is the joined file. It stays in the buffer's directory and is
	// removed when the buffer is closed.
	Path string
	// Source is the source the buffer was opened for, when one was named.
	Source core.SourceID
	// SourceMediaEpoch is the run of the source's media clock this file was
	// cut from. It is fixed at cut time: an anchor measured in another epoch
	// cannot map this file's times, even for the same source.
	SourceMediaEpoch uint64
	// BufferInstance names the buffer that produced the file. Two buffers for
	// one source keep different clocks, so an anchor from the other one is
	// refused rather than applied with an unknown offset.
	BufferInstance string
	// RequestedBufferTime is the time the caller asked to start from.
	RequestedBufferTime time.Duration
	// StartBufferTime is the buffer time of the file's first frame: the start
	// of the segment that holds the request.
	StartBufferTime time.Duration
	// EndBufferTime is the buffer time where the file's last segment ends.
	EndBufferTime time.Duration
	// FirstSequence and LastSequence are the media sequence numbers in the
	// file, for matching a recording against a playlist.
	FirstSequence int
	LastSequence  int
	// Ranges and Gaps describe what the buffer held when the file was written.
	Ranges []Range
	Gaps   []Gap
	// JoinedAt is when the file was published.
	JoinedAt time.Time
	// Size is the file size at that moment, used by Valid to notice a file
	// that was truncated or removed from outside.
	Size int64
}

// Anchor ties the buffer's clock to a source's media clock. It is measured for
// one source instance; after a reopen or a seek past a discontinuity the answer
// changes, so the caller must confirm the anchor still describes the source it
// is mapping.
type Anchor struct {
	// Source is the source the anchor was measured on.
	Source core.SourceID
	// Epoch is the source's media-clock run the anchor was measured in. It must
	// match the epoch the recording was cut in.
	Epoch uint64
	// BufferInstance names the buffer the anchor was measured on. A clock from
	// another buffer is a different clock even for the same source.
	BufferInstance string
	// BufferStart is the buffer time the anchor was measured at.
	BufferStart time.Duration
	// MediaStart is the source media time observed at BufferStart, in the
	// container's timestamps. It calibrates the file against the buffer; it is
	// not the content clock, because a mux delay carried by every timestamp
	// would otherwise move every event time.
	MediaStart time.Duration
	// Interval is the contiguous buffer range that was available when the
	// anchor was measured. A time outside it is not explained by this anchor:
	// the buffer may have been rebuilt or evicted across the jump.
	Interval Range
	// MeasuredAt is when the anchor was measured. A zero value means it was
	// constructed rather than measured, which is not an anchor.
	MeasuredAt time.Time
}

// Measured reports whether the anchor was actually observed rather than
// constructed by a caller that guessed the mapping.
func (a Anchor) Measured() bool {
	return !a.MeasuredAt.IsZero()
}

// Duration is how much media the file holds.
func (r Recording) Duration() time.Duration {
	if r.EndBufferTime <= r.StartBufferTime {
		return 0
	}
	return r.EndBufferTime - r.StartBufferTime
}

// BufferTime maps a position inside the file to the buffer's clock. This
// relation is exact: the file is the segment run itself.
func (r Recording) BufferTime(position time.Duration) (time.Duration, error) {
	if position < 0 || position > r.Duration() {
		return 0, fmt.Errorf("%w: position %s in %s is outside a recording of %s",
			ErrNoRange, position.Round(time.Millisecond), r.name(), r.Duration().Round(time.Millisecond))
	}
	buffer, ok := addTime(r.StartBufferTime, position)
	if !ok {
		return 0, fmt.Errorf("%w: position %s plus recording start %s cannot be represented",
			ErrNoRange, position, r.StartBufferTime)
	}
	return buffer, nil
}

// Position maps a buffer time back to a position inside the file.
func (r Recording) Position(at time.Duration) (time.Duration, error) {
	if at < r.StartBufferTime || at > r.EndBufferTime {
		return 0, fmt.Errorf("%w: %s in %s is outside a recording of %s..%s",
			ErrNoRange, at.Round(time.Millisecond), r.name(),
			r.StartBufferTime.Round(time.Millisecond), r.EndBufferTime.Round(time.Millisecond))
	}
	position, ok := subTime(at, r.StartBufferTime)
	if !ok {
		return 0, fmt.Errorf("%w: %s minus recording start %s cannot be represented",
			ErrNoRange, at, r.StartBufferTime)
	}
	return position, nil
}

// clockMatch checks that the anchor was measured for this very recording's
// source, buffer instance and epoch. Both mappings run it, because an anchor
// from another clock can cover the same numbers and produce a plausible time.
func (r Recording) clockMatch(anchor Anchor) error {
	if anchor.Source == "" || r.Source == "" {
		return fmt.Errorf("%w: %s has no anchor that ties its buffer clock to a source",
			ErrNoAnchor, r.name())
	}
	if anchor.Source != r.Source {
		return fmt.Errorf("%w: the anchor belongs to %s, not %s", ErrNoAnchor, anchor.Source, r.Source)
	}
	if anchor.BufferInstance != r.BufferInstance || anchor.BufferInstance == "" {
		return fmt.Errorf("%w: the anchor was measured on %s, %s was cut from %s",
			ErrNoAnchor, orUnknown(anchor.BufferInstance), r.name(), orUnknown(r.BufferInstance))
	}
	if anchor.Epoch != r.SourceMediaEpoch {
		return fmt.Errorf("%w: the anchor is for epoch %d of %s, %s was cut in epoch %d",
			ErrNoAnchor, anchor.Epoch, r.Source, r.name(), r.SourceMediaEpoch)
	}
	return nil
}

// SourceMediaTime maps a position inside the file to the source's media clock.
// It refuses without a measured anchor for this very source: assuming the
// buffer starts at zero would silently shift a live buffer that began mid-stream.
func (r Recording) SourceMediaTime(position time.Duration, anchor Anchor) (time.Duration, error) {
	at, err := r.BufferTime(position)
	if err != nil {
		return 0, err
	}
	if err := r.clockMatch(anchor); err != nil {
		return 0, err
	}
	return anchor.MediaTime(at)
}

// MediaTime maps a buffer time to the source's media clock. The anchor must
// have been measured, and it only explains the contiguous interval it states:
// outside that interval the relation was never observed. A missing or guessed
// anchor is refused instead of assuming the buffer started at zero.
func (a Anchor) MediaTime(at time.Duration) (time.Duration, error) {
	if a.Source == "" {
		return 0, fmt.Errorf("%w: the anchor names no source", ErrNoAnchor)
	}
	if !a.Measured() {
		return 0, fmt.Errorf("%w: the anchor for %s was not measured; a constructed mapping would shift the result by an unknown amount",
			ErrNoAnchor, a.Source)
	}
	if err := a.explains(at); err != nil {
		return 0, fmt.Errorf("%w: %v", ErrNoAnchor, err)
	}
	delta, ok := subTime(at, a.BufferStart)
	if !ok {
		return 0, fmt.Errorf("%w: buffer time %s minus anchor start %s cannot be represented",
			ErrNoAnchor, at, a.BufferStart)
	}
	media, ok := addTime(a.MediaStart, delta)
	if !ok {
		return 0, fmt.Errorf("%w: media time %s plus %s cannot be represented",
			ErrNoAnchor, a.MediaStart, delta)
	}
	return media, nil
}

// ContentTime maps a buffer time to the source's content clock, which is what
// the Core timeline holds. Buffer time already is that clock: a buffer counts
// from the first segment it stored, not from the source's own start, so the
// container's mux delay never enters it. Two files carrying the same frames but
// a different mux delay therefore give the same content time for the same frame.
// A caller that needs the container's timestamps, for example to open the file
// at a position, uses MediaTime or playerWindow instead.
//
// The checks are the point of the method: it refuses a time the anchor cannot
// explain, so a caller cannot turn "this anchor does not cover that" into a
// number.
func (a Anchor) ContentTime(at time.Duration) (time.Duration, error) {
	if a.Source == "" {
		return 0, fmt.Errorf("%w: the anchor names no source", ErrNoAnchor)
	}
	if !a.Measured() {
		return 0, fmt.Errorf("%w: the anchor for %s was not measured; a constructed mapping would shift the result by an unknown amount",
			ErrNoAnchor, a.Source)
	}
	if err := a.explains(at); err != nil {
		return 0, fmt.Errorf("%w: %v", ErrNoAnchor, err)
	}
	return at, nil
}

// explains reports whether the anchor covers a buffer time. The interval is the
// contiguous range that was available when the anchor was measured; a time
// outside it may belong to a clock run the anchor never saw.
func (a Anchor) explains(at time.Duration) error {
	if a.Interval.End <= a.Interval.Start {
		return fmt.Errorf("the anchor for %s states no interval, so it cannot explain %s",
			a.Source, at.Round(time.Millisecond))
	}
	if !a.Interval.Contains(a.BufferStart) {
		return fmt.Errorf("the anchor for %s was measured at %s, outside its stated interval %s..%s",
			a.Source, a.BufferStart.Round(time.Millisecond),
			a.Interval.Start.Round(time.Millisecond), a.Interval.End.Round(time.Millisecond))
	}
	if at < a.Interval.Start || at >= a.Interval.End {
		return fmt.Errorf("%s is outside %s..%s, the interval the anchor for %s explains",
			at.Round(time.Millisecond), a.Interval.Start.Round(time.Millisecond),
			a.Interval.End.Round(time.Millisecond), a.Source)
	}
	return nil
}

// orUnknown names an empty buffer instance so a refusal reads as a sentence.
func orUnknown(instance string) string {
	if instance == "" {
		return "an unnamed buffer"
	}
	return instance
}

// EventTime maps a position inside the file to shared event time. The Core
// timeline holds content time, not container time: a position becomes buffer
// time through where the file starts, then content time through the anchor, and
// only then loses the confirmed track offset. SourceMediaTime is the separate,
// explicitly container-domain mapping a caller uses when it needs to open the
// file at a timestamp rather than place a frame on the timeline.
func (r Recording) EventTime(position time.Duration, anchor Anchor, offset time.Duration) (time.Duration, error) {
	buffer, err := r.BufferTime(position)
	if err != nil {
		return 0, err
	}
	// The last instant of the file is not inside it: the recording covers
	// [StartBufferTime, EndBufferTime), so the frame at the end is gone.
	if buffer < r.StartBufferTime || buffer >= r.EndBufferTime {
		return 0, fmt.Errorf("%w: buffer time %s in %s is outside a recording of %s..%s",
			ErrNoRange, buffer.Round(time.Millisecond), r.name(),
			r.StartBufferTime.Round(time.Millisecond), r.EndBufferTime.Round(time.Millisecond))
	}
	if err := r.clockMatch(anchor); err != nil {
		return 0, err
	}
	content, err := anchor.ContentTime(buffer)
	if err != nil {
		return 0, err
	}
	event, ok := subTime(content, offset)
	if !ok {
		return 0, fmt.Errorf("content %s minus offset %s cannot be represented", content, offset)
	}
	return event, nil
}

// Valid reports whether the file still matches the recording. It detects a file
// that was removed or truncated from outside; it never licenses overwriting one.
func (r Recording) Valid() error {
	if r.Path == "" {
		return fmt.Errorf("%w: the recording has no file", ErrNoRange)
	}
	info, err := os.Stat(r.Path)
	if err != nil {
		return fmt.Errorf("%w: %s is gone: %v", ErrNoRange, r.name(), err)
	}
	if info.Size() != r.Size {
		return fmt.Errorf("%w: %s changed on disk: %d bytes, %d when written",
			ErrNoRange, r.name(), info.Size(), r.Size)
	}
	return nil
}

// FileName is the recording's file name. Logs use it so a line never repeats a
// directory that the surrounding message already names.
func (r Recording) FileName() string {
	if r.Path == "" {
		return "the recording"
	}
	return filepath.Base(r.Path)
}

// String returns the spelling used in diagnostics and logs.
func (r Recording) String() string {
	source := string(r.Source)
	if source == "" {
		source = "source"
	}
	return fmt.Sprintf("recording %s %s · asked %s · file starts %s · covers %s..%s",
		source, r.FileName(),
		r.RequestedBufferTime.Round(time.Millisecond),
		r.StartBufferTime.Round(time.Millisecond),
		r.StartBufferTime.Round(time.Millisecond), r.EndBufferTime.Round(time.Millisecond))
}

// name is what messages call the file.
func (r Recording) name() string {
	return r.FileName()
}
