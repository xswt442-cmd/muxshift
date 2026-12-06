# Verification index

This page lists the checks in the repository, what each check covers, and what it
cannot establish. It records current entry points and coverage limits, not the
result of a particular run.

MuxShift has two Go modules. The desktop module is separate, so a command run at
the repository root does not reach the client.

## 1. Go module checks

Run these checks at the repository root:

```sh
go vet ./...
go build ./...
go test ./...
go test -race ./...
```

Run these checks inside `desktop/`:

```sh
go vet ./...
go build .
go test ./...
go test -race ./...
go vet -tags e2e ./...
go build -tags e2e .
go vet -tags scenarios ./...
go build -tags scenarios .
go test -tags scenarios ./...
```

| Scope | What it covers |
| --- | --- |
| Root module | Session and event timeline contracts, HLS metadata reads and address guards, the bounded replay buffer, recording cuts and leases, replay seek plans, alignment primitives, file locks, network dialing policy, the Web session service, the Native Messaging host, and design-token generation |
| Desktop default build | Session recovery, stage membership, settings, player lifecycle, replay switching and confirmation, transport, layouts, localization, Windows helpers, and the absence of scenario code from the shipped build |
| Desktop `e2e` build | Compilation of the automation hook used by end-to-end interaction checks |
| Desktop `scenarios` build | Compilation and unit tests selected by the scenario tag. The same tag enables the scripted runners and WebView proof of concept. |
| Race detector | Concurrent Go execution in the covered package tests. CI runs this command on Ubuntu. It does not turn the real-window scenarios below into race tests. |

The default desktop build does not register `-scenario`, `-scenario-decoder`,
or the other scenario flags. Those flags exist only in a build made with
`-tags scenarios`.

## 2. Client and tool checks

Run the JavaScript and Python checks from the repository root:

```sh
node --check web/app.js
node --check extension/background.js
node --check extension/popup.js
node --test web/app_test.mjs
node --test extension/tests/security.test.mjs
python -m unittest discover -s tools/align -p "test_*.py" -v
python -m unittest discover -s tools/separate -p "test_*.py" -v
```

The Node suites use built-in `node:test` and `node:assert` and need no
`package.json` or `node_modules`. They cover Web state polling and retry limits,
extension address classification, and detection of a desktop restart through
the pairing health response.

The Python suites synthesize their own WAV and fingerprint inputs and need
NumPy, and the `tools/separate` suite also needs `onnxruntime`. They do not
need the separation model or ONNX weights. They cover the alignment scripts'
offset and invalid-input behavior, frame-hash lag handling, the separation
chunk-shape contract, and the comparison tool's WAV checks.

The shared design tokens are generated from `design/tokens.json`. Check that the
generated Web and desktop files match the source:

```sh
go run ./tools/designtokens --check
```

## 3. Build and release checks

The default desktop build is the release build:

```powershell
Push-Location desktop
go build .
Pop-Location
```

The full release path builds the portable directory and ZIP, checks the binary
and package layout, and builds the per-user installer:

```powershell
scripts\release.ps1
scripts\verify-release.ps1
scripts\build-installer.ps1
```

`verify-release.ps1` clones the selected revision into two different
directories, builds both, and checks deterministic bytes, commit identity,
build-path leakage, PE icon and version resources, and the required extension
and document files. It needs Git, Windows and a working Go toolchain.
`build-installer.ps1` needs Inno Setup 6. The operational sequence and failure
rules are in [RELEASE.en.md](RELEASE.en.md).

## 4. Real-window scenarios

Build a scenario binary and run one scripted check:

```powershell
Push-Location desktop
go build -tags scenarios -o <scenario-binary>.exe .
.\<scenario-binary>.exe -scenario <name> -dir <output> -media <file-or-url>
Pop-Location
```

The scenario needs a visible window. A minimised or hidden window does not
advance players, so screenshots and readiness readings from it are invalid.
Some checks also need a local media server, sample stream, or ffmpeg and ffprobe.
The scenario build lists its available names in `-help`.

| Group | What the scenarios inspect |
| --- | --- |
| Playback lifecycle | Opening and reopening sources, handover failure, rapid reloads, source replacement, retries, and shutdown |
| Scene, audio, and alignment | Picture and sound routing, listening controls, manual alignment, probe reports, and read-only timeline output |
| Replay and buffering | Segment retention, gaps, leases, recording cuts, replay switch transactions, seek confirmation and rollback, and overlapping transactions |
| Interface and recovery | Navigation, layout thresholds, scaling behavior, settings and session recovery, diagnostics, cancellations, and page visibility |

Scenario logs and screenshots are local evidence. They are not bundled into the
release and are not a substitute for the package checks above.

## 5. Manual checks

| Check | Why automated coverage is incomplete |
| --- | --- |
| Browser extension in a physical browser | Automated tests can inspect address checks and controlled responses. A real toolbar click requires a person to grant active-tab access, and live sites must be checked against their current behavior. |
| Display scaling and multiple monitors | A scenario can simulate layout consequences with zoom. It cannot reproduce every host DPI transition or monitor arrangement. |
| Audio output | Level readings show signal, not what a listener hears on a particular output device. |
| Long-running sessions | The scripted scenarios run for minutes. Drift and resource growth over hours remain unmeasured. |
| Real-world video alignment | The automated alignment suite uses synthetic inputs. Accuracy on real match footage still needs a covered fixture. |
| Separation quality | The repository does not ship ONNX weights, so tests cover shapes and invalid inputs rather than model output quality. |
| Audio continuity across replay | A position or mute-state assertion does not establish continuous audible output through a switch. |

## 6. Coverage limits

- CI does not run the real-window scenarios because its runners do not provide the visible window, media inputs, and interactive desktop used by those checks.
- Windows is the only platform with scripted real-window evidence. Other platforms are covered by package tests unless a client-specific check says otherwise.
- Package tests and syntax checks do not prove that HLS media decodes, that a frame is on screen, or that an imported source becomes playable.
- No script covers opening another source while one source is being switched.
- A replay seek can prove an authorised plan and a reported settled position. It cannot prove that the requested frame is visible.
- Tests for isolation, credentials, redirects, and origin checks reduce known risks. They do not audit every third-party browser, codec, or operating-system behavior.
