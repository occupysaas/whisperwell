#!/usr/bin/env bash
# Signs in to Whisperwell in a browser through a real zeroauthy. CI runs it with an
# empty database. Needs docker, curl, ./whisperwell with the web app inside, and
# Playwright with Chromium in web/.
#
# Settings, from the environment:
#   WHISPERWELL_DATABASE_URL
set -euo pipefail
cd "$(dirname "$0")/.."
: "${WHISPERWELL_DATABASE_URL:?}"

image=ghcr.io/occupysaas/zeroauthy:1.0.0@sha256:36d37bfd24b8e4df446f4bc8cd56c1a71aad695bd6b83f74b16239eb29766dfd
name=whisperwell-compat-zeroauthy
work=$(mktemp -d)
server=
finish() {
	status=$?
	[ -z "$server" ] || kill "$server" || true
	if [ "$status" != 0 ]; then
		echo '--- whisperwell'
		cat "$work/whisperwell.log" || true
		echo '--- zeroauthy'
		docker logs --tail 50 "$name" || true
	fi
	docker rm --force --volumes "$name" >/dev/null || true
	rm -rf "$work"
	exit "$status"
}
trap finish EXIT

docker run --detach --name "$name" --publish 127.0.0.1:8443:8443 \
	--volume "$PWD/compat/zeroauthy-seed.yaml:/seed.yaml:ro" \
	--env ZEROAUTHY_SERVER__LISTEN=:8443 \
	--env ZEROAUTHY_SERVER__SYSTEM_HOST=system.localhost:8443 \
	--env ZEROAUTHY_SERVER__TLS_SELF_SIGNED=true \
	--env ZEROAUTHY_SERVER__TLS_SELF_SIGNED_CA_FILE=/data/ca.pem \
	--env ZEROAUTHY_STORAGE__DSN=memory:// \
	--env ZEROAUTHY_SEED=/seed.yaml \
	"$image" >/dev/null

# It makes a new certificate authority at every start.
for try in {1..60}; do
	docker cp "$name:/data/ca.pem" "$work/ca.pem" 2>/dev/null &&
		curl -fsS --cacert "$work/ca.pem" https://localhost:8443/healthz && break
	[ "$try" != 60 ] || exit 1
	sleep 1
done
echo

for person in ada bob; do
	# A password nobody knows, so only zeroauthy can sign them in.
	head -c 32 /dev/urandom | base64 | ./whisperwell add-user -admin -email "$person@example.test" -name "$person"
done

SSL_CERT_FILE=$work/ca.pem \
	WHISPERWELL_URL=http://127.0.0.1:8080 \
	WHISPERWELL_OIDC_ISSUER=https://localhost:8443/ \
	WHISPERWELL_OIDC_CLIENT_ID=whisperwell \
	WHISPERWELL_OIDC_CLIENT_SECRET=only-for-the-whisperwell-check \
	WHISPERWELL_OIDC_NAME=zeroauthy \
	WHISPERWELL_OIDC_GROUPS_CLAIM=https://whisperwell.example/access.teams \
	WHISPERWELL_OIDC_SIGN_OUT=true \
	./whisperwell >"$work/whisperwell.log" 2>&1 &
server=$!
curl -fsS --retry 30 --retry-delay 1 --retry-connrefused http://127.0.0.1:8080/healthz
echo

cd web
npx playwright test --config provider/playwright.config.ts
cd ..

# The last test turned passwords off. This is the way back.
passwords() { curl -fsS http://127.0.0.1:8080/whisperwell/1/oidc | tee /dev/stderr | grep -q "\"passwords\":$1"; }
passwords false
./whisperwell allow-passwords
passwords true
