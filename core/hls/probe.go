package hls

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"sync"
	"time"

	gohlslib "github.com/bluenviron/gohlslib/v2"
	"github.com/bluenviron/gohlslib/v2/pkg/codecs"

	"github.com/xswt442-cmd/muxshift/core"
)

const maxProbeResponseSize int64 = 32 << 20

// TrackInfo describes one track a stream announced and the first sample it
// delivered.
type TrackInfo struct {
	// Index is the position of the track in the stream's track list. It stays
	// the same across Probe and Attach, so callers can map one to the other.
	Index int
	// Kind is video or audio. Tracks with no Core kind (KLV metadata) are not
	// reported.
	Kind core.MediaKind
	// Codec is the codec name, as "h264" or "mpeg4-audio".
	Codec string
	// ClockRate is the clock in ticks per second that the stream's timestamps
	// are measured in. In MPEG-TS both video and audio use 90000, so this is
	// the container timescale rather than an audio sample rate; audio sample
	// rates belong to decoding and are not reported here.
	ClockRate int
	// Name and Language come from an audio rendition.
	Name     string
	Language string
	// IsDefault reports a rendition the playlist marks as default.
	IsDefault bool

	// FirstPTS and FirstDTS are the first sample's timestamps, converted to
	// the track's own media time.
	FirstPTS time.Duration
	FirstDTS time.Duration
	// HasSample reports whether a sample arrived before the probe stopped. A
	// track without one gives no trustworthy timestamp.
	HasSample bool

	// ProgramDateTime is the wall clock the stream states for the sample,
	// available only when the playlist carries EXT-X-PROGRAM-DATE-TIME.
	ProgramDateTime    time.Time
	HasProgramDateTime bool

	// firstSeen lets the probe record a track once and ignore later samples.
	firstSeen bool
}

// Stream is what an address exposed before playback: its playlist as read and the
// tracks it carries with their first timestamps.
type Stream struct {
	// URI is the playlist address, without credentials.
	URI string
	// Playlist is the playlist description. It is empty for a multivariant
	// playlist, which Probe follows to a default variant instead.
	Playlist Info
	// Tracks are the usable tracks in stream order.
	Tracks []TrackInfo
}

// Probe reads the playlist at rawURL and the first sample of every usable
// track. It starts a gohlslib client, waits for the tracks and their first
// samples, then closes the client: no segment beyond the first is kept and
// nothing is written to disk. ctx cancels the wait and releases the client.
func Probe(ctx context.Context, rawURL string, opts Options) (Stream, error) {
	endpoint, err := checkURI(rawURL)
	if err != nil {
		return Stream{}, err
	}

	info, err := Read(ctx, endpoint.String(), opts)
	if err != nil && !errors.Is(err, ErrMasterPlaylist) {
		return Stream{}, err
	}

	state := &probeState{
		byTrack: make(map[*gohlslib.Track]*TrackInfo),
		ready:   make(chan struct{}),
	}
	responseTooLarge := make(chan struct{}, 1)

	client := &gohlslib.Client{
		URI:                       endpoint.String(),
		HTTPClient:                limitResponseBodies(opts.client(endpoint), responseTooLarge),
		StartDistance:             opts.StartDistance,
		MaxDistance:               opts.MaxDistance,
		OnDownloadPrimaryPlaylist: func(string) {},
		OnDownloadStreamPlaylist:  func(string) {},
		OnDownloadSegment:         func(string) {},
		OnDownloadPart:            func(string) {},
		OnDecodeError:             func(err error) { log.Printf("hls: decode error: %s", Redact(err.Error())) },
	}
	client.OnTracks = func(tracks []*gohlslib.Track) error {
		return state.onTracks(client, tracks)
	}
	if err := client.Start(); err != nil {
		return Stream{}, readFailureWithContext(ctx, "start hls client for "+StripAddress(endpoint.String()), err)
	}
	defer client.Close()

	settled := make(chan error, 1)
	go func() { settled <- client.Wait2() }()

	timer := time.NewTimer(opts.timeout())
	defer timer.Stop()

	select {
	case <-state.ready:
		// The HLS client reads an entire segment or part before decoding it.
		// Honor a size limit hit during startup without waiting for later polls.
		select {
		case <-responseTooLarge:
			return Stream{}, fmt.Errorf("%w: %s", ErrResponseTooLarge, StripAddress(endpoint.String()))
		default:
		}
	case <-responseTooLarge:
		return Stream{}, fmt.Errorf("%w: %s", ErrResponseTooLarge, StripAddress(endpoint.String()))
	case err := <-settled:
		return Stream{}, readFailureWithContext(ctx, "read "+StripAddress(endpoint.String()), err)
	case <-ctx.Done():
		return Stream{}, ctx.Err()
	case <-timer.C:
		return Stream{}, fmt.Errorf("%w: %s", ErrTimeout, StripAddress(endpoint.String()))
	}

	tracks, err := state.snapshot()
	if err != nil {
		return Stream{}, fmt.Errorf("read %s: %w", StripAddress(endpoint.String()), err)
	}
	stream := Stream{URI: endpoint.Redacted(), Playlist: info, Tracks: tracks}
	if len(stream.Tracks) == 0 {
		return Stream{}, fmt.Errorf("%w: %s", ErrNoTracks, StripAddress(endpoint.String()))
	}
	return stream, nil
}

