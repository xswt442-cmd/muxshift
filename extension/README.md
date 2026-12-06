# MuxShift bridge

A Manifest V3 extension that hands one address a page already plays over to the
MuxShift desktop window. It reads the page only after the user clicks, and it
never copies cookies, request headers, or keys.

## What it does

- The popup scans the active tab after a click and shows ordinary candidates in
  its main view. Use the radio list to select an address. Open the arrow at the
  end of an ordinary or resolved address row to see and copy its full link.
  You can focus the arrow with Tab and open it with Enter or Space. Scan notes
  are in **Scan details**.
- Pressing **Send selected address** sends
  `{url: ...}` to the window's own loopback listener, `POST http://127.0.0.1:8731/import`,
  with the window's token in `X-MuxShift-Handoff`. The desktop applies that
  request through the stage's own add command. On supported live pages,
  **Resolve and send** sends a candidate if the page's probe reaches it. If
  the probe cannot reach any candidate, the popup offers an unverified HLS
  address for you to send explicitly.
- The window runs the same add command as the stage's Sources panel, so an address
  the extension hands over lands in the same session, with the same errors, as
  one typed in by hand. The popup distinguishes scanning, pairing, sending, and
  acceptance; acceptance means the desktop accepted the import command, not
  that the media opened. Check Stage → Sources for its status and any later
  failure. If the popup did not receive confirmation in time, check there
  before retrying.
- Resolve and send use the scanned active page. If the tab switches, navigates,
  or reloads, the popup clears the old candidates and asks you to reopen it
  for a fresh scan.

There is no native messaging host. The window prints a six-digit pairing code
on the Diagnostics page; typing it in the popup once exchanges it for a token
kept in `chrome.storage.local`. A redeemed code expires immediately. Select
**New code** in Diagnostics to issue another one. Five consecutive wrong codes
expire the current pairing code until a new one is issued. The desktop stores
its token and code in memory, so closing its window ends the pairing. When the
popup opens, it sends the stored token to `/health`. A new window answers with
`paired: false`; the extension removes the stale token and asks for a new code.

The extension does not capture a tab's stream. A capture produces a live
`MediaStream` that only the browser can decode, and the desktop takes playable
addresses and files; the popup says so instead of pretending.

## Limits that are part of the design

- Page-owned `blob:` media is reported in **Scan details**. The extension
  rejects `mediasource:` and other schemes outside HTTP and HTTPS.
- An address with credentials in it is refused by the window, and the log keeps
  only the scheme, host, and path of an imported address, because a signed
  address carries its credential in the query.
- The listener only accepts its own `Host`, an empty `Origin` or the pinned
  origin `chrome-extension://agacmebmmcbkclbblmekgdkfcehehccl`, and a JSON body
  up to 8 KiB (8,192 bytes). None of that is authentication against another
  process on this machine; the token is what keeps such a process from importing
  anything the user did not choose.
- A cross-origin address is played by the window under that origin's normal
  rules. When the origin does not allow reading its segments, playback fails and
  the window reports why; the extension does not proxy around it.
- Protected media is not touched: no DRM keys, no decryption, no header replay.
- Permissions are `activeTab`, `scripting`, and `storage`, plus
  `host_permissions` for `http://127.0.0.1:8731/*` only. The extension cannot
  read the active tab until the user opens its popup. Pairing, health checks,
  and import requests go to the fixed loopback origin. On supported sites,
  live resolution runs in the page and mirror checks omit credentials.
- The live-page resolver runs in the page's `MAIN` world. The service worker
  rechecks every returned address before automatic sending: it must be HTTP(S),
  contain no user name or password, use a host other than `localhost` or a
  numeric IP literal, and end in `.m3u8`. A result that fails these checks
  remains an unverified candidate and is sent only after the user selects it.

## Extension ID

`manifest.json` carries a `key`, so the ID is fixed whatever directory the
extension is loaded from: `agacmebmmcbkclbblmekgdkfcehehccl`. This version does
not use a native host, so nothing else depends on that ID; it is kept so a
profile that already trusts the extension keeps the same identity.

## Pairing, once per window

1. Start the desktop window. Its Diagnostics page shows
   `127.0.0.1:8731 · pairing code 123456 (expires in 2m)`.
2. Load the extension unpacked (below), open its popup and type that code.
3. Select an address in the popup's main view and press **Send selected
   address**. On supported live pages, **Resolve and send** can send a
   reachable candidate in one step.

If the window is closed, the extension reports that the window is not
answering. A restarted window fails the stored-token health check, so the
extension clears the old pairing and asks for a new code.

## Loading the extension

In a release the extension sits in an `extension\` folder beside `muxshift.exe`.
Open Settings → About in the desktop window and press **Open the folder** under
"Browser extension" to reach it, or open that folder by hand after unpacking the
ZIP.

In Edge or Chrome, open `edge://extensions` or `chrome://extensions`, enable
developer mode, and select **Load unpacked** to choose the extension folder.

## Source layout

- `manifest.json`, `background.js`, `popup.html`, `popup.js`: the extension.
- `icons/`: the toolbar icons.
- `host/main.go`: the older native-messaging host. This version of the extension
  does not use it and does not request `nativeMessaging`; it is kept in the tree
  for the web session's bridge-file path and can be deleted when that path stops
  using it.
