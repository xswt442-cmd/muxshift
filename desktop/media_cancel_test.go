package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func stallProgram(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "stall.go")
	body := "package main\n\nimport \"time\"\n\nfunc main() { time.Sleep(60 * time.Second) }\n"
	if err := os.WriteFile(src, []byte(body), 0o644); err != nil {
		t.Fatalf("write the helper: %v", err)
	}
	bin := filepath.Join(dir, "stall.exe")
	build := exec.Command("go", "build", "-o", bin, src)
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Skipf("cannot build the helper: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return bin
}

// TestCancellingADecodeEndsTheChild checks the guarantee the close path depends
// on: cancelling the session's context ends the decoder it started. The helper
// sleeps for a minute, so returning at all is proof the child was killed; the pid
// it reports is the one the test watched.
func TestCancellingADecodeEndsTheChild(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not on PATH, so the helper cannot be built")
	}
	bin := stallProgram(t)
	runtime := defaultRuntimeConfig()
	runtime.decodeProgram = bin

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pids := make(chan int, 1)
	done := make(chan error, 1)
	started := time.Now()
	go func() {
		_, err := decodeEnvelope(ctx, runtime.decodeProgram, "capture.wav", 0, time.Second, func(pid int) {
			pids <- pid
		}, nil)
		done <- err
	}()

	var pid int
	select {
	case pid = <-pids:
	case err := <-done:
		t.Fatalf("the decoder ended before it was cancelled: %v", err)
	case <-time.After(20 * time.Second):
		t.Fatal("the decoder never reported a pid")
	}
	if pid <= 0 {
		t.Fatalf("the decoder reported pid %d, want a real one", pid)
	}
	cancel()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a cancelled decode returned no error")
		}
		if !strings.Contains(err.Error(), "stopped") {
			t.Fatalf("the cancelled decode says %q, want it to say it stopped", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("the decoder with pid %d outlived its cancellation", pid)
	}
	if elapsed := time.Since(started); elapsed > 30*time.Second {
		t.Fatalf("the cancelled decode took %s", elapsed)
	}
}

// TestStoppingAProbeDropsItsResult checks the second guarantee: after the session
// closed, a comparison that was in flight cannot become part of its account, even
// if its goroutine reaches the drawing thread later.
func TestStoppingAProbeDropsItsResult(t *testing.T) {
	app := &appState{stageState: stageState{
		sync: newSyncState(),
	}}
	ctx, cancel := context.WithCancel(context.Background())
	app.probeRunning = true
	app.probeAttempt = 4
	app.probeCtx, app.probeCancel = ctx, cancel
	app.probeChild.Store(4242)

	if !app.stopProbe("the check closed the session") {
		t.Fatal("stopProbe found nothing to stop")
	}
	if app.probeRunning {
		t.Fatal("the probe is still marked as running")
	}
	if app.probeAttempt != 5 {
		t.Fatalf("probeAttempt = %d, want 5: the cancelled attempt must not be reusable", app.probeAttempt)
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("the decoder's context is still alive after stopProbe")
	}

	app.applyProbeResult(4, alignSuggestion{CoreOffset: 9 * time.Second}, nil, alignWindow{}, nil, alignWindow{}, nil)
	if app.syncNote != "" {
		t.Fatalf("a cancelled result reached the status bar: %q", app.syncNote)
	}
	if app.probeDone == 4 {
		t.Fatal("a cancelled result was recorded as the newest finished attempt")
	}
	if app.lastProbe.CoreOffset != 0 {
		t.Fatalf("a cancelled result became the account: %+v", app.lastProbe)
	}
}

