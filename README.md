# video-compress

`vcompress` compresses videos to H.264 MP4 with FFmpeg on macOS and Linux.

**A successful encode replaces the original with `<name>_out.mp4`. Keep backups.** The output must contain a readable video stream and save at least 20% before the original is deleted. Use `--dry-run` to preview candidates and estimated savings.

## Install and update

Release binaries support AMD64 and ARM64 on both macOS and Linux. The installer verifies SHA-256 checksums, installs under `~/.local/share/video-compress`, and links `vcompress` into `~/.local/bin`. It can install missing FFmpeg tools via Homebrew, apt, or pacman.

```sh
curl -fsSL https://raw.githubusercontent.com/daussho/video-compress/main/install.sh | bash
```

If your shell cannot find `vcompress`, add `~/.local/bin` to `PATH`. In Fish, run `fish_add_path "$HOME/.local/bin"`. Set `VCOMPRESS_VERSION` in the installer's environment to install a specific release. Rerun the installer to replace a standard legacy Bash installation.

Use `vcompress --update` to update an installed release. Rebuild from source to update a development build.

## Usage

```sh
vcompress "/path/to/video.mp4"
vcompress --recursive "/path/to/videos"
vcompress --dry-run --tier detail "/path/to/videos"
vcompress --remux --recursive .
vcompress --check-gpu
vcompress --help
```

| Tier | Maximum height | Target video bitrate |
| --- | ---: | ---: |
| `compact` (default) | 480p | 800 kb/s |
| `balanced` | 540p | 1,100 kb/s |
| `detail` | 720p | 2,200 kb/s |

All tiers cap video at 30 fps, preserve aspect ratio, and copy the first audio track. Smaller videos keep their original resolution.

The CLI skips files below 50 MiB, files with unknown video bitrate or bitrate at or below the tier target, and files with a valid existing output. Results that miss the 20% savings threshold are remembered in `.vcompress-skips.json`.

During encoding, the CLI shows speed, progress, and ETA when duration is available. The final summary reports savings in MiB or GiB. Use `--verbose` for FFmpeg logs. Press Ctrl+C to stop the batch and print results so far.

`--remux` copies video and audio from `.ts` files to sibling `.mp4` files without re-encoding. It keeps the original `.ts`, skips existing destinations, and accepts files of any nonzero size. The destination filesystem must support hard links. Add `--dry-run` to list candidates without writing files.

## Multi-GPU compression

On Linux, opt in to splitting one input across multiple H.264 VA-API devices:

```sh
vcompress --multi-gpu "video.mp4"
vcompress --multigpu 10s "video.mp4"
vcompress --multi-gpu=10s "video.mp4"
```

The default segment size in this mode is 20 seconds. GPUs take segments as they become free. The original audio is copied once into the merged output. This mode requires video with a known, zero-based, whole-number constant frame rate up to 30 fps. If an input cannot be split safely, fewer than two devices are accessible, or processing fails, the command reports why and uses the normal encoder. Leave `VCOMPRESS_VAAPI_DEVICE` unset to allow multiple devices.

`vcompress --fast --recursive .` prioritizes encoding speed on VideoToolbox and uses the `veryfast` preset on `libx264`. VA-API keeps its usual settings. Speed and image quality can vary by encoder and source. The selected tier still sets resolution and target bitrate.

## Hardware acceleration

`vcompress` uses VideoToolbox on macOS or VA-API on Linux when available. It uses `libx264` when hardware encoding is unavailable or VA-API encoding fails. Use `vcompress --check-gpu` to test hardware encoding, decoding, scaling, and the full pipeline. On Linux, set `VCOMPRESS_VAAPI_DEVICE` to choose a render device.

## Shell completion

Add the command for your shell to its startup file. For Zsh, place it after your shell framework initializes.

| Shell | Command |
| --- | --- |
| Bash | `source <(vcompress --autocomplete bash)` |
| Zsh | `source <(vcompress --autocomplete zsh)` |
| Fish | `vcompress --autocomplete fish \| source` |

## Development

Use Go 1.27 or newer. The FFmpeg integration test requires `ffmpeg` and `ffprobe`.

```sh
go build -o bin/vcompress ./cmd/vcompress
go vet ./...
go test -race ./...
VCOMPRESS_INTEGRATION=1 go test ./internal/app -run TestRealFFmpeg -v
```

CI runs on the self-hosted `homelab` runner and builds artifacts for macOS ARM64 and Linux AMD64.

## Publish a release

Open **Actions → Release binaries → Run workflow**, select `main`, and enter a version such as `v0.4.2`. You can also start it from a checkout.

```sh
gh workflow run release.yml --ref main -f version=v0.4.2
```

The workflow tests the commit, builds the binaries, creates a tag, and publishes the release with shell completions and checksums. A version suffix such as `-rc.1` creates a prerelease. Push a version tag to trigger the same workflow. If publishing fails, use **Re-run jobs** on the original run to retry from the same commit.
