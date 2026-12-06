//go:build windows

package atomicfile

import (
	"errors"
	"os"
	"syscall"
	"time"
)

const (
	renameAttempts          = 7
	windowsSharingViolation = syscall.Errno(32)
)

func renameTemp(oldPath, newPath string) error {
	var err error
	delay := 10 * time.Millisecond
	for attempt := 0; attempt < renameAttempts; attempt++ {
		err = os.Rename(oldPath, newPath)
		if err == nil || !shouldRetryRename(err) || attempt == renameAttempts-1 {
			return err
		}
		time.Sleep(delay)
		delay *= 2
	}
	return err
}

func shouldRetryRename(err error) bool {
	return errors.Is(err, windowsSharingViolation) || errors.Is(err, syscall.ERROR_ACCESS_DENIED)
}
