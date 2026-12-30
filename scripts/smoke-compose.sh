#!/usr/bin/env bash
# Usage: scripts/smoke-compose.sh [version]
# Tries compose.yaml as README.md describes it, with its own project name and
# port, then deletes all of it. Never prints a password. With a version it uses
# that image, which has to be here already, from an empty folder with nothing but
# compose.yaml and .env. Without one it builds the image.
set -euo pipefail
cd "$(dirname "$0")/.."

# What is exported here could name a real installation or its settings.
port=${WHISPERWELL_PORT:-18590}
for name in $(compgen -e); do
	case $name in COMPOSE_* | WHISPERWELL_*) unset "$name" ;; esac
done
export COMPOSE_PROJECT_NAME=whisperwell-smoke WHISPERWELL_PORT=$port
site=http://127.0.0.1:$WHISPERWELL_PORT
work=$(mktemp -d)
start=()
if [ $# = 0 ]; then
	# Not the .env and compose.override.yaml of whoever works here.
	export WHISPERWELL_VERSION=smoke COMPOSE_FILE=compose.yaml COMPOSE_ENV_FILES=/dev/null
	start=(--build)
else
	mkdir "$work/install"
	cp compose.yaml "$work/install/"
	cd "$work/install"
	echo "WHISPERWELL_VERSION=$1" >.env
fi
finish() {
	status=$?
	[ "$status" = 0 ] || docker compose logs --tail 50 whisperwell db || true
	docker compose down --volumes || status=1
	[ ${#start[@]} = 0 ] || docker image rm ghcr.io/occupysaas/whisperwell:smoke || status=1
	rm -rf "$work"
	exit "$status"
}
trap finish EXIT

# sign_in <password> prints the HTTP status.
sign_in() {
	printf '{"email":"ada@example.com","password":"%s"}' "$1" |
		curl -sS -o "$work/answer" -c "$work/cookies" -w '%{http_code}' \
			-H 'Content-Type: application/json' --data @- "$site/whisperwell/1/session"
}

docker compose up -d "${start[@]}"
curl -sS --fail --retry 60 --retry-delay 2 --retry-all-errors "$site/healthz"
echo

echo "Add an account and sign in"
password=$(openssl rand -hex 16)
printf '%s\n' "$password" |
	docker compose run --rm -T whisperwell add-user -email ada@example.com -name "Ada Bello" -admin
[ "$(sign_in wrong-password)" = 401 ]
[ "$(sign_in "$password")" = 200 ]
curl -sS --fail -b "$work/cookies" "$site/whisperwell/1/people" | grep -q '"Ada Bello"'
curl -sS --fail "$site/" | grep -q '<div id="app">'

echo "Stopping keeps the data"
docker compose down
docker compose up -d
curl -sS --fail --retry 60 --retry-delay 2 --retry-all-errors "$site/healthz"
[ "$(sign_in "$password")" = 200 ]

echo "The image has its licences"
docker compose cp whisperwell:/licenses "$work/"
for file in LICENSE NOTICE THIRD-PARTY-LICENSES.txt; do [ -s "$work/licenses/$file" ]; done
echo "All good"
