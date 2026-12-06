// Command web serves the MuxShift web client and the session it reads.
//
// The client is a static page in this directory; this program serves it, the
// test media it plays, and a small JSON view of one Core session. Everything is
// bound to the loopback interface, and every request to the session or to the
// media has to carry the token printed at startup, so a page from somewhere else
// cannot drive this process.
package main

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/xswt442-cmd/muxshift/core"
	"github.com/xswt442-cmd/muxshift/internal/filelock"
)

//go:embed index.html app.js styles.css tokens.css icon.svg icon.png vendor
var assets embed.FS

// mediaTypes maps the file endings the client plays to the type the browser
// needs; Go's default table knows neither of them on Windows.
var mediaTypes = map[string]string{
	".m3u8": "application/vnd.apple.mpegurl",
	".ts":   "video/mp2t",
	".m4s":  "video/iso.segment",
	".mp4":  "video/mp4",
}

const expectedScheme = "http"

// source is one media address the page can show, together with the Core tracks
// that were registered for it.
type source struct {
	ID    core.SourceID
	URI   string
	Video core.TrackID
	Audio core.TrackID
}

// sessionState is the piece of one Core session this client can see and change.
// The player objects live in the browser; the session only decides which source
// is shown, which one is heard, and at what level.
type sessionState struct {
	mu      sync.Mutex
	session *core.Session
	scene   core.SceneID
	sources []source
}

func newSessionState(uris []string) (*sessionState, error) {
	session := core.NewSession("web")
	scene, err := session.AddScene("main")
	if err != nil {
		return nil, err
	}
	if _, err := session.AddOutput(core.OutputWebPage, scene.ID); err != nil {
		return nil, err
	}
	state := &sessionState{session: session, scene: scene.ID}
	for _, uri := range uris {
		src, err := session.AddSource(uri)
		if err != nil {
			return nil, err
		}
		video, err := session.AddTrack(src.ID, core.MediaVideo, "video (the player does not enumerate tracks)")
		if err != nil {
			return nil, err
		}
		audio, err := session.AddTrack(src.ID, core.MediaAudio, "audio (the player does not enumerate tracks)")
		if err != nil {
			return nil, err
		}
		state.sources = append(state.sources, source{ID: src.ID, URI: uri, Video: video.ID, Audio: audio.ID})
	}
	if len(state.sources) > 0 {
		if _, err := session.SetSceneVideo(scene.ID, state.sources[0].Video); err != nil {
			return nil, err
		}
		if _, err := session.SetSceneAudio(scene.ID, state.sources[0].Audio, 1, false); err != nil {
			return nil, err
		}
	}
	return state, nil
}

// view is what the page receives: the session's sources and the scene it
// currently presents.
type view struct {
	Session string    `json:"session"`
	Scene   string    `json:"scene"`
	Video   string    `json:"videoSource"`
	Sources []srcView `json:"sources"`
}

type srcView struct {
	ID     string  `json:"id"`
	URI    string  `json:"uri"`
	URL    string  `json:"url"`
	Video  string  `json:"video"`
	Audio  string  `json:"audio"`
	Shown  bool    `json:"shown"`
	Volume float64 `json:"volume"`
	Muted  bool    `json:"muted"`
}

