package dvr

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/xswt442-cmd/muxshift/core"
)

// recordingPlan is the immutable slice and accounting reserved under the buffer
// lock before streaming starts. segmentPins keeps every source file alive until
// the plan is published or abandoned.
type recordingPlan struct {
	id          string
	path        string
	temp        string
	tempCreated bool
	segments    []Segment
	need        int64
	written     int64
	recording   Recording
}

// Join writes the continuous range that holds from into a new transport stream
// file and returns its path. It is Record without the timing metadata; a caller
// that has to place the file on the buffer clock, or on shared event time, uses
// Record instead.
//
// Each call publishes a new file: a published recording is never overwritten, so
// a player that has one open keeps reading the bytes it was given. Close removes
// every recording the buffer published.
func (b *Buffer) Join(from time.Duration) (string, error) {
	recording, err := b.Record(from)
	if err != nil {
		return "", err
	}
	return recording.Path, nil
}

// Record writes the continuous range that holds from into a new transport stream
// file and reports what the file contains and where it sits on the buffer's
// clock.
//
// A start inside a segment begins at that segment's first frame, because a
// transport stream segment cannot be cut, so the file's first frame is at the
// chosen segment's start and not at from. Recording carries both times rather
// than letting a caller mistake one for the other.
//
// Every recording gets its own name: two requests in the same second do not
// collide, and a published file is never overwritten. The bytes go to a
// temporary name first and are renamed only after they are all written and
// closed, so a failed cut leaves no half file and cannot damage an earlier one.
func (b *Buffer) Record(from time.Duration) (Recording, error) {
	recording, _, err := b.record(from, false)
	return recording, err
}

// RecordAndLease writes the range that holds from and returns a lease on it.
//
// Publishing and leasing happen under one lock, so no other cut can drop the
// file between the moment it appears and the moment a player holds it: a caller
// that used Record and then Lease would leave a window in which a second cut
// under the recording budget could remove what the first one just published.
// The engine must open the file from this lease, not from a path it looked up
// separately.
func (b *Buffer) RecordAndLease(from time.Duration) (Recording, *Lease, error) {
	return b.record(from, true)
}

// record reserves one linear range under the lock, streams it outside the lock,
// then reacquires the lock for closure, budget and publication checks.
func (b *Buffer) record(from time.Duration, keepLease bool) (Recording, *Lease, error) {
	plan, err := b.prepareRecording(from)
	if err != nil {
		return Recording{}, nil, err
	}
	if err := b.writeRecording(plan); err != nil {
		b.abandonRecording(plan)
		return Recording{}, nil, err
	}
	recording, err := b.publishRecording(plan, keepLease)
	if err != nil {
		b.abandonRecording(plan)
		return Recording{}, nil, err
	}
	if !keepLease {
		return recording, nil, nil
	}
	return recording, &Lease{buffer: b, id: recording.ID, recording: recording}, nil
}

// prepareRecording snapshots one linear range, reserves its recording budget
// and pins every source segment it will read outside the lock.
func (b *Buffer) prepareRecording(from time.Duration) (*recordingPlan, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, core.ErrClosed
	}
	chosen, err := b.rangeAtLocked(from)
	if err != nil {
		return nil, err
	}
	segments := make([]Segment, 0, len(chosen.Segments))
	need := int64(0)
	for _, segment := range chosen.Segments {
		if segment.End <= from {
			continue
		}
		segments = append(segments, segment)
		need += segment.Bytes
	}
	if b.opts.RecordingBytes > 0 && need > b.opts.RecordingBytes {
		return nil, fmt.Errorf("%w: one recording needs %d bytes, the budget is %d",
			ErrNoSpace, need, b.opts.RecordingBytes)
	}
	for b.opts.RecordingBytes > 0 && b.recordingBytes+b.recordingReserved+need > b.opts.RecordingBytes {
		if !b.dropOldestRecordingLocked() {
			return nil, fmt.Errorf("%w: the recording budget of %d bytes is held by files a player is using or files the system will not let the buffer remove",
				ErrNoSpace, b.opts.RecordingBytes)
		}
	}
	if b.pins == nil {
		b.pins = make(map[int]int)
	}
	for _, segment := range segments {
		b.pins[segment.Sequence]++
	}
	b.recordingReserved += need
	b.cuts++
	id := fmt.Sprintf("rec-%d-%d", time.Now().UnixNano(), b.cuts)
	return &recordingPlan{
		id:       id,
		path:     filepath.Join(b.opts.RecordingsDir, id+".ts"),
		temp:     filepath.Join(b.opts.RecordingsDir, "."+b.instance+"-"+id+".part"),
		segments: segments,
		need:     need,
		recording: Recording{
			ID:                  id,
			Path:                filepath.Join(b.opts.RecordingsDir, id+".ts"),
			Source:              b.opts.Source,
			SourceMediaEpoch:    chosen.Epoch,
			BufferInstance:      b.instance,
			RequestedBufferTime: from,
			Ranges:              b.ranges(),
			Gaps:                append([]Gap(nil), b.gaps...),
		},
	}, nil
}

