//go:build windows

package filelock

import (
	"errors"
	"os"
	"sync"
	"syscall"
)

// ErrLocked means another process holds the lock.
var ErrLocked = errors.New("the file lock is held by another process")

var errUnsafePath = errors.New("the file lock path is a link or reparse point")

// Win32 codes syscall does not name. 32 is
// ERROR_SHARING_VIOLATION and 33 is ERROR_LOCK_VIOLATION; the last two mean
// somebody else already has the file open.
const (
	errorSharingViolation = syscall.Errno(32)
	errorLockViolation    = syscall.Errno(33)
)

// Lock is an exclusively held lock file. On Windows it is opened with no
// sharing at all, so the system itself releases it when the process ends,
// however it ends.
type Lock struct {
	mu     sync.Mutex
	handle syscall.Handle
}

// Acquire takes the lock without waiting. With create false the file must exist.
func Acquire(path string, create bool) (*Lock, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	info, statErr := os.Lstat(path)
	switch {
	case statErr == nil:
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, errUnsafePath
		}
		attributes, err := syscall.GetFileAttributes(name)
		if err != nil {
			return nil, err
		}
		if attributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return nil, errUnsafePath
		}
	case !errors.Is(statErr, os.ErrNotExist):
		return nil, statErr
	case !create:
		return nil, statErr
	}
	mode := uint32(syscall.OPEN_EXISTING)
	if create {
		mode = syscall.OPEN_ALWAYS
	}
	handle, err := syscall.CreateFile(name,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		0, // no sharing: the handle is the lock
		nil,
		mode,
		syscall.FILE_ATTRIBUTE_NORMAL|syscall.FILE_FLAG_OPEN_REPARSE_POINT,
		0)
	if err != nil {
		if errors.Is(err, errorSharingViolation) || errors.Is(err, errorLockViolation) {
			return nil, ErrLocked
		}
		return nil, err
	}
	var fileInfo syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(handle, &fileInfo); err != nil {
		_ = syscall.CloseHandle(handle)
		return nil, err
	}
	if fileInfo.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		_ = syscall.CloseHandle(handle)
		return nil, errUnsafePath
	}
	return &Lock{handle: handle}, nil
}

func (l *Lock) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.handle == 0 {
		return nil
	}
	err := syscall.CloseHandle(l.handle)
	l.handle = 0
	return err
}
