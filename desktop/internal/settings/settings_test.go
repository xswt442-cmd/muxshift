package settings

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultContainsTheCompleteSchema(t *testing.T) {
	got := Default()
	if got.StartPage != "stage" || got.DVR != BuiltinDVRBudget() {
		t.Fatalf("defaults are incomplete: %#v", got)
	}
	if got.Workspace.On || got.SourceMemory.On || got.SourceMemory.Remember {
		t.Fatalf("defaults enable remembered state: %#v", got)
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("defaults do not validate: %v", err)
	}
}

func TestValidateCoversLanguageNaNAndDVR(t *testing.T) {
	unknownLanguage := Default()
	unknownLanguage.Language = "fr"
	if err := unknownLanguage.Validate(); err == nil || !strings.Contains(err.Error(), "language") {
		t.Fatalf("unknown language was accepted: %v", err)
	}
	nanVolume := Default()
	nanVolume.DefaultVolume = math.NaN()
	if err := nanVolume.Validate(); err == nil || !strings.Contains(err.Error(), "defaultVolume") {
		t.Fatalf("NaN volume was accepted: %v", err)
	}
	badBudget := Default()
	badBudget.DVR.RetentionSeconds = MinRetentionSeconds - 1
	if err := badBudget.Validate(); err == nil || !strings.Contains(err.Error(), "retentionSeconds") {
		t.Fatalf("invalid DVR budget was accepted: %v", err)
	}
}

func TestSettingsRoundTripAndShape(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	want := Default()
	want.SourceMemory = SourceMemory{
		On:       true,
		Remember: true,
		Entries: []SourceMemoryEntry{{
			Address: "http://[::1]/a.m3u8",
			Volume:  0.35,
			Muted:   true,
		}},
	}
	if err := Save(path, want); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, note := Load(path)
	if note != "" {
		t.Fatalf("load reported %q", note)
	}
	if !Same(got, want) {
		t.Fatalf("loaded %#v, want %#v", got, want)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read JSON: %v", err)
	}
	if bytes.Contains(data, []byte(`"Settings"`)) {
		t.Fatalf("embedded settings produced a nested object: %s", data)
	}
	for _, key := range []string{
		`"startPage"`, `"workspace"`, `"dvr"`, `"sourceMemory"`,
	} {
		if !bytes.Contains(data, []byte(key)) {
			t.Fatalf("JSON is missing %s: %s", key, data)
		}
	}
}

func TestLoadRejectsInvalidDocuments(t *testing.T) {
	cases := map[string]string{
		"null":     "null\n",
		"trailing": "{\"language\":\"zh\"}\n{}\n",
		"unknown":  "{\"unknown\":true}\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}
			got, note := Load(path)
			if note == "" {
				t.Fatal("invalid document was accepted")
			}
			if !Same(got, Default()) {
				t.Fatalf("invalid document did not return defaults: %#v", got)
			}
		})
	}
}

func TestSourceMemoryNormalisesAndRefusesSecrets(t *testing.T) {
	cases := map[string]string{
		"http://[::1]:80/a.m3u8":      "http://[::1]/a.m3u8",
		"https://[2001:db8::1]:443/b": "https://[2001:db8::1]/b",
	}
	for input, want := range cases {
		got, err := NormalizeIdentity(input)
		if err != nil {
			t.Fatalf("normalize %q: %v", input, err)
		}
		if got != want {
			t.Fatalf("normalize %q = %q, want %q", input, got, want)
		}
	}
	if _, err := NormalizeIdentity("https://example.test/a?token=secret"); err == nil ||
		!strings.Contains(err.Error(), "query") {
		t.Fatalf("query-carrying address was accepted: %v", err)
	}
}

func TestBudgetInForceValidatesTheWinningBudget(t *testing.T) {
	from := BuiltinDVRBudget()
	flags := from
	flags.RetentionSeconds = 1
	got, won, err := BudgetInForce(from, map[string]bool{"dvr-retention": true}, flags)
	if err == nil || !strings.Contains(err.Error(), "-dvr-retention") {
		t.Fatalf("invalid explicit retention was accepted: %v, %#v", err, got)
	}
	if won != "the command line (-dvr-retention)" {
		t.Fatalf("winner = %q", won)
	}
}
