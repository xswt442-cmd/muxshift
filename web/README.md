# Web client

This directory holds a minimal web client and the loopback-only Go service that
serves it. It is one Go package, `main`, plus static files, so the whole client
builds with the rest of the module:

```sh
go run ./web -media-root <directory> -media /media/<playlist or file> [-media ...]
```

The service prints `http://127.0.0.1:<port>/?token=<token>` and offers:

- `GET /api/session` — the Core session the page reads: sources, their tracks,
  and the scene that currently decides the picture and the heard sound.
- `POST /api/scene` — `{"video": "<source>", "audio": "<source>", "volume": 1,
  "muted": false}`; it applies the change through `Session.SetSceneVideo` and
  `Session.SetSceneAudio` and returns the new scene.
- `POST /api/import` — `{"url": "<http(s) address>"}`; the native bridge uses
  the private `X-MuxShift-Bridge` token and the session add command to register
  one more source. Using the legacy host in `extension/host/` requires a separate
  build and browser registration.
- `/media/...` — the addresses given with `-media`, read from `-media-root` and
  refused outside it.

The static page at `/` is available only on the loopback listener. The page
bootstrap carries the token once as `?token=`, removes it from the address bar,
and stores it for that browser tab in same-origin `sessionStorage`, so a reload
keeps the page authorized. `/api/session`, `/api/scene`, and `/media/*` accept
that token as `X-MuxShift-Token` or as the bootstrap query parameter. The page
uses the header for API and hls.js requests and appends the query parameter to
same-origin MP4 addresses. Closing the tab clears the stored credential. After
the server generates a new token, open the newly printed URL to replace the
stored one.

`/api/scene` also requires a JSON body and an `Origin` matching the request's
scheme and host. `/api/import`
instead requires `X-MuxShift-Bridge`, accepts only plain HTTP(S) addresses
without credentials, and is the private native-host path. Every request must
name a loopback `Host`, and `-addr` is refused at startup unless it is a
loopback address.

`/media/` serves only `.m3u8`, `.ts`, `.m4s`, and `.mp4` files. Each response
sets an explicit `Content-Type`, `X-Content-Type-Options: nosniff`, and
`Cache-Control: no-store`; other extensions return 404. The media path is opened
through `os.OpenRoot`, so `..`, a symbolic link, or a junction cannot escape
`-media-root`. A scene change is applied in full or rejected in full, and a
rejected volume leaves the previous scene in place.

Playback uses [hls.js](https://github.com/video-dev/hls.js) (Apache-2.0, light
build 1.7.4, vendored in `vendor/`) on top of Media Source Extensions. Local HLS
requires MSE because native media requests cannot attach the page token to
playlist variants, segments, maps, or keys, and those relative requests do not
inherit the bootstrap query parameter. Remote HLS can use the browser's native
support when hls.js is unavailable. MP4 files go straight into a media element.
The exact source, size, and SHA-256 of the vendored build are recorded in
`vendor/README.md`. Browsers require a click before sound, so all sources start
muted and the first click unmutes the source the session says is heard.

The page keeps the stage and the session side by side:

- the stage holds the picture of the source the scene selects, with a transport
  that plays, pauses, steps ten seconds, scrubs inside the buffered range, and
  shows the buffer on the progress bar;
- each source is a card with a live thumbnail, a state dot, `PICTURE`/`SOUND`
  badges, and Show, Hear, Peek, and Retry buttons;
- `peek` floats another source over the stage as a small window that can be
  dragged and made more or less transparent; it moves the video element, so the
  player keeps running, and it changes nothing in the session;
- the scene slots under the cards name the picture and the sound the Go session
  currently holds;
- an events list records what the page did, and the keyboard drives the same
  transport (`space`, `←`/`→`, `M`, `P`, `1`–`9`).

What this client does not do, and does not pretend to do:

- it does not align two live sources on a shared timeline;
- it does not buffer or replay history;
- it cannot seek beyond what the browser has buffered, and a live playlist
  starts at the live edge;
- it reports playback errors that hls.js or the media element surface, and
  nothing more.

The static files and their limits are described in the top-level README and the
architecture document.
