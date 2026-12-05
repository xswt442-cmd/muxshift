package filelock

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestAcquireExclusiveAndRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.lock")
	first, err := Acquire(path, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close() })
	if competing, err := Acquire(path, true); !errors.Is(err, ErrLocked) {
		_ = competing.Close()
		t.Fatalf("competing acquire = %v, want ErrLocked", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := Acquire(path, false)
	if err != nil {
		t.Fatalf("acquire after close: %v", err)
	}
	if err := next.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestAcquireExistingMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.lock")
	if lock, err := Acquire(path, false); !errors.Is(err, os.ErrNotExist) {
		_ = lock.Close()
		t.Fatalf("acquire missing file = %v, want os.ErrNotExist", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("acquire created the missing lock: %v", err)
	}
}

func TestLockCloseIsConcurrentAndIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.lock")
	lock, err := Acquire(path, true)
	if err != nil {
		t.Fatal(err)
	}

	const callers = 16
	start := make(chan struct{})
	errs := make(chan error, callers)
	var wg sync.WaitGroup
	wg.Add(callers)
	for range callers {
		go func() {
			defer wg.Done()
			<-start
			errs <- lock.Close()
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("concurrent close: %v", err)
		}
	}
	if err := lock.Close(); err != nil {
		t.Fatalf("idempotent close: %v", err)
	}
}

func TestAcquireRejectsLink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.lock")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.lock")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create a file link: %v", err)
	}

	lock, err := Acquire(link, true)
	if lock != nil {
		_ = lock.Close()
		t.Fatal("acquired a lock through a link")
	}
	if !errors.Is(err, errUnsafePath) {
		t.Fatalf("acquire link = %v, want errUnsafePath", err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("the link target changed: %v", err)
	}
}
