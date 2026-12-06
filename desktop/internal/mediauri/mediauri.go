// Package mediauri contains the address validation, identity, persistence and
// redaction rules shared by the desktop client's non-UI code.
package mediauri

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/xswt442-cmd/muxshift/core"
	"github.com/xswt442-cmd/muxshift/core/hls"
)

const maxIdentityLength = 2048

var (
	ErrWhitespace = errors.New("address contains whitespace")
	ErrNoHost     = errors.New("URI has no host")
	ErrScheme     = errors.New("scheme is not http or https")
	ErrRelative   = errors.New("address has no scheme")
)

// ValidateAddress checks an address that may be opened or handed to the media
// reader. Query strings and fragments are valid for a live request; only an
// empty fragment marker is rejected because url.Parse otherwise accepts it.
func ValidateAddress(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return core.ErrEmptyURI
	}
	if strings.ContainsAny(trimmed, " \t\r\n") {
		return fmt.Errorf("%w: %w", core.ErrInvalid, ErrWhitespace)
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("%w: address has invalid URL syntax", core.ErrInvalid)
	}
	switch parsed.Scheme {
	case "http", "https":
	case "":
		return fmt.Errorf("%w: %w", core.ErrInvalid, ErrRelative)
	default:
		return fmt.Errorf("%w: %w", core.ErrInvalid, ErrScheme)
	}
	if parsed.Hostname() == "" {
		return fmt.Errorf("%w: %w", core.ErrInvalid, ErrNoHost)
	}
	if parsed.User != nil {
		return core.ErrCredentialsInURI
	}
	if parsed.Fragment == "" && strings.Contains(trimmed, "#") {
		return fmt.Errorf("%w: URI has an empty fragment", core.ErrInvalid)
	}
	return nil
}

// NormalizeHTTPIdentity keeps an http(s) address's path exactly as typed.
// Scheme and host case, and a scheme's default port, are spelling. The path is
// retained because servers may treat repeated slashes and encoded slashes as
// different resources.
func NormalizeHTTPIdentity(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("%w: this address cannot be read", core.ErrInvalid)
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https":
	default:
		return "", fmt.Errorf("%q addresses are not remembered; use an http(s) address or a local file", u.Scheme)
	}
	if u.User != nil {
		return "", fmt.Errorf("%w: this address carries credentials, so it is not written to the settings file", core.ErrCredentialsInURI)
	}
	if u.RawQuery != "" || u.ForceQuery {
		return "", fmt.Errorf("this address has a query string, which may carry a signature; it is not written to the settings file")
	}
	if strings.Contains(raw, "#") {
		return "", fmt.Errorf("this address has a fragment, so it is not written to the settings file")
	}
	if u.Hostname() == "" {
		return "", fmt.Errorf("this address has no host")
	}
	host := strings.ToLower(u.Host)
	if name, port, err := net.SplitHostPort(host); err == nil {
		if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
			host = name
			if strings.Contains(name, ":") {
				host = "[" + name + "]"
			}
		}
	}
	identity := scheme + "://" + host + u.EscapedPath()
	if len(identity) > maxIdentityLength {
		return "", fmt.Errorf("the address is longer than %d characters, so it is not remembered", maxIdentityLength)
	}
	return identity, nil
}

// PersistentURI omits addresses that may contain credentials or temporary
// access material. Absolute local paths and plain http(s) addresses without
// user information, queries or fragments are safe to persist.
func PersistentURI(raw string) (uri string, omitted bool) {
	raw = strings.TrimSpace(raw)
	if filepath.IsAbs(raw) {
		return raw, false
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", true
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
		if parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || strings.Contains(raw, "#") {
			return "", true
		}
	default:
		return "", true
	}
	return raw, false
}

// Redact removes credentials, queries and fragments from addresses in text.
func Redact(text string) string {
	return hls.Redact(text)
}

// Strip removes credentials, queries and fragments from one address.
func Strip(raw string) string {
	return hls.StripAddress(raw)
}
