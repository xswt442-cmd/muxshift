# Builds the desktop release directory.
#
# The output is self-describing: the binary says which version and commit it was
# built from, the directory carries the same facts as text, and the third-party
# notice is generated from what the binary actually links rather than by hand.
#
# Nothing here needs a network beyond the Go modules the build already uses, and
# nothing reads a path from this working copy: -trimpath keeps the checkout out
# of the binary.
param(
    # Empty means "read VERSION at the repository root"; pass -Version only to
    # build a one-off, never for a release.
    [string]$Version = "",
    [string]$OutRoot = "dist",
    [switch]$AllowDirty
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
if ([string]::IsNullOrWhiteSpace($Version)) {
    $versionFile = Join-Path $root "VERSION"
    if (-not (Test-Path $versionFile)) {
        throw "no VERSION file at $versionFile; a release needs one"
    }
    $Version = (Get-Content $versionFile -Raw).Trim()
}
if ($Version -notmatch '^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$') {
    throw "the version '$Version' is not x.y.z; put the release version in VERSION, without a suffix"
}
$commitOutput = & git -C $root rev-parse --short HEAD
if ($LASTEXITCODE -ne 0) { throw "git rev-parse failed with exit code $LASTEXITCODE" }
$commit = $commitOutput.Trim()
$dirty = (& git -C $root status --porcelain)
if ($LASTEXITCODE -ne 0) { throw "git status failed with exit code $LASTEXITCODE" }
if ($dirty -and -not $AllowDirty) {
    throw "the working tree has changes; commit them first, or pass -AllowDirty to build a marked build"
}
$stamp = $Version
if ($dirty) {
    $stamp = "$Version+dirty"
}

$name = "muxshift-$stamp-windows-amd64"
$out = Join-Path $root (Join-Path $OutRoot $name)
New-Item -ItemType Directory -Force -Path $out | Out-Null

Push-Location (Join-Path $root "desktop")
try {
    # cgo off on purpose: with it on, the C objects carry the build directory
    # and two clones of the same commit produce different bytes. The desktop
    # client uses purego for Windows APIs, so it builds and runs without cgo.
    $previousCgo = $env:CGO_ENABLED
    $env:CGO_ENABLED = "0"
    try {
        & go build -trimpath -ldflags "-H=windowsgui -X github.com/xswt442-cmd/muxshift/desktop/internal/version.BuildVersion=$stamp -X github.com/xswt442-cmd/muxshift/desktop/internal/version.BuildCommit=$commit" -o (Join-Path $out "muxshift.exe") .
        if ($LASTEXITCODE -ne 0) { throw "go build failed" }
    }
    finally {
        $env:CGO_ENABLED = $previousCgo
    }
}
finally {
    Pop-Location
}

$exe = Join-Path $out "muxshift.exe"
$versionOut = Join-Path $out "version-check.txt"
$versionErr = Join-Path $out "version-check.err"
$versionProcess = Start-Process -FilePath $exe -ArgumentList "-version" -Wait -NoNewWindow -PassThru `
    -RedirectStandardOutput $versionOut -RedirectStandardError $versionErr
$reported = (Get-Content $versionOut -Raw -ErrorAction SilentlyContinue)
if ($null -ne $reported) { $reported = $reported.Trim() }
$versionError = (Get-Content $versionErr -Raw -ErrorAction SilentlyContinue)
Remove-Item $versionOut, $versionErr -Force -ErrorAction SilentlyContinue
if ($versionProcess.ExitCode -ne 0) {
    throw "the built binary cannot say what it is (exit $($versionProcess.ExitCode)): $versionError"
}
if ($reported -notmatch [regex]::Escape($commit)) {
    throw "the binary does not name the commit it was built from: $reported"
}

# The version block Windows prints in the file's Properties is baked into
# desktop\rsrc_windows_amd64.syso, not into the ldflags, so it can disagree with
# the build. Say so instead of shipping a file that calls itself something else.
$numeric = ($stamp -split '[+-]')[0]
$resourceVersion = (Get-Item $exe).VersionInfo.FileVersion
if ($resourceVersion -ne $numeric) {
    throw "the file's version resource says '$resourceVersion' but this build is $numeric; run scripts\winres.ps1 -Version $numeric and commit desktop\rsrc_windows_amd64.syso"
}
$sha = (Get-FileHash -Algorithm SHA256 $exe).Hash.ToLower()
$commitLine = "commit $commit"
if ($dirty) { $commitLine = "$commitLine (working tree had changes)" }
Set-Content -Path (Join-Path $out "VERSION.txt") -Encoding utf8 -Value @(
    "MuxShift $stamp",
    $commitLine,
    "built $([DateTime]::UtcNow.ToString('yyyy-MM-ddTHH:mm:ssZ'))",
    "sha256 $sha",
    $reported
)

Copy-Item (Join-Path $root "LICENSE") (Join-Path $out "LICENSE") -Force

# What a person opens after unpacking or installing keeps the program at the
# top and groups the rest: the extension the window pairs with, and the
# documents. The About page finds extension\ beside muxshift.exe.
$extension = Join-Path $root "extension"
$extensionOut = Join-Path $out "extension"
New-Item -ItemType Directory -Force -Path $extensionOut | Out-Null
foreach ($file in @("manifest.json", "background.js", "popup.html", "popup.js")) {
    Copy-Item (Join-Path $extension $file) (Join-Path $extensionOut $file) -Force
}
$icons = Join-Path $extensionOut "icons"
New-Item -ItemType Directory -Force -Path $icons | Out-Null
foreach ($file in Get-ChildItem -LiteralPath (Join-Path $extension "icons") -File -Filter "*.png") {
    Copy-Item -LiteralPath $file.FullName -Destination $icons -Force
}
# host\ is the older native-messaging program. This version of the extension
# pairs over loopback and never starts a host, so it is not shipped.
if (-not (Test-Path (Join-Path $extensionOut "manifest.json"))) {
    throw "the release has no extension\manifest.json; without it a website address could never reach the window"
}

$docs = Join-Path $out "docs"
New-Item -ItemType Directory -Force -Path $docs | Out-Null
Copy-Item (Join-Path $root "README.md") (Join-Path $docs "README.md") -Force
Copy-Item (Join-Path $root "README.en.md") (Join-Path $docs "README.en.md") -Force
$docsLogo = Join-Path $docs "logo\transparent-bg"
New-Item -ItemType Directory -Force -Path $docsLogo | Out-Null
Copy-Item -LiteralPath (Join-Path $root "logo\transparent-bg\muxshift-logo-256.png") -Destination $docsLogo -Force
$hostExe = (Get-Process -Id $PID).Path
& $hostExe -NoProfile -ExecutionPolicy Bypass -File (Join-Path $root "scripts\thirdparty.ps1") -Out (Join-Path $docs "THIRD-PARTY.md") | Out-Null
if ($LASTEXITCODE -ne 0) {
    # A release without an accurate notice is not a release: the generator
    # names the modules the binary links, and a failure there leaves the file
    # half-written.
    throw "thirdparty.ps1 failed with exit code $LASTEXITCODE, so the release has no trustworthy THIRD-PARTY.md"
}

$readme = @'
MuxShift desktop build
======================

Run muxshift.exe with an address or a local file. This is a GUI build: a normal
start opens the window without a console.

    muxshift.exe -media https://example.invalid/stream.m3u8
    muxshift.exe -media "C:\videos\sample.mp4"

The window has three pages: Stage, Diagnostics and Settings. Ctrl+1..3 jump
between them, Ctrl+S shows the selected source, Ctrl+H hears it, and Ctrl+R
retries a source that failed.

This directory
--------------
* muxshift.exe is the program.
* extension\ is the browser extension that hands one website address to the
  window. Load it unpacked: open edge://extensions or chrome://extensions, turn
  on developer mode, choose "Load unpacked" and pick this folder. Then pair once
  with the six-digit code on the Diagnostics page. It is on no extension store,
  and nothing loads it for you; Settings > About shows this folder and opens it.
* docs\ holds README.md (Chinese), README.en.md (English), this file and the
  third-party notice.
* VERSION.txt names the version, the build commit and the SHA-256 of
  muxshift.exe; LICENSE is the MIT licence.

What this build needs from the machine
--------------------------------------
* Windows 10 or 11.
* ffmpeg and ffprobe on PATH for alignment and for measuring a recording's first
  timestamp. Everything else runs without them; those two commands are reported
  as missing rather than guessed at.
* The Microsoft Edge WebView2 runtime only if the optional web control panel is
  started (not part of a normal start).
* Edge or Chrome for the extension; no other feature needs a browser.

What it does not ship
---------------------
* No media, no sample streams, and no vocal-separation weights.
* The third-party notice in docs\ lists the Go modules the binary links and the
  licences of the copies it was built from.
* README.md and README.en.md are the repository's, not a version written for the
  release.
'@
[IO.File]::WriteAllText((Join-Path $docs "RUNNING.txt"), $readme, (New-Object Text.UTF8Encoding($false)))

# The release asset is the archive, not the loose directory: the directory is
# what was built, the zip is what a user downloads.
$zip = "$out.zip"
if (Test-Path $zip) { Remove-Item $zip -Force }
Compress-Archive -Path $out -DestinationPath $zip -CompressionLevel Optimal
$zipSha = (Get-FileHash -Algorithm SHA256 $zip).Hash.ToLower()

Write-Output "built $out"
Write-Output "  $reported"
Write-Output "  sha256 $sha"
Write-Output "zip $zip"
Write-Output "  sha256 $zipSha"
