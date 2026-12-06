package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/xswt442-cmd/muxshift/desktop/internal/mediauri"
)

// Source memory is a preference, not an authorisation.
//
// It remembers two things about an address a person worked with: the level they
// set for its sound, and whether they muted that source. It does not remember
// where the play head was, which offset a track was given, or whether an
// unaligned source was allowed to be heard: those describe this run's timing,
// and a new run has to measure them again. It also does not open anything: the
// command line still says which sources a window starts with.
//
// The identity is the normalised address, never the session's source-1: that
// changes every run. Two rules follow from "preference, not authorisation":
// addresses that may carry a secret (credentials, a query string, a fragment)
// are refused rather than cleaned, because cleaning produces a different
// address that may not open at all; and a test-only address that cannot be
// normalised is simply not remembered.

const (
	// maxRememberedSources bounds the file. The bound is refused, not enforced
	// by dropping somebody's older preferences.
	maxRememberedSources = 50
	// maxIdentityLength is the longest address worth remembering. Anything
	// longer is refused rather than truncated into a different address.
	maxIdentityLength = 2048
)

// sourceMemoryEntry is one remembered address. The order of the entries is
// "most recently saved first"; a read that only matches an address does not
// move an entry, so the order never claims a play order.
type sourceMemoryEntry struct {
	Address string  `json:"address"`
	Volume  float64 `json:"volume"`
	Muted   bool    `json:"muted"`
}

// sourceMemory is the settings block for those entries.
//
// On is the master switch: while it is off, entries are neither applied nor
// written, but they stay in the file until somebody presses Clear. Remember
// decides whether a newly added source updates an entry; it is separate from On
// because "use what you already know" and "keep learning new addresses" are
// different choices.
type sourceMemory struct {
	On       bool                `json:"on"`
	Remember bool                `json:"remember"`
	Entries  []sourceMemoryEntry `json:"entries"`
}

// clone copies the entries, so a draft and the applied settings never share a
// backing array.
func (m sourceMemory) clone() sourceMemory {
	next := m
	next.Entries = append([]sourceMemoryEntry(nil), m.Entries...)
	return next
}

// indexOf finds the entry for an identity, or -1.
func (m sourceMemory) indexOf(identity string) int {
	for i, entry := range m.Entries {
		if entry.Address == identity {
			return i
		}
	}
	return -1
}

// lookup reports the remembered level and mute for an identity.
func (m sourceMemory) lookup(identity string) (volume float64, muted bool, ok bool) {
	if i := m.indexOf(identity); i >= 0 {
		return m.Entries[i].Volume, m.Entries[i].Muted, true
	}
	return 0, false, false
}

// set records a level and mute for an identity, newest first. The refusal is a
// sentence for the page, not an error: not remembering an address is normal.
func (m *sourceMemory) set(identity string, volume float64, muted bool) (bool, string) {
	if i := m.indexOf(identity); i >= 0 {
		if m.Entries[i].Volume == volume && m.Entries[i].Muted == muted {
			return false, ""
		}
		m.Entries = append(m.Entries[:i], m.Entries[i+1:]...)
		m.Entries = append([]sourceMemoryEntry{{Address: identity, Volume: volume, Muted: muted}}, m.Entries...)
		return true, ""
	}
	if len(m.Entries) >= maxRememberedSources {
		return false, fmt.Sprintf("%d addresses are already remembered; clear some before adding another", len(m.Entries))
	}
	m.Entries = append([]sourceMemoryEntry{{Address: identity, Volume: volume, Muted: muted}}, m.Entries...)
	return true, ""
}

// clear forgets every entry and reports how many were forgotten.
func (m *sourceMemory) clear() int {
	n := len(m.Entries)
	m.Entries = nil
	return n
}

// normalizeSourceIdentity turns an address a person typed into the identity the
// settings file stores, or explains why it will not be remembered.
//
// Only two shapes are accepted: an http(s) address and an absolute local path.
// A `file:` URL is refused because the player's own open path does not accept
// one either; remembering it would store something this build cannot open.
func normalizeSourceIdentity(raw string) (string, error) {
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
	return normalizeLocalIdentity(trimmed)
}

// normalizeLocalIdentity makes one spelling of a path. Symbolic links are not
// resolved: two paths to one file are two identities, which costs a preference
// and never applies one file's level to another file.
func normalizeLocalIdentity(raw string) (string, error) {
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
	if len(fixed) > maxIdentityLength {
		return "", fmt.Errorf("the path is longer than %d characters, so it is not remembered", maxIdentityLength)
	}
	return fixed, nil
}

