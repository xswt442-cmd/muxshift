//go:build windows

package atomicfile

import (
	"fmt"
	"testing"
)

func TestWindowsRenameRetryRecognizesAWrappedSharingViolation(t *testing.T) {
	err := fmt.Errorf("replace file: %w", windowsSharingViolation)
	if !shouldRetryRename(err) {
		t.Fatal("the retry path would miss a wrapped sharing violation")
	}
}
