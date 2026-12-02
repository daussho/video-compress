#!/bin/bash
set -e

installer_source=${BASH_SOURCE[0]:-}

# Define the installer before a piped invocation runs any commands.
install_vcompress() {
  local platform architecture os_name arch_name package_manager source_dir=
  local install_dir="$HOME/.local/share/video-compress"
  local bin_dir="$HOME/.local/bin"
  local temporary version asset base expected actual target link current
  platform=$(uname -s)
  architecture=$(uname -m)
  case "$platform" in
    Darwin) os_name=darwin ;;
    Linux) os_name=linux ;;
    *) echo "Supported systems: macOS and Linux" >&2; return 1 ;;
  esac
  case "$architecture" in
    arm64|aarch64) arch_name=arm64 ;;
    x86_64|amd64) arch_name=amd64 ;;
    *) echo "Unsupported architecture: $architecture" >&2; return 1 ;;
  esac
  if [[ -n "$installer_source" ]]; then
    source_dir=$(cd "$(dirname "$installer_source")" && pwd -P)
    [[ -f "$source_dir/go.mod" ]] || {
      echo "Run install.sh from a Go checkout, or pipe it into bash" >&2
      return 1
    }
    command -v go >/dev/null || {
      echo "Source installation requires Go. Pipe the published installer into bash to use a release binary." >&2
      return 1
    }
  fi
  target="$install_dir/bin/vcompress"
  link="$bin_dir/vcompress"
  if [[ -L "$link" ]]; then
    current=$(readlink "$link")
    if [[ "$current" != "$target" && "$current" != "$install_dir/compress.sh" ]] &&
      { [[ -z "$source_dir" ]] || [[ "$current" != "$source_dir/compress.sh" ]]; }; then
      echo "Refusing to replace unrelated command: $link" >&2
      return 1
    fi
  elif [[ -e "$link" ]]; then
    echo "Refusing to replace unrelated command: $link" >&2
    return 1
  fi
  # Avoid following links when publishing the executable and completion files.
  local directory
  for directory in "$install_dir" "$install_dir/bin" "$install_dir/shell" "$bin_dir"; do
    [[ ! -L "$directory" ]] || { echo "Refusing symlink directory: $directory" >&2; return 1; }
  done
  [[ ! -L "$target" ]] || { echo "Refusing symlink binary: $target" >&2; return 1; }

  local packages=() elevate=()
  if ! command -v ffmpeg >/dev/null || ! command -v ffprobe >/dev/null; then
    packages+=(ffmpeg)
  fi
  if [[ -z "$source_dir" ]]; then
    command -v curl >/dev/null || packages+=(curl)
    if ! command -v shasum >/dev/null && ! command -v sha256sum >/dev/null; then
      [[ "$os_name" != linux ]] || packages+=(coreutils)
    fi
  fi
  if (( ${#packages[@]} )); then
    if [[ "$os_name" == darwin ]]; then
      command -v brew >/dev/null || {
        echo "Install Homebrew from https://brew.sh, then rerun install.sh" >&2; return 1;
      }
      brew install "${packages[@]}" </dev/null
    else
      if command -v pacman >/dev/null; then package_manager=pacman
      elif command -v apt-get >/dev/null; then package_manager=apt-get
      else echo "Install ${packages[*]} and rerun install.sh" >&2; return 1
      fi
      if [[ "$(id -u)" != 0 ]]; then elevate=(sudo); fi
      if [[ "$package_manager" == pacman ]]; then
        "${elevate[@]}" pacman -S --needed --noconfirm "${packages[@]}" </dev/null
      else
        "${elevate[@]}" apt-get update </dev/null
        "${elevate[@]}" apt-get install -y "${packages[@]}" </dev/null
      fi
    fi
  fi
  local tool
  for tool in ffmpeg ffprobe; do
    command -v "$tool" >/dev/null || { echo "Missing command: $tool" >&2; return 1; }
  done
  mkdir -p "$install_dir/bin" "$install_dir/shell" "$bin_dir"
  temporary=$(mktemp -d "$install_dir/.install-XXXXXX")
  trap 'rm -rf -- "$temporary"' EXIT
  if [[ -n "$source_dir" ]]; then
    (cd "$source_dir" && CGO_ENABLED=0 go build -buildvcs=false -trimpath -o "$temporary/vcompress" ./cmd/vcompress)
    cp "$source_dir/completions/vcompress.bash" "$temporary/vcompress.bash"
    cp "$source_dir/completions/vcompress.zsh" "$temporary/vcompress.zsh"
    cp "$source_dir/completions/vcompress.fish" "$temporary/vcompress.fish"
  else
    version=${VCOMPRESS_VERSION:-}
    if [[ -z "$version" ]]; then
      # Resolve GitHub's latest-release redirect without requiring a JSON parser.
      version=$(curl -fsSL -o /dev/null -w '%{url_effective}' https://github.com/daussho/video-compress/releases/latest)
      version=${version##*/}
    fi
    [[ "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.-]+)?$ ]] || {
      echo "Invalid release version: $version" >&2; return 1;
    }
    asset="vcompress_${os_name}_${arch_name}"
    base="https://github.com/daussho/video-compress/releases/download/$version"
    curl -fsSL "$base/checksums.txt" -o "$temporary/checksums.txt"
    curl -fsSL "$base/$asset" -o "$temporary/vcompress"
    curl -fsSL "$base/vcompress.bash" -o "$temporary/vcompress.bash"
    curl -fsSL "$base/vcompress.zsh" -o "$temporary/vcompress.zsh"
    curl -fsSL "$base/vcompress.fish" -o "$temporary/vcompress.fish"
    local name path
    for name in "$asset" vcompress.bash vcompress.zsh vcompress.fish; do
      path="$temporary/$name"
      [[ "$name" != "$asset" ]] || path="$temporary/vcompress"
      expected=$(awk -v name="$name" '$2 == name {print $1}' "$temporary/checksums.txt")
      [[ "$expected" =~ ^[0-9a-f]{64}$ ]] || { echo "Missing checksum: $name" >&2; return 1; }
      if command -v sha256sum >/dev/null; then actual=$(sha256sum "$path")
      else actual=$(shasum -a 256 "$path")
      fi
      [[ "${actual%% *}" == "$expected" ]] || { echo "Checksum mismatch: $name" >&2; return 1; }
    done
  fi
  chmod 755 "$temporary/vcompress"
  # Each rename is on the same filesystem. Leave the old command intact until downloads and verification succeed.
  mv -f "$temporary/vcompress.bash" "$install_dir/shell/vcompress.bash"
  mv -f "$temporary/vcompress.zsh" "$install_dir/shell/vcompress.zsh"
  mv -f "$temporary/vcompress.fish" "$install_dir/shell/vcompress.fish"
  mv -f "$temporary/vcompress" "$target"
  ln -s "$target" "$temporary/link"
  mv -f "$temporary/link" "$link"
  echo "Installed: $link"
  case ":$PATH:" in
    *":$bin_dir:"*) ;;
    *)
      case "${SHELL:-}" in
        */fish) echo 'Run once in Fish: fish_add_path "$HOME/.local/bin"' ;;
        *) echo 'Add to your shell configuration: export PATH="$HOME/.local/bin:$PATH"' ;;
      esac
      ;;
  esac
  echo 'Usage: vcompress --tier balanced --recursive "/path/to/videos"'
  case "${SHELL:-}" in
    */fish)
      echo 'Run and add to ~/.config/fish/config.fish:'
      printf 'source %q\n' "$install_dir/shell/vcompress.fish"
      ;;
    */zsh)
      echo 'Run and add to ~/.zshrc:'
      echo 'autoload -Uz compinit; (( $+functions[compdef] )) || compinit'
      printf 'source %q\n' "$install_dir/shell/vcompress.zsh"
      ;;
    *)
      echo 'Run and add to ~/.bashrc:'
      printf 'source %q\n' "$install_dir/shell/vcompress.bash"
      ;;
  esac
  rm -rf -- "$temporary"
  trap - EXIT
}

install_vcompress "$@"
