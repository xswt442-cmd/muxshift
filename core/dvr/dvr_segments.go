package dvr

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/xswt442-cmd/muxshift/core"
	"github.com/xswt442-cmd/muxshift/core/hls"
)

const (
	// maxSegmentSize bounds one segment download.
	maxSegmentSize = 32 << 20
	// tsPacket is the fixed MPEG-TS packet size.
	tsPacket = 188
	// syncByte starts every MPEG-TS packet.
	syncByte = 0x47
)

// Segment is one buffered segment and where it sits on the source's own clock.
type Segment struct {
	// Sequence is the media sequence number the playlist gave it.
	Sequence int
	// Start and End are media times on this source's clock, measured from the
	// first segment this buffer stored. They are contiguous with the previous
	// segment only inside one range.
	Start time.Duration
	End   time.Duration
	// Duration is the stated EXTINF duration.
	Duration time.Duration
	// Path is the local file, named by sequence number.
	Path string
	// Bytes is the stored size.
	Bytes int64
	// ProgramDateTime is the playlist's EXT-X-PROGRAM-DATE-TIME, when stated.
	ProgramDateTime time.Time
	// HasProgramDateTime reports whether the playlist stated one.
	HasProgramDateTime bool
	// split marks the first segment of a range: the segment stored before it is
	// not contiguous with it, either because media is missing or because the
	// playlist said the timestamps jump.
	split bool
	// epoch is the media-clock epoch this segment belongs to, taken when it was
	// stored. It is older than the buffer's epoch as soon as the playlist
	// declares a discontinuity, which is why a recording has to inherit the
	// epoch of the range it was cut from rather than whatever the buffer says
	// now.
	epoch uint64
}

// Add fetches one segment, checks that it can be played, stores it, and places
// it on the media clock. A segment that cannot be played is not stored: the
// buffer records a gap with the reason and returns the error, so the window
// never claims more than it can replay.
//
// The bytes are written under a temporary name without holding the buffer lock.
// Publication reacquires the lock and rechecks closure, sequence order and
// duplication immediately before the rename. Two concurrent adds therefore
// cannot both publish the same sequence.
func (b *Buffer) Add(ctx context.Context, client *http.Client, segment hls.Segment) (Segment, error) {
	b.mu.Lock()
	closed := b.closed
	duplicate := segment.Sequence >= 0 && b.storedSequenceLocked(segment.Sequence)
	b.mu.Unlock()
	if closed {
		return Segment{}, fmt.Errorf("add segment %d: %w", segment.Sequence, core.ErrClosed)
	}
	if segment.Sequence < 0 {
		return Segment{}, fmt.Errorf("%w: segment sequence cannot be negative", core.ErrInvalid)
	}
	if client == nil {
		return Segment{}, fmt.Errorf("%w: http client is required", core.ErrInvalid)
	}
	if segment.Duration <= 0 {
		return Segment{}, fmt.Errorf("%w: segment %d has a non-positive duration", core.ErrInvalid, segment.Sequence)
	}
	if duplicate {
		return Segment{}, duplicateSegmentError(segment.Sequence)
	}
	pending, err := b.beginSegmentAdd(segment.Sequence)
	if err != nil {
		return Segment{}, err
	}
	defer b.finishSegmentAdd(pending)
	if err := checkSegmentURI(segment.URI); err != nil {
		b.noteGap(segment, err)
		return Segment{}, redactedAddError(segment.Sequence, err)
	}

	body, err := fetchSegment(ctx, client, segment.URI)
	if err != nil {
		b.noteGap(segment, err)
		return Segment{}, redactedAddError(segment.Sequence, err)
	}
	if err := validateTransportStream(body); err != nil {
		b.noteGap(segment, err)
		return Segment{}, redactedAddError(segment.Sequence, err)
	}

	temp, err := b.beginSegmentTemp(segment.Sequence)
	if err != nil {
		return Segment{}, err
	}
	out, err := os.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return b.failSegmentTemp(segment, "", err)
	}
	n, err := out.Write(body)
	if err == nil && n != len(body) {
		err = io.ErrShortWrite
	}
	if err != nil {
		_ = out.Close()
		return b.failSegmentTemp(segment, temp, err)
	}
	if err := out.Close(); err != nil {
		return b.failSegmentTemp(segment, temp, err)
	}
	if err := b.lockForSegmentPublication(ctx, segment.Sequence); err != nil {
		b.noteGap(segment, err)
		b.discardSegmentTemp(temp)
		return Segment{}, redactedAddError(segment.Sequence, err)
	}

	if b.storedSequenceLocked(segment.Sequence) {
		b.mu.Unlock()
		b.discardSegmentTemp(temp)
		return Segment{}, duplicateSegmentError(segment.Sequence)
	}
	gap, timeErr := b.incomingGapLocked(segment)
	start := b.next
	if gap != nil {
		start = gap.End
	}
	end, endOK := addTime(start, segment.Duration)
	if timeErr != nil || !endOK {
		b.mu.Unlock()
		b.discardSegmentTemp(temp)
		return Segment{}, fmt.Errorf("add segment %d: %w", segment.Sequence, core.ErrTimeRange)
	}

	path := b.segmentPath(segment.Sequence)
	if err := os.Rename(temp, path); err != nil {
		b.recordSegmentGapLocked(segment.Sequence, fmt.Errorf("write segment %d: %v", segment.Sequence, err))
		b.mu.Unlock()
		b.discardSegmentTemp(temp)
		return Segment{}, fmt.Errorf("%w: %v", ErrNoSpace, err)
	}

	b.acceptIncomingLocked(segment.Sequence, gap)
	split := gap != nil
	if b.seen && segment.Discontinuity {
		// The playlist says this segment's timestamps do not follow the
		// previous one, so the two cannot share a replayable range. The media
		// clock itself was rebuilt, which also ends the epoch: an anchor
		// measured before this segment cannot describe a time after it.
		split = true
		b.epoch++
	}

	stored := Segment{
		Sequence:           segment.Sequence,
		Start:              start,
		End:                end,
		Duration:           segment.Duration,
		Path:               path,
		Bytes:              int64(len(body)),
		ProgramDateTime:    segment.ProgramDateTime,
		HasProgramDateTime: segment.HasProgramDateTime,
		split:              split,
		epoch:              b.epoch,
	}
	b.segments = append(b.segments, stored)
	b.bytes += stored.Bytes
	b.next = stored.End
	b.expected = uint64(segment.Sequence) + 1
	b.seen = true
	if len(b.pendingFailures) > 0 {
		b.setPendingGapLocked()
	}
	b.activeTemps--
	b.mu.Unlock()
	return stored, nil
}

