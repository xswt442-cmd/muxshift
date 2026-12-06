package sessionstore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/xswt442-cmd/muxshift/desktop/internal/atomicfile"
	"github.com/xswt442-cmd/muxshift/internal/filelock"
)

// Path puts the snapshot beside the settings file, so both travel together.
func Path(settingsPath string) string {
	if settingsPath == "" {
		return ""
	}
	return settingsPath + ".session.json"
}

func Lock(path string) (*filelock.Lock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return filelock.Acquire(path+".lock", true)
}

// Save validates the location and atomically replaces the target with a
// complete owner-only snapshot.
func Save(path string, snap Session) error {
	if path == "" {
		return errors.New("there is no configuration directory to save the session into")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return atomicfile.WriteJSON(path, snap, 0o600)
}

// Load reads a snapshot. A missing file is a first run. A file that cannot be
// read or decoded is reported and replaced by an empty snapshot, so a corrupt
// file starts the app empty instead of crashing it. Unknown and absent fields
// are ignored rather than refused.
func Load(path string) (Session, string) {
	if path == "" {
		return Session{}, ""
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Session{}, ""
	}
	if err != nil {
		return Session{}, fmt.Sprintf("could not read %s (%v); starting with an empty session", path, err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	var snap *Session
	if err := dec.Decode(&snap); err != nil {
		return Session{}, fmt.Sprintf("%s is not a session file (%v); starting with an empty session", path, err)
	}
	if snap == nil {
		return Session{}, fmt.Sprintf("%s does not contain a session object; starting with an empty session", path)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("unexpected data after the session object")
		}
		return Session{}, fmt.Sprintf("%s is not a session file (%v); starting with an empty session", path, err)
	}
	return Sanitize(*snap), ""
}