// writeRecording streams pinned source segments into the private temporary
// file. The buffer lock is not held while either file is read or written.
func (b *Buffer) writeRecording(plan *recordingPlan) error {
	name := filepath.Base(plan.path)
	out, err := os.OpenFile(plan.temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("%w: create %s: %v", ErrNoSpace, name, err)
	}
	plan.tempCreated = true
	first := true
	for _, segment := range plan.segments {
		in, err := os.Open(segment.Path)
		if err != nil {
			_ = out.Close()
			return fmt.Errorf("%w: read %s: %v", ErrNotPlayable, filepath.Base(segment.Path), err)
		}
		writer := &recordingWriter{out: out}
		_, copyErr := io.Copy(writer, in)
		closeErr := in.Close()
		if copyErr != nil {
			_ = out.Close()
			if writer.err != nil {
				return fmt.Errorf("%w: write %s: %v", ErrNoSpace, name, writer.err)
			}
			return fmt.Errorf("%w: read %s: %v", ErrNotPlayable, filepath.Base(segment.Path), copyErr)
		}
		if closeErr != nil {
			_ = out.Close()
			return fmt.Errorf("%w: read %s: %v", ErrNotPlayable, filepath.Base(segment.Path), closeErr)
		}
		if first {
			// The file begins at this segment's first frame, which is why the
			// requested time alone cannot be used as the file's start.
			plan.recording.StartBufferTime = segment.Start
			plan.recording.FirstSequence = segment.Sequence
			first = false
		}
		plan.recording.EndBufferTime = segment.End
		plan.recording.LastSequence = segment.Sequence
		plan.written += writer.written
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return fmt.Errorf("%w: sync %s: %v", ErrNoSpace, name, err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("%w: close %s: %v", ErrNoSpace, name, err)
	}
	return nil
}

// recordingWriter remembers a destination failure so io.Copy errors can keep the
// existing read and write error domains.
type recordingWriter struct {
	out     io.Writer
	written int64
	err     error
}

func (w *recordingWriter) Write(data []byte) (int, error) {
	n, err := w.out.Write(data)
	w.written += int64(n)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	if err != nil {
		w.err = err
	}
	return n, err
}

// publishRecording reacquires the lock after streaming, rechecks closure and the
// recording budget, and atomically renames, registers and optionally leases the
// file.
func (b *Buffer) publishRecording(plan *recordingPlan, keepLease bool) (Recording, error) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return Recording{}, core.ErrClosed
	}
	reservedWithoutPlan := b.recordingReserved - plan.need
	if reservedWithoutPlan < 0 {
		reservedWithoutPlan = 0
	}
	for b.opts.RecordingBytes > 0 && b.recordingBytes+reservedWithoutPlan+plan.written > b.opts.RecordingBytes {
		if !b.dropOldestRecordingLocked() {
			b.mu.Unlock()
			return Recording{}, fmt.Errorf("%w: the recording budget of %d bytes is held by files a player is using or files the system will not let the buffer remove",
				ErrNoSpace, b.opts.RecordingBytes)
		}
	}
	recording := plan.recording
	recording.Size = plan.written
	recording.JoinedAt = time.Now()
	name := filepath.Base(plan.path)
	if err := os.Rename(plan.temp, plan.path); err != nil {
		b.mu.Unlock()
		return Recording{}, fmt.Errorf("%w: publish %s: %v", ErrNoSpace, name, err)
	}
	b.releaseRecordingReservationLocked(plan)
	b.unpinRecordingLocked(plan)
	b.recordings = append(b.recordings, recorded{Recording: recording})
	b.recordingBytes += recording.Size
	if keepLease {
		b.recordings[len(b.recordings)-1].refs++
	}
	b.mu.Unlock()
	return recording, nil
}

// abandonRecording removes an unpublished temporary file and releases the pins
// and budget held by the plan.
func (b *Buffer) abandonRecording(plan *recordingPlan) {
	var err error
	if plan.tempCreated {
		err = os.Remove(plan.temp)
	}
	b.mu.Lock()
	if plan.tempCreated {
		b.noteTemporaryRemovalLocked(plan.temp, err)
	}
	b.releaseRecordingReservationLocked(plan)
	b.unpinRecordingLocked(plan)
	b.cleanupClosedLocked()
	b.mu.Unlock()
}

// releaseRecordingReservationLocked returns this plan's reserved bytes. The
// caller holds the lock.
func (b *Buffer) releaseRecordingReservationLocked(plan *recordingPlan) {
	b.recordingReserved -= plan.need
	if b.recordingReserved < 0 {
		b.recordingReserved = 0
	}
}

// unpinRecordingLocked releases one reference on every source segment in the
// plan. The caller holds the lock.
func (b *Buffer) unpinRecordingLocked(plan *recordingPlan) {
	for _, segment := range plan.segments {
		count := b.pins[segment.Sequence] - 1
		if count <= 0 {
			delete(b.pins, segment.Sequence)
			continue
		}
		b.pins[segment.Sequence] = count
	}
}