// identityOf is the identity for an item's address, or "" when the address
// cannot be remembered. Callers treat "" as "no preference".
func identityOf(uri string) string {
	identity, err := normalizeSourceIdentity(uri)
	if err != nil {
		return ""
	}
	return identity
}

// identityDigest names an identity in a log line without printing it. The first
// characters of an http address are always "https://", so a prefix would say
// nothing; a digest prefix distinguishes two entries without revealing either.
func identityDigest(identity string) string {
	sum := sha256.Sum256([]byte(identity))
	return hex.EncodeToString(sum[:])[:8]
}

// memoryDigest names the whole set, so two different remembered sets do not log
// the same summary.
func memoryDigest(m sourceMemory) string {
	parts := make([]string, 0, len(m.Entries))
	for _, entry := range m.Entries {
		parts = append(parts, entry.Address)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])[:8]
}

// applySourceMemory installs a remembered level and mute on a source. It reads
// only when memory is on: with the switch off the file's entries stay as they
// are and are not used, which is what "inactive" on the settings page means.
func (a *appState) applySourceMemory(it *item) {
	memory := a.settings.SourceMemory
	if !memory.On {
		return
	}
	identity := identityOf(it.uri)
	if identity == "" {
		return
	}
	volume, muted, ok := memory.lookup(identity)
	if !ok {
		return
	}
	it.volume = volume
	if muted {
		// The source's own mute, not the unaligned protection: that one is
		// decided by the timeline and the Allow button on every start.
		it.muted = true
	}
	// A source that is already in the scene carries its level there, and that
	// is the number the player is handed: setting the item's copy alone would
	// show 25% on the card while the output kept playing at the scene's 100%.
	if a.session != nil {
		if level, routed := a.sceneLevel(it); routed && level.Volume != volume {
			if _, err := a.session.SetSceneAudio(a.scene, it.audio, volume, level.Muted); err != nil {
				log.Printf("source memory: %s stays at the scene's level: %v", identityDigest(identity), err)
			}
		}
		a.apply()
	}
	log.Printf("source memory: %s comes back at %.0f%%%s", identityDigest(identity), volume*100, muteWord(muted))
}

// muteWord is the tail of the log line above, so a remembered mute is visible
// without looking at the page.
func muteWord(muted bool) string {
	if muted {
		return ", muted"
	}
	return ""
}

// noteSourcePreference remembers the sound of a source without blocking the
// drawing thread that just moved a slider: the in-memory set is made here, on
// the thread that owns it, and only the write is handed to a goroutine.
func (a *appState) noteSourcePreference(it *item) {
	a.rememberSource(it)
}

// rememberSource records the level and mute now in force for the source's
// address. It is the only write path, so the four refusals live here: memory
// off, remembering off, a source started from the command line, and an address
// that cannot be an identity. It runs on the drawing thread: a.settings is
// read by every frame, so a background goroutine must not change it.
func (a *appState) rememberSource(it *item) {
	memory := a.settings.SourceMemory
	if !memory.On || !memory.Remember {
		return
	}
	// A start that could not read the settings file must not write it: the file
	// may be holding a configuration this start never applied, and replacing it
	// with the in-memory defaults would lose it. The same rule already protects
	// the workspace save.
	if !a.settingsTrusted {
		log.Printf("source memory: not saved, the settings file was not loaded")
		return
	}
	if it.origin == originCommandLine {
		return
	}
	identity := identityOf(it.uri)
	if identity == "" {
		return
	}
	// The applied settings own the copy that will be saved; the draft is left
	// alone so a page someone is editing is not rewritten underneath them.
	next := cloneSettings(a.settings)
	changed, refusal := next.SourceMemory.set(identity, it.volume, it.muted)
	if refusal != "" {
		log.Printf("source memory: %s", refusal)
		return
	}
	if !changed {
		return
	}
	a.settings = next
	// The write gets its own copy: by the time it runs, a newer set or an
	// Apply may already have replaced a.settings. The ticket is taken here, on
	// the thread that made the snapshot, so a write that starts late still
	// knows it is older than one that already landed.
	saved := cloneSettings(next)
	ticket := a.saveTicket()
	digest, volume, muted := identityDigest(identity), it.volume, it.muted
	go func() {
		if err := a.saveSettingsSerialized(saved, ticket); err != nil {
			log.Printf("source memory: could not save %s: %v", digest, err)
			a.noteBackgroundFailure("saving a source's remembered sound", err)
			return
		}
		// The flag the page reads is owned by the drawing thread like the rest
		// of the state; setting it here would be a write from a goroutine.
		a.settingsSaved.Store(true)
		log.Printf("source memory: remembered %s at %.0f%%%s", digest, volume*100, muteWord(muted))
	}()
}
