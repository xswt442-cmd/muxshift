package hls

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestReadFailureDoesNotRetainSignedAddress(t *testing.T) {
	original := fmt.Errorf("连接 SOCKS5://user:proxysecret@[::1]:1080 failed when reading https://example.test/seg.ts?token=secret: %w", context.Canceled)
	err := readFailure("could not read media", original)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation cause was lost: %v", err)
	}
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		if strings.Contains(cause.Error(), "secret") {
			t.Fatal("the error chain retained a credential")
		}
	}
}

// A signed address names one stream for one reader; what identifies the stream
// is scheme, host and path, and what explains a failure is the reason.
func TestStripAddressKeepsTheNameAndDropsTheSecret(t *testing.T) {
	const signed = "https://cdn.example.com/live/index.m3u8?token=TOP_SECRET_123&expires=9#key"
	if got, want := StripAddress(signed), "https://cdn.example.com/live/index.m3u8"; got != want {
		t.Fatalf("StripAddress = %q, want %q", got, want)
	}
	withUser := "https://user:hunter2@cdn.example.com/a/b.m3u8?x=1"
	if got, want := StripAddress(withUser), "https://cdn.example.com/a/b.m3u8"; got != want {
		t.Fatalf("user info: got %q, want %q", got, want)
	}
	if got := StripAddress(""); got != "" {
		t.Fatalf("empty address = %q", got)
	}
	if got, want := StripAddress("https://cdn.example.com/live/index.m3u8#"), "https://cdn.example.com/live/index.m3u8"; got != want {
		t.Fatalf("empty fragment: got %q, want %q", got, want)
	}
	address := "https://user:fixture-secret@example.test/@channel/live.m3u8?token=fixture-query#fixture-fragment"
	if got, want := StripAddress(address), "https://example.test/@channel/live.m3u8"; got != want {
		t.Fatalf("address with @ in path: got %q, want %q", got, want)
	}
}

func TestStripAddressHandlesQuestionAndHashInPassword(t *testing.T) {
	for _, test := range []struct {
		name    string
		address string
		want    string
	}{
		{
			name:    "question mark in password",
			address: "https://user:p?ss@cdn.example.com/live/index.m3u8?token=fixture",
			want:    "https://cdn.example.com/live/index.m3u8",
		},
		{
			name:    "hash in password",
			address: "https://user:p#ss@cdn.example.com/live/index.m3u8?token=fixture",
			want:    "https://cdn.example.com/live/index.m3u8",
		},
		{
			name:    "question mark in password with secret query",
			address: "https://user:p?ss@cdn.example.com/live.m3u8?token=SECRET",
			want:    "https://cdn.example.com/live.m3u8",
		},
		{
			name:    "at sign in query without path",
			address: "https://cdn.example.com?email=a@b.com&token=TOP_SECRET_123",
			want:    "https://cdn.example.com",
		},
		{
			name:    "at sign and slash in query without path",
			address: "https://cdn.example.com?email=a@b.com&redirect=/home&token=TOP_SECRET_123",
			want:    "https://cdn.example.com",
		},
		{
			name:    "at sign in fragment without path",
			address: "https://cdn.example.com#user@host&key=SECRET",
			want:    "https://cdn.example.com",
		},
		{
			name:    "scheme relative",
			address: "//user:password@cdn.example.com/live/index.m3u8?token=fixture",
			want:    "//cdn.example.com/live/index.m3u8",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := StripAddress(test.address); got != test.want {
				t.Fatalf("StripAddress = %q, want %q", got, test.want)
			}
		})
	}
}

func TestRedactMediaAndProxySchemes(t *testing.T) {
	for _, scheme := range []string{"SOCKS", "socks4", "socks4a", "socks5h", "rtsp", "rtsps", "rtmp", "rtmps", "ftp"} {
		address := scheme + "://user:fixture-secret@example.test/@path?fixture-query#fixture-fragment"
		if got, want := Redact("could not use "+address), "could not use "+scheme+"://example.test/@path"; got != want {
			t.Errorf("%s: got %q, want %q", scheme, got, want)
		}
	}
}

func TestRedactPreservesParensAndStripsToken(t *testing.T) {
	for _, test := range []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "balanced path parens",
			input: "failed (https://cdn.example.com/live(1)/seg.ts?token=TOP_SECRET_123)",
			want:  "failed (https://cdn.example.com/live(1)/seg.ts)",
		},
		{
			name:  "unbalanced path parens before query",
			input: "failed (https://cdn.example.com/a)b/seg.ts?token=TOP_SECRET_123)",
			want:  "failed (https://cdn.example.com/a)b/seg.ts)",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := Redact(test.input); got != test.want {
				t.Fatalf("redacted text = %q, want %q", got, test.want)
			}
		})
	}
}

