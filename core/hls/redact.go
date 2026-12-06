package hls

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strings"

	"github.com/xswt442-cmd/muxshift/core"
)

// A stream can be signed: the address carries a token in its query, a key in its
// fragment, or a credential in its user info. Those parts let one reader fetch
// one stream, and they are not something a window, a log or a stored reason may
// repeat. What identifies a stream is the scheme, the host and the path; what
// explains a failure is the reason, such as an HTTP status.

// StripAddress removes the user info, the query and the fragment from one
// address, leaving the part that names the stream.
func StripAddress(address string) string {
	if address == "" {
		return address
	}
	parsed, err := url.Parse(address)
	if err == nil &&
		parsed.Host != "" &&
		parsed.User == nil &&
		parsed.RawQuery == "" &&
		!parsed.ForceQuery &&
		parsed.Fragment == "" &&
		!strings.Contains(address, "#") {
		return address
	}

	authorityStart := -1
	if scheme := strings.Index(address, "://"); scheme >= 0 {
		authorityStart = scheme + 3
	} else if strings.HasPrefix(address, "//") {
		authorityStart = 2
	}
	if authorityStart >= 0 {
		rest := address[authorityStart:]
		authorityEnd := len(rest)
		if end := strings.IndexAny(rest, "/?#"); end >= 0 {
			authorityEnd = end
		}
		if err != nil {
			// A malformed authority cannot reliably distinguish credentials
			// from a query or fragment. Keep only the scheme in this case.
			return address[:authorityStart] + "[redacted]"
		}
		if at := strings.LastIndexByte(rest[:authorityEnd], '@'); at >= 0 {
			rest = rest[at+1:]
		}
		if cut := strings.IndexAny(rest, "?#"); cut >= 0 {
			rest = rest[:cut]
		}
		return address[:authorityStart] + rest
	}
	if cut := strings.IndexAny(address, "?#"); cut >= 0 {
		address = address[:cut]
	}
	return address
}

// Redact removes the same parts from every media or proxy address inside a piece of
// text, so an error written by an HTTP client — which quotes the address it
// could not reach — can be kept whole without keeping the secret.
func Redact(text string) string {
	var out strings.Builder
	rest := text
	for {
		start := indexAddress(rest)
		if start < 0 {
			break
		}
		end := start
		authority := start + strings.Index(rest[start:], "://") + 3
		delimiters := " \t\r\n\"'<>"
		bracketed := start > 0 && rest[start-1] == '['
	scan:
		for end < len(rest) {
			if strings.ContainsRune(delimiters, rune(rest[end])) {
				break
			}
			if end > start && strings.HasPrefix(rest[end:], ")(") && hasAddressPrefix(rest[end+2:]) {
				break
			}
			switch rest[end] {
			case ']':
				if bracketed {
					break scan
				}
			case '[':
				if end != authority && (end < authority || rest[end-1] != '@') {
					break
				}
				address, _, found := strings.Cut(rest[end+1:], "]")
				ip, err := netip.ParseAddr(address)
				if found && err == nil && ip.Is6() {
					end += len(address) + 2
					continue
				}
			}
			end++
		}
		opened, closed := 0, 0
		for i := start; i < end; i++ {
			switch rest[i] {
			case '(':
				opened++
			case ')':
				closed++
			}
		}
		for closed > opened && end > start && rest[end-1] == ')' {
			end--
			closed--
		}
		out.WriteString(rest[:start])
		out.WriteString(StripAddress(rest[start:end]))
		rest = rest[end:]
	}
	out.WriteString(rest)
	return out.String()
}

// indexAddress finds the next media or proxy address in text, or -1.
func indexAddress(text string) int {
	for i := range len(text) {
		if hasAddressPrefix(text[i:]) {
			return i
		}
	}
	return -1
}

func hasAddressPrefix(text string) bool {
	if text == "" || !strings.ContainsRune("hHsSrRfF", rune(text[0])) {
		return false
	}
	for _, prefix := range []string{"http://", "https://", "socks://", "socks4://", "socks4a://", "socks5://", "socks5h://", "rtsp://", "rtsps://", "rtmp://", "rtmps://", "ftp://"} {
		if len(text) >= len(prefix) && strings.EqualFold(text[:len(prefix)], prefix) {
			return true
		}
	}
	return false
}

// readFailure retains known causes without exposing an original transport
// error that can carry a signed URL in its unwrap chain.
func readFailure(message string, err error) error {
	return readFailureWithContext(context.Background(), message, err)
}

func readFailureWithContext(ctx context.Context, message string, err error) error {
	if err == nil {
		return errors.New(message + ": media ended before the probe was ready")
	}
	text := Redact(message + ": " + err.Error())
	var timeout interface{ Timeout() bool }
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()) {
		if ctx != nil && ctx.Err() != nil {
			return fmt.Errorf("%s: %w", text, ctx.Err())
		}
		return fmt.Errorf("%s: %w", text, ErrTimeout)
	}
	for _, cause := range []error{context.Canceled, core.ErrInvalid, core.ErrCredentialsInURI, core.ErrTimeRange, ErrResponseTooLarge} {
		if errors.Is(err, cause) {
			return fmt.Errorf("%s: %w", text, cause)
		}
	}
	return errors.New(text)
}
