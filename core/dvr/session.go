package dvr

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/xswt442-cmd/muxshift/core"
	"github.com/xswt442-cmd/muxshift/internal/filelock"
)

const (
	// MarkerName is the file that says a directory belongs to a MuxShift
	// session. A directory without it is never touched by a sweep.
	MarkerName = "session.json"
	// SegmentsName is the subdirectory for the rolling HLS segments.
	SegmentsName = "segments"
	// RecordingsName is the subdirectory for the published recordings.
	RecordingsName = "recordings"
	lockName       = "session.lock"
	// markerVersion lets a later build recognise a marker it cannot read
	// instead of guessing.
	markerVersion = 1
	// markerRemoving is written into the marker before a session starts
	// deleting its files. A directory in that state is one its owner already
	// gave up on, so a half-finished removal can be retried without guessing.
	markerRemoving = "removing"
	// markerApp names the application that wrote a marker, so a sweep never
	// deletes a directory another program left in the same cache root.
	markerApp = "muxshift"
	// sessionPrefix marks the directories this package creates. Anything else
	// in the cache root belongs to someone else and is left alone.
	sessionPrefix = "session-"
)

// marker is the record a session leaves next to its cache. The id must match
// the directory name: a directory whose marker describes another session is
// treated as damaged rather than deleted.
type marker struct {
	Version int `json:"version"`
	// App names the program that wrote the marker. A marker written by
	// something else is never swept away. Markers from before this field
	// existed leave it empty and are still recognised as this application's.
	App       string    `json:"app,omitempty"`
	ID        string    `json:"id"`
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"started_at"`
	// State is empty while the session runs and markerRemoving once it has
	// started to clean up.
	State string `json:"state,omitempty"`
}

// Session is one run's cache root: a private directory holding this run's
// rolling segments and its published recordings. The directory is guarded by an
// exclusively held lock file, so a sweep can tell a live session from the
// leftovers of one that ended badly.
type Session struct {
	// Dir is the session's own directory. Everything this session writes lives
	// under it.
	Dir string
	// ID is the random id in the directory name and the marker.
	ID string

	lock   *filelock.Lock
	record marker
	close  bool
}

// OpenSession creates a new session directory under root and takes its lock.
// root is created when missing. Two sessions may share a root: each gets its
// own directory and neither sweeps the other.
func OpenSession(root string) (*Session, error) {
	if root == "" {
		return nil, fmt.Errorf("%w: session needs a root directory", core.ErrInvalid)
	}
	root = filepath.Clean(root)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("%w: session root: %v", ErrNoSpace, err)
	}
	id, err := newSessionID()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, sessionPrefix+id)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, fmt.Errorf("%w: session directory: %v", ErrNoSpace, err)
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	for _, sub := range []string{SegmentsName, RecordingsName} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o700); err != nil {
			cleanup()
			return nil, fmt.Errorf("%w: session directory: %v", ErrNoSpace, err)
		}
	}
	lock, err := filelock.Acquire(filepath.Join(dir, lockName), true)
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("%w: session lock: %v", ErrNoSpace, err)
	}
	record := marker{Version: markerVersion, App: markerApp, ID: id, PID: os.Getpid(), StartedAt: time.Now().UTC()}
	if err := writeMarker(filepath.Join(dir, MarkerName), record); err != nil {
		lock.Close()
		cleanup()
		return nil, err
	}
	return &Session{Dir: dir, ID: id, lock: lock, record: record}, nil
}

// SegmentsDir is where this session's rolling HLS segments belong.
func (s *Session) SegmentsDir() string { return filepath.Join(s.Dir, SegmentsName) }

// RecordingsDir is where this session's published recordings belong.
func (s *Session) RecordingsDir() string { return filepath.Join(s.Dir, RecordingsName) }

// Close removes the session directory once nothing is left in it. The files
// belong to the buffers, not to the session: the session only removes the
// directories a buffer has already emptied, so a recording a player still holds
// cannot be deleted from under it. The marker is rewritten first to say the
// session is going away; a close that finds files still in use keeps the marker
// and the lock and returns an error, and a later call retries once they are
// gone.
func (s *Session) Close() error {
	if s == nil || s.close {
		return nil
	}
	if s.lock == nil {
		if s.record.State == markerRemoving {
			return s.removeSessionNames()
		}
		return fmt.Errorf("%w: the session is not open, so it cannot be cleaned up", core.ErrInvalid)
	}
	markerPath := filepath.Join(s.Dir, MarkerName)
	going := s.record
	going.State = markerRemoving
	// The marker goes first and a failure stops everything: if the directory
	// cannot say what it is any more, deleting its files would leave something
	// nobody can identify later. The lock is kept on every failure, so a retry
	// in this process runs under the same protection as the first attempt and a
	// concurrent sweep cannot take the directory apart underneath it.
	if err := writeMarker(markerPath, going); err != nil {
		return err
	}
	s.record = going
	if left, err := s.emptyContentDirs(); err != nil {
		return err
	} else if len(left) > 0 {
		return fmt.Errorf("%w: the session still holds %s", ErrNoSpace, strings.Join(left, ", "))
	}
	// Leave the removing marker in place until the lock file is gone. A sweep
	// can then finish an interrupted close, even if Windows still holds the
	// lock file open.
	if err := s.releaseLock(); err != nil {
		return err
	}
	return s.removeSessionNames()
}

func (s *Session) removeSessionNames() error {
	if err := removeSessionNames(s.Dir, os.Remove); err != nil {
		return err
	}
	s.close = true
	return nil
}

func removeSessionNames(dir string, removeDir func(string) error) error {
	const windowsSharingViolation = syscall.Errno(32)
	path := filepath.Join(dir, lockName)
	for attempt := 0; ; attempt++ {
		err := os.Remove(path)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			break
		}
		if runtime.GOOS != "windows" || attempt == 9 ||
			(!errors.Is(err, windowsSharingViolation) && !errors.Is(err, os.ErrPermission)) {
			return fmt.Errorf("%w: remove session lock: %v", ErrNoSpace, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := os.Remove(filepath.Join(dir, MarkerName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: remove session marker: %v", ErrNoSpace, err)
	}
	if err := removeDir(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: remove session directory: %v", ErrNoSpace, err)
	}
	return nil
}

// emptyContentDirs removes the per-source directories a buffer has already
// emptied, then the segments and recordings directories themselves, and reports
// whatever is still there. It never removes a file: those belong to the buffers.
func (s *Session) emptyContentDirs() ([]string, error) {
	var left []string
	for _, dir := range []string{s.SegmentsDir(), s.RecordingsDir()} {
		name := filepath.Base(dir)
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return left, fmt.Errorf("%w: read session %s: %v", ErrNoSpace, name, err)
		}
		remaining := 0
		for _, entry := range entries {
			path := filepath.Join(dir, entry.Name())
			if !entry.IsDir() {
				remaining++
				left = append(left, filepath.Join(name, entry.Name()))
				continue
			}
			n, err := emptySubdir(path)
			if err != nil {
				return left, fmt.Errorf("%w: read session %s: %v", ErrNoSpace, name, err)
			}
			if n == 0 {
				if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
					left = append(left, filepath.Join(name, entry.Name()))
					remaining++
				}
				continue
			}
			remaining++
			left = append(left, fmt.Sprintf("%s (%d file(s))", filepath.Join(name, entry.Name()), n))
		}
		if remaining == 0 {
			if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
				left = append(left, name)
			}
		} else {
			left = append(left, name)
		}
	}
	return left, nil
}

// emptySubdir removes dir when it holds nothing and reports how many entries
// were left.
func emptySubdir(dir string) (int, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if len(entries) > 0 {
		return len(entries), nil
	}
	if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	return 0, nil
}

func (s *Session) releaseLock() error {
	if s.lock == nil {
		return nil
	}
	err := s.lock.Close()
	s.lock = nil
	if err != nil {
		return fmt.Errorf("%w: release session lock: %v", ErrNoSpace, err)
	}
	return nil
}

// clearDirContents removes everything inside dir and leaves dir itself. A
// missing dir is already clear.
func clearDirContents(dir string) (err error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || isLink(dir) {
		return fmt.Errorf("refusing to clear linked content directory %q", dir)
	}
	if !info.IsDir() {
		return fmt.Errorf("content path %q is not a directory", dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := root.Close(); err == nil && closeErr != nil {
			err = closeErr
		}
	}()
	current, err := root.Open(".")
	if err != nil {
		return err
	}
	currentInfo, err := current.Stat()
	if err != nil {
		_ = current.Close()
		return err
	}
	if !os.SameFile(info, currentInfo) {
		_ = current.Close()
		return fmt.Errorf("content directory %q was replaced while it was being opened", dir)
	}
	entries, readErr := current.ReadDir(-1)
	closeErr := current.Close()
	if readErr != nil {
		return readErr
	}
	if closeErr != nil {
		return closeErr
	}
	for _, entry := range entries {
		if err := root.RemoveAll(entry.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%s: %v", entry.Name(), err)
		}
	}
	return nil
}

// SweepResult reports what a sweep found. Removed directories were confirmed
// stale; Live ones are held by a running session; Kept ones were left alone and
// say why.
type SweepResult struct {
	Removed []string
	Live    []string
	Kept    []KeptDirectory
}

// KeptDirectory is a directory a sweep declined to remove.
type KeptDirectory struct {
	Path   string
	Reason string
}

// SweepSessions removes session directories under root that no running session
// holds a lock on. A directory is only removed when it carries a readable
// marker that names its own path; unmarked or damaged directories are kept and
// reported.
func SweepSessions(root string) (SweepResult, error) {
	var result SweepResult
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, fmt.Errorf("%w: read cache root: %v", ErrNoSpace, err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if len(entry.Name()) < len(sessionPrefix) || entry.Name()[:len(sessionPrefix)] != sessionPrefix {
			continue // not ours
		}
		dir := filepath.Join(root, entry.Name())
		// A link is not a directory this package made. Following one would let
		// a sweep delete the tree it points at, so it is reported and left
		// alone even though its name looks like a session.
		info, err := os.Lstat(dir)
		if err != nil {
			result.Kept = append(result.Kept, KeptDirectory{Path: dir, Reason: "the entry cannot be inspected: " + err.Error()})
			continue
		}
		// Links and junctions both lead elsewhere. Go reports a junction as a
		// reparse point rather than a symbolic link on Windows, so Readlink is
		// the check that catches both: following either would delete the tree
		// it points at.
		if info.Mode()&os.ModeSymlink != 0 || isLink(dir) {
			result.Kept = append(result.Kept, KeptDirectory{Path: dir, Reason: "the entry is a link, not a session directory"})
			continue
		}
		if !info.IsDir() {
			continue // a stray file with our prefix belongs to nobody
		}
		// A junction looks like a directory but leads somewhere else. Following
		// one would delete the tree it points at, so a name that resolves away
		// from itself is reported and left alone.
		if reason := confirmOwnDirectory(dir); reason != "" {
			result.Kept = append(result.Kept, KeptDirectory{Path: dir, Reason: reason})
			continue
		}
		reason, live, err := sweepOne(dir)
		if err != nil {
			return result, err
		}
		switch {
		case live:
			result.Live = append(result.Live, dir)
		case reason != "":
			result.Kept = append(result.Kept, KeptDirectory{Path: dir, Reason: reason})
		default:
			result.Removed = append(result.Removed, dir)
		}
	}
	return result, nil
}

// sweepOne inspects one candidate directory. live means a process still holds
// the lock; a non-empty reason means the directory was kept on purpose.
func sweepOne(dir string) (reason string, live bool, err error) {
	markerPath := filepath.Join(dir, MarkerName)
	record, err := readMarker(markerPath)
	if err != nil {
		return err.Error(), false, nil
	}
	if sessionPrefix+record.ID != filepath.Base(dir) {
		return "the marker names another directory", false, nil
	}
	lockPath := filepath.Join(dir, lockName)
	lock, err := filelock.Acquire(lockPath, false)
	releaseLock := func() error {
		if lock == nil {
			return nil
		}
		return lock.Close()
	}
	switch {
	case errors.Is(err, os.ErrNotExist):
		// A session that wrote "removing" and no longer holds its lock was
		// killed after it decided to go away: nothing is using the directory,
		// so the next boot finishes what the killed process started. A marker
		// that never asked to be removed is left alone, because a missing lock
		// file says nothing about the process that owns the data.
		if record.State != markerRemoving {
			return "the session has no lock file, so it cannot be confirmed dead", false, nil
		}
	case errors.Is(err, filelock.ErrLocked):
		return "", true, nil
	case err != nil:
		return "the lock cannot be taken: " + err.Error(), false, nil
	}
	// The lock is free and this process holds it, so nobody else can start the
	// same cleanup while it runs. Content goes before the marker: a removal
	// that fails half way keeps the directory's identity for the next boot.
	for _, sub := range []string{SegmentsName, RecordingsName} {
		subDir := filepath.Join(dir, sub)
		if err := clearDirContents(subDir); err != nil {
			_ = releaseLock()
			return "the " + sub + " cannot be removed: " + err.Error(), false, nil
		}
		if err := os.Remove(subDir); err != nil && !errors.Is(err, os.ErrNotExist) {
			_ = releaseLock()
			return "the " + sub + " directory cannot be removed: " + err.Error(), false, nil
		}
	}
	if record.State != markerRemoving {
		record.State = markerRemoving
		if err := writeMarker(markerPath, record); err != nil {
			_ = releaseLock()
			return "the cleanup state cannot be saved: " + err.Error(), false, nil
		}
	}
	if err := releaseLock(); err != nil {
		return "the stale lock cannot be released: " + err.Error(), false, nil
	}
	if err := removeSessionNames(dir, os.RemoveAll); err != nil {
		return err.Error(), false, nil
	}
	return "", false, nil
}

func newSessionID() (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("%w: session id: %v", core.ErrInvalid, err)
	}
	return hex.EncodeToString(raw[:]), nil
}

func writeMarker(path string, record marker) error {
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return fmt.Errorf("%w: marker: %v", core.ErrInvalid, err)
	}
	temp := path + ".part"
	if err := os.WriteFile(temp, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("%w: marker: %v", ErrNoSpace, err)
	}
	if err := os.Rename(temp, path); err != nil {
		_ = os.Remove(temp)
		return fmt.Errorf("%w: marker: %v", ErrNoSpace, err)
	}
	return nil
}

func readMarker(path string) (marker, error) {
	var record marker
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return record, errors.New("the directory has no marker")
	}
	if err != nil {
		return record, fmt.Errorf("the marker cannot be read: %v", err)
	}
	if err := json.Unmarshal(data, &record); err != nil {
		return record, fmt.Errorf("the marker is damaged: %v", err)
	}
	if record.Version != markerVersion {
		return record, fmt.Errorf("the marker version %d is not understood", record.Version)
	}
	if record.App != "" && record.App != markerApp {
		return record, fmt.Errorf("the marker belongs to %q, not %q", record.App, markerApp)
	}
	if record.ID == "" {
		return record, errors.New("the marker has no session id")
	}
	switch record.State {
	case "", markerRemoving:
	default:
		return record, fmt.Errorf("the marker state %q is not understood", record.State)
	}
	return record, nil
}

// confirmOwnDirectory reports why a directory with a session name is not the
// directory it claims to be. Links and junctions are resolved and the result
// must sit in the same parent under the same name: a session directory that
// points somewhere else is not this package's to delete.
func confirmOwnDirectory(dir string) string {
	parent, err := filepath.EvalSymlinks(filepath.Dir(dir))
	if err != nil {
		return "the parent directory cannot be resolved: " + err.Error()
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "the entry cannot be resolved: " + err.Error()
	}
	expected := filepath.Join(parent, filepath.Base(dir))
	// The two spellings are compared through their 8.3 form: on Windows a
	// temporary directory can arrive as RUNNER~1 while resolution answers with
	// runneradmin, and comparing the strings would call an ordinary directory a
	// link. A junction or symlink still fails, because its short form names the
	// place it leads to rather than itself.
	if !samePath(shortForm(expected), shortForm(resolved)) {
		return "the entry resolves to " + resolved + ", so it is not the directory it claims to be"
	}
	return ""
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// isLink reports whether a path is a link or a junction. Readlink answers for
// both, which Lstat alone does not on Windows.
func isLink(path string) bool {
	_, err := os.Readlink(path)
	return err == nil
}