// beginSegmentAdd records that a download is active so a later sequence cannot
// publish before it. finishSegmentAdd releases the order slot.
func (b *Buffer) beginSegmentAdd(sequence int) (*pendingSegmentAdd, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, fmt.Errorf("add segment %d: %w", sequence, core.ErrClosed)
	}
	if b.storedSequenceLocked(sequence) {
		return nil, duplicateSegmentError(sequence)
	}
	pending := &pendingSegmentAdd{sequence: sequence, done: make(chan struct{})}
	if b.pendingAdds == nil {
		b.pendingAdds = make(map[*pendingSegmentAdd]struct{})
	}
	b.pendingAdds[pending] = struct{}{}
	return pending, nil
}

// finishSegmentAdd wakes any later download that was waiting for this sequence.
func (b *Buffer) finishSegmentAdd(pending *pendingSegmentAdd) {
	b.mu.Lock()
	delete(b.pendingAdds, pending)
	close(pending.done)
	b.mu.Unlock()
}

// lockForSegmentPublication returns with the buffer locked once no earlier
// active segment remains. A failed call returns without the lock held.
func (b *Buffer) lockForSegmentPublication(ctx context.Context, sequence int) error {
	for {
		b.mu.Lock()
		if b.closed {
			b.mu.Unlock()
			return core.ErrClosed
		}
		var earlier <-chan struct{}
		for pending := range b.pendingAdds {
			if pending.sequence < sequence {
				earlier = pending.done
				break
			}
		}
		if earlier == nil {
			if err := ctx.Err(); err != nil {
				b.mu.Unlock()
				return err
			}
			return nil
		}
		b.mu.Unlock()
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for earlier segment: %w", ctx.Err())
		case <-b.closeDone:
			return core.ErrClosed
		case <-earlier:
		}
	}
}

// beginSegmentTemp reserves a unique temporary name and tells Close that a file
// outside the lock will be present in the buffer directory.
func (b *Buffer) beginSegmentTemp(sequence int) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return "", fmt.Errorf("add segment %d: %w", sequence, core.ErrClosed)
	}
	if b.storedSequenceLocked(sequence) {
		return "", duplicateSegmentError(sequence)
	}
	b.nextTemp++
	path := filepath.Join(b.opts.Dir, fmt.Sprintf(".seg-%s-%08d-%d.part", b.instance, sequence, b.nextTemp))
	b.activeTemps++
	return path, nil
}

