package settings

import (
	"fmt"
	"strings"
)

const (
	MinRetentionSeconds = 5
	MaxRetentionSeconds = 3600
	MaxBudgetBytes      = int64(1) << 40
	BytesPerMiB         = int64(1) << 20
)

// DVRBudget is the replay buffer's share of the disk.
type DVRBudget struct {
	RetentionSeconds int   `json:"retentionSeconds"`
	MaxBytes         int64 `json:"maxBytes"`
	RecordingBytes   int64 `json:"recordingBytes"`
}

// BuiltinDVRBudget is the fallback when neither a flag nor the file chooses.
func BuiltinDVRBudget() DVRBudget {
	return DVRBudget{
		RetentionSeconds: 60,
		MaxBytes:         0,
		RecordingBytes:   256 << 20,
	}
}

// FieldValues returns the three limits in page order.
func (b DVRBudget) FieldValues() [3]int64 {
	return [3]int64{int64(b.RetentionSeconds), b.MaxBytes, b.RecordingBytes}
}

// Validate rejects a budget the buffer cannot run with.
func (b DVRBudget) Validate() error {
	if b.RetentionSeconds < MinRetentionSeconds || b.RetentionSeconds > MaxRetentionSeconds {
		return fmt.Errorf("dvr.retentionSeconds %d is not between %d and %d", b.RetentionSeconds, MinRetentionSeconds, MaxRetentionSeconds)
	}
	if b.MaxBytes < 0 || b.MaxBytes > MaxBudgetBytes {
		return fmt.Errorf("dvr.maxBytes %d is not between 0 (no limit) and %d", b.MaxBytes, MaxBudgetBytes)
	}
	if b.RecordingBytes < 0 || b.RecordingBytes > MaxBudgetBytes {
		return fmt.Errorf("dvr.recordingBytes %d is not between 0 (no limit) and %d", b.RecordingBytes, MaxBudgetBytes)
	}
	return nil
}

// BytesLine spells a byte limit for logs. Zero means the limit is absent.
func BytesLine(n int64) string {
	switch {
	case n == 0:
		return "no limit"
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d bytes", n)
	}
}

// Line spells all three limits in page order.
func (b DVRBudget) Line() string {
	return fmt.Sprintf("keeps %ds, buffer %s, recordings %s",
		b.RetentionSeconds, BytesLine(b.MaxBytes), BytesLine(b.RecordingBytes))
}

// BudgetInForce resolves an explicit flag first, the file second and the
// built-in values last. The second result names the winning rule.
func BudgetInForce(from DVRBudget, explicit map[string]bool, flags DVRBudget) (DVRBudget, string, error) {
	effective := from
	won := "the settings file"
	var named []string
	if explicit["dvr-retention"] {
		effective.RetentionSeconds = flags.RetentionSeconds
		named = append(named, "-dvr-retention")
	}
	if explicit["dvr-max-bytes"] {
		effective.MaxBytes = flags.MaxBytes
		named = append(named, "-dvr-max-bytes")
	}
	if explicit["dvr-recording-bytes"] {
		effective.RecordingBytes = flags.RecordingBytes
		named = append(named, "-dvr-recording-bytes")
	}
	if len(named) > 0 {
		won = "the command line (" + strings.Join(named, ", ") + ")"
	}
	if err := effective.Validate(); err != nil {
		return DVRBudget{}, won, fmt.Errorf("the budget from %s cannot run: %w", won, err)
	}
	return effective, won, nil
}
