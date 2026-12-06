// Package atomicfile replaces files without exposing partially written data.
package atomicfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// WriteFile writes data to a temporary file beside path, flushes it, and
// renames it over path. On failure, the original path is left untouched and
// the temporary file is removed.
func WriteFile(path string, data []byte, perm os.FileMode) (err error) {
	if path == "" {
		return errors.New("atomicfile: empty path")
	}

	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".atomicfile-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	closed := false
	finished := false
	defer func() {
		if finished {
			return
		}

		var closeErr error
		if !closed {
			closeErr = tmp.Close()
		}
		removeErr := os.Remove(tmpName)
		if closeErr != nil || removeErr != nil {
			err = errors.Join(err, closeErr, removeErr)
		}
	}()

	if _, err := io.Copy(tmp, bytes.NewReader(data)); err != nil {
		return err
	}
	if err := tmp.Chmod(perm.Perm()); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	closeErr := tmp.Close()
	closed = true
	if closeErr != nil {
		return closeErr
	}
	if err := renameTemp(tmpName, path); err != nil {
		return err
	}

	finished = true
	return nil
}

// WriteJSON writes the indented JSON representation of v with a trailing
// newline, using the same atomic replacement as WriteFile.
func WriteJSON(path string, v any, perm os.FileMode) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return WriteFile(path, data, perm)
}