// TestTheDecoderRecordIsClearedWhenItEnds checks the bookkeeping the reviewer
// reproduced: once ffmpeg has exited, probePID must say 0, or every reader has
// to guess whether a pid that once ran is still running.
func TestTheDecoderRecordIsClearedWhenItEnds(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not on PATH, so the helper cannot be built")
	}
	bin := stallProgram(t)
	runtime := defaultRuntimeConfig()
	runtime.decodeProgram = bin

	app := &appState{stageState: stageState{
		sync: newSyncState(),
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	started := time.Now()
	go func() {
		_, err := decodeEnvelope(ctx, runtime.decodeProgram, "capture.wav", 0, time.Second, app.noteProbeChild, app.clearProbeChild)
		done <- err
	}()

	deadline := time.Now().Add(20 * time.Second)
	for app.probePID() == 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	pid := app.probePID()
	if pid == 0 {
		t.Fatal("the decoder never reported its pid")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatalf("the decoder with pid %d outlived its cancellation", pid)
	}
	if left := app.probePID(); left != 0 {
		t.Fatalf("probePID still says %d after the decoder ended (%s)", left, time.Since(started))
	}
}

// TestAnEndedDecoderLeavesARunningOneRecorded proves the record belongs to the
// decoder that is still running: when an older one ends after a newer one
// started, it must not clear the newer one's pid.
//
// Comparisons do not overlap through the button today — a second one is refused —
// so this is a guard on the bookkeeping, not a path a user can walk today.
func TestAnEndedDecoderLeavesARunningOneRecorded(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not on PATH, so the helper cannot be built")
	}
	bin := stallProgram(t)
	runtime := defaultRuntimeConfig()
	runtime.decodeProgram = bin

	app := &appState{stageState: stageState{
		sync: newSyncState(),
	}}
	firstCtx, cancelFirst := context.WithCancel(context.Background())
	defer cancelFirst()
	firstDone := make(chan error, 1)
	firstPid := make(chan int, 1)
	go func() {
		_, err := decodeEnvelope(firstCtx, runtime.decodeProgram, "capture.wav", 0, time.Second, func(pid int) {
			firstPid <- pid
			app.noteProbeChild(pid)
		}, app.clearProbeChild)
		firstDone <- err
	}()
	var older int
	select {
	case older = <-firstPid:
	case <-time.After(20 * time.Second):
		t.Fatal("the first decoder never reported its pid")
	}

	secondCtx, cancelSecond := context.WithCancel(context.Background())
	defer cancelSecond()
	secondDone := make(chan error, 1)
	secondPid := make(chan int, 1)
	go func() {
		_, err := decodeEnvelope(secondCtx, runtime.decodeProgram, "capture.wav", 0, time.Second, func(pid int) {
			secondPid <- pid
			app.noteProbeChild(pid)
		}, app.clearProbeChild)
		secondDone <- err
	}()
	var newer int
	select {
	case newer = <-secondPid:
	case <-time.After(20 * time.Second):
		t.Fatal("the second decoder never reported its pid")
	}

	cancelFirst()
	select {
	case <-firstDone:
	case <-time.After(20 * time.Second):
		t.Fatal("the first decoder outlived its cancellation")
	}
	if now := app.probePID(); now != newer {
		t.Fatalf("the ended decoder %d cleared the record of the running one: probePID = %d, want %d", older, now, newer)
	}

	cancelSecond()
	select {
	case <-secondDone:
	case <-time.After(20 * time.Second):
		t.Fatal("the second decoder outlived its cancellation")
	}
	if left := app.probePID(); left != 0 {
		t.Fatalf("probePID still says %d after the last decoder ended", left)
	}
}

// TestShutdownCancelsTheComparisonInFlight checks that closing the session is
// what cancels the decoder, not a separate button the user has to find.
func TestShutdownCancelsTheComparisonInFlight(t *testing.T) {
	app := &appState{stageState: stageState{
		sync: newSyncState(),
	}}
	ctx, cancel := context.WithCancel(context.Background())
	app.probeRunning = true
	app.probeAttempt = 1
	app.probeCtx, app.probeCancel = ctx, cancel
	app.shutdown()

	select {
	case <-ctx.Done():
	default:
		t.Fatal("shutdown left the comparison's context alive")
	}
	if app.probeRunning {
		t.Fatal("shutdown left the probe marked as running")
	}
	if app.probeCancel != nil || app.probeCtx != nil {
		t.Fatal("shutdown kept the cancelled context around")
	}
}

func TestASafeOpenErrorKeepsTheChainButNotTheSecret(t *testing.T) {
	refused := errors.New(`open "http://127.0.0.1:9/live/index.m3u8?token=TOP_SECRET_123#key": 503 Service Unavailable`)
	safe := safeOpenError(refused)

	if strings.Contains(safe.Error(), "TOP_SECRET_123") || strings.Contains(safe.Error(), "?token=") {
		t.Fatalf("the stored error repeats the secret: %q", safe.Error())
	}
	if !strings.Contains(safe.Error(), "503 Service Unavailable") {
		t.Fatalf("the stored error lost the reason: %q", safe.Error())
	}
	if !errors.Is(safe, refused) {
		t.Fatalf("the stored error no longer wraps the one it came from")
	}
	if safeOpenError(nil) != nil {
		t.Fatal("a missing error became a present one")
	}
	plain := errors.New("the file is not there")
	if got := safeOpenError(plain); got != plain {
		t.Fatalf("an error with nothing to redact was replaced: %v", got)
	}
}

// The same through the path a start-up takes: a signed playlist address the
// origin refuses leaves a safe open error on the item.
func TestAFailedProbeLeavesASafeOpenError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)

	app, err := newAppState(nil)
	if err != nil {
		t.Fatalf("new app: %v", err)
	}
	it := &item{uri: server.URL + "/live/index.m3u8?token=TOP_SECRET_123"}
	if err := app.addProbed(it); err == nil {
		t.Fatal("a refused playlist opened")
	}
	if it.openErr == nil {
		t.Fatal("the item kept no open error")
	}
	if strings.Contains(it.openErr.Error(), "TOP_SECRET_123") {
		t.Fatalf("the item's open error repeats the token: %q", it.openErr.Error())
	}
	if !strings.Contains(errorString(it.openErr), "503") {
		t.Fatalf("the reported error lost the status: %q", errorString(it.openErr))
	}
}