func (s *sessionState) snapshot() (view, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

// snapshotLocked builds the view of the session; the caller holds the lock.
func (s *sessionState) snapshotLocked() (view, error) {
	current, err := s.session.Scene(s.scene)
	if err != nil {
		return view{}, err
	}
	shown := map[core.TrackID]bool{}
	for _, track := range current.Video {
		shown[track] = true
	}
	levels := map[core.TrackID]core.AudioLevel{}
	for _, level := range current.Audio {
		levels[level.Track] = level
	}
	out := view{Session: string(s.session.Name()), Scene: string(current.ID)}
	for _, src := range s.sources {
		entry := srcView{ID: string(src.ID), URI: src.URI, URL: sourceURL(src.URI), Video: string(src.Video), Audio: string(src.Audio)}
		entry.Shown = shown[src.Video]
		if level, ok := levels[src.Audio]; ok {
			entry.Volume = level.Volume
			entry.Muted = level.Muted
		} else {
			entry.Muted = true
		}
		if entry.Shown {
			out.Video = entry.ID
		}
		out.Sources = append(out.Sources, entry)
	}
	return out, nil
}

// changeScene applies one client request: which source is shown, which one is
// heard, and at what level. Sources that are not named are muted, which is the
// same rule the desktop client applies.
type changeScene struct {
	Video  string  `json:"video"`
	Audio  string  `json:"audio"`
	Volume float64 `json:"volume"`
	Muted  bool    `json:"muted"`
}

func (s *sessionState) change(request changeScene) (view, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if request.Volume < 0 || request.Volume > 1 {
		return view{}, fmt.Errorf("%w: volume %v is outside 0..1", core.ErrInvalid, request.Volume)
	}
	var video, audio *source
	for i := range s.sources {
		if string(s.sources[i].ID) == request.Video {
			video = &s.sources[i]
		}
		if string(s.sources[i].ID) == request.Audio {
			audio = &s.sources[i]
		}
	}
	if video == nil || audio == nil {
		return view{}, fmt.Errorf("unknown source in the request")
	}
	// The whole request is applied or none of it: a scene that half-changed
	// because the last audio track was invalid would be worse than a refusal.
	previous, err := s.session.Scene(s.scene)
	if err != nil {
		return view{}, err
	}
	if err := s.applySceneLocked(video.Video, audio.Audio, request.Volume, request.Muted); err != nil {
		s.restoreSceneLocked(previous)
		return view{}, err
	}
	return s.snapshotLocked()
}

func (s *sessionState) applySceneLocked(video, audio core.TrackID, volume float64, muted bool) error {
	if _, err := s.session.SetSceneVideo(s.scene, video); err != nil {
		return err
	}
	current, err := s.session.Scene(s.scene)
	if err != nil {
		return err
	}
	for _, level := range current.Audio {
		if level.Track != audio {
			if _, err := s.session.RemoveSceneAudio(s.scene, level.Track); err != nil {
				return err
			}
		}
	}
	_, err = s.session.SetSceneAudio(s.scene, audio, volume, muted)
	return err
}

// restoreSceneLocked puts back the scene that was in force before a failed
// change, so a rejected request leaves no partial state behind.
func (s *sessionState) restoreSceneLocked(previous core.Scene) {
	if _, err := s.session.SetSceneVideo(s.scene, previous.Video...); err != nil {
		log.Printf("web: restore video: %v", err)
	}
	current, err := s.session.Scene(s.scene)
	if err != nil {
		log.Printf("web: restore scene: %v", err)
		return
	}
	for _, level := range current.Audio {
		if _, err := s.session.RemoveSceneAudio(s.scene, level.Track); err != nil {
			log.Printf("web: restore audio removal: %v", err)
		}
	}
	for _, level := range previous.Audio {
		if _, err := s.session.SetSceneAudio(s.scene, level.Track, level.Volume, level.Muted); err != nil {
			log.Printf("web: restore audio: %v", err)
		}
	}
}

// add registers one more media address in the session. The browser extension
// uses this through the local bridge, so it takes the same shape as the sources
// started from the command line: one video and one audio track, because the
// player does not enumerate the tracks of an address it has not opened yet.
func (s *sessionState) add(uri string) (srcView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	uri = strings.TrimSpace(uri)
	if err := checkImportAddress(uri); err != nil {
		return srcView{}, err
	}
	existing, err := s.snapshotLocked()
	if err != nil {
		return srcView{}, err
	}
	for _, candidate := range existing.Sources {
		if candidate.URI == uri {
			return srcView{}, fmt.Errorf("source %s is already in the session", candidate.ID)
		}
	}
	src, err := s.session.AddSource(uri)
	if err != nil {
		return srcView{}, err
	}
	video, err := s.session.AddTrack(src.ID, core.MediaVideo, "video (the player does not enumerate tracks)")
	if err != nil {
		return srcView{}, err
	}
	audio, err := s.session.AddTrack(src.ID, core.MediaAudio, "audio (the player does not enumerate tracks)")
	if err != nil {
		return srcView{}, err
	}
	s.sources = append(s.sources, source{ID: src.ID, URI: uri, Video: video.ID, Audio: audio.ID})
	if len(existing.Sources) == 0 {
		if _, err := s.session.SetSceneVideo(s.scene, video.ID); err != nil {
			return srcView{}, err
		}
		if _, err := s.session.SetSceneAudio(s.scene, audio.ID, 1, false); err != nil {
			return srcView{}, err
		}
	}
	snapshot, err := s.snapshotLocked()
	if err != nil {
		return srcView{}, err
	}
	for _, candidate := range snapshot.Sources {
		if candidate.URI == uri {
			return candidate, nil
		}
	}
	return srcView{}, fmt.Errorf("source %s was added but not reported", src.ID)
}

// checkImportAddress keeps the bridge from turning this process into a fetcher
// for anything it should not read: only plain http(s) addresses, never one that
// carries credentials.
func checkImportAddress(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("%w: %v", core.ErrInvalid, err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("%w: only http and https addresses can be imported", core.ErrInvalid)
	}
	if parsed.Hostname() == "" {
		return fmt.Errorf("%w: the address has no host", core.ErrInvalid)
	}
	if parsed.User != nil {
		return fmt.Errorf("%w: the address carries credentials", core.ErrCredentialsInURI)
	}
	return nil
}

// importSource is what the local bridge asks the server to add.
type importSource struct {
	URL string `json:"url"`
}

// bridgeFile is the small file the server leaves for the native host: where it
// is listening and which token it expects. It stays inside the user's profile
// directory, so another user cannot read it.
type bridgeFile struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

// Server owns the HTTP listener and the bridge file published for it.
type Server struct {
	httpServer *http.Server
	bridgePath string
	bridge     bridgeFile
	closeOnce  sync.Once
	closeErr   error
}

func newServer(handler http.Handler) *Server {
	return &Server{
		httpServer: &http.Server{
			Handler:           handler,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       60 * time.Second,
		},
	}
}

func (s *Server) publishBridge(path string, bridge bridgeFile) error {
	if err := writeBridgeFile(path, bridge); err != nil {
		return err
	}
	s.bridgePath, s.bridge = path, bridge
	return nil
}

func (s *Server) Serve(listener net.Listener) error {
	return s.httpServer.Serve(listener)
}

// Close stops the listener and removes the bridge file this process published.
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		serverErr := s.httpServer.Close()
		if errors.Is(serverErr, http.ErrServerClosed) {
			serverErr = nil
		}
		var bridgeErr error
		if s.bridgePath != "" {
			bridgeErr = removeBridgeFile(s.bridgePath, s.bridge)
		}
		s.closeErr = errors.Join(serverErr, bridgeErr)
	})
	return s.closeErr
}

