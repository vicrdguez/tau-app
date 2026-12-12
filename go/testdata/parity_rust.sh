#!/usr/bin/env bash
# Run from anywhere in this repository with Nix and the pinned revision in Git.
set -euo pipefail
if [ "$#" -ne 1 ]; then
  echo 'usage: bash go/testdata/parity_rust.sh NEW_REFERENCE_DIRECTORY' >&2
  exit 2
fi
root=$(git rev-parse --show-toplevel)
source=c9a943f4e0b81565980fb7ef8071a59e611b3d7f
pins="$root/reports/parity/rust-references.sha256"
mkdir -p "$(dirname "$1")"
mkdir "$1"
out=$(cd "$1" && pwd -P)
checkout=$(mktemp -d "$out/.source.XXXXXX")
trap 'rm -rf "$checkout"' EXIT
# Archive the exact revision, not the current working tree. The snapshot
# launcher builds and writes into this archive only.
git -C "$root" archive "$source" | tar -xf - -C "$checkout"
cd "$checkout"
while read -r _ rel; do
  size=${rel%/*}
  file=${rel##*/}
  mkdir -p "$out/$size"
  nix run path:.#snap -- "${file%.png}" "$size"
  cp "target/snaps/$file" "$out/$rel"
done < "$pins"
cd "$out"
shasum -a 256 -c "$pins"