// probeState collects tracks and their first samples from the client callbacks.
type probeState struct {
	mu           sync.Mutex
	infos        []*TrackInfo
	byTrack      map[*gohlslib.Track]*TrackInfo
	pending      int
	ready        chan struct{}
	closed       bool
	firstFailure error
}

// onTracks records the announced tracks and subscribes to their first samples.
// It runs on the client goroutine, so it takes the lock.
func (p *probeState) onTracks(client *gohlslib.Client, tracks []*gohlslib.Track) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	for index, track := range tracks {
		kind, codec, register := describeCodec(track.Codec)
		if register == nil {
			continue
		}
		info := &TrackInfo{
			Index:     index,
			Kind:      kind,
			Codec:     codec,
			ClockRate: track.ClockRate,
			Name:      track.Name,
			Language:  track.Language,
			IsDefault: track.IsDefault,
		}
		p.infos = append(p.infos, info)
		p.byTrack[track] = info
		p.pending++
		register(client, track, func(pts, dts int64) { p.sample(client, track, info, pts, dts) })
	}
	p.settleLocked()
	return nil
}

// sample records the first sample of a track and releases the wait once every
// announced track has one.
func (p *probeState) sample(client *gohlslib.Client, track *gohlslib.Track, info *TrackInfo, pts, dts int64) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if info.firstSeen {
		return
	}
	info.firstSeen = true
	stamp, hasStamp := client.AbsoluteTime(track)
	firstPTS, err := ticksToDuration(pts, info.ClockRate)
	if err != nil {
		if p.firstFailure == nil {
			p.firstFailure = fmt.Errorf("track %d (%s) first PTS %d at %d Hz: %w", info.Index, info.Codec, pts, info.ClockRate, err)
		}
		p.settleLocked()
		return
	}
	firstDTS, err := ticksToDuration(dts, info.ClockRate)
	if err != nil {
		if p.firstFailure == nil {
			p.firstFailure = fmt.Errorf("track %d (%s) first DTS %d at %d Hz: %w", info.Index, info.Codec, dts, info.ClockRate, err)
		}
		p.settleLocked()
		return
	}
	info.HasSample = true
	info.FirstPTS = firstPTS
	info.FirstDTS = firstDTS
	if hasStamp {
		info.ProgramDateTime = stamp
		info.HasProgramDateTime = true
	}
	p.pending--
	p.settleLocked()
}

// settleLocked closes the ready channel when nothing is left to wait for.
func (p *probeState) settleLocked() {
	if p.closed || (p.firstFailure == nil && p.pending > 0) {
		return
	}
	p.closed = true
	close(p.ready)
}

// snapshot copies the collected tracks in stream order while callbacks are
// excluded from mutating them.
func (p *probeState) snapshot() ([]TrackInfo, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.firstFailure != nil {
		return nil, p.firstFailure
	}
	out := make([]TrackInfo, 0, len(p.infos))
	for _, info := range p.infos {
		copied := *info
		copied.firstSeen = false
		out = append(out, copied)
	}
	return out, nil
}

// ticksToDuration converts a track timestamp to media time with integer
// arithmetic. Fractional nanoseconds are truncated. A track without a clock
// rate keeps its ticks as nanoseconds rather than inventing a rate.
func ticksToDuration(ticks int64, clockRate int) (time.Duration, error) {
	if clockRate <= 0 {
		return time.Duration(ticks), nil
	}
	value := new(big.Int).Mul(big.NewInt(ticks), big.NewInt(int64(time.Second)))
	value.Quo(value, big.NewInt(int64(clockRate)))
	if !value.IsInt64() {
		return 0, core.ErrTimeRange
	}
	return time.Duration(value.Int64()), nil
}

