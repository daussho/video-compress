#!/bin/bash
set -euo pipefail

missing=()
for tool in "$@"; do
  command -v "$tool" >/dev/null || missing+=("$tool")
done
(( ${#missing[@]} )) || exit 0

elevate=()
if [[ "$(id -u)" != 0 ]]; then
  if ! command -v sudo >/dev/null; then
    echo "Runner dependency provisioning requires root or sudo. Missing tools: ${missing[*]}" >&2
    id
    cat /etc/os-release
    for tool in docker podman apt-get dpkg-deb cc curl tar unshare; do
      command -v "$tool" || true
    done
    if command -v docker >/dev/null; then
      docker info --format '{{.ServerVersion}}' || true
    fi
    exit 1
  fi
  elevate=(sudo -n)
fi
packages=()
if command -v apt-get >/dev/null; then
  for tool in "${missing[@]}"; do
    case "$tool" in
      ffprobe) packages+=(ffmpeg) ;;
      cc) packages+=(build-essential) ;;
      *) packages+=("$tool") ;;
    esac
  done
  "${elevate[@]}" apt-get update
  "${elevate[@]}" apt-get install -y "${packages[@]}"
elif command -v pacman >/dev/null; then
  for tool in "${missing[@]}"; do
    case "$tool" in
      ffprobe) packages+=(ffmpeg) ;;
      cc) packages+=(gcc) ;;
      gh) packages+=(github-cli) ;;
      *) packages+=("$tool") ;;
    esac
  done
  "${elevate[@]}" pacman -S --needed --noconfirm "${packages[@]}"
else
  echo "Install these CI tools on the runner: ${missing[*]}" >&2
  exit 1
fi
for tool in "$@"; do
  command -v "$tool" >/dev/null || { echo "Missing CI tool: $tool" >&2; exit 1; }
done
