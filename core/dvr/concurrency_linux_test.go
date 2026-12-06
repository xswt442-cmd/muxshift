package dvr

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestEvictCanRunWhileRecordingWaitsForInput(t *testing.T) {
	dir := t.TempDir()
	buffer, err := New(Options{Dir: filepath.Join(dir, "buffer"), MaxBytes: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = buffer.Close() })
	addFixture(t, buffer)
	plan, err := buffer.prepareRecording(2 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	input, err := os.ReadFile(plan.segments[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	pipe := filepath.Join(dir, "recording-input")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	plan.segments[0].Path = pipe
	streamed := make(chan error, 1)
	go func() {
		err := buffer.writeRecording(plan)
		buffer.abandonRecording(plan)
		streamed <- err
	}()

	var writer *os.File
	deadline := time.Now().Add(5 * time.Second)
	for {
		fd, err := syscall.Open(pipe, syscall.O_WRONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
		if err == nil {
			writer = os.NewFile(uintptr(fd), pipe)
			break
		}
		if err != syscall.ENXIO {
			t.Fatal(err)
		}
		select {
		case err := <-streamed:
			t.Fatalf("recording stopped before waiting for input: %v", err)
		default:
			if time.Now().After(deadline) {
				t.Fatal("recording never opened its input")
			}
		}
		time.Sleep(time.Millisecond)
	}
	defer writer.Close()
	removed := make(chan []int, 1)
	go func() { removed <- buffer.Evict(nil) }()
	select {
	case got := <-removed:
		if len(got) != 1 || got[0] != 0 {
			t.Errorf("evicted %v while reading, want only segment 0", got)
		}
	case <-time.After(2 * time.Second):
		t.Error("eviction was blocked by recording I/O")
	}
	if _, err := writer.Write(input); err != nil {
		t.Error(err)
	}
	if err := writer.Close(); err != nil {
		t.Error(err)
	}
	select {
	case err := <-streamed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("recording did not finish after receiving input")
	}
}
