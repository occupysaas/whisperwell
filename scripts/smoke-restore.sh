#!/usr/bin/env bash
# Usage: scripts/smoke-restore.sh [version]
# Copies a server's database and brings it back beside the first server, as
# README.md describes it, then asks both the same questions. Deletes all of it at
# the end. With a version it uses that image, which has to be here already.
# Without one it builds the image.
set -euo pipefail
cd "$(dirname "$0")/.."
# What is exported here wins over .env and could name a real installation.
for name in $(compgen -e); do
	case $name in COMPOSE_* | WHISPERWELL_*) unset "$name" ;; esac
done
work=$(mktemp -d)
version=${1:-smoke-restore}
[ $# != 0 ] || docker build -q --build-arg VERSION="$version" -t "ghcr.io/occupysaas/whisperwell:$version" .

old=http://127.0.0.1:18591 new=http://127.0.0.1:18592
mkdir "$work/old" "$work/new"
cp compose.yaml "$work/old/"
cp compose.yaml "$work/new/"
printf 'WHISPERWELL_PORT=18591\nWHISPERWELL_VERSION=%s\n' "$version" >"$work/old/.env"
printf 'WHISPERWELL_PORT=18592\nWHISPERWELL_VERSION=%s\n' "$version" >"$work/new/.env"
# compose <old|new> <arguments> always names the project, also when deleting.
compose() {
	local which=$1
	shift
	(cd "$work/$which" && docker compose -p "whisperwell-smoke-$which" "$@")
}
finish() {
	status=$?
	for which in old new; do
		[ "$status" = 0 ] || compose "$which" logs --tail 50 || true
		compose "$which" down --volumes || status=1
	done
	[ "$version" != smoke-restore ] || docker image rm "ghcr.io/occupysaas/whisperwell:$version" || status=1
	rm -rf "$work"
	exit "$status"
}
trap finish EXIT
ready() { curl -sS --fail -o /dev/null --retry 60 --retry-delay 2 --retry-all-errors "$1/healthz"; }

# sign_in <site> keeps the session for ask.
password=$(openssl rand -hex 16)
sign_in() {
	printf '{"email":"ada@example.com","password":"%s"}' "$password" |
		curl -sS --fail -o /dev/null -c "$work/cookies" -H 'Content-Type: application/json' --data @- "$1/whisperwell/1/session"
}
ask() {
	for path in /whisperwell/1/people /json/user_groups /json/users /whisperwell/1/sign-in-settings; do
		curl -sS --fail -b "$work/cookies" "$1$path"
		echo
	done
}

echo "Fill a server"
compose old up -d
ready "$old"
printf '%s\n' "$password" | compose old run --rm -T whisperwell add-user -email ada@example.com -name "Ada Bello" -admin
openssl rand -hex 16 | compose old run --rm -T whisperwell add-user -email mei@example.com -name "Mei 田中"
sign_in "$old"
curl -sS --fail -o /dev/null -b "$work/cookies" --data-urlencode 'name=Support team' --data-urlencode 'description=Answers "everyone"' \
	--data-urlencode 'members=[]' "$old/json/user_groups/create"
ask "$old" >"$work/before"
grep -q 'Mei 田中' "$work/before"
grep -q 'Support team' "$work/before"

echo "Copy it"
compose old stop whisperwell
compose old exec -T db pg_dump -U whisperwell -Fc whisperwell >"$work/whisperwell.dump"
compose old exec -T db pg_restore --list <"$work/whisperwell.dump" >/dev/null
compose old up -d
ready "$old"

echo "Bring it back beside the first"
compose new up -d --wait db
compose new exec -T db pg_restore -U whisperwell -d whisperwell --exit-on-error <"$work/whisperwell.dump"
compose new up -d
ready "$new"
sign_in "$new"
ask "$new" >"$work/after"
diff "$work/before" "$work/after"

echo "The first is as it was"
sign_in "$old"
ask "$old" | diff "$work/before" -
echo "All good"
