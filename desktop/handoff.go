package main

// P5: the browser hands one media address to this window over a loopback HTTP
// listener the desktop owns. The extension pairs once with a code the person
// reads from the desktop, keeps the token, and later posts one address at a
// time. Nothing is shared through files, no cookie or Referer is invented, and
// the socket is reachable from this machine only.

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/xswt442-cmd/muxshift/core"
	"github.com/xswt442-cmd/muxshift/desktop/internal/mediauri"
)

const (
	handoffBodyLimit        = 8 << 10
	handoffPairTTL          = 2 * time.Minute
	handoffPairFailureLimit = 5
	handoffPairFailureDelay = 200 * time.Millisecond
	handoffImportTTL        = 2 * time.Minute
	handoffImportLimit      = 256
	pinnedExtensionOrigin   = "chrome-extension://agacmebmmcbkclbblmekgdkfcehehccl"
)

var handoffRandomRead = rand.Read

type handoffServer struct {
	addr          string
	secret        string
	allowedOrigin string
	closeDone     <-chan struct{}
	translate     func(en, zh string) string
	// add is the window's own add command, handed in when the listener starts so
	// an accepted address takes exactly the path the chooser's Add takes.
	add func(string) commandResult
	// onMain runs the add on the drawing thread; nil means call it directly,
	// which only a test does.
	onMain func(func())

	mu     sync.Mutex
	code   string
	expiry time.Time
	// pairFailures counts consecutive wrong guesses for the current code. Five
	// failures expire it until the person asks for a new code.
	pairFailures int
	server       *http.Server
	imports      map[string]*handoffImport
}

type handoffImport struct {
	addressHash [sha256.Size]byte
	done        chan struct{}
	expires     time.Time
	result      commandResult
	interrupted bool
}

// startHandoff listens on the loopback address the extension is told about. A
// port already in use is reported as a blocked reason instead of being retried
// elsewhere: the extension has one address, and silently moving it would leave
// the person pairing with a listener that is not this window.
func startHandoff(a *appState, port int) (*handoffServer, error) {
	if port < 0 || port > 65535 {
		return nil, fmt.Errorf("the handoff port %d is not a port this build can listen on", port)
	}
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, fmt.Errorf("the browser handoff could not listen on 127.0.0.1:%d: %w", port, err)
	}
	secret, err := randomHex(32)
	if err != nil {
		listener.Close()
		return nil, err
	}
	h := &handoffServer{
		addr:          listener.Addr().String(),
		secret:        secret,
		allowedOrigin: pinnedExtensionOrigin,
		closeDone:     a.closeDone,
		add:           a.handoffAdd,
		translate:     a.tr,
	}
	if a.window != nil {
		h.onMain = a.window.Update
	}
	if _, err := h.rotatePairCode(); err != nil {
		listener.Close()
		return nil, err
	}
	h.server = &http.Server{
		Handler:           h.routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
	}
	go func() {
		if err := h.server.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.Printf("handoff: the listener stopped: %v", err)
		}
	}()
	a.handoff = h
	log.Printf("handoff: listening on %s for the browser extension", h.addr)
	return h, nil
}

// routes is the whole surface a browser can reach, behind the loopback guard.
func (h *handoffServer) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", h.health)
	mux.HandleFunc("/pair", h.pair)
	mux.HandleFunc("/import", h.importAddress)
	return h.localOnly(mux)
}

// stop closes the listener. The token and the pairing code live in this process
// only, so there is nothing on disk to clean up.
func (h *handoffServer) stop() {
	if h == nil || h.server == nil {
		return
	}
	_ = h.server.Close()
}

// rotate makes a new pairing code, valid for a short while.
func (h *handoffServer) rotate() string {
	code, err := h.rotatePairCode()
	if err != nil {
		log.Printf("handoff: could not generate a pairing code: %v", err)
	}
	return code
}

func (h *handoffServer) rotatePairCode() (string, error) {
	code, err := randomDigits(6)
	h.mu.Lock()
	h.pairFailures = 0
	if err != nil {
		h.code = ""
		h.expiry = time.Time{}
	} else {
		h.code = code
		h.expiry = time.Now().Add(handoffPairTTL)
	}
	h.mu.Unlock()
	return code, err
}

