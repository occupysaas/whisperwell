#!/usr/bin/env bash
# Usage: scripts/release-text.sh <version> <repository> [image digest]
# Prints a release's text: its part of CHANGELOG.md, then how to run it. Fails
# if CHANGELOG.md has no part for the version.
set -euo pipefail
cd "$(dirname "$0")/.."
version=${1:?version} repository=${2:?repository} digest=${3:-sha256:unknown}

changes=$(awk -v heading="## $version" '$0 == heading {on = 1; next} /^## / {on = 0} on' CHANGELOG.md)
[ -n "$changes" ] || { echo "CHANGELOG.md has no part \"## $version\"" >&2; exit 1; }
# Links between files don't work in a release's text.
sed -E "s|\]\(([^):]+)\)|](https://github.com/$repository/blob/v$version/\1)|g" <<<"$changes"
sed -e "s|@DIGEST@|$digest|g" -e "s|@REPOSITORY@|$repository|g" -e "s|@VERSION@|$version|g" -e "s|@TAG@|v$version|g" .github/release-docker.md
