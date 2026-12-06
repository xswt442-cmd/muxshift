package settings

import "fmt"

const (
	MinWorkspaceWidth  = 320
	MinWorkspaceHeight = 240
	MaxWorkspaceSide   = 20000
)

// WorkspaceMemory is the window shape a restart can restore.
type WorkspaceMemory struct {
	On        bool   `json:"on"`
	Page      string `json:"page,omitempty"`
	X         int    `json:"x"`
	Y         int    `json:"y"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Rail      string `json:"rail"`
	Inspector string `json:"inspector"`
	Dock      string `json:"dock"`
}

// Validate rejects a remembered shape the window cannot honour.
func (w WorkspaceMemory) Validate() error {
	if !w.On {
		return nil
	}
	if w.Page != "" {
		switch w.Page {
		case "stage", "diagnostics", "settings", "sources", "mixer":
		default:
			return fmt.Errorf("workspace page %q is not a page this build has", w.Page)
		}
	}
	for name, value := range map[string]string{
		"rail": w.Rail, "inspector": w.Inspector, "dock": w.Dock,
	} {
		switch value {
		case "auto", "open", "closed":
		default:
			return fmt.Errorf("workspace %s %q is not auto, open or closed", name, value)
		}
	}
	if w.Width < MinWorkspaceWidth || w.Width > MaxWorkspaceSide {
		return fmt.Errorf("workspace width %d is not between %d and %d", w.Width, MinWorkspaceWidth, MaxWorkspaceSide)
	}
	if w.Height < MinWorkspaceHeight || w.Height > MaxWorkspaceSide {
		return fmt.Errorf("workspace height %d is not between %d and %d", w.Height, MinWorkspaceHeight, MaxWorkspaceSide)
	}
	if w.X < -MaxWorkspaceSide || w.X > MaxWorkspaceSide ||
		w.Y < -MaxWorkspaceSide || w.Y > MaxWorkspaceSide {
		return fmt.Errorf("workspace position %d,%d is outside any screen", w.X, w.Y)
	}
	return nil
}
