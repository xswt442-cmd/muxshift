package win

import (
	"testing"

	"golang.org/x/text/language"
)

func TestLocaleReturnsCanonicalLanguageTagOrEmpty(t *testing.T) {
	got := Locale()
	if got == "" {
		return
	}
	tag, err := language.Parse(got)
	if err != nil {
		t.Fatalf("Locale() returned invalid language tag %q: %v", got, err)
	}
	if canonical := tag.String(); got != canonical {
		t.Fatalf("Locale() = %q, want canonical tag %q", got, canonical)
	}
}
