package mediauri

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xswt442-cmd/muxshift/core"
)

func TestValidateAddressAcceptsDeliveryAddresses(t *testing.T) {
	for _, raw := range []string{
		"http://example.test/live",
		"  https://Example.TEST:8443/a/b?token=fixture#player  ",
		"http://127.0.0.1:8080/live",
		"https://[2001:db8::1]/live",
	} {
		if err := ValidateAddress(raw); err != nil {
			t.Errorf("ValidateAddress(%q) = %v, want nil", raw, err)
		}
	}
}

func TestValidateAddressRejectsUnsafeOrMalformedInput(t *testing.T) {
	for _, raw := range []string{
		"",
		"   ",
		"example.test/watch",
		"javascript:alert(1)",
		"https://",
		"https://:443/live",
		"https://example.test/a b",
		"https://example.test/%zz",
		"https://example.test/live#",
	} {
		if err := ValidateAddress(raw); err == nil {
			t.Errorf("ValidateAddress(%q) = nil, want an error", raw)
		}
	}

	err := ValidateAddress("https://user:fixture-secret@example.test/live")
	if !errors.Is(err, core.ErrCredentialsInURI) {
		t.Fatalf("credentialed address error = %v, want ErrCredentialsInURI", err)
	}
	if strings.Contains(err.Error(), "fixture-secret") {
		t.Fatalf("credentialed address error repeats the password: %v", err)
	}
}

func TestNormalizeHTTPIdentityPreservesPath(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{"https://Example.COM/a/b.m3u8", "https://example.com/a/b.m3u8"},
		{"https://example.com:443/a/b.m3u8", "https://example.com/a/b.m3u8"},
		{"http://example.com:80/a/b.m3u8", "http://example.com/a/b.m3u8"},
		{"https://example.com/a//b.m3u8", "https://example.com/a//b.m3u8"},
		{"https://example.com/a%2Fb.m3u8", "https://example.com/a%2Fb.m3u8"},
		{"https://[2001:DB8::1]:443/a", "https://[2001:db8::1]/a"},
		{"https://[2001:DB8::1]:8443/a", "https://[2001:db8::1]:8443/a"},
		{"https://example.com", "https://example.com"},
	} {
		got, err := NormalizeHTTPIdentity(tc.raw)
		if err != nil {
			t.Errorf("NormalizeHTTPIdentity(%q): %v", tc.raw, err)
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizeHTTPIdentity(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	first, err := NormalizeHTTPIdentity("https://example.com/a//b.m3u8")
	if err != nil {
		t.Fatal(err)
	}
	second, err := NormalizeHTTPIdentity("https://example.com/a/b.m3u8")
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatalf("different paths share one identity: %q", first)
	}
}

func TestNormalizeHTTPIdentityRejectsTemporaryOrInvalidAddresses(t *testing.T) {
	for _, raw := range []string{
		"rtmp://example.test/live",
		"https://example.test/live?token=fixture",
		"https://example.test/live?",
		"https://example.test/live#fragment",
		"https://example.test/live#",
		"https:///live",
		"https://:443/live",
		"https://example.test/%zz",
		"https://example.test/" + strings.Repeat("a", maxIdentityLength),
	} {
		if _, err := NormalizeHTTPIdentity(raw); err == nil {
			t.Errorf("NormalizeHTTPIdentity(%q) = nil, want an error", raw)
		}
	}

	_, err := NormalizeHTTPIdentity("https://user:fixture-secret@example.test/live")
	if !errors.Is(err, core.ErrCredentialsInURI) {
		t.Fatalf("credentialed identity error = %v, want ErrCredentialsInURI", err)
	}
	if strings.Contains(err.Error(), "fixture-secret") {
		t.Fatalf("credentialed identity error repeats the password: %v", err)
	}
}

func TestPersistentURIKeepsSafeAddresses(t *testing.T) {
	local := filepath.Join(t.TempDir(), "clip.mp4")
	for _, raw := range []string{
		local,
		"https://example.test/watch",
		"https://[2001:db8::1]/live",
	} {
		got, omitted := PersistentURI(raw)
		if got != raw || omitted {
			t.Errorf("PersistentURI(%q) = %q, %v; want the original address", raw, got, omitted)
		}
	}
}

func TestPersistentURIRejectsSensitiveOrUnsupportedAddresses(t *testing.T) {
	for _, raw := range []string{
		"https://user:fixture-secret@example.test/watch",
		"https://example.test/watch?signature=fixture",
		"https://example.test/watch?",
		"https://example.test/watch#temporary",
		"https://example.test/watch#",
		"rtmp://example.test/live",
		"relative/media.mp4",
		"https://example.test/%zz",
	} {
		got, omitted := PersistentURI(raw)
		if got != "" || !omitted {
			t.Errorf("PersistentURI(%q) = %q, %v; want omitted", raw, got, omitted)
		}
	}
}

func TestRedactionUsesTheHLSPolicy(t *testing.T) {
	const address = "https://user:fixture-secret@example.test/live/index.m3u8?token=fixture#key"
	if got, want := Strip(address), "https://example.test/live/index.m3u8"; got != want {
		t.Fatalf("Strip(%q) = %q, want %q", address, got, want)
	}

	got := Redact(`Get "` + address + `": 503`)
	if strings.Contains(got, "fixture-secret") || strings.Contains(got, "token=") || strings.Contains(got, "#key") {
		t.Fatalf("Redact left temporary material in %q", got)
	}
	if !strings.Contains(got, "503") || !strings.Contains(got, "example.test/live/index.m3u8") {
		t.Fatalf("Redact lost the stable reason or address: %q", got)
	}
}
