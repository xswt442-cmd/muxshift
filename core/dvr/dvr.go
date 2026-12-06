// Package dvr keeps a bounded, replayable window of an HLS source on local
// disk and reports exactly which media times can be replayed.
//
// The buffer stores whole MPEG-TS segments, because those are what the playlist
// already declares and what the player can fetch again. It never rewrites
// media, never transcodes and never hides a gap: a segment that is missing,
// short, or does not start on a transport-stream packet boundary is recorded as
// a gap with a reason, and ranges are split there. A caller that asks for a
// time inside a gap gets a refusal that names the gap, not a plausible-looking
// range that would play the wrong content.
//
// The cache is on disk under a directory the buffer owns. Segment files are
// named by media sequence number only; the source address, including any query
// string or credentials, is never part of a file name or a log line.
package dvr

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xswt442-cmd/muxshift/core"
	"github.com/xswt442-cmd/muxshift/core/hls"
)

// Errors reported by the buffer. They are wrapped with the segment and the
// operation, so callers match them with errors.Is.
var (
	// ErrNotPlayable reports a segment that was fetched but cannot be handed to
	// a player: empty, truncated, not a whole number of transport-stream
	// packets, or an HTML error page instead of media.
	ErrNotPlayable = errors.New("segment is not playable")
	// ErrTooLarge reports a segment over maxSegmentSize.
	ErrTooLarge = errors.New("segment exceeds the size limit")
	// ErrNoRange reports a request for a media time the buffer holds no
	// contiguous run for.
	ErrNoRange = errors.New("media time is not in a buffered range")
	// ErrNoSpace reports a buffer that has no room for what was asked: a segment
	// the disk refused, or a recording the directory or the recording budget
	// cannot hold.
	ErrNoSpace = errors.New("the buffer has no room for this")
	// ErrNoAnchor reports a recording that cannot be placed on a source's media
	// clock because no measured anchor ties the buffer clock to it.
	ErrNoAnchor = errors.New("buffer clock has no anchor for this source")
)

// Options bounds what the buffer may keep.
type Options struct {
	// Dir is the directory the buffer owns. It is created when missing and
	// removed when the buffer is closed.
	Dir string
	// RecordingsDir is where published recordings go. Empty means Dir, which is
	// what a standalone buffer wants; a session passes a directory of its own so
	// a recording is not mixed in with the rolling segments.
	RecordingsDir string
	// Retention is how much media time to keep. Zero keeps everything the
	// byte limit allows.
	Retention time.Duration
	// MaxBytes is how many bytes of segments to keep. Zero means the byte limit
	// is not enforced.
	MaxBytes int64
	// Source names the source whose media clock the buffer's times belong to.
	// It is copied into every Recording so a saved file can be attributed
	// without a second lookup; an empty value is allowed for a bare buffer.
	Source core.SourceID
	// SourceEpoch names the run of the source's media clock this buffer
	// records. It is copied into every Recording and every Anchor is checked
	// against it, so a recording made before a discontinuity cannot be mapped
	// with an anchor measured after it. Zero means the buffer starts the first
	// epoch itself; a caller that reopens a source increments it.
	SourceEpoch uint64
	// RecordingBytes bounds the disk the published recordings may take. Zero
	// leaves them unbounded, which is a deliberate risk the caller takes: with no
	// budget nothing but Close reclaims a published file. When a new cut does not
	// fit, the oldest recordings nobody holds are removed first; if it still does
	// not fit, the cut is refused instead of deleting a file a player is reading.
	RecordingBytes int64
}

// recorded is one published recording and how many players hold it.
type recorded struct {
	Recording
	refs int
	gone bool
}

// pendingSegmentAdd keeps a completed download from publishing ahead of an
// earlier segment that is still active.
type pendingSegmentAdd struct {
	sequence int
	done     chan struct{}
}

