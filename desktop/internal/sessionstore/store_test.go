package sessionstore

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/xswt442-cmd/muxshift/internal/filelock"
)

func TestSaveAndLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config", "settings.json.session.json")
	snap := Session{
		ActiveScene: "stage-1",
		Layout:      "grid",
		LayoutOrder: []string{"camera"},
		Sources: []Source{{
			ID: "camera", URI: "https://example.test/camera.m3u8", Name: "Camera",
			Volume: 0.4, Muted: true, Shown: true,
		}},
		Scenes: []Scene{{
			ID: "stage-1", Name: "Opening",
			Video: []string{"camera"},
			Audio: []Audio{{Source: "camera", Volume: 0.4, Muted: true}},
		}},
	}
	if err := Save(path, snap); err != nil {
		t.Fatal(err)
	}
	got, note := Load(path)
	if note != "" {
		t.Fatalf("load note = %q", note)
	}
	if got.ActiveScene != snap.ActiveScene || got.Layout != snap.Layout ||
		!slices.Equal(got.LayoutOrder, snap.LayoutOrder) ||
		len(got.Sources) != 1 || got.Sources[0] != snap.Sources[0] ||
		len(got.Scenes) != 1 || got.Scenes[0].Name != snap.Scenes[0].Name ||
		!slices.Equal(got.Scenes[0].Video, snap.Scenes[0].Video) ||
		!slices.Equal(got.Scenes[0].Audio, snap.Scenes[0].Audio) {
		t.Fatalf("loaded snapshot = %+v", got)
	}
}

func TestSessionStoreAllowsOnlyOneWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config", "settings.json.session.json")
	lock, err := Lock(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if second, err := Lock(path); !errors.Is(err, filelock.ErrLocked) {
		second.Close()
		t.Fatalf("second writer: %v, want occupied session", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := Lock(path)
	if err != nil {
		t.Fatalf("reacquire released session: %v", err)
	}
	next.Close()
}

func TestLoadRedactsSensitiveAddressAndKeepsSourceSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json.session.json")
	data := `{"scenes":[{"id":"scene-1","name":"Opening","video":["legacy-source"]}],"sources":[{"id":"legacy-source","uri":"https://user:fictional-pass@example.test/watch?token=fictional-token","name":"Camera A","volume":0.4,"muted":true,"shown":true}]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, note := Load(path)
	if note != "" {
		t.Fatalf("load note = %q, want none", note)
	}
	if len(got.Sources) != 1 {
		t.Fatalf("sources = %+v, want retained source", got.Sources)
	}
	src := got.Sources[0]
	if src.URI != "" || !src.NeedsReselect || src.ID != "legacy-source" ||
		src.Name != "Camera A" || src.Volume != 0.4 || !src.Muted || !src.Shown {
		t.Fatalf("redacted source = %+v", src)
	}
	if got.Scenes[0].Video[0] != "legacy-source" {
		t.Fatalf("scene binding = %v, want retained source identity", got.Scenes[0].Video)
	}
}

func TestLoadRejectsTrailingDataWithoutChangingOriginal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json.session.json")
	original := []byte(`{"scenes":[]} {"sources":[]}`)
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, note := Load(path)
	if note == "" || len(got.Sources) != 0 || len(got.Scenes) != 0 {
		t.Fatalf("load = %+v, %q; want rejected empty snapshot with a note", got, note)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read original: %v", err)
	}
	if string(after) != string(original) {
		t.Fatal("failed session load changed the original file")
	}
}

func TestSessionStoreCorruptTolerated(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json.session.json")
	if err := os.WriteFile(path, []byte("{ not a session"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, note := Load(path)
	if note == "" {
		t.Fatal("a corrupt file produced no note")
	}
	if len(got.Sources) != 0 || len(got.Scenes) != 0 || got.ActiveScene != "" {
		t.Fatalf("corrupt file produced %+v, want an empty snapshot", got)
	}
}

func TestSessionStoreIgnoresUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json.session.json")
	data := `{"activeScene":"scene-1","fromTheFuture":{"x":1},"sources":[{"uri":"https://example.test/a.m3u8","volume":2,"colour":"red"}],"scenes":[{"id":"scene-1","name":"A","audio":[{"source":"source-1","volume":-1}]}]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, note := Load(path)
	if note != "" {
		t.Fatalf("load note = %q, want none", note)
	}
	if len(got.Sources) != 1 || got.Sources[0].Volume != 1 {
		t.Fatalf("source volume = %+v, want clamped to 1", got.Sources)
	}
	if len(got.Scenes) != 1 || len(got.Scenes[0].Audio) != 1 || got.Scenes[0].Audio[0].Volume != 0 {
		t.Fatalf("scene audio = %+v, want clamped to 0", got.Scenes)
	}
}

func TestSessionStoreMissingIsFirstRun(t *testing.T) {
	got, note := Load(filepath.Join(t.TempDir(), "absent.json"))
	if note != "" {
		t.Fatalf("missing file note = %q, want none", note)
	}
	if len(got.Sources) != 0 || len(got.Scenes) != 0 {
		t.Fatalf("missing file produced %+v, want an empty snapshot", got)
	}
}

func TestLoadRejectsTopLevelNullAndDeduplicatesSourceIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(path, []byte(" \n null \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, note := Load(path); note == "" {
		t.Error("top-level null was accepted as a writable snapshot")
	}
	data := `{"sources":[{"id":"first","uri":" https://example.test/one.mp4 "},
		{"id":"first","uri":"https://example.test/two.mp4"},
		{"uri":"https://example.test/three.mp4"},
		{"id":"muxshift-source-1","uri":"https://example.test/four.mp4"}],
		"scenes":[{"video":["first","muxshift-source-1"]}]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	snap, note := Load(path)
	if note != "" || len(snap.Sources) != 4 {
		t.Fatalf("load = %+v, note = %q", snap, note)
	}
	seen := map[string]bool{}
	for _, source := range snap.Sources {
		if source.ID == "" || seen[source.ID] {
			t.Errorf("missing or repeated source ID %q", source.ID)
		}
		seen[source.ID] = true
	}
	if snap.Sources[0].ID != "first" || snap.Sources[3].ID != "muxshift-source-1" ||
		snap.Sources[0].URI != "https://example.test/one.mp4" {
		t.Errorf("the first IDs or trimmed address were not retained: %+v", snap.Sources)
	}
}

func TestSanitizeFiltersAndNormalizesStageBoxes(t *testing.T) {
	snap := Sanitize(Session{
		Layout: "future-layout",
		StageEdits: []StageEdits{{
			Scene: "stage-1",
			Boxes: []Box{
				{Source: "empty"},
				{Source: "bad", Box: Rect{W: 1}},
				{Source: "valid", Box: Rect{X: 0.1, Y: 0.2, W: 0.6, H: 0.7}},
				{Source: "small", Box: Rect{X: -2, Y: 4, W: 0.01, H: 0.01}},
			},
		}},
	})
	if snap.Layout != "focus" {
		t.Fatalf("layout = %q, want focus", snap.Layout)
	}
	boxes := snap.StageEdits[0].Boxes
	if len(boxes) != 2 || boxes[0].Source != "valid" || boxes[1].Source != "small" {
		t.Fatalf("boxes = %+v", boxes)
	}
	if boxes[1].Box != (Rect{X: 0, Y: 0.95, W: 0.05, H: 0.05}) {
		t.Fatalf("normalized box = %+v", boxes[1].Box)
	}
}
