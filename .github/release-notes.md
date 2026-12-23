## Downloads

| File | For |
|---|---|
| `…-windows-amd64-installer.exe` | **Windows, recommended.** Installs Music Sync with Start menu and desktop shortcuts and an uninstaller, and adds WebView2 if it's missing. |
| `…-windows-amd64.exe` | Windows, portable. No install, just run it. |
| `…-linux-amd64.tar.gz` | Linux desktop app with a `.desktop` file and icon. Needs GTK 3 and WebKitGTK 4.1 (`libwebkit2gtk-4.1-0`). |
| `hiby-sync-cli-…` | Command-line version for Windows, Linux amd64 and Linux arm64 (static). |
| `SHA256SUMS` | Checksums |

**NixOS / Nix:** `nix profile install github:jdguillot/hiby-sync`

The Windows executables aren't code-signed, so SmartScreen will warn on first run. Choose **More info → Run anyway**.

Every file has signed build provenance. To check one:
`gh attestation verify <file> --repo jdguillot/hiby-sync`
