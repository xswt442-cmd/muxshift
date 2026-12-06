//go:build !windows

package atomicfile

import "os"

func renameTemp(oldPath, newPath string) error {
	return os.Rename(oldPath, newPath)
}
