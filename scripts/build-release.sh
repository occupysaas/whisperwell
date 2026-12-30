#!/usr/bin/env bash
# Usage: scripts/build-release.sh <version> <folder>
# Builds the web app and an archive for each kind of Linux computer, and puts them
# with compose.yaml and checksums into an empty or new folder. Needs Go, Node, and GNU tar. The same commit and tools
# give the same files.
set -euo pipefail

version=${1:?usage: build-release.sh <version> <folder>}
mkdir -p "${2:?usage: build-release.sh <version> <folder>}"
to=$(cd "$2" && pwd)
[ -z "$(ls -A "$to")" ] || { echo "$to isn't empty" >&2; exit 1; }
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
time=$(git log -1 --format=%ct)
here=$(go env GOOS)_$(go env GOARCH)

(cd web && npm ci && npm run build)

export CGO_ENABLED=0 GOOS GOARCH
GOOS=linux
for GOARCH in amd64 arm64; do
	name=whisperwell_${version}_linux_$GOARCH
	mkdir "$work/$name"
	go build -trimpath -ldflags "-X main.version=$version" -o "$work/$name/whisperwell" ./cmd/whisperwell
	./scripts/notices.sh "$work/$name"
	if [ "linux_$GOARCH" = "$here" ]; then
		[ "$("$work/$name/whisperwell" version)" = "$version" ]
	fi
	tar -C "$work" --sort=name --mtime="@$time" --owner=0 --group=0 --numeric-owner \
		--mode=u=rwX,go=rX -cf - "$name" | gzip -n >"$to/$name.tar.gz"
done
cp compose.yaml "$to/"
cd "$to"
sha256sum -- *.tar.gz compose.yaml >SHA256SUMS
