//go:build windows

package win

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	iconHelperEnvironment = "MUXSHIFT_ICON_HELPER"
	iconHelperDirectory   = "MUXSHIFT_ICON_TEMP"
)

func TestMain(m *testing.M) {
	if os.Getenv(iconHelperEnvironment) == "1" {
		os.Exit(runIconHelper())
	}
	os.Exit(m.Run())
}

func TestInstallWindowIconUsesUniqueTemporaryFilesAndRemovesThem(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	directory := t.TempDir()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
	command.Env = append(filteredEnvironment(iconHelperEnvironment, iconHelperDirectory),
		iconHelperEnvironment+"=1",
		iconHelperDirectory+"="+directory,
		"TMP="+directory,
		"TEMP="+directory,
		"TMPDIR="+directory,
	)
	output, err := command.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("icon helper timed out: %v\n%s", ctx.Err(), output)
	}
	if err != nil {
		t.Fatalf("icon helper failed: %v\n%s", err, output)
	}
	if !strings.Contains(string(output), "icon helper ok") {
		t.Fatalf("icon helper did not report success:\n%s", output)
	}
}

func filteredEnvironment(keys ...string) []string {
	filtered := make([]string, 0, len(os.Environ()))
	for _, entry := range os.Environ() {
		skip := false
		for _, key := range keys {
			if strings.HasPrefix(entry, key+"=") {
				skip = true
				break
			}
		}
		if !skip {
			filtered = append(filtered, entry)
		}
	}
	return filtered
}

func runIconHelper() int {
	directory := os.Getenv(iconHelperDirectory)
	if directory == "" {
		fmt.Fprintln(os.Stderr, "icon helper temp directory is missing")
		return 1
	}

	results := make(chan error, 1)
	mygo.App.WhenReady(func() {
		first := mygo.NewWindow(mygo.WindowOptions{
			Title:  "MuxShift icon contract 1",
			Width:  320,
			Height: 200,
			Hidden: true,
			Content: ui.View(func(*ui.Context) {
			}),
		})
		second := mygo.NewWindow(mygo.WindowOptions{
			Title:  "MuxShift icon contract 2",
			Width:  320,
			Height: 200,
			Hidden: true,
			Content: ui.View(func(*ui.Context) {
			}),
		})
		go func() {
			err := observeIconInstallation(directory, first, second)
			first.Close()
			second.Close()
			mygo.App.Quit()
			results <- err
		}()
	})

	runErr := mygo.App.Run()
	if runErr != nil {
		fmt.Fprintf(os.Stderr, "run icon helper: %v\n", runErr)
		return 1
	}
	select {
	case err := <-results:
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	case <-time.After(5 * time.Second):
		fmt.Fprintln(os.Stderr, "icon helper did not return its result")
		return 1
	}
	fmt.Println("icon helper ok")
	return 0
}

func observeIconInstallation(directory string, windows ...*mygo.Window) error {
	results := make(chan string, len(windows))
	var installs sync.WaitGroup
	for _, window := range windows {
		installs.Go(func() {
			hwnd := window.NativeHandle()
			if hwnd == 0 {
				return
			}
			withWindowIconFile(directory, func(path string) {
				installWindowIconFile(hwnd, path)
				results <- path
			})
		})
	}
	installs.Wait()
	close(results)

	seen := make(map[string]bool)
	for path := range results {
		seen[path] = true
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			return fmt.Errorf("temporary icon %s still exists or cannot be checked: %v", path, err)
		}
	}
	if len(seen) != len(windows) {
		return fmt.Errorf("observed %d unique temporary icon files for %d windows", len(seen), len(windows))
	}
	return nil
}