// limitBodyRoundTripper bounds every response body read by the HLS client.
type limitBodyRoundTripper struct {
	base             http.RoundTripper
	limit            int64
	responseTooLarge chan<- struct{}
}

func (t *limitBodyRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp.Body != nil {
		body := &limitedReadCloser{
			body:             resp.Body,
			remaining:        t.limit,
			responseTooLarge: t.responseTooLarge,
		}
		if resp.ContentLength > t.limit {
			_ = body.Close()
			return nil, body.reportOverflow()
		}
		resp.Body = body
	}
	return resp, nil
}

// limitResponseBodies preserves the supplied client and transport while
// wrapping response bodies with the probe's size limit.
func limitResponseBodies(client *http.Client, responseTooLarge chan<- struct{}) *http.Client {
	copied := *client
	transport := copied.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	copied.Transport = &limitBodyRoundTripper{
		base:             transport,
		limit:            maxProbeResponseSize,
		responseTooLarge: responseTooLarge,
	}
	return &copied
}

type limitedReadCloser struct {
	body             io.ReadCloser
	remaining        int64
	responseTooLarge chan<- struct{}
	overflowed       bool
	notified         bool
	closeOnce        sync.Once
	closeErr         error
}

func (r *limitedReadCloser) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.overflowed {
		return 0, ErrResponseTooLarge
	}
	if r.remaining == 0 {
		var extra [1]byte
		n, err := r.body.Read(extra[:])
		if n > 0 {
			return 0, r.reportOverflow()
		}
		return 0, err
	}
	if int64(len(p)) > r.remaining {
		p = p[:r.remaining+1]
	}
	n, err := r.body.Read(p)
	if int64(n) > r.remaining {
		n = int(r.remaining)
		r.remaining = 0
		return n, r.reportOverflow()
	}
	r.remaining -= int64(n)
	return n, err
}

func (r *limitedReadCloser) Close() error {
	r.closeOnce.Do(func() {
		r.closeErr = r.body.Close()
	})
	return r.closeErr
}

func (r *limitedReadCloser) reportOverflow() error {
	r.overflowed = true
	if r.notified || r.responseTooLarge == nil {
		return ErrResponseTooLarge
	}
	r.notified = true
	select {
	case r.responseTooLarge <- struct{}{}:
	default:
	}
	return ErrResponseTooLarge
}

// describeCodec maps a stream codec to the Core media kind, a stable name, and
// the callback that delivers its samples. A codec with no Core kind returns a
// nil callback and is skipped instead of being forced into one.
func describeCodec(codec codecs.Codec) (core.MediaKind, string, func(*gohlslib.Client, *gohlslib.Track, func(int64, int64))) {
	switch codec.(type) {
	case *codecs.H264:
		return core.MediaVideo, "h264", func(c *gohlslib.Client, t *gohlslib.Track, capture func(int64, int64)) {
			c.OnDataH26x(t, func(pts, dts int64, _ [][]byte) { capture(pts, dts) })
		}
	case *codecs.H265:
		return core.MediaVideo, "h265", func(c *gohlslib.Client, t *gohlslib.Track, capture func(int64, int64)) {
			c.OnDataH26x(t, func(pts, dts int64, _ [][]byte) { capture(pts, dts) })
		}
	case *codecs.AV1:
		return core.MediaVideo, "av1", func(c *gohlslib.Client, t *gohlslib.Track, capture func(int64, int64)) {
			c.OnDataAV1(t, func(pts int64, _ [][]byte) { capture(pts, 0) })
		}
	case *codecs.VP9:
		return core.MediaVideo, "vp9", func(c *gohlslib.Client, t *gohlslib.Track, capture func(int64, int64)) {
			c.OnDataVP9(t, func(pts int64, _ []byte) { capture(pts, 0) })
		}
	case *codecs.MPEG4Audio:
		return core.MediaAudio, "mpeg4-audio", func(c *gohlslib.Client, t *gohlslib.Track, capture func(int64, int64)) {
			c.OnDataMPEG4Audio(t, func(pts int64, _ [][]byte) { capture(pts, 0) })
		}
	case *codecs.Opus:
		return core.MediaAudio, "opus", func(c *gohlslib.Client, t *gohlslib.Track, capture func(int64, int64)) {
			c.OnDataOpus(t, func(pts int64, _ [][]byte) { capture(pts, 0) })
		}
	case *codecs.FLAC:
		return core.MediaAudio, "flac", func(c *gohlslib.Client, t *gohlslib.Track, capture func(int64, int64)) {
			c.OnDataFLAC(t, func(pts int64, _ []byte) { capture(pts, 0) })
		}
	}
	return 0, "", nil
}