// failSegmentTemp removes an unpublished temporary file, releases its Close
// guard and records the failed sequence unless the buffer has closed meanwhile.
func (b *Buffer) failSegmentTemp(segment hls.Segment, temp string, cause error) (Segment, error) {
	b.noteGap(segment, fmt.Errorf("write: %w", cause))
	b.discardSegmentTemp(temp)
	return Segment{}, fmt.Errorf("%w: %v", ErrNoSpace, cause)
}

// discardSegmentTemp keeps the directory reserved until temporary cleanup ends.
func (b *Buffer) discardSegmentTemp(path string) {
	var removeErr error
	if path != "" {
		removeErr = os.Remove(path)
	}
	b.mu.Lock()
	b.activeTemps--
	b.noteTemporaryRemovalLocked(path, removeErr)
	b.cleanupClosedLocked()
	b.mu.Unlock()
}

// Evict removes segments while the buffer is over its byte or retention limit.
// Both active-recording pins and a caller-provided protect predicate stop
// eviction at the first protected segment, preserving the ordered-window rule.
func (b *Buffer) Evict(protect func(Segment) bool) []int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	removed := make([]int, 0, len(b.segments))
	for len(b.segments) > 0 && b.over() {
		oldest := b.segments[0]
		if b.pinnedLocked(oldest.Sequence) || (protect != nil && protect(oldest)) {
			break
		}
		if err := os.Remove(oldest.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			b.lastRemoveErr = fmt.Errorf("remove segment %d: %w", oldest.Sequence, err)
			break
		}
		b.segments = append(b.segments[:0], b.segments[1:]...)
		b.bytes -= oldest.Bytes
		removed = append(removed, oldest.Sequence)
	}
	return removed
}

// over reports whether a limit is exceeded. The caller holds the lock.
func (b *Buffer) over() bool {
	if b.opts.MaxBytes > 0 && b.bytes > b.opts.MaxBytes {
		return true
	}
	if b.opts.Retention > 0 && len(b.segments) > 1 {
		span := b.segments[len(b.segments)-1].End - b.segments[0].Start
		return span > b.opts.Retention
	}
	return false
}

// storedSequenceLocked reports whether this sequence was already stored or is
// behind the sequence the next stored segment must follow. The caller holds the
// lock.
func (b *Buffer) storedSequenceLocked(sequence int) bool {
	if b.seen && uint64(sequence) < b.expected {
		return true
	}
	for _, stored := range b.segments {
		if stored.Sequence == sequence {
			return true
		}
	}
	return false
}

// checkSegmentURI keeps the download to plain HTTP(S) and refuses credentials in
// the address, the same rule the playlist reader applies.
func checkSegmentURI(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return fmt.Errorf("%w: empty segment address", core.ErrEmptyURI)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%w: segment address: %v", core.ErrInvalid, err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("%w: segment address scheme %q", core.ErrInvalid, parsed.Scheme)
	}
	if parsed.User != nil {
		return fmt.Errorf("%w: segment address carries credentials", core.ErrCredentialsInURI)
	}
	if parsed.Host == "" {
		return fmt.Errorf("%w: segment address has no host", core.ErrInvalid)
	}
	return nil
}

// fetchSegment downloads one segment within the size limit.
func fetchSegment(ctx context.Context, client *http.Client, raw string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build request: %v", core.ErrInvalid, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch segment: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch segment: %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSegmentSize+1))
	if err != nil {
		return nil, fmt.Errorf("fetch segment: %w", err)
	}
	if len(body) > maxSegmentSize {
		return nil, fmt.Errorf("%w: %d bytes", ErrTooLarge, len(body))
	}
	return body, nil
}

// validateTransportStream checks that the body is a whole number of MPEG-TS
// packets, each starting with the sync byte. A truncated download or an HTML
// error page fails here instead of being stored as if it were media.
func validateTransportStream(body []byte) error {
	if len(body) == 0 {
		return fmt.Errorf("%w: empty body", ErrNotPlayable)
	}
	if len(body)%tsPacket != 0 {
		return fmt.Errorf("%w: %d bytes is not a whole number of %d-byte packets", ErrNotPlayable, len(body), tsPacket)
	}
	for offset := 0; offset < len(body); offset += tsPacket {
		if body[offset] != syncByte {
			return fmt.Errorf("%w: packet at %d does not start with 0x47", ErrNotPlayable, offset)
		}
	}
	return nil
}

// SortSegments orders segments by media sequence, which is the order a playlist
// lists them in.
func SortSegments(segments []Segment) {
	sort.Slice(segments, func(i, j int) bool { return segments[i].Sequence < segments[j].Sequence })
}