// Buffer is one source's rolling window.
type Buffer struct {
	opts Options

	mu          sync.Mutex
	segments    []Segment
	gaps        []Gap
	bytes       int64
	next        time.Duration
	expected    uint64
	seen        bool
	pendingAdds map[*pendingSegmentAdd]struct{}

	pending         *Gap
	pendingFailures map[int]string
	closed          bool
	closeDone       chan struct{}
	dirOwned        bool
	// recordingsOwned says this buffer created RecordingsDir, so only then does
	// Close remove it. A shared recordings directory belongs to the session.
	recordingsOwned bool
	// cuts counts recordings so two cuts in the same nanosecond still get
	// different names; recordings lists the published files, which Close keeps
	// while a lease holds them.
	cuts           int
	recordings     []recorded
	recordingBytes int64
	// recordingReserved is the part of RecordingBytes held by cuts that are
	// still streaming. Counting it with recordingBytes keeps concurrent cuts
	// from each deciding the same free space is available.
	recordingReserved int64
	pendingCleanup    []string
	lastRemoveErr     error
	// pins counts recordings currently reading a segment. Evict and Close keep
	// a pinned file until the last reader releases it.
	pins map[int]int
	// activeTemps counts segment files being written outside the lock. Close
	// keeps the buffer directory until every temporary file has been removed.
	activeTemps int
	nextTemp    int
	// instance names this buffer and never changes, so an anchor measured on
	// another buffer instance is refused even when the source identity and the
	// epoch match: two buffers for one source keep different clocks.
	instance string
	// epoch is the run of the source's media clock the buffer is storing. A
	// discontinuity in the playlist moves it forward, which makes every earlier
	// recording refuse an anchor measured after the jump.
	epoch uint64
}

// New creates the buffer's directory and returns it empty. The directory is
// removed by Close when the buffer created it, so a session that exits leaves no
// cache behind.
func New(opts Options) (*Buffer, error) {
	if strings.TrimSpace(opts.Dir) == "" {
		return nil, fmt.Errorf("%w: buffer needs a directory", core.ErrInvalid)
	}
	if opts.Retention < 0 || opts.MaxBytes < 0 || opts.RecordingBytes < 0 {
		return nil, fmt.Errorf("%w: retention, size and recording limits cannot be negative", core.ErrInvalid)
	}
	if strings.TrimSpace(opts.RecordingsDir) == "" {
		opts.RecordingsDir = opts.Dir
	}
	owned := false
	if _, err := os.Stat(opts.Dir); errors.Is(err, os.ErrNotExist) {
		owned = true
	}
	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoSpace, err)
	}
	recordingsOwned := false
	if opts.RecordingsDir != opts.Dir {
		if _, err := os.Stat(opts.RecordingsDir); errors.Is(err, os.ErrNotExist) {
			recordingsOwned = true
		}
		if err := os.MkdirAll(opts.RecordingsDir, 0o755); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrNoSpace, err)
		}
	}
	epoch := opts.SourceEpoch
	if epoch == 0 {
		epoch = 1
	}
	return &Buffer{
		opts:            opts,
		closeDone:       make(chan struct{}),
		dirOwned:        owned,
		recordingsOwned: recordingsOwned,
		instance:        newInstanceID(),
		epoch:           epoch,
	}, nil
}

// instanceSeq keeps two buffers created in the same nanosecond apart.
var instanceSeq atomic.Uint64

// newInstanceID names one buffer. The process-wide counter is what makes the
// name unique; the creation time only helps when logs from different runs are
// compared side by side.
func newInstanceID() string {
	return fmt.Sprintf("buf-%d-%d", time.Now().UnixNano(), instanceSeq.Add(1))
}

// Instance names this buffer. It is unique for the life of the process and is
// fixed when the buffer is created.
func (b *Buffer) Instance() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.instance
}

// Epoch is the run of the source's media clock the buffer is currently storing.
// It moves forward when the playlist states a discontinuity.
func (b *Buffer) Epoch() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.epoch
}

