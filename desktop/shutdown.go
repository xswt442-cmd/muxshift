package main

import (
	"log"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// release closes every player and the session.
// release shuts the run down in the one order that keeps a recording readable:
// stop producing files, close the players that read them, give the leases back,
// let the buffers remove what nobody holds, then close the sessions. Closing the
// same way in pieces — session first, say — would delete a file a lease was
// still guarding. Both a scenario and the window call it, so it runs once.
func (a *appState) release() {
	a.mainDo(func() { a.releaseOnce.Do(a.shutdown) })
}

func (a *appState) shutdown() {
	if a.closeDone == nil {
		a.closeDone = make(chan struct{})
	}
	close(a.closeDone)
	a.stopControlsTimer()
	a.stopProbe("the session closed")
	a.stopRecording()
	// A comparison still decoding belongs to the session that is closing: cancel
	// it first, so its ffmpeg ends here instead of running against a window that
	// will never show the result.
	// A transaction still preparing owns files and players of its own; give them
	// back before the sources they were cut from are closed.
	a.shutdownReplayTxn()
	a.drainReplayCloses()
	log.Printf("shutdown: recording stopped; closing %d player(s)", len(a.items))
	for _, it := range a.items {
		a.closeOnMain(it)
	}
	a.closeWait.Wait()
	for job := range a.retiring {
		delete(a.retiring, job)
		for _, handle := range job.handles {
			a.closeMediaOnMain(handle)
		}
	}
	for _, queued := range a.mediaCloseQueue {
		a.closeMediaOnMain(queued.handle)
	}
	a.mediaCloseQueue = nil
	a.pendingMu.Lock()
	wait := a.pending
	a.pending = nil
	a.pendingMu.Unlock()
	for _, handle := range wait {
		a.closeMediaOnMain(handle)
	}
	a.leaseCloseWait.Wait()
	if pending := a.releaseLeases(); len(pending) > 0 {
		log.Printf("shutdown: the system still holds %s", strings.Join(pending, ", "))
	}
	a.closeBuffers()
	if left := a.retryCleanup(); len(left) > 0 {
		log.Printf("shutdown: the system still holds %s", strings.Join(left, ", "))
	}
	if a.session != nil && !a.session.Closed() {
		a.lastErr = a.session.Close()
	}
	if a.dvrSession != nil {
		if err := a.dvrSession.Close(); err != nil && a.lastErr == nil {
			a.lastErr = safeOpenError(err)
		}
		a.dvrSession = nil
	}
}

// trackRunner records a buffer so shutdown reaches it after the players.
func (a *appState) trackRunner(uri string, runner *dvrRunner) *dvrRunner {
	a.runners = append(a.runners, trackedRunner{uri: uri, runner: runner})
	return runner
}

func (a *appState) stopRecording() {
	var stopped sync.WaitGroup
	for _, tracked := range a.runners {
		stopped.Go(tracked.runner.stopRecording)
	}
	stopped.Wait()
}

func (a *appState) cancelRecording() {
	for _, tracked := range a.runners {
		if tracked.runner.cancel != nil {
			tracked.runner.cancel()
		}
	}
}

func (a *appState) releaseLeases() []string {
	var pending []string
	for _, tracked := range a.runners {
		left, err := tracked.runner.releaseHold()
		if err != nil {
			log.Printf("shutdown: release the lease on %s: %v", shortURI(tracked.uri), err)
		}
		pending = append(pending, left...)
	}
	return pending
}

func (a *appState) closeBuffers() {
	for _, tracked := range a.runners {
		err := tracked.runner.Close()
		if err == nil {
			continue
		}
		// A close that failed because a handle was still open is not the last
		// word: the holder may have let go since. Say which of the two happened
		// instead of reporting a failure that no longer exists.
		if left := tracked.runner.retryCleanup(); len(left) == 0 {
			log.Printf("shutdown: the buffer for %s reported %v; the file was released before exit",
				shortURI(tracked.uri), err)
			continue
		}
		log.Printf("shutdown: close the buffer for %s: %v", shortURI(tracked.uri), err)
	}
}

// retryCleanup gives a file whose handle closed late a bounded few chances to go
// away before the process exits, and reports what is still held. The wait is
// short on purpose: shutdown must not hang on a file another program keeps open.
func (a *appState) retryCleanup() []string {
	const attempts = 3
	const pause = 250 * time.Millisecond
	var left []string
	for attempt := 1; attempt <= attempts; attempt++ {
		left = left[:0]
		for _, tracked := range a.runners {
			left = append(left, tracked.runner.retryCleanup()...)
		}
		if len(left) == 0 {
			return nil
		}
		log.Printf("shutdown: cleanup attempt %d/%d left %s",
			attempt, attempts, strings.Join(left, ", "))
		if attempt < attempts {
			time.Sleep(pause)
		}
	}
	return left
}

// dvrDirFor names one buffer directory inside this run's session, so every
// segment and recording this process writes carries the session's identity.
func (a *appState) dvrDirFor(name string) string {
	if a.dvrSession != nil {
		return filepath.Join(a.dvrSession.SegmentsDir(), name)
	}
	return filepath.Join(a.dvrRoot, name)
}

// dvrRecordingsDirFor names the directory a buffer keeps its published
// recordings in. It sits beside the segments rather than inside them, so a
// recording is never mistaken for a rolling segment or swept up with one.
func (a *appState) dvrRecordingsDirFor(name string) string {
	if a.dvrSession != nil {
		return filepath.Join(a.dvrSession.RecordingsDir(), name)
	}
	return filepath.Join(a.dvrRoot, name, "recordings")
}
