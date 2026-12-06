package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"time"
)

var traceSessionSaveTiming = os.Getenv("MUXSHIFT_SESSION_SAVE_TIMING") == "1"

// saveSession writes the current arrangement. A missing path (nowhere to write)
// and a write error are logged, never fatal: losing persistence must not take
// the running session down.
func (a *appState) saveSession() error {
	if a.session == nil || a.sessionPath == "" || !a.sessionWriteEnabled {
		return nil
	}
	var started time.Time
	if traceSessionSaveTiming {
		started = time.Now()
	}
	snap := a.captureSessionStore()
	if !started.IsZero() {
		log.Printf("session timing: capture_us=%d", time.Since(started).Microseconds())
	}
	a.sessionSaveMu.Lock()
	a.sessionSaveSeq++
	a.sessionSavePending = &snap
	a.sessionSavePendingSeq = a.sessionSaveSeq
	if a.sessionSaveTimer != nil {
		a.sessionSaveTimer.Stop()
	}
	a.sessionSaveTimer = time.AfterFunc(150*time.Millisecond, a.flushPendingSession)
	a.sessionSaveMu.Unlock()
	return nil
}

func (a *appState) flushPendingSession() {
	a.sessionSaveWriteMu.Lock()
	a.sessionSaveMu.Lock()
	snap := a.sessionSavePending
	seq := a.sessionSavePendingSeq
	a.sessionSavePending = nil
	a.sessionSavePendingSeq = 0
	a.sessionSaveTimer = nil
	a.sessionSaveMu.Unlock()
	if snap != nil {
		err := a.writeSessionSnapshotLocked(*snap)
		notify := a.recordSessionSnapshot(seq, err)
		a.sessionSaveWriteMu.Unlock()
		a.notifySessionSnapshot(seq, notify)
		return
	}
	a.sessionSaveWriteMu.Unlock()
}

// writeSessionSnapshotLocked requires sessionSaveWriteMu. The writer lock
// precedes the state lock when a timer or shutdown claims a snapshot.
func (a *appState) writeSessionSnapshotLocked(snap storedSession) error {
	writer := a.sessionStoreWriter
	if writer == nil {
		writer = saveSessionStore
	}
	if !traceSessionSaveTiming {
		return writer(a.sessionPath, snap)
	}
	started := time.Now()
	err := writer(a.sessionPath, snap)
	log.Printf("session timing: write_us=%d ok=%t", time.Since(started).Microseconds(), err == nil)
	return err
}

func (a *appState) finishSessionSnapshot(seq uint64, err error) {
	a.notifySessionSnapshot(seq, a.recordSessionSnapshot(seq, err))
}

func (a *appState) recordSessionSnapshot(seq uint64, err error) func(func()) {
	a.sessionSaveMu.Lock()
	if seq >= a.sessionSaveDone {
		a.sessionSaveDone = seq
		if err != nil {
			a.sessionErr = fmt.Sprintf("could not save session (%v)", err)
		} else {
			a.sessionErr = ""
		}
	}
	notify := a.sessionSaveNotify
	a.sessionSaveMu.Unlock()
	if err != nil {
		log.Printf("session: could not save (%v)", err)
	} else {
		log.Printf("session: saved")
	}
	return notify
}

func (a *appState) notifySessionSnapshot(seq uint64, notify func(func())) {
	if notify == nil {
		return
	}
	notify(func() {
		a.sessionSaveMu.Lock()
		current := a.sessionSaveDone == seq
		a.sessionSaveMu.Unlock()
		if current && !a.closed {
			a.invalidate()
		}
	})
}

// flushSessionSave makes a queued change durable before the live session is
// released. It also waits for a write that already left the debounce queue.
func (a *appState) flushSessionSave() error {
	a.sessionSaveWriteMu.Lock()
	a.sessionSaveMu.Lock()
	if a.sessionSaveTimer != nil {
		a.sessionSaveTimer.Stop()
		a.sessionSaveTimer = nil
	}
	snap := a.sessionSavePending
	seq := a.sessionSavePendingSeq
	a.sessionSavePending = nil
	a.sessionSavePendingSeq = 0
	a.sessionSaveMu.Unlock()
	if snap == nil {
		err := a.sessionSaveError()
		a.sessionSaveWriteMu.Unlock()
		if err == "" {
			return nil
		}
		return errors.New(err)
	}
	err := a.writeSessionSnapshotLocked(*snap)
	notify := a.recordSessionSnapshot(seq, err)
	a.sessionSaveWriteMu.Unlock()
	a.notifySessionSnapshot(seq, notify)
	return err
}

func (a *appState) sessionSaveError() string {
	a.sessionSaveMu.Lock()
	defer a.sessionSaveMu.Unlock()
	return a.sessionErr
}
