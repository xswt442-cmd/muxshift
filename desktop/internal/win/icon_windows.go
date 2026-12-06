//go:build windows

package win

import (
	_ "embed"
	"log"
	"os"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo"
)

// windowIcon is the .ico committed next to this file. Windows only accepts an
// icon file for LoadImage, so the bytes go to a temporary file, the handle is
// loaded from there, and the file is removed again: the returned handle owns
// its own pixels, not the path.
//
//go:embed icon.ico
var windowIcon []byte

const (
	wmSetIcon      = 0x0080
	iconSmall      = 0
	iconBig        = 1
	imageIcon      = 1
	lrLoadFromFile = 0x0010
	smCXIcon       = 11
	smCYIcon       = 12
	smCXSmallIcon  = 49
	smCYSmallIcon  = 50
)

var (
	user32           = syscall.NewLazyDLL("user32.dll")
	getSystemMetrics = user32.NewProc("GetSystemMetrics")
	loadImage        = user32.NewProc("LoadImageW")
	sendMessage      = user32.NewProc("SendMessageW")
)

// InstallWindowIcon puts the project icon on the window's title bar and
// taskbar button. MyGo has no option for this, so the window handle it
// exposes is used directly; a failure is logged and does not stop the app.
func InstallWindowIcon(window *mygo.Window) {
	hwnd := window.NativeHandle()
	if hwnd == 0 {
		log.Printf("icon: the window has no handle yet")
		return
	}
	withWindowIconFile("", func(path string) { installWindowIconFile(hwnd, path) })
}

func withWindowIconFile(dir string, use func(string)) {
	file, err := os.CreateTemp(dir, "muxshift-icon-*.ico")
	if err != nil {
		log.Printf("icon: create temporary file: %v", err)
		return
	}
	path := file.Name()
	defer func() {
		if err := os.Remove(path); err != nil {
			log.Printf("icon: remove %s: %v", path, err)
		}
	}()
	if _, err := file.Write(windowIcon); err != nil {
		_ = file.Close()
		log.Printf("icon: write %s: %v", path, err)
		return
	}
	if err := file.Close(); err != nil {
		log.Printf("icon: close %s: %v", path, err)
		return
	}
	use(path)
}

func installWindowIconFile(hwnd uintptr, path string) {
	handle, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		log.Printf("icon: %v", err)
		return
	}
	for _, slot := range []struct {
		kind     uintptr
		widthSM  int32
		heightSM int32
	}{
		{iconBig, smCXIcon, smCYIcon},
		{iconSmall, smCXSmallIcon, smCYSmallIcon},
	} {
		width, _, _ := getSystemMetrics.Call(uintptr(slot.widthSM))
		height, _, _ := getSystemMetrics.Call(uintptr(slot.heightSM))
		icon, _, callErr := loadImage.Call(
			0,
			uintptr(unsafe.Pointer(handle)),
			imageIcon,
			width,
			height,
			lrLoadFromFile,
		)
		if icon == 0 {
			log.Printf("icon: LoadImage: %v", callErr)
			continue
		}
		previous, _, _ := sendMessage.Call(hwnd, wmSetIcon, slot.kind, icon)
		log.Printf("icon: slot %d set %#x, replacing %#x", slot.kind, icon, previous)
	}
}
