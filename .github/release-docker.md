
## Install it with Docker Compose

You need Docker with Compose. This starts Whisperwell and its database. The image is
for amd64 and arm64.

```sh
mkdir whisperwell && cd whisperwell &&
curl -fsSLO https://github.com/@REPOSITORY@/releases/download/@TAG@/compose.yaml &&
echo WHISPERWELL_VERSION=@VERSION@ > .env &&
docker compose up -d &&
docker compose run --rm whisperwell add-user -email you@example.com -name "Your name" -admin
```

The last command asks for a password. Then open <http://127.0.0.1:8080>. Only your
computer can reach it.

There are also archives with the program for Linux, for a PostgreSQL 18 of your own. The
README describes [that](https://github.com/@REPOSITORY@/blob/@TAG@/README.md#install-the-program-for-linux),
and how to [upgrade](https://github.com/@REPOSITORY@/blob/@TAG@/README.md#upgrade), [copy](https://github.com/@REPOSITORY@/blob/@TAG@/README.md#copy-the-data)
and [restore](https://github.com/@REPOSITORY@/blob/@TAG@/README.md#restore-a-copy).

## Check what you downloaded

GitHub signed a proof that our release workflow built each file from this repository:

```sh
gh attestation verify compose.yaml --repo @REPOSITORY@ \
  --signer-workflow @REPOSITORY@/.github/workflows/release.yml
gh attestation verify whisperwell_@VERSION@_linux_amd64.tar.gz --repo @REPOSITORY@ \
  --signer-workflow @REPOSITORY@/.github/workflows/release.yml
gh attestation verify oci://ghcr.io/@REPOSITORY@:@VERSION@ --repo @REPOSITORY@ \
  --signer-workflow @REPOSITORY@/.github/workflows/release.yml
```

Image: `ghcr.io/@REPOSITORY@:@VERSION@@@DIGEST@`
