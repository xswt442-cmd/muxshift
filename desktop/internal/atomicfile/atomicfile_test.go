package atomicfile

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriteFileReplacesTheWholeFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := WriteFile(path, []byte("new value"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new value" {
		t.Fatalf("file = %q, want %q", got, "new value")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("permissions = %o, want 600", info.Mode().Perm())
	}
	assertOnlyFile(t, dir, filepath.Base(path))
}

func TestWriteFileRemovesTheTempFileAfterRenameFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}

	if err := WriteFile(path, []byte("new value"), 0o600); err == nil {
		t.Fatal("WriteFile succeeded over a directory")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() {
		t.Fatal("the original directory was replaced")
	}
	assertOnlyFile(t, dir, filepath.Base(path))
}

func TestWriteJSONUsesIndentationAndANewline(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	value := struct {
		Name   string   `json:"name"`
		Levels []string `json:"levels"`
	}{
		Name:   "camera",
		Levels: []string{"video", "audio"},
	}

	if err := WriteJSON(path, value, 0o600); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"name\": \"camera\",\n  \"levels\": [\n    \"video\",\n    \"audio\"\n  ]\n}\n"
	if string(got) != want {
		t.Fatalf("file =\n%q\nwant\n%q", got, want)
	}
	assertOnlyFile(t, dir, filepath.Base(path))
}

func TestWriteJSONLeavesTheTargetUntouchedWhenMarshalFails(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := WriteJSON(path, make(chan int), 0o600); err == nil {
		t.Fatal("WriteJSON marshaled a channel")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "keep" {
		t.Fatalf("file = %q, want the original content", got)
	}
	assertOnlyFile(t, dir, filepath.Base(path))
}

func assertOnlyFile(t *testing.T, dir, name string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != name {
		t.Fatalf("directory entries = %v, want only %q", entries, name)
	}
}