// sourceURL is the address the page plays. An address this server owns stays a
// path on this server; an address imported from a page is already absolute and
// is handed over untouched, because prefixing it would produce a nonsense URL
// such as /media/http://host/...
func sourceURL(uri string) string {
	return uri
}

// newHandler builds the loopback-only HTTP surface shared by main and tests.
func newHandler(pages fs.FS, state *sessionState, mediaRoot *os.Root, pageToken, bridgeToken string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.FileServer(http.FS(pages)).ServeHTTP(w, r)
	})
	mux.HandleFunc("/api/session", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(r, pageToken) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		snapshot, err := state.snapshot()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, snapshot)
	})
	mux.HandleFunc("/api/scene", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(r, pageToken) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if !guardMutation(w, r, bridgeToken) {
			return
		}
		var request changeScene
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&request); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		snapshot, err := state.change(request)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, snapshot)
	})
	mux.HandleFunc("/api/import", func(w http.ResponseWriter, r *http.Request) {
		if !authorizedBridge(r, bridgeToken) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if !guardMutation(w, r, bridgeToken) {
			return
		}
		var request importSource
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&request); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		added, err := state.add(request.URL)
		if err != nil {
			log.Printf("web: import %q refused: %v", redactAddress(request.URL), err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		log.Printf("web: imported %q as %s", redactAddress(added.URI), added.ID)
		writeJSON(w, added)
	})
	mux.HandleFunc("/media/", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(r, pageToken) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil {
			log.Printf("web: clear media write deadline: %v", err)
		}
		serveMedia(w, r, mediaRoot)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !loopbackHost(r.Host) {
			http.Error(w, "unexpected host", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// writeBridgeFile replaces bridge.json through a temporary file in the same
// directory, so a reader sees either the old complete file or the new one.
func writeBridgeFile(path string, bridge bridgeFile) error {
	encoded, err := json.MarshalIndent(bridge, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".bridge-*.json")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if _, err := temp.Write(append(encoded, '\n')); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return withBridgeLock(path, func() error {
		var renameErr error
		for attempt := 0; attempt < 10; attempt++ {
			renameErr = os.Rename(tempPath, path)
			if !errors.Is(renameErr, fs.ErrPermission) {
				return renameErr
			}
			time.Sleep(50 * time.Millisecond)
		}
		return renameErr
	})
}

func removeBridgeFile(path string, owner bridgeFile) error {
	return withBridgeLock(path, func() error {
		file, err := os.Open(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		var current bridgeFile
		readErr := json.NewDecoder(io.LimitReader(file, 4096)).Decode(&current)
		if err := errors.Join(readErr, file.Close()); err != nil {
			return err
		}
		if current != owner {
			return nil
		}
		err = os.Remove(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	})
}

// Both publication and the ownership check use the same cross-process lock.
func withBridgeLock(path string, update func() error) error {
	var err error
	for attempt := 0; attempt < 20; attempt++ {
		var lock *filelock.Lock
		lock, err = filelock.Acquire(path+".lock", true)
		if err == nil {
			return errors.Join(update(), lock.Close())
		}
		if !errors.Is(err, filelock.ErrLocked) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("lock bridge file: %w", err)
}

func main() {
	mediaRoot := flag.String("media-root", "", "directory the demo media is read from")
	addr := flag.String("addr", "127.0.0.1:0", "address to listen on")
	token := flag.String("token", "", "token to require; a random one is generated when empty")
	tokenFile := flag.String("token-file", "", "write the listening address and token to this file for the local bridge; defaults to a file under LOCALAPPDATA")
	var media multiFlag
	flag.Var(&media, "media", "path under -media-root to offer as one source; may be repeated")
	flag.Parse()
	if *mediaRoot == "" || len(media) == 0 {
		log.Fatal("muxshift-web: -media-root and at least one -media are required")
	}
	if err := checkListenAddress(*addr); err != nil {
		log.Fatalf("muxshift-web: %v", err)
	}
	root, err := filepath.Abs(*mediaRoot)
	if err != nil {
		log.Fatalf("muxshift-web: %v", err)
	}
	if _, err := os.Stat(root); err != nil {
		log.Fatalf("muxshift-web: %v", err)
	}
	// A root handle is what keeps /media/ inside the directory even when a
	// symlink or a junction inside it points somewhere else; a string prefix
	// check cannot see that.
	mediaRootHandle, err := os.OpenRoot(root)
	if err != nil {
		log.Fatalf("muxshift-web: %v", err)
	}
	defer mediaRootHandle.Close()
	state, err := newSessionState(media)
	if err != nil {
		log.Fatalf("muxshift-web: %v", err)
	}
	tokenValue := *token
	if tokenValue == "" {
		buffer := make([]byte, 16)
		if _, err := rand.Read(buffer); err != nil {
			log.Fatalf("muxshift-web: %v", err)
		}
		tokenValue = hex.EncodeToString(buffer)
	}
	// The bridge token is separate from the page token: it only ever lives in
	// the file the native host reads, it is never handed to a page, and the
	// import endpoint accepts it only as a request header, so a page cannot
	// import by reusing its token.
	bridgeBuffer := make([]byte, 24)
	if _, err := rand.Read(bridgeBuffer); err != nil {
		log.Fatalf("muxshift-web: %v", err)
	}
	bridgeToken := hex.EncodeToString(bridgeBuffer)

	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatalf("muxshift-web: %v", err)
	}
	pages, err := fs.Sub(assets, ".")
	if err != nil {
		log.Fatalf("muxshift-web: %v", err)
	}
	handler := newHandler(pages, state, mediaRootHandle, tokenValue, bridgeToken)
	// The native host looks for this file under LOCALAPPDATA by default, so the
	// browser extension can reach the running session without the user copying
	// an address or a token.
	bridgePath := *tokenFile
	if bridgePath == "" {
		if base := os.Getenv("LOCALAPPDATA"); base != "" {
			bridgePath = filepath.Join(base, "MuxShift", "bridge.json")
		}
	}
	webServer := newServer(handler)
	if bridgePath != "" {
		bridge := bridgeFile{URL: "http://" + listener.Addr().String(), Token: bridgeToken}
		if err := webServer.publishBridge(bridgePath, bridge); err != nil {
			log.Fatalf("muxshift-web: %v", err)
		}
		log.Printf("web: bridge file written to %s", bridgePath)
	}
	defer func() {
		if err := webServer.Close(); err != nil {
			log.Printf("web: close: %v", err)
		}
	}()
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupts)
	go func() {
		<-interrupts
		if err := webServer.Close(); err != nil {
			log.Printf("web: close after interrupt: %v", err)
		}
	}()
	log.Printf("web: listening on http://%s/?token=%s", listener.Addr().String(), tokenValue)
	if err := webServer.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Printf("muxshift-web: %v", err)
	}
}

// authorized compares the request token without leaking its length or content
// through timing. The bootstrap address and native media elements use the query
// parameter; page fetches and hls.js use the header. Cookies are not credentials.
func authorized(r *http.Request, token string) bool {
	got := r.URL.Query().Get("token")
	if got == "" {
		got = r.Header.Get("X-MuxShift-Token")
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1
}

// authorizedBridge checks the credential the native host sends. It is a header
// on purpose: the bridge token is never put in a URL, so it cannot appear in a
// log line or the address bar, and a page cannot reach this endpoint with the
// cookie it holds.
func authorizedBridge(r *http.Request, token string) bool {
	got := r.Header.Get("X-MuxShift-Bridge")
	return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1
}

// redactAddress keeps a media address out of the log in anything but its
// scheme, host, and path: a signed address carries its credential in the query,
// so logging the whole URL would leak it.
func redactAddress(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" {
		return "(unparsable address)"
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	return parsed.String()
}

// guardMutation rejects a state change that did not come from this page. The
// native host carries the private bridge token and sends no Origin. Every other
// caller must send a JSON body and an Origin for the scheme and host we serve.
func guardMutation(w http.ResponseWriter, r *http.Request, bridgeToken string) bool {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		http.Error(w, "a JSON body is required", http.StatusUnsupportedMediaType)
		return false
	}
	if authorizedBridge(r, bridgeToken) {
		return true
	}
	origin := r.Header.Get("Origin")
	parsed, err := url.Parse(origin)
	if origin == "" || err != nil || parsed.Scheme != expectedScheme || !strings.EqualFold(parsed.Host, r.Host) {
		http.Error(w, "the request does not come from this page", http.StatusForbidden)
		return false
	}
	return true
}

// checkListenAddress keeps -addr from turning the loopback default into an
// accidental network listener.
func checkListenAddress(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid address %q: %v", addr, err)
	}
	if host == "" || !loopbackHost(host) {
		return fmt.Errorf("address %q is not a loopback address; the session must stay local", addr)
	}
	return nil
}

// loopbackHost reports whether a host string names this machine.
func loopbackHost(host string) bool {
	name := strings.Trim(host, "[]")
	if split, _, err := net.SplitHostPort(host); err == nil {
		name = split
	}
	if strings.EqualFold(name, "localhost") {
		return true
	}
	ip := net.ParseIP(name)
	return ip != nil && ip.IsLoopback()
}

// serveMedia serves one file under the media root. The root handle refuses any
// name that leaves the directory, including one that only leaves it through a
// symbolic link or a junction inside the tree.
func serveMedia(w http.ResponseWriter, r *http.Request, root *os.Root) {
	name := strings.TrimPrefix(r.URL.Path, "/media/")
	cleaned := filepath.Clean(filepath.FromSlash(name))
	if cleaned == "." || strings.HasPrefix(cleaned, "..") || filepath.IsAbs(cleaned) {
		http.NotFound(w, r)
		return
	}
	kind, ok := mediaTypes[strings.ToLower(filepath.Ext(cleaned))]
	if !ok {
		http.NotFound(w, r)
		return
	}
	file, err := root.Open(cleaned)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", info.ModTime(), file)
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		log.Printf("web: encode: %v", err)
	}
}

// multiFlag collects one address per -media flag.
type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }

func (m *multiFlag) Set(value string) error {
	*m = append(*m, value)
	return nil
}