// Close removes the stored segments and, when the buffer created it, the
// directory. A recording a player still holds stays on disk until the last lease
// is released, so closing a session cannot pull a file out from under a player;
// the directory is left in place while such a file remains. It is safe to call
// twice.
//
// A cut or segment write already reading or writing outside the lock keeps its
// file pinned. Close marks the buffer closed immediately, removes everything it
// can, and leaves final directory cleanup to the operation that releases the
// last pin or temporary file.
func (b *Buffer) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	b.closed = true
	close(b.closeDone)
	var first error
	// Recordings are immutable and never overwritten. Each one is removed by
	// name, and a leased one is kept: its lease removes it on release.
	for i := range b.recordings {
		if b.recordings[i].refs > 0 || b.recordings[i].gone {
			continue
		}
		b.removeRecordingLocked(i)
		if b.lastRemoveErr != nil && first == nil {
			first = b.lastRemoveErr
		}
	}
	if err := b.removeUnpinnedSegmentsLocked(); err != nil && first == nil {
		first = err
	}
	if err := b.removeOwnedDirsLocked(); err != nil && first == nil {
		first = err
	}
	if first != nil {
		return fmt.Errorf("close buffer: %v", first)
	}
	return nil
}

// cleanupClosedLocked removes segments that were kept only for an in-flight
// recording and finishes directory cleanup once no outside operation remains.
// The caller holds the lock.
func (b *Buffer) cleanupClosedLocked() {
	if !b.closed {
		return
	}
	if err := b.removeUnpinnedSegmentsLocked(); err != nil {
		b.lastRemoveErr = err
	}
	if err := b.removeOwnedDirsLocked(); err != nil {
		b.lastRemoveErr = err
	}
}

func (b *Buffer) noteTemporaryRemovalLocked(path string, err error) {
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		b.pendingCleanup = append(b.pendingCleanup, path)
		b.lastRemoveErr = err
	}
}

// removeUnpinnedSegmentsLocked deletes every stored segment that no recording
// is reading. A file the system refuses to remove joins pendingCleanup so a
// retry does not silently forget it. The caller holds the lock.
func (b *Buffer) removeUnpinnedSegmentsLocked() error {
	kept := b.segments[:0]
	var first error
	b.bytes = 0
	for _, segment := range b.segments {
		if b.pinnedLocked(segment.Sequence) {
			kept = append(kept, segment)
			b.bytes += segment.Bytes
			continue
		}
		if err := os.Remove(segment.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			if first == nil {
				first = err
			}
			if !contains(b.pendingCleanup, segment.Path) {
				b.pendingCleanup = append(b.pendingCleanup, segment.Path)
			}
		}
	}
	b.segments = kept
	return first
}

// pinnedLocked reports whether a recording is reading one segment. The caller
// holds the lock.
func (b *Buffer) pinnedLocked(sequence int) bool {
	return b.pins[sequence] > 0
}

// emptyLocked reports whether no file the buffer owns is still on disk, so only
// then may its directory be removed. The caller holds the lock.
func (b *Buffer) emptyLocked() bool {
	if !b.closed || len(b.segments) > 0 || b.activeTemps > 0 {
		return false
	}
	if len(b.pendingCleanup) > 0 {
		return false
	}
	for _, count := range b.pins {
		if count > 0 {
			return false
		}
	}
	for _, rec := range b.recordings {
		if !rec.gone {
			return false
		}
	}
	return true
}

// duplicateSegmentError reports a sequence that has already been stored or has
// fallen behind the buffer's ordered window.
func duplicateSegmentError(sequence int) error {
	return fmt.Errorf("%w: segment %d is duplicate or out of order", core.ErrInvalid, sequence)
}

// redactedError keeps the original cause available to errors.Is while presenting
// the address-free text a caller may log.
type redactedError struct {
	cause   error
	message string
}

func (e redactedError) Error() string {
	return e.message
}

func (e redactedError) Unwrap() error {
	return e.cause
}

func redactedAddError(sequence int, err error) error {
	return fmt.Errorf("add segment %d: %w", sequence, redactedError{
		cause:   err,
		message: hls.Redact(err.Error()),
	})
}

// segmentPath names the published file for one media sequence.
func (b *Buffer) segmentPath(sequence int) string {
	return filepath.Join(b.opts.Dir, fmt.Sprintf("seg-%08d.ts", sequence))
}
