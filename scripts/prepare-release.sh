#!/usr/bin/env bash
# Local packaging only. The release owner publishes the verified files.
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ $# != 1 || ! $1 =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.-]+)?$ ]]; then
  echo "Usage: bash scripts/prepare-release.sh vX.Y.Z" >&2
  exit 2
fi
revision=$(git rev-parse HEAD)
changes=$(git status --porcelain)
if [[ -n $changes ]]; then
  echo "Build from a clean checkout of the release commit." >&2
  exit 1
fi
export GOTOOLCHAIN=local
wanted=$(awk '$1=="toolchain"{print $2}' go.mod)
if [[ $(go env GOVERSION) != "$wanted" ]]; then
  echo "Use the pinned $wanted toolchain with mise exec." >&2
  exit 1
fi
mkdir -p dist
out=$(mktemp -d "dist/$1.XXXXXX")
make dist VERSION="$1" DIST_DIR="$out"
host="backbar-$(go env GOHOSTOS)-$(go env GOHOSTARCH)"
if [[ -x "$out/$host" ]]; then
  actual=$("$out/$host" version)
  [[ $actual == "backbar $1 ("* ]] || { echo "Unexpected version: $actual" >&2; exit 1; }
  echo "$actual"
fi
printf 'Prepared %s from %s in %s\n' "$1" "$revision" "$out"
