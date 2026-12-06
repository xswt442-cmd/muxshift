package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNeedsWakeSkipsLocalFiles(t *testing.T) {
	local := t.TempDir()
	for _, name := range []string{"clip.mp4", "segment.ts"} {
		path := filepath.Join(local, name)
		if needsWake(path) {
			t.Fatalf("needsWake(%q) = true, want a local file left alone", path)
		}
	}
	if !needsWake(filepath.Join(local, "playlist.m3u8")) {
		t.Fatal("a local HLS playlist was not woken")
	}
	for _, address := range []string{"http://example.test/live.ts", "https://example.test/playlist"} {
		if !needsWake(address) {
			t.Fatalf("needsWake(%q) = false, want a network source woken", address)
		}
	}
	app := &appState{playerLifecycle: playerLifecycle{
		closeDone: make(chan struct{}),
	}}
	app.wakeNetworkPlayer("https://example.test/live", nil, func() bool {
		t.Fatal("a missing player reached the wake task")
		return false
	})
}

func TestRunEveryStopsOnCloseDone(t *testing.T) {
	done := make(chan struct{})
	fired := make(chan struct{}, 1)
	exited := make(chan struct{})
	go func() {
		runEvery(done, time.Millisecond, func() {
			select {
			case fired <- struct{}{}:
			default:
			}
		})
		close(exited)
	}()
	select {
	case <-fired:
	case <-time.After(time.Second):
		t.Fatal("the interval did not run")
	}
	close(done)
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("the interval task did not stop on closeDone")
	}
}

func TestControlsTimerIgnoresAnOlderQueuedCallback(t *testing.T) {
	callbacks := make(chan func(), 2)
	a := &appState{
		playerLifecycle: playerLifecycle{
			closeDone: make(chan struct{}),
		},
		uiChrome: uiChrome{
			onMain: func(fn func()) {
				callbacks <- fn
			},
		},
	}
	oldRuns, newRuns := 0, 0
	a.armControlsTimer(10*time.Millisecond, func() { oldRuns++ })
	oldCallback := nextMainCallback(t, callbacks)

	a.armControlsTimer(10*time.Millisecond, func() { newRuns++ })
	oldCallback()
	if oldRuns != 0 {
		t.Fatal("a queued callback for the replaced timer changed the overlay")
	}
	newCallback := nextMainCallback(t, callbacks)
	newCallback()
	if newRuns != 1 {
		t.Fatalf("the current timer ran %d times, want 1", newRuns)
	}
	if a.controlsTimer != nil {
		t.Fatal("the fired timer was not cleared")
	}
}

func TestClosedAppDropsPickerAnswers(t *testing.T) {
	frames := 0
	a := &appState{
		playerLifecycle: playerLifecycle{
			closed: true,
		},
		uiChrome: uiChrome{
			pickingFile: true,
		},
		replayState: replayState{
			requestFrame: func() {
				frames++
			},
		},
	}
	a.acceptPickedFile(filepath.Join(t.TempDir(), "clip.mp4"), errors.New("picker failed"))
	if frames != 0 || a.lastErr != nil || a.pickingFile == false {
		t.Fatalf("closed answer changed frames=%d lastErr=%v picking=%v", frames, a.lastErr, a.pickingFile)
	}
}

func TestPickerErrorIsBilingual(t *testing.T) {
	app, err := newAppState(nil)
	if err != nil {
		t.Fatalf("new app state: %v", err)
	}
	app.settings.Language = languageZH
	app.requestFrame = func() {}
	app.acceptPickedFile("", errors.New("dialog unavailable"))
	if app.lastErr == nil {
		t.Fatal("the picker error was not reported")
	}
	if !strings.Contains(app.lastErr.Error(), "选择文件失败：dialog unavailable") {
		t.Fatalf("the Chinese picker error = %q", app.lastErr)
	}
}

func nextMainCallback(t *testing.T, callbacks <-chan func()) func() {
	t.Helper()
	select {
	case callback := <-callbacks:
		return callback
	case <-time.After(time.Second):
		t.Fatal("the timer did not return to the main thread")
		return nil
	}
}