func TestRedactAdjacentBracketedAddresses(t *testing.T) {
	for _, separator := range []string{"", ",", "; "} {
		input := "[https://user:first@[2001:db8::1]:8443/a?signed]" + separator + "[https://user:second@example.test/b#fragment]"
		want := "[https://[2001:db8::1]:8443/a]" + separator + "[https://example.test/b]"
		if got := Redact(input); got != want {
			t.Fatalf("redacted text = %q, want %q", got, want)
		}
	}
}

type fixtureNetworkTimeout struct{}

func (fixtureNetworkTimeout) Error() string {
	return "timeout reading https://example.test/live?fixture-signature"
}
func (fixtureNetworkTimeout) Timeout() bool { return true }

func TestReadFailureKeepsTimeoutCategory(t *testing.T) {
	err := readFailure("read playlist", fixtureNetworkTimeout{})
	if !errors.Is(err, ErrTimeout) || strings.Contains(err.Error(), "fixture-signature") {
		t.Fatalf("timeout = %v", err)
	}
}

func TestReadFailureClassifiesClientDeadlineAsTimeout(t *testing.T) {
	err := readFailure("read playlist", fmt.Errorf("request failed: %w", context.DeadlineExceeded))
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("error = %v, want ErrTimeout", err)
	}
}

func TestReadFailurePreservesCallerDeadline(t *testing.T) {
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	err := readFailureWithContext(ctx, "read playlist", context.DeadlineExceeded)
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrTimeout) {
		t.Fatalf("error = %v, want caller deadline without ErrTimeout", err)
	}
}

func TestProbeDoesNotLogSignedURLs(t *testing.T) {
	const signature = "fixture-query"
	var signedDownloads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery == signature {
			signedDownloads.Add(1)
		}
		if r.URL.Path == "/vod/signed.m3u8" {
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:2\n#EXTINF:2.000,\nseg0.ts?"+signature+"\n#EXT-X-ENDLIST\n")
			return
		}
		http.FileServer(http.Dir("testdata")).ServeHTTP(w, r)
	}))
	defer server.Close()
	var logs bytes.Buffer
	writer := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(writer)
	if _, err := Probe(context.Background(), server.URL+"/vod/signed.m3u8?"+signature+"#fixture-fragment", Options{}); err != nil {
		t.Fatal(err)
	}
	if signedDownloads.Load() < 3 {
		t.Fatal("the probe did not fetch the signed playlist and segment")
	}
	if strings.Contains(logs.String(), signature) || strings.Contains(logs.String(), "fixture-fragment") {
		t.Fatal("the probe logged part of a signed URL")
	}
}

// An HTTP client quotes the address it could not reach, so an error has to be
// redacted whole rather than only at the address the caller knew about.
func TestRedactRewritesEveryAddressInTheText(t *testing.T) {
	text := `fetch "https://cdn.example.com/seg0.ts?token=TOP_SECRET_123" and https://cdn.example.com/a.m3u8#k failed: 403`
	got := Redact(text)
	if strings.Contains(got, "TOP_SECRET_123") || strings.Contains(got, "#k") || strings.Contains(got, "?token=") {
		t.Fatalf("a secret survived: %q", got)
	}
	for _, keep := range []string{"403", "cdn.example.com/seg0.ts", "a.m3u8"} {
		if !strings.Contains(got, keep) {
			t.Fatalf("redacted text lost %q: %q", keep, got)
		}
	}
}

func TestRedactStripsAtSignQueriesAndFragments(t *testing.T) {
	for _, test := range []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "query with email and secret",
			input: `Get "https://cdn.example.com?email=a@b.com&token=TOP_SECRET_123": 403 Forbidden`,
			want:  `Get "https://cdn.example.com": 403 Forbidden`,
		},
		{
			name:  "query with email redirect slash and secret",
			input: `Get "https://cdn.example.com?email=a@b.com&redirect=/home&token=TOP_SECRET_123": 403 Forbidden`,
			want:  `Get "https://cdn.example.com": 403 Forbidden`,
		},
		{
			name:  "fragment with at sign and secret",
			input: `Get "https://cdn.example.com#user@host&key=SECRET": 403 Forbidden`,
			want:  `Get "https://cdn.example.com": 403 Forbidden`,
		},
		{
			name:  "question mark in password with secret query",
			input: `Get "https://user:p?ss@cdn.example.com/live.m3u8?token=SECRET": 403 Forbidden`,
			want:  `Get "https://cdn.example.com/live.m3u8": 403 Forbidden`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := Redact(test.input); got != test.want {
				t.Fatalf("Redact = %q, want %q", got, test.want)
			}
		})
	}
}
