package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/xswt442-cmd/muxshift/desktop/internal/atomicfile"
)

// Path returns the override path or the per-user settings file.
func Path(override string) string {
	if override != "" {
		return override
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "MuxShift", "settings.json")
}

// Load reads strict JSON. A missing file is the first run; unreadable,
// unknown-field, trailing-data and invalid files return defaults and a note.
func Load(path string) (Settings, string) {
	defaults := Default()
	if path == "" {
		return defaults, "no configuration directory; settings are not saved"
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return defaults, ""
	}
	if err != nil {
		return defaults, fmt.Sprintf("could not read %s (%v); using the defaults", path, err)
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return defaults, fmt.Sprintf("%s is not a settings object (empty file); using the defaults", path)
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return defaults, fmt.Sprintf("%s is not a settings object (null); using the defaults", path)
	}
	loaded := defaults
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&loaded); err != nil {
		return defaults, fmt.Sprintf("%s is not a settings file (%v); using the defaults", path, err)
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("more than one JSON value")
		}
		return defaults, fmt.Sprintf("%s has data after the settings object (%v); using the defaults", path, err)
	}
	seen := make(map[string]bool, len(loaded.SourceMemory.Entries))
	seenMigrated := make(map[string]bool, len(loaded.SourceMemory.Entries))
	entries := make([]SourceMemoryEntry, 0, len(loaded.SourceMemory.Entries))
	for _, entry := range loaded.SourceMemory.Entries {
		address, migrated := migrateLegacyIPv6Identity(entry.Address)
		entry.Address = address
		_, exists := seen[entry.Address]
		if exists && (migrated || seenMigrated[entry.Address]) {
			// Entries are newest first. Collapse only a collision involving a
			// migrated spelling; unrelated duplicates remain invalid below.
			continue
		}
		if !exists {
			seen[entry.Address] = true
			seenMigrated[entry.Address] = migrated
		}
		entries = append(entries, entry)
	}
	loaded.SourceMemory.Entries = entries
	if err := loaded.Validate(); err != nil {
		return defaults, fmt.Sprintf("%s does not validate (%v); using the defaults", path, err)
	}
	return loaded, ""
}

// Save validates and writes settings atomically with owner-only permissions.
func Save(path string, value Settings) error {
	if err := value.Validate(); err != nil {
		return err
	}
	if path == "" {
		return errors.New("there is no configuration directory to save into")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return atomicfile.WriteJSON(path, value, 0o600)
}
