# Whisperwell

Whisperwell is an open-source, self-hosted team chat in Go and Vue. It is a port
of Zulip: conversations have topics, and programs written for Zulip's API are
meant to work with it. It is licensed [Apache-2.0](LICENSE).

Whisperwell is based on Zulip. It is not affiliated with or endorsed by Zulip,
Kandra Labs or Slack.

## Status

You can sign in, and manage people and groups. There are no channels or messages
yet. The [roadmap](docs/paths/README.md) lists what is planned and
what you can build, and the [design](docs/superpowers/specs/2026-12-29-whisperwell-roadmap-design.md)
says why.

## Try it

You need Docker or Podman with Compose.

```bash
docker compose up -d --build
docker compose run --rm whisperwell add-user -email you@example.com -name "Your name" -admin
```

The second command asks for a password. Then open <http://127.0.0.1:8080>. If
something else uses that port, set `WHISPERWELL_PORT`. `whisperwell help` lists
every setting, and [compose.yaml](compose.yaml) passes on the usual ones.

## Work on the code

You need Go 1.27, Node 22.12 or newer, and a PostgreSQL 18 database.

```bash
export WHISPERWELL_DATABASE_URL=postgres://postgres:password@127.0.0.1:5432/postgres
(cd web && npm ci && npm run build)
go run ./cmd/whisperwell
```

`npm run dev` in `web/` serves the web app with live reload and passes requests
on to that server. `npm run dev:mock` answers Zulip's API with examples instead.

## Contributing

Read [CONTRIBUTING.md](CONTRIBUTING.md) and [PORTING.md](PORTING.md) first.
Report security problems in private, as [SECURITY.md](SECURITY.md) describes.
