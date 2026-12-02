# video-compress

A Go CLI that runs FFmpeg to compress videos on macOS and Linux. It scans directories with four workers, encodes eligible videos sequentially in batches of ten, and reports file sizes and total savings.

**Successful compression deletes the original file. Keep backups.** The output must contain a readable video stream and save at least 20% before the original is deleted. Metadata validation does not decode every frame.

## Install

Published releases provide binaries for macOS and Linux on AMD64 and ARM64. FFmpeg and ffprobe are required. Go and Python are unnecessary for release installations.

```bash
curl -fsSL https://raw.githubusercontent.com/daussho/video-compress/main/install.sh | bash
```

The installer downloads the latest release binary and shell completions, verifies their SHA-256 checksums, and installs under `~/.local/share/video-compress`. It links `~/.local/bin/vcompress` to the binary. It refuses to replace an unrelated command.

Missing dependencies are installed with Homebrew on macOS, apt on Ubuntu, or pacman on Arch Linux. Install Homebrew first if needed. Linux dependency installation may request sudo.

Ensure `~/.local/bin` is in your PATH:

```bash
export PATH="$HOME/.local/bin:$PATH"
```

For Fish, add the command directory with `fish_add_path "$HOME/.local/bin"`.

To inspect the installer before executing it:

```bash
curl -fsSL https://raw.githubusercontent.com/daussho/video-compress/main/install.sh -o /tmp/install-vcompress.sh
less /tmp/install-vcompress.sh
cat /tmp/install-vcompress.sh | bash
```

Set `VCOMPRESS_VERSION=vX.Y.Z` to select a published version with binary assets. The first Go release must be published before this release installer can download binaries. Earlier Bash releases do not contain these assets.

## Migrating an existing Bash installation

Rerun the piped installer after the first Go release. It replaces the standard legacy `vcompress` symlink while preserving the old Git checkout and local files. If your command points to a custom checkout, run `bash install.sh` from that checkout with Go installed, or move the custom command aside before using the release installer.

Legacy `.vcompress-skips.json` records are read directly. File size, nanosecond modification time, relative-path hash, and encoder settings must match. Existing valid `_out.mp4` files continue to be skipped, including files produced by another tier.

## Usage

```bash
vcompress "/path/to/video.mp4"
vcompress --recursive "/path/to/videos"
vcompress --tier detail --dry-run "/path/to/videos"
vcompress --verbose "/path/to/video.mp4"
vcompress --check-gpu
vcompress --version
```

Flags work before or after the path. Choose one encoding tier with `--tier compact|balanced|detail` or `--tier=detail`.

| Tier | Codec | Maximum height | Target video bitrate |
|---|---|---:|---:|
| `compact` | H.265 | 480p | 450 kb/s |
| `balanced` (default) | H.265 | 540p | 600 kb/s |
| `detail` | H.265 | 720p | 1,600 kb/s |

All tiers cap frame rate at 30 fps, preserve aspect ratio, and copy the first audio stream. Smaller videos are not upscaled. Other streams are omitted. Output uses MP4 with the `hvc1` tag.

Normal output shows encoding speed, progress, and estimated remaining time when duration is available. `--verbose` shows FFmpeg logs. Final tables include compressed, skipped, failed, and interrupted files. Total savings use MiB or GiB.

Ctrl+C stops active FFmpeg and scan processes, prints results so far, and exits with status 130. FFmpeg receives SIGINT, followed by SIGKILL if it has not exited after two seconds. Failed files do not stop a normal batch; any failure gives exit status 1.

Directory mode accepts MP4, MOV, MKV, WebM, M4V, AVI, MPG, MPEG, TS, MTS, and M2TS extensions, case-insensitively. Symlink entries are not traversed. Filesystem traversal order is preserved within each scan group; eligible files are encoded after the current batch fills or scanning ends.

## Hardware acceleration

macOS uses `hevc_videotoolbox` when advertised by FFmpeg. It requests hardware decoding and scaling. A failed pass retries with CPU decoding and scaling plus VideoToolbox encoding.

Linux probes VA-API encoding and scaling on readable/writable `/dev/dri/renderD*` devices. Set `VCOMPRESS_VAAPI_DEVICE=/dev/dri/renderD128` to choose one. Hardware decoding failures retry with CPU decoding and scaling plus VA-API encoding. Further VA-API failures retry the complete pipeline with `libx265`.

When hardware encoding is unavailable, software encoding uses `libx265`, preset `fast`, and the selected tier bitrate. Your FFmpeg build must include the selected encoder. Intel Linux GPUs typically need `intel-media-va-driver` and render-device permissions.

## GPU diagnostics

`vcompress --check-gpu` generates a temporary HEVC sample and tests hardware encoding, decoding, scaling, and the complete pipeline. Failed stages include FFmpeg errors. Exit status is 0 when all stages pass, otherwise 1. Temporary diagnostic files are removed.

`--tier detail --check-gpu` selects another tier bitrate for diagnostics. The generated HEVC sample does not establish decoding support for every source codec or profile.

