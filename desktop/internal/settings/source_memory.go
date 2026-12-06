package settings

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/xswt442-cmd/muxshift/desktop/internal/mediauri"
)

const (
	MaxRememberedSources = 50
	MaxIdentityLength    = 2048
)

// SourceMemoryEntry is one remembered address.
type SourceMemoryEntry struct {
	Address string  `json:"address"`
	Volume  float64 `json:"volume"`
	Muted   bool    `json:"muted"`
}

// SourceMemory stores per-address preferences in newest-first order.
type SourceMemory struct {
	On       bool                `json:"on"`
	Remember bool                `json:"remember"`
	Entries  []SourceMemoryEntry `json:"entries"`
}

// Clone copies the entries.
func (m SourceMemory) Clone() SourceMemory {
	next := m
	next.Entries = append([]SourceMemoryEntry(nil), m.Entries...)
	return next
}

// Same reports whether two memories contain the same switches and entries.
func (m SourceMemory) Same(other SourceMemory) bool {
	if m.On != other.On || m.Remember != other.Remember ||
		len(m.Entries) != len(other.Entries) {
		return false
	}
	for i := range m.Entries {
		if m.Entries[i] != other.Entries[i] {
			return false
		}
	}
	return true
}

// IndexOf finds an identity, or returns -1.
func (m SourceMemory) IndexOf(identity string) int {
	for i, entry := range m.Entries {
		if entry.Address == identity {
			return i
		}
	}
	return -1
}

// Lookup returns an address's remembered level and mute.
func (m SourceMemory) Lookup(identity string) (volume float64, muted bool, ok bool) {
	if i := m.IndexOf(identity); i >= 0 {
		return m.Entries[i].Volume, m.Entries[i].Muted, true
	}
	return 0, false, false
}

// Set records a level and mute, newest first.
func (m *SourceMemory) Set(identity string, volume float64, muted bool) (bool, string) {
	if i := m.IndexOf(identity); i >= 0 {
		if m.Entries[i].Volume == volume && m.Entries[i].Muted == muted {
			return false, ""
		}
		m.Entries = append(m.Entries[:i], m.Entries[i+1:]...)
		m.Entries = append([]SourceMemoryEntry{{Address: identity, Volume: volume, Muted: muted}}, m.Entries...)
		return true, ""
	}
	if len(m.Entries) >= MaxRememberedSources {
		return false, fmt.Sprintf("%d addresses are already remembered; clear some before adding another", len(m.Entries))
	}
	m.Entries = append([]SourceMemoryEntry{{Address: identity, Volume: volume, Muted: muted}}, m.Entries...)
	return true, ""
}

// Clear forgets every entry and reports how many were removed.
func (m *SourceMemory) Clear() int {
	n := len(m.Entries)
	m.Entries = nil
	return n
}

// NormalizeIdentity turns an address into the identity stored in the file.
func NormalizeIdentity(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("the address is empty")
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "file:") {
		return "", errors.New("file: addresses are not remembered yet; add the local path instead")
	}
	if strings.Contains(trimmed, "://") {
		return mediauri.NormalizeHTTPIdentity(trimmed)
	}
	return NormalizeLocalIdentity(trimmed)
}

// migrateLegacyIPv6Identity repairs an unbracketed IPv6 authority from older
// settings files while preserving the source's saved preferences.
func migrateLegacyIPv6Identity(raw string) (string, bool) {
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok {
		return raw, false
	}
	separator := strings.IndexByte(rest, '/')
	authority, path := rest, ""
	if separator >= 0 {
		authority, path = rest[:separator], rest[separator:]
	}
	if strings.ContainsAny(path, "?#") {
		return raw, false
	}
	ip, err := netip.ParseAddr(authority)
	if err != nil || !ip.Is6() || ip.Zone() != "" {
		return raw, false
	}
	return strings.ToLower(scheme) + "://[" + strings.ToLower(authority) + "]" + path, true
}

// NormalizeLocalIdentity makes one spelling of an absolute local path.
func NormalizeLocalIdentity(raw string) (string, error) {
	if !filepath.IsAbs(raw) {
		return "", fmt.Errorf("only absolute local paths are remembered, and %q is relative", raw)
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("this path cannot be read: %v", err)
	}
	fixed := filepath.Clean(abs)
	if runtime.GOOS == "windows" {
		fixed = strings.ToLower(fixed)
	}
	if len(fixed) > MaxIdentityLength {
		return "", fmt.Errorf("the path is longer than %d characters, so it is not remembered", MaxIdentityLength)
	}
	return fixed, nil
}

// IdentityOf returns an address identity, or "" when it cannot be stored.
func IdentityOf(uri string) string {
	identity, err := NormalizeIdentity(uri)
	if err != nil {
		return ""
	}
	return identity
}

// IdentityDigest names an identity without revealing it.
func IdentityDigest(identity string) string {
	sum := sha256.Sum256([]byte(identity))
	return hex.EncodeToString(sum[:])[:8]
}

// MemoryDigest names the whole remembered set without revealing addresses.
func MemoryDigest(m SourceMemory) string {
	parts := make([]string, 0, len(m.Entries))
	for _, entry := range m.Entries {
		parts = append(parts, entry.Address)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])[:8]
}

// ValidateSourceMemory rejects a memory the caller cannot honour.
func ValidateSourceMemory(m SourceMemory) error {
	if len(m.Entries) > MaxRememberedSources {
		return fmt.Errorf("sourceMemory.entries has %d addresses, more than the %d the file allows",
			len(m.Entries), MaxRememberedSources)
	}
	seen := make(map[string]bool, len(m.Entries))
	for i, entry := range m.Entries {
		if math.IsNaN(entry.Volume) || entry.Volume < 0 || entry.Volume > 1 {
			return fmt.Errorf("sourceMemory.entries[%d].volume %.3f is not a level between 0 and 1", i, entry.Volume)
		}
		identity, err := NormalizeIdentity(entry.Address)
		if err != nil {
			return fmt.Errorf("sourceMemory.entries[%d]: %w", i, err)
		}
		if identity != entry.Address {
			return fmt.Errorf("sourceMemory.entries[%d] is not stored in its normalised form", i)
		}
		if seen[identity] {
			return fmt.Errorf("sourceMemory.entries[%d] repeats an address already in the list", i)
		}
		seen[identity] = true
	}
	return nil
}