// codeLine is what the diagnostics page shows: where the listener is and which
// code a browser may pair with right now.
func (h *handoffServer) codeLine() string {
	if h == nil {
		return "the browser handoff is not listening"
	}
	h.mu.Lock()
	code, expiry := h.code, h.expiry
	h.mu.Unlock()
	left := time.Until(expiry).Round(time.Second)
	if left < 0 {
		return h.addr + h.text(" · the pairing code has expired; make a new one", " · 配对码已过期；请生成新码")
	}
	return fmt.Sprintf(h.text("%s · pairing code %s (expires in %s)", "%s · 配对码 %s（%s 后过期）"), h.addr, code, left)
}

func (h *handoffServer) text(en, zh string) string {
	if h == nil || h.translate == nil {
		return en
	}
	return h.translate(en, zh)
}

// localOnly refuses anything that did not arrive with the exact Host the
// listener was given: a DNS rebinding attempt carries another Host header, and
// an off-machine request cannot reach a loopback socket at all.
func (h *handoffServer) localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != h.addr {
			http.Error(w, "this listener only answers its own address", http.StatusForbidden)
			return
		}
		origin := r.Header.Get("Origin")
		allowedOrigin := h.allowedOrigin
		if allowedOrigin == "" {
			allowedOrigin = pinnedExtensionOrigin
		}
		// The extension's pages send a JSON post and one extra header, so the
		// browser asks about the request first and then checks the answer. Both
		// halves are allowed only for the extension's own origin.
		if origin != "" {
			if origin != allowedOrigin {
				http.Error(w, "only the MuxShift extension may call this listener", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-MuxShift-Handoff")
			w.Header().Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS")
			w.Header().Set("Vary", "Origin")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *handoffServer) health(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "use GET", http.StatusMethodNotAllowed)
		return
	}
	status := map[string]any{"app": "muxshift"}
	if tokens := r.Header.Values("X-MuxShift-Handoff"); len(tokens) != 0 {
		status["paired"] = len(tokens) == 1 && tokens[0] != "" && h.tokenMatches(tokens[0])
	}
	writeJSON(w, http.StatusOK, status)
}

func (h *handoffServer) tokenMatches(token string) bool {
	if len(token) != len(h.secret) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(h.secret)) == 1
}

func (h *handoffServer) pair(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := readJSON(r, &body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	now := time.Now()
	code := strings.TrimSpace(body.Code)
	h.mu.Lock()
	ok := now.Before(h.expiry) && subtle.ConstantTimeCompare([]byte(code), []byte(h.code)) == 1
	if ok {
		h.expiry = now.Add(-time.Second)
		h.pairFailures = 0
	} else if h.code != "" && now.Before(h.expiry) {
		h.pairFailures++
		if h.pairFailures >= handoffPairFailureLimit {
			h.expiry = now.Add(-time.Second)
		}
	}
	h.mu.Unlock()
	if !ok {
		time.Sleep(handoffPairFailureDelay)
		http.Error(w, "that is not the pairing code this window is showing, or it has expired", http.StatusForbidden)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": h.secret, "address": "http://" + h.addr})
}

// importAddress accepts one address at a time. The answer says the address was
// accepted by the add command; it does not claim the picture plays.
func (h *handoffServer) importAddress(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	if !h.tokenMatches(r.Header.Get("X-MuxShift-Handoff")) {
		http.Error(w, "this window has not paired with that token", http.StatusForbidden)
		return
	}
	var body struct {
		URL       string `json:"url"`
		RequestID string `json:"requestId"`
	}
	if err := readJSON(r, &body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	address := strings.TrimSpace(body.URL)
	if !strings.HasPrefix(address, "http://") && !strings.HasPrefix(address, "https://") {
		http.Error(w, "a browser can only hand over an http or https address", http.StatusBadRequest)
		return
	}
	if err := mediauri.ValidateAddress(address); err != nil {
		message := "the address names no host"
		if errors.Is(err, core.ErrCredentialsInURI) {
			message = "addresses with a user name are not read"
		}
		http.Error(w, message, http.StatusBadRequest)
		return
	}
	if h.closeDone != nil {
		select {
		case <-h.closeDone:
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"accepted": false,
				"reason":   "the window closed before the address could be added",
			})
			return
		default:
		}
	}
	if len(body.RequestID) > 36 {
		http.Error(w, "the import request ID is too long", http.StatusBadRequest)
		return
	}
	entry, fresh, err := h.rememberImport(body.RequestID, address)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if fresh {
		ctx := r.Context()
		requestID := body.RequestID
		run := func() {
			select {
			case <-ctx.Done():
				entry.interrupted = true
			case <-h.closeDone:
				entry.interrupted = true
			default:
				out := h.add(address)
				entry.result = commandResult{Err: out.Err, Message: out.Message}
			}
			h.mu.Lock()
			if entry.interrupted {
				delete(h.imports, requestID)
			}
			entry.expires = time.Now().Add(handoffImportTTL)
			close(entry.done)
			h.mu.Unlock()
		}
		if h.onMain == nil {
			run()
		} else {
			h.onMain(run)
		}
	}
	select {
	case <-entry.done:
	case <-r.Context().Done():
		return
	case <-h.closeDone:
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"accepted": false,
			"reason":   "the window closed before the address could be added",
		})
		return
	}
	if entry.interrupted {
		http.Error(w, "the browser stopped waiting before the import started", http.StatusRequestTimeout)
		return
	}
	out := entry.result
	if out.Err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"accepted": false, "reason": redactSecrets(out.Err.Error())})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true, "message": out.Message})
}

