# Music Sync (hiby-sync)

[![CI](https://github.com/jdguillot/hiby-sync/actions/workflows/ci.yml/badge.svg)](https://github.com/jdguillot/hiby-sync/actions/workflows/ci.yml)
[![CodeQL](https://github.com/jdguillot/hiby-sync/actions/workflows/codeql.yml/badge.svg)](https://github.com/jdguillot/hiby-sync/actions/workflows/codeql.yml)
[![Release](https://img.shields.io/github/v/release/jdguillot/hiby-sync)](https://github.com/jdguillot/hiby-sync/releases/latest)

A small desktop app for Windows and Linux that copies a YouTube Music
playlist, downloaded by [Pinchflat-NGX](https://github.com/TheBadFella/Pinchflat-NGX),
onto a **HiBy R1** (or any music player that shows up as a USB drive).

```
YouTube Music playlist ──► Pinchflat-NGX ──► playlist folder ──► Music Sync ──► HiBy R1
   (she adds songs)        (downloads)       (share or API)     (one button)    (SD card)
```

Day to day: plug in the HiBy, open **Music Sync**, press **Sync my music**.
She sees which songs are new and which are about to be removed, and can
choose to keep the removed ones. When it says *"You can unplug your HiBy now"*,
she's done.

## How it works

- **Sources.** Either:
  - **Folder or network share.** Any path: a mounted SMB/NFS share
    (`\\nas\media\playlist`, `/mnt/media/playlist`), a Syncthing folder, or a local
    folder. Audio files only (`.m4a .mp3 .opus .flac .ogg .wav …`);
    thumbnails, `.json`/`.nfo` sidecars and hidden folders are skipped.
  - **Pinchflat server.** Talks to the Pinchflat-NGX API directly, with no share
    needed. It uses `GET /api/sources` and `GET /api/media?source_id=N` (needs
    Pinchflat's Basic Auth login, i.e. `BASIC_AUTH_USERNAME`/`BASIC_AUTH_PASSWORD`),
    then downloads each song from `/media/<uuid>/stream`.
    *Limit:* the API returns at most the newest **500** songs and has no
    paging. Past that, removals are switched off automatically, so nothing is
    wrongly deleted. Use the folder source for bigger playlists.
- **On the HiBy.** Songs go into their own folder (default `YouTube Music/`).
  A manifest (`YouTube Music/.hiby-sync-manifest.json`) records which files the
  app put there. **Only files in the manifest are ever deleted.** Music copied
  onto the card any other way is never touched.
- **Playlist.** `playlist_data/<name>.m3u` is rewritten on every sync. HiBy
  players read playlists from `playlist_data/`. Paths are relative
  (`../YouTube Music/song.m4a`) by default. HiBy owners report mixed results,
  so if the playlist shows up empty, switch Settings → *Song paths in the
  playlist* to *From the card root*.
- **Device recognition.** During setup a small marker file
  (`.hiby-sync-device.json`) is written to the card root. The app then finds
  the HiBy whatever drive letter or mount point it gets.

### Safety rules

| Situation | What happens |
|---|---|
| Song removed from the playlist | Listed under *"Songs that will be removed"*. She picks **Remove** or **Keep them**. |
| Share not mounted / server unreachable | Sync stops with *"Can't reach the music library"*. Nothing changes. |
| Source folder suddenly **empty** | Removals are blocked: an unmounted share must never wipe the device. |
| Pinchflat listing capped at 500 | Removals are blocked. |
| A file with the same name already on the card | If it's the same size it's adopted. Otherwise the new song gets `Name (2).m4a`. Existing files are never overwritten. |
| Unplugged mid-sync | Each song is copied to a temp file, verified, flushed and renamed. The manifest is saved after every song, so the next sync picks up where it stopped. |
| Not enough space | Checked before copying anything. |
| Filenames with `: ? " * < > \|` etc. | Replaced with `_` (FAT32/exFAT safe). Long names are shortened. |

## Setup (once, by a grown-up)

1. On the HiBy, set USB mode to **USB storage / Mass Storage** and plug it in.
2. Open **Music Sync** → ⚙ **Settings**:
   - **Where the music comes from:** pick the folder Pinchflat saves the
     playlist into, *or* switch to **Pinchflat server**, enter the address
     (e.g. `http://nas.local:8945`) and login, press **Connect** and choose the
     playlist.
   - **The HiBy:** press **Use this one** next to the HiBy's drive and give it a
     name ("Sam's HiBy").
   - **On the HiBy:** folder name, playlist name and order.
3. **Save.**

Settings are stored in `%AppData%\hiby-sync\config.json` (Windows) or
`~/.config/hiby-sync/config.json` (Linux). The file is owner-only (0600) because it
can hold the Pinchflat password in plain text.

### Pinchflat side

Create a Pinchflat **source** for her YouTube Music playlist with an
audio-only media profile. For the folder source, point that profile's output
at the folder her computer can reach.

This app mirrors whatever is in that folder (or in the Pinchflat source).
Pinchflat doesn't necessarily delete a song's file when it's taken off the
YouTube playlist. Pinchflat-NGX has a per-source "check removed" action. If
removed songs linger, check how your Pinchflat handles them (or delete them in
Pinchflat), and the next sync will offer to remove them from the HiBy.

## Building, testing and installing

Everything builds from Linux; the Windows `.exe` is cross-compiled (no CGO).

### Test

```sh
nix develop                          # Go, Wails, GTK, WebKitGTK 4.1, NSIS
go test -race ./internal/...         # unit + integration tests
./scripts/ui-preview.sh              # click through the UI with a fake backend
```

To test a real sync without the HiBy, make a FAT32 image and attach it the way a
USB drive would appear (udisks mounts it under `/run/media/$USER/`):

```sh
truncate -s 256M /tmp/sd.img
nix shell nixpkgs#dosfstools -c mkfs.vfat -F 32 -n HIBYTEST /tmp/sd.img
udisksctl loop-setup -f /tmp/sd.img       # auto-mounts it
# ...run the app, set the drive up, sync...
udisksctl unmount -b /dev/loopN && udisksctl loop-delete -b /dev/loopN
```

Use `HIBY_SYNC_CONFIG=/tmp/test-config.json` (or `hiby-sync-cli -config …`) to
keep test settings apart from the real ones.

### Linux (NixOS / Nix)

```sh
nix build                  # -> result/bin/hiby-sync, result/bin/hiby-sync-cli
./result/bin/hiby-sync     # try it
nix profile install .      # install for your user (adds "Music Sync" to the app menu)
```

Or in a NixOS/home-manager config, add this repo as a flake input and include
`inputs.hiby-sync.packages.${pkgs.system}.default` in
`environment.systemPackages` / `home.packages`.

Don't copy a binary from `wails build` elsewhere on NixOS: it links straight into
`/nix/store` paths that garbage collection can remove.

### Linux (other distros)

Install Go 1.25+, the Wails CLI v2.10+, `libgtk-3-dev` and
`libwebkit2gtk-4.1-dev`, then on that machine:

```sh
wails build -tags webkit2_41 -ldflags "-X main.version=0.1.1"
install -Dm755 build/bin/hiby-sync ~/.local/bin/hiby-sync
```

### Windows

```sh
# from the Nix dev shell on Linux:
wails build -platform windows/amd64 -nsis -ldflags "-X main.version=0.1.1" -o hiby-sync.exe
GOOS=windows go build -o build/bin/hiby-sync-cli.exe ./cmd/hiby-sync-cli   # optional CLI
```

This produces `build/bin/hiby-sync-amd64-installer.exe` (Start menu entry,
desktop shortcut and uninstaller) and the standalone `build/bin/hiby-sync.exe`
(no install needed: copy it anywhere and run it). Windows 10/11 already
include the WebView2 runtime it needs; the installer fetches it if missing.
The `.exe` isn't code-signed, so SmartScreen will warn on first run: choose
*More info → Run anyway*.

### Starting automatically

- **Windows:** put a shortcut to Music Sync in `shell:startup`, or just pin
  it to the taskbar.
- **Linux:** `cp ~/.nix-profile/share/applications/hiby-sync.desktop ~/.config/autostart/`

The app only allows one copy of itself to run; opening it again brings the
existing window to the front.

## Command line

```sh
hiby-sync-cli devices                 # list drives that could be the HiBy
hiby-sync-cli setup /run/media/$USER/HIBY "Sam's HiBy"
hiby-sync-cli config                  # show settings and what's left to set up
hiby-sync-cli sources                 # list Pinchflat sources (IDs for pinchflat_source_id)
hiby-sync-cli sync -dry-run           # show what would change
hiby-sync-cli sync                    # sync; asks before removing songs
hiby-sync-cli sync -yes | -keep       # remove without asking | never remove
hiby-sync-cli -config other.json …    # use a different settings file
```

## Development

### CI and releases

- **CI** (`.github/workflows/ci.yml`) runs on every push and pull request:
  - gofmt and `go vet`
  - tests on Linux (with the race detector) and on Windows
  - Linux GUI build and Windows cross-build
  - `govulncheck`
  - `nix build`
- **CodeQL** scans the Go code, the JavaScript and the workflows on every push and pull request, and weekly.
- **Dependabot** opens weekly pull requests for Go modules and GitHub Actions.
  Actions are pinned to commit SHAs, and Dependabot updates the pins.
  A Go module update also changes `vendorHash` in `flake.nix`. If the CI *Nix build*
  job fails on one of these, it prints the new hash; paste it into `flake.nix`.
- **Releases** (`.github/workflows/release.yml`): bump the version in
  `flake.nix` and `wails.json`, then push a tag:

  ```sh
  git tag -s v0.2.0 -m "v0.2.0" && git push origin v0.2.0
  ```

  The workflow:
  1. tests;
  2. builds the Windows installer and portable `.exe`, the Linux GUI tarball
     (on Ubuntu 22.04 for wide glibc compatibility) and the static CLIs;
  3. signs build provenance;
  4. publishes the release. The notes are `.github/release-notes.md` followed
     by GitHub's generated changelog.

  To check the build without publishing, run the workflow manually from the
  Actions tab. The files are then attached to that run as an artifact.

`./scripts/ui-preview.sh` serves the UI on http://localhost:8765 with a fake
backend. Scenarios: `?unplugged ?fresh ?nochanges ?blocked ?fail ?nospace ?noremove`.

Layout:

| Path | What |
|---|---|
| `internal/source` | Folder and Pinchflat-NGX sources |
| `internal/syncer` | Planning (diff against the on-device manifest), executing, playlist, filename sanitising |
| `internal/device` | Finding removable volumes (Linux mountinfo/sysfs, Windows drive letters) and the device marker |
| `internal/config` | Settings file |
| `internal/app` | Service shared by GUI and CLI (preview → approve → sync) |
| `gui.go`, `main.go`, `frontend/dist` | Wails desktop app (plain HTML/CSS/JS, no npm build) |
| `cmd/hiby-sync-cli` | Command-line interface |

## Known limitations

- Not yet tested on a physical HiBy R1. The sync is tested against a real
  FAT32 volume. The playlist path style is the main thing to confirm on the device.
- The app doesn't eject the device. Files are flushed (`fsync`) before it says
  "safe to unplug". On Linux, unmounting first is still the cautious option.
- Pinchflat API source: newest 500 songs only (see above). OIDC/SSO logins
  are not accepted by Pinchflat's API; Basic Auth is required if any login is
  configured.
