package main

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xswt442-cmd/muxshift/core/dvr"
)

func TestDVRRunnerCancelInterruptsPollAndAnchorPromptly(t *testing.T) {
	t.Run("poll and segment read", func(t *testing.T) {
		started := make(chan struct{})
		cancelled := make(chan struct{})
		var startedOnce, cancelledOnce sync.Once
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/live.m3u8":
				fmt.Fprint(w, "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\nsegment.ts\n")
			case "/segment.ts":
				startedOnce.Do(func() { close(started) })
				<-r.Context().Done()
				cancelledOnce.Do(func() { close(cancelled) })
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()

		runner, err := startDVR(server.URL+"/live.m3u8", dvr.Options{
			Dir: filepath.Join(t.TempDir(), "buffer"),
		})
		if err != nil {
			t.Fatal(err)
		}
		defer runner.Close()

		select {
		case <-started:
		case <-time.After(4 * time.Second):
			t.Fatal("the DVR poll never reached the segment read")
		}

		stopped := make(chan struct{})
		go func() {
			runner.stopRecording()
			close(stopped)
		}()
		select {
		case <-stopped:
		case <-time.After(time.Second):
			t.Fatal("stopRecording did not interrupt the in-flight segment read promptly")
		}
		select {
		case <-cancelled:
		case <-time.After(time.Second):
			t.Fatal("the segment server did not observe the cancelled connection")
		}
	})

	t.Run("anchor probe", func(t *testing.T) {
		buffer, _ := fixtureBuffer(t)
		probeStarted := make(chan struct{})
		probeStopped := make(chan struct{})
		original := probeFirstMediaTime
		t.Cleanup(func() { probeFirstMediaTime = original })
		probeFirstMediaTime = func(ctx context.Context, path string) (time.Duration, error) {
			close(probeStarted)
			<-ctx.Done()
			close(probeStopped)
			return 0, ctx.Err()
		}

		ctx, cancel := context.WithCancel(context.Background())
		runner := &dvrRunner{
			buffer: buffer,
			source: "fixture",
			ctx:    ctx,
			cancel: cancel,
			stop:   make(chan struct{}),
			done:   make(chan struct{}),
		}
		close(runner.done)
		runner.refreshAnchor()
		select {
		case <-probeStarted:
		case <-time.After(time.Second):
			t.Fatal("the anchor probe did not start")
		}

		stopped := make(chan struct{})
		go func() {
			runner.stopRecording()
			close(stopped)
		}()
		select {
		case <-stopped:
		case <-time.After(time.Second):
			t.Fatal("stopRecording did not interrupt and drain the in-flight anchor probe")
		}
		select {
		case <-probeStopped:
		default:
			t.Fatal("the anchor probe did not observe cancellation before stopRecording returned")
		}
	})
}

func TestDVRRunnerPollLogUsesPollCount(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\nmissing.ts\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	buffer, err := dvr.New(dvr.Options{Dir: filepath.Join(t.TempDir(), "buffer")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = buffer.Close() })
	runner := &dvrRunner{
		uri:    server.URL + "/live.m3u8",
		buffer: buffer,
		client: server.Client(),
		ctx:    context.Background(),
		polls:  41,
	}

	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(previous) })
	runner.pollOnce()

	if got := output.String(); !strings.Contains(got, "poll 42 added nothing") {
		t.Fatalf("poll log did not use the runner's accumulated count: %q", got)
	}
}

func TestReplayClockRejectsNonFiniteAndOutOfRangeSeconds(t *testing.T) {
	for _, test := range []struct {
		name    string
		seconds float64
		want    time.Duration
		ok      bool
	}{
		{name: "positive", seconds: 1.5, want: 1500 * time.Millisecond, ok: true},
		{name: "negative", seconds: -1.5, want: -1500 * time.Millisecond, ok: true},
		{name: "nan", seconds: math.NaN()},
		{name: "positive infinity", seconds: math.Inf(1)},
		{name: "negative infinity", seconds: math.Inf(-1)},
		{name: "too large", seconds: math.MaxFloat64},
		{name: "too small", seconds: -math.MaxFloat64},
		{name: "upper duration boundary", seconds: float64(math.MaxInt64) / float64(time.Second)},
		{name: "lower duration boundary", seconds: float64(math.MinInt64) / float64(time.Second)},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, ok := durationFromSeconds(test.seconds)
			if ok != test.ok || got != test.want {
				t.Fatalf("durationFromSeconds(%v) = %v, %v; want %v, %v", test.seconds, got, ok, test.want, test.ok)
			}
		})
	}
}

func TestLiveAndMediaClientsCloseIdleConnections(t *testing.T) {
	closed := make(chan struct{}, 4)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\nsegment.ts\n")
		case "/movie.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'})
		default:
			http.NotFound(w, r)
		}
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			closed <- struct{}{}
		}
	}
	server.Start()
	defer server.Close()

	waitClosed := func(name string) {
		t.Helper()
		select {
		case <-closed:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s left an idle HTTP connection open", name)
		}
	}

	if _, _, err := fetchPlaylist(context.Background(), server.URL+"/live.m3u8", true); err != nil {
		t.Fatalf("fetchPlaylist: %v", err)
	}
	waitClosed("live playlist read")

	if _, err := sniffAddress(context.Background(), server.URL+"/movie.mp4"); err != nil {
		t.Fatalf("sniffAddress: %v", err)
	}
	waitClosed("media address sniff")
}