// rememberImport gives concurrent retries one result. The request ID is
// optional for older clients. Keep completed results for the retry window.
func (h *handoffServer) rememberImport(id, address string) (*handoffImport, bool, error) {
	entry := &handoffImport{done: make(chan struct{})}
	if id == "" {
		return entry, true, nil
	}
	entry.addressHash = sha256.Sum256([]byte(address))
	now := time.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	for key, saved := range h.imports {
		if !saved.expires.IsZero() && !now.Before(saved.expires) {
			delete(h.imports, key)
		}
	}
	if saved := h.imports[id]; saved != nil {
		if saved.addressHash != entry.addressHash {
			return nil, false, errors.New("the import request ID already belongs to another address")
		}
		return saved, false, nil
	}
	if len(h.imports) >= handoffImportLimit {
		return nil, false, errors.New("too many recent imports; try again in a moment")
	}
	if h.imports == nil {
		h.imports = make(map[string]*handoffImport)
	}
	h.imports[id] = entry
	return entry, true, nil
}

// handoffAdd is the one path an accepted handoff takes: the same add command the
// window's own chooser uses. It runs on the draw thread like every other command.
func (a *appState) handoffAdd(address string) commandResult {
	if a.closed {
		return commandResult{Err: fmt.Errorf("the window closed before the address could be added")}
	}
	result := a.runCommand(command{Kind: commandAdd, URI: address})
	a.report(result)
	return result
}

func readJSON(r *http.Request, into any) error {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || !strings.EqualFold(mediaType, "application/json") {
		return fmt.Errorf("the body must be application/json")
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, handoffBodyLimit+1))
	if err != nil {
		return fmt.Errorf("the body could not be read: %w", err)
	}
	if len(data) > handoffBodyLimit {
		return fmt.Errorf("the body is larger than %d bytes", handoffBodyLimit)
	}
	if err := json.Unmarshal(data, into); err != nil {
		return fmt.Errorf("the body is not the JSON this endpoint expects: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := handoffRandomRead(buf); err != nil {
		return "", fmt.Errorf("no randomness for the handoff token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

func randomDigits(n int) (string, error) {
	digits := make([]byte, 0, n)
	var b [1]byte
	for len(digits) < n {
		if _, err := handoffRandomRead(b[:]); err != nil {
			return "", fmt.Errorf("no randomness for the handoff code: %w", err)
		}
		if b[0] >= 250 {
			continue
		}
		digits = append(digits, '0'+b[0]%10)
	}
	return string(digits), nil
}
