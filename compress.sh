#!/bin/bash
set -e
# Compatibility entry point for source checkouts and existing symlinks.
script=${BASH_SOURCE[0]}
while [[ -L "$script" ]]; do
  directory=$(cd -P "$(dirname "$script")" && pwd)
  script=$(readlink "$script")
  [[ "$script" == /* ]] || script="$directory/$script"
done
source_dir=$(cd -P "$(dirname "$script")" && pwd)
if [[ ! -x "$source_dir/bin/vcompress" ]]; then
  echo "Build first: go build -o bin/vcompress ./cmd/vcompress" >&2
  exit 1
fi
exec "$source_dir/bin/vcompress" "$@"
