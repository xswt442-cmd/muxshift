package main

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestLateImportFailureRemovesSourceAndSchedulesSave(t *testing.T) {
	app, _, _ := newStoreFixture(t)
	app.onMain = func(run func()) { run() }
	app.sessionPath = filepath.Join(t.TempDir(), "settings.json.session.json")
	app.sessionWriteEnabled = true
	saved := make(chan storedSession, 1)
	app.sessionStoreWriter = func(_ string, snapshot storedSession) error {
		saved <- snapshot
		return nil
	}
	item := app.items[0]
	item.generation = 7
	item.handover = &handover{}
	app.abandonImport(item, 7, errors.New("replacement failed"), false)
	if len(app.items) != 1 || item.handover == nil {
		t.Fatal("the first-open watcher removed a source during player handover")
	}
	item.handover = nil

	app.abandonImport(item, 7, errors.New("late decode failure"), false)

	if len(app.items) != 0 {
		t.Fatalf("the late failure left %d source(s) in the window", len(app.items))
	}
	select {
	case snapshot := <-saved:
		if len(snapshot.Sources) != 0 {
			t.Fatalf("the saved snapshot kept %d failed source(s)", len(snapshot.Sources))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the late failure did not schedule a session save")
	}
}

func TestSessionSaveCoalescesAndFlushesLatestSnapshot(t *testing.T) {
	app, _, _ := newStoreFixture(t)
	app.sessionPath = filepath.Join(t.TempDir(), "session.json")
	app.sessionWriteEnabled = true
	var mu sync.Mutex
	var writes []storedSession
	app.sessionStoreWriter = func(_ string, snap storedSession) error {
		mu.Lock()
		writes = append(writes, snap)
		mu.Unlock()
		return nil
	}
	app.saveSession()
	app.items[0].volume = 0.2
	app.saveSession()
	app.items[0].volume = 0.8
	app.saveSession()
	if err := app.flushSessionSave(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(writes) != 1 {
		t.Fatalf("writes = %d, want one coalesced write", len(writes))
	}
	if got := writes[0].Sources[0].Volume; got != 0.8 {
		t.Fatalf("saved volume = %v, want last value 0.8", got)
	}
}

func TestSessionSaveDoesNotWriteTemporaryRun(t *testing.T) {
	app, _, _ := newStoreFixture(t)
	app.sessionPath = filepath.Join(t.TempDir(), "session.json")
	var writes int
	app.sessionStoreWriter = func(string, storedSession) error {
		writes++
		return nil
	}
	if err := app.saveSession(); err != nil {
		t.Fatalf("save temporary run: %v", err)
	}
	if err := app.flushSessionSave(); err != nil {
		t.Fatalf("flush temporary run: %v", err)
	}
	if writes != 0 {
		t.Fatalf("writes = %d, want zero for an isolated run", writes)
	}
}

func TestSessionSaveCloseFlushCannotBeOvertakenByOlderTimer(t *testing.T) {
	app, _, _ := newStoreFixture(t)
	app.sessionPath = filepath.Join(t.TempDir(), "session.json")
	app.sessionWriteEnabled = true
	started := make(chan struct{})
	releaseOld := make(chan struct{})
	var mu sync.Mutex
	var saved []float64
	app.sessionStoreWriter = func(_ string, snap storedSession) error {
		mu.Lock()
		index := len(saved)
		saved = append(saved, snap.Sources[0].Volume)
		mu.Unlock()
		if index == 0 {
			close(started)
			<-releaseOld
		}
		return nil
	}
	app.items[0].volume = 0.2
	app.saveSession()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("debounced write did not start")
	}
	app.items[0].volume = 0.9
	app.saveSession()
	flushed := make(chan error, 1)
	go func() { flushed <- app.flushSessionSave() }()
	close(releaseOld)
	select {
	case err := <-flushed:
		if err != nil {
			t.Fatalf("flush: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("final flush deadlocked behind the older write")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(saved) != 2 || saved[0] != 0.2 || saved[1] != 0.9 {
		t.Fatalf("write order = %v, want [0.2 0.9]", saved)
	}
}

func TestSessionSaveOverlappingDebounceTimers(t *testing.T) {
	app, _, _ := newStoreFixture(t)
	app.sessionPath = filepath.Join(t.TempDir(), "session.json")
	app.sessionWriteEnabled = true
	writes := make(chan float64, 2)
	releaseFirst := make(chan struct{})
	app.sessionStoreWriter = func(_ string, snapshot storedSession) error {
		level := snapshot.Sources[0].Volume
		writes <- level
		if level == 0.2 {
			<-releaseFirst
		}
		return nil
	}
	app.items[0].volume = 0.2
	app.saveSession()
	select {
	case <-writes:
	case <-time.After(3 * time.Second):
		close(releaseFirst)
		t.Fatal("first timer did not start")
	}
	app.items[0].volume = 0.9
	app.saveSession()
	time.Sleep(300 * time.Millisecond)
	close(releaseFirst)
	select {
	case level := <-writes:
		if level != 0.9 {
			t.Fatalf("second write level = %v, want 0.9", level)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("second timer could not flush while the first writer completed")
	}
	if err := app.flushSessionSave(); err != nil {
		t.Fatal(err)
	}
}

func TestSessionSaveIgnoresStaleCompletionAndCallback(t *testing.T) {
	app, _, _ := newStoreFixture(t)
	app.sessionSaveSeq = 2
	var invalidations int
	app.sessionSaveNotify = func(fn func()) { fn() }
	app.requestFrame = func() { invalidations++ }
	app.finishSessionSnapshot(2, nil)
	app.finishSessionSnapshot(1, os.ErrPermission)
	if got := app.sessionSaveError(); got != "" {
		t.Fatalf("stale failed write replaced the newest success: %q", got)
	}
	if invalidations != 1 {
		t.Fatalf("invalidations = %d, want only the current completion", invalidations)
	}
}
