# Windows installer

`muxshift.iss` is the per-user Inno Setup script. It installs the files from an
already built release directory under `%LocalAppData%\Programs\MuxShift`,
creates Start Menu shortcuts and an optional desktop shortcut, and registers an
uninstall entry. The release directory carries the browser extension under
`extension\` and the documents under `docs\`, so an installed copy has the same
layout as the portable ZIP.

The script refuses to compile (`#error`) when the release directory has no
`extension\manifest.json`, so a setup cannot be built from a release that
forgot to package the extension the desktop window pairs with.

Build the release first, then the setup:

```powershell
scripts\release.ps1
scripts\build-installer.ps1
```

`build-installer.ps1` needs Inno Setup 6 (`ISCC.exe`); pass `-Iscc` when it is
not in one of the standard install directories. The output is
`dist\muxshift-<version>-windows-amd64-setup.exe`.

The setup contains only the release directory it is given and downloads no
files. On an upgrade it overwrites the installed program files even when their
version is newer (`ignoreversion`). Before copying, `[InstallDelete]` removes
the previous `extension\` and `docs\` trees, so stale files from those folders
do not remain beside the new release. To check silent installation in an
isolated Windows environment, run:

```powershell
dist\muxshift-<version>-windows-amd64-setup.exe /VERYSILENT /NORESTART /DIR="<test-directory>"
```
