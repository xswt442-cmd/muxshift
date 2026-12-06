# Release process (maintainers)

MuxShift has one product, the Windows amd64 desktop application. Each release
publishes a portable ZIP and a per-user installer. The version, changelog and
published assets must describe the same commit; if they disagree, nothing is
published.

| Item | Value |
| --- | --- |
| Version source | `VERSION` at the repository root (`x.y.z`) and the matching section of `CHANGELOG.md` |
| Tag | annotated `vX.Y.Z` |
| Channel | GitHub Releases |
| Assets | `muxshift-<version>-windows-amd64.zip` (portable) and `muxshift-<version>-windows-amd64-setup.exe` (per-user installer) |
| Asset layout | Both forms carry the same layout: `muxshift.exe`, `LICENSE` and `VERSION.txt` at the top, the browser extension under `extension\`, and the documents under `docs\`. The release carries no sample media, ffmpeg or separation weights |

## Steps

1. **Prepare the version with the feature or fix PR.** The same commit updates
   `VERSION`, adds the bilingual `CHANGELOG.md` entry, and checks the download
   version, links, CI branch badge and dynamic release badge in `README.md` and
   `README.en.md`. When the version changes, run `scripts\winres.ps1` and commit
   the regenerated `desktop\rsrc_windows_amd64.syso`. The change is eligible for
   release only after review and merge to `main`.
2. **Tag as a separate step.** Run `tag.yml` manually with the exact version.
   The workflow only checks and creates an annotated tag. It requires `VERSION`
   to match the input, the tag to be absent, the commit to equal the current
   `main` head, and every `ci.yml` push run for that commit to be
   `completed/success`. A mismatch fails closed; it does not bump the version or
   force a tag.
3. **Publish as another separate step.** After the tag exists, run `release.yml`
   manually with the same version. It checks out the tag, checks `VERSION`, and
   requires the tagged commit to be on `main` with successful push CI. Before
   drafting, it verifies that the remote tag still points to the built commit.
   `scripts\release.ps1` builds the portable
   directory and ZIP and generates `docs\THIRD-PARTY.md` from the Go modules the
   desktop binary actually links. `scripts\verify-release.ps1` builds the same
   commit from two different clones and requires identical binary bytes, the
   correct commit identity, no build-machine path, PE icon and version
   resources, and the required extension and document files. The workflow then
   verifies the pinned Inno Setup download's SHA-256 and publisher signature
   before running `scripts\build-installer.ps1`. The installer overwrites application
   files with `ignoreversion` and removes the previous `extension\`, `docs\` and
   old top-level shortcuts before installing. `installer\muxshift.iss` refuses
   with `#error` a release directory without `extension\manifest.json`.
4. **Generate the release body.** Run
   `scripts\release-notes.ps1 -Tag vX.Y.Z -Asset <zip> -Setup <setup.exe>`.
   The text comes from `CHANGELOG.md` and the actual assets. Its title is only
   `MuxShift vX.Y.Z`, with a Chinese block first and English second. Each block
   lists file names, sizes, SHA-256 values and download links.
5. **Create the release as a draft, check it, then publish.** The draft holds
   only this version's ZIP, installer and `VERSION.txt`, and every checksum must
   match its file. Published tags are not moved and binaries are not replaced.
   A wrong description is corrected in the body only.

## Changelog rules

- `CHANGELOG.md` records completed changes that matter to users, not
  development history, plans or a roadmap.
- `[Unreleased]` accumulates entries; a release moves them into
  `[X.Y.Z] - YYYY-MM-DD` with identical meaning in Chinese and English.
- Categories are used only when they have items: **新增 / 改进 / 修复 / 安全 /
  兼容性 / 移除** and **Added / Improved / Fixed / Security / Compatibility /
  Removed**. The extractor rejects empty categories, template comments and
  `TODO`/`TBD` placeholders.
- Notes describe observable behaviour: "position settled" never becomes "frame
  presented", and an experimental capability is never described as a product
  feature.

## Local build and verification

```powershell
scripts\winres.ps1
scripts\release.ps1
scripts\verify-release.ps1
scripts\build-installer.ps1
scripts\release-notes.ps1 -Tag vX.Y.Z -Asset <zip> -Setup <setup.exe>
```

`winres.ps1` runs only when the version changes, and its output must be
committed. `release.ps1` writes
`dist\muxshift-<version>-windows-amd64\` and the matching ZIP. It refuses a dirty
tree. `-AllowDirty` permits a local build but labels it `+dirty`, which cannot
be released. The script also refuses a version block that disagrees with
`VERSION`. `verify-release.ps1` requires Git, Windows and a working Go toolchain.
`build-installer.ps1` requires Inno Setup 6.

## Failure and rollback

- **Build or verification failed:** do not publish; fix and cut a new version
  with a new tag.
- **Missing or wrong assets:** delete the draft release and the tag, fix, and
  run the process again. A published release is not rewritten.
- **Wrong description:** edit the release body only, and say it was corrected.
- **User rollback:** install the previous published version; configuration
  lives in the user's directory and is not deleted by rolling back, but an older
  build is not promised to read configuration a newer one wrote — back it up
  first.

## Security

- No personal absolute paths, LAN addresses, tokens or credentials in the
  repository or the release notes.
- Build output (`dist/`) is not committed; `VERSION.txt` carries only the
  version, commit, build time, SHA-256 and `-version` output.
- `THIRD-PARTY.md` is generated from the published binary's dependency graph
  and lists only the linked third-party Go modules with their licence texts.
  It excludes MuxShift itself and hls.js, which is not shipped in the desktop
  release. Release stops if generation fails.
- Release logs keep only the non-sensitive evidence needed to judge the release
  state.