## Dry run

`--dry-run` scans up to four files concurrently, applies the same eligibility checks, and prints candidates and estimated sizes without encoding or writing the skip cache. Linux hardware availability is inferred from devices and encoder listings without a test encode.

Estimates use duration, the selected video bitrate, and the first audio bitrate, excluding container overhead. Missing duration or audio bitrate gives an unknown estimate. Summary totals cover candidates with known estimates and count unknown candidates separately. Actual savings are checked after encoding.

## File handling and skip cache

- Files below 50 MiB, unknown video bitrates, and video bitrates at or below the tier target are skipped.
- Generated `_out` and `.part` files and inputs with valid existing outputs are skipped.
- Outputs and inputs must be regular files. Output symlinks are refused.
- Encodes use a unique temporary `*.part.mp4` beside the source. Failed or interrupted encodes may leave it for inspection.
- The source identity is checked again after encoding and before publication. A changed input is kept.
- Actual savings must reach 20%. Otherwise the temporary output is deleted and the source is kept.
- Accepted output is renamed to `<name>_out.mp4` before deleting the source.
- Modification and access times are copied. macOS creation time is also copied when `SetFile` is available. Linux birth time is not portably writable.

Insufficient-savings results are stored in `.vcompress-skips.json` under the target directory, or beside a single input. Records store SHA-256 hashes of relative paths and no filenames. Changing the file or encoder settings enables another attempt. Delete the cache to retry all entries. Concurrent writers use a directory lock and atomic replacement. Malformed or inaccessible caches produce a warning and compression continues.

Encoding is lossy. Audio is copied and must be compatible with MP4. Hardware and software encoders can exceed target bitrates.

## Tab completion

Generate Bash, Zsh, and Fish completions directly from the binary with `--autocomplete`. These complete flags, tier names, shell names, and file paths. For Bash:

```bash
source <(vcompress --autocomplete bash)
```

For Zsh, after shell framework initialization:

```zsh
source <(vcompress --autocomplete zsh)
```

For Fish, run this and add it to `~/.config/fish/config.fish`:

```fish
vcompress --autocomplete fish | source
```

Add the matching command to your shell startup file to enable completion in new sessions. Scripts are embedded in the binary, so `vcompress --update` also updates scripts generated with `--autocomplete`. You can save a script with `vcompress --autocomplete zsh > vcompress.zsh`. Generating completion does not require FFmpeg or ffprobe.

Tier names complete after `--tier`. File and directory completion remains available. Run the source command again after updating the binary to load refreshed completion.

## Update

```bash
vcompress --update
```

Release builds download the latest GitHub release for the current OS/architecture, verify SHA-256, and atomically replace the resolved executable. Failed downloads or checksum checks keep the installed binary. Completion generated with `--autocomplete` follows the binary version. Reinstall to refresh standalone completion files. This no longer pulls or modifies a Git checkout.

Development builds report `dev` and require rebuilding from source.

## Build and test

Go 1.27 or newer is needed for development:

```bash
go build -o bin/vcompress ./cmd/vcompress
./bin/vcompress --help
bash install.sh
go vet ./...
go test -race ./...
VCOMPRESS_INTEGRATION=1 go test ./internal/app -run TestRealFFmpeg -v
```

Running `bash install.sh` from a checkout builds and installs a development binary. `./compress.sh` is a compatibility entry point for `bin/vcompress` and requires building it first.

Tests use disposable files and subprocess tools for tier selection, fallback, cancellation, metadata scanning, legacy cache compatibility, cache writers, timestamps, unsafe outputs, installer checksums, and command protection. The opt-in integration test uses real FFmpeg software encoding and decodes the resulting HEVC file.

CI and release jobs use the shared labels `self-hosted`, `Linux`, `X64`, and `homelab`. GitHub automatically assigns each job to an available matching runner, including newly registered runners with these labels. CI runs race tests, vet, Bash/Zsh/Fish completion tests, real FFmpeg integration, and cross-builds binaries for macOS ARM64 and Linux AMD64. The runner needs Fish, Zsh, a C compiler for race tests, and FFmpeg/ffprobe. Provision these in the runner image. The dependency helper can install missing tools with apt or pacman when root or passwordless sudo is available. Native macOS behavior can be tested locally with `go test -race ./...`.

## Publish a release

In GitHub, open **Actions → Release binaries → Run workflow**. Select `main`, enter a version such as `v0.4.1`, and run it. From a checkout, the equivalent command is:

```sh
gh workflow run release.yml --ref main -f version=v0.4.1
```

The runner tests the selected commit, builds the four binaries, creates the tag, and publishes the release with shell completions and SHA-256 checksums. A suffix such as `-rc.1` marks a prerelease. If an upload fails, use **Re-run jobs** on the original run to retry publication for the same commit. Pushing a version tag also triggers the workflow.

CI artifacts are development builds. Published binaries embed the version used by `vcompress --update`.
