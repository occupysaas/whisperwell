# Whisperwell

Whisperwell is an open-source, self-hosted team chat in Go and Vue. It is a port
of Zulip: conversations have topics, and programs written for Zulip's API are
meant to work with it. It is licensed [Apache-2.0](LICENSE).

Whisperwell is based on Zulip. It is not affiliated with or endorsed by Zulip,
Kandra Labs or Slack.

> [!WARNING]
> **Not ready for production.** 0.1.0 and its previews are for trying Whisperwell out. Use made-up
> conversations, keep it off the internet, and don't move your team to it yet: no team uses it, and no
> person has reviewed its security, only [AI](docs/security/review-0.1.0.md). The
> [known gaps](docs/known-gaps.md) say what else is missing.

## Status

![A conversation about onboarding, with a list, a table and a mention](docs/screenshots/conversation.png)

| Inbox | Dark | Phone |
|---|---|---|
| ![Unread conversations by channel and topic](docs/screenshots/inbox.png) | ![A channel with its topics and highlighted code](docs/screenshots/dark.png) | ![The same conversation in a narrow window](docs/screenshots/phone.png) |

| Search | Settings |
|---|---|
| ![Messages with a word that is marked, and fields for where, from whom and with what](docs/screenshots/search.png) | ![Rules for editing and deleting messages](docs/screenshots/settings.png) |

The people in the pictures are made up.

**[The first preview](https://github.com/occupysaas/whisperwell/releases/tag/v0.1.0-rc.1), 0.1.0-rc.1, is out.** You can sign in, manage people, groups and channels, and read,
write, edit and delete messages with mentions, emoji, files and reactions, in 31 languages. Done
since, and coming with 0.1.0: search, moving messages, notifications in the browser and by
email, profiles with pictures, bots, messages that are sent later, moving from [Zulip](docs/import-from-zulip.md) or [Slack](docs/import-from-slack.md), and [programs made for Slack](docs/slack-programs.md). **Still missing:** phone apps, calls
and more, in [known gaps](docs/known-gaps.md). The [roadmap](docs/paths/README.md) lists what is planned and
what you can build, and the [design](docs/superpowers/specs/2026-12-29-whisperwell-roadmap-design.md)
says why.

**We would like to hear what you think of it:** what is hard to find, what surprised you,
what you missed. [Open a suggestion](https://github.com/occupysaas/whisperwell/issues/new?template=suggestion.yml).

## Try it

You need Docker or Podman with Compose. In a copy of this repository:

```bash
docker compose up -d --build
docker compose run --rm whisperwell demo
```

The second command asks for a password, and fills the empty server with made-up people
and conversations. Then open <http://127.0.0.1:8080> and sign in as `ada@example.com`, or
as the others in private windows. To start with an empty server instead:

```bash
docker compose run --rm whisperwell add-user -email you@example.com -name "Your name" -admin
```

If something else uses that port, set `WHISPERWELL_PORT`. `whisperwell help` lists
every setting, and [compose.yaml](compose.yaml) passes on the usual ones.

## Install a release

[The releases](https://github.com/occupysaas/whisperwell/releases) are previews so far, and [not for production](#whisperwell). We support
Docker Compose, which we recommend, and the program for Linux.

### With Docker Compose

The text of each release has the commands: they fetch its `compose.yaml` into an empty
folder, write the version into `.env`, start it and add your account. Other settings
go into `.env` too. Only your own computer can reach it at first.

### Let others reach it

That needs a proxy with HTTPS in front. With Docker Compose, Caddy can do it and gets the
certificate by itself, if the name leads to your server and ports 80 and 443 are open. Put this into
`compose.override.yaml`, beside `compose.yaml`, with your own name. If you have that file already, add
these parts to it and keep what is there:

```yaml
services:
  caddy:
    image: docker.io/library/caddy:2
    restart: unless-stopped
    command: caddy reverse-proxy --from chat.example.com --to whisperwell:8080
    ports: ["80:80", "443:443"]
    volumes: ["caddy:/data"]

networks:
  default:
    ipam:
      config: [{subnet: 172.30.80.0/24}]

volumes:
  caddy:
```

Add this to `.env`, then run `docker compose down` and `docker compose up -d`. Your data stays:

```bash
WHISPERWELL_URL=https://chat.example.com
WHISPERWELL_PROXIES=172.30.80.0/24
```

With another proxy, set `WHISPERWELL_PROXIES` to the network that it connects from. One address needs `/32` at
its end, such as `127.0.0.1/32`, or `/128` for IPv6. **Don't leave it out:** without it nobody knows who is guessing passwords, and the limits on that are
weaker. The proxy has to add the visitor's address to `X-Forwarded-For`, and to allow requests that take a minute, because
programs wait up to 55 seconds for new messages.

### Install the program for Linux

For amd64 and arm64, with a PostgreSQL 18 of your own. The archive has one program,
with the web app in it, and the licences of everything in it. Check it and unpack it:

```bash
gh attestation verify whisperwell_0.1.0-rc.1_linux_amd64.tar.gz --repo occupysaas/whisperwell \
  --signer-workflow occupysaas/whisperwell/.github/workflows/release.yml
tar -xzf whisperwell_0.1.0-rc.1_linux_amd64.tar.gz
sudo install whisperwell_0.1.0-rc.1_linux_amd64/whisperwell /usr/local/bin/
```

Make a database. The first command asks for a password for it:

```bash
sudo -u postgres createuser --pwprompt whisperwell
sudo -u postgres createdb --owner whisperwell whisperwell
```

Put the settings into `/etc/whisperwell.env`, which only root may read
(`sudo chmod 600 /etc/whisperwell.env`):

```bash
WHISPERWELL_DATABASE_URL=postgres://whisperwell:PASSWORD@127.0.0.1:5432/whisperwell
WHISPERWELL_URL=https://chat.example.com
WHISPERWELL_PROXIES=127.0.0.1/32
```

With systemd, `/etc/systemd/system/whisperwell.service` runs it:

```ini
[Unit]
Description=Whisperwell
After=network-online.target postgresql.service
Wants=network-online.target

[Service]
EnvironmentFile=/etc/whisperwell.env
ExecStart=/usr/local/bin/whisperwell
DynamicUser=yes
ProtectSystem=strict
ProtectHome=yes
NoNewPrivileges=yes
Restart=on-failure
TimeoutStopSec=50

[Install]
WantedBy=multi-user.target
```

Start it, then add your account. This asks for a password:

```bash
sudo systemctl enable --now whisperwell
sudo sh -c 'set -a; . /etc/whisperwell.env; whisperwell add-user -email you@example.com -name "Your name" -admin'
```

It listens on `127.0.0.1:8080`. Put a proxy with HTTPS in front. `WHISPERWELL_PROXIES` above fits one on the
same computer; see [Let others reach it](#let-others-reach-it) for others. After a change of the settings, run
`sudo systemctl restart whisperwell`.

## Copy the data

Everything is in the database, unless you keep files in a bucket. In the folder with
`compose.yaml`:

```bash
copy=$(mktemp "whisperwell-$(date +%Y-%m-%d)-XXXXXX")
docker compose exec -T db pg_dump -U whisperwell -Fc whisperwell > "$copy" &&
  docker compose exec -T db pg_restore --list < "$copy" > /dev/null &&
  echo "$copy is complete"
```

Each copy has a name of its own, so a new one that fails leaves the last good one alone. **Without the last line the copy is no good.**
For a database of your own, use `pg_dump -Fc "$WHISPERWELL_DATABASE_URL"` and `pg_restore --list` in the same way.

The copy has everyone's data, so keep it as safe as the server. It doesn't have your
settings: copy `.env` or `/etc/whisperwell.env` too. **With a bucket, copy the database first, then the
bucket.** Objects never change, and one stays for 7 days after its file is deleted
(`WHISPERWELL_S3_KEEP_DAYS`). So a bucket that is copied within that time has every file that the database names.

## Upgrade

The new version changes the database when it starts, and an older version then refuses
it. So the only way back is a copy. **Stop Whisperwell before making it**, or what people
write after the copy is lost on the way back:

```bash
docker compose stop whisperwell
```

[Copy the data](#copy-the-data), and go on only if it says that the copy is complete. If not, `docker compose start whisperwell` brings the
old version back. Then put the `compose.yaml` of the new release in place, set `WHISPERWELL_VERSION` in
`.env`, and run `docker compose up -d`. For the program: stop the service, copy the database,
install the new program, and start the service.

To go back, [restore the copy](#restore-a-copy) with the old version.

## Restore a copy

This brings a copy back beside the old server, so you can look at it before you
switch. Use the version that the copy is from, or a newer one. **It has nothing that people
wrote after the copy was made.** To move without losing anything, stop Whisperwell before you copy, and don't start the old one again.

Settings that are exported in your terminal win over `.env`, and could connect the restored server to the real
bucket or mail server. So this has to print nothing. If it prints something, use a new terminal without them:

```bash
env | grep -E '^(WHISPERWELL|COMPOSE)_'
```

1. Make a new, empty folder with the `compose.yaml` of that version, and a `.env` with
   **only** this. Without your other settings it sends no email:

   ```bash
   COMPOSE_PROJECT_NAME=whisperwell-restored
   WHISPERWELL_PORT=8081
   WHISPERWELL_VERSION=0.1.0-rc.1
   ```

   With a bucket, add its `WHISPERWELL_S3_` settings, but **for a copy of the bucket, never the same one**: two
   servers on one bucket delete each other's files.
2. The name `whisperwell-restored` keeps it away from the old server's data, so every command here says it. This has to print
   nothing; if it does, choose another name everywhere:

   ```bash
   docker volume ls -q --filter name=whisperwell-restored
   ```

   Then, in the new folder, fill the empty database before Whisperwell starts:

   ```bash
   docker compose -p whisperwell-restored up -d --wait db &&
     docker compose -p whisperwell-restored exec -T db pg_restore -U whisperwell -d whisperwell --exit-on-error < /path/to/the-copy.dump &&
     docker compose -p whisperwell-restored up -d
   ```
3. Look at it: sign in at <http://127.0.0.1:8081> as before. With a bucket,
   `docker compose -p whisperwell-restored run --rm whisperwell check-files` lists files that are missing. Without one they are in the database.
4. Switch over: run `docker compose down` in the old folder, which keeps its data. In the new one, put your other
   settings and the old port into `.env`, but keep `COMPOSE_PROJECT_NAME`. If you run Caddy as above, copy
   `compose.override.yaml` too. Then run `docker compose -p whisperwell-restored up -d`.

The old server's data stays until you delete it. For a database of your own, make a second
database, run `pg_restore --exit-on-error --no-owner -d "$NEW_DATABASE_URL" the-copy.dump`, and start
the program with it on another `WHISPERWELL_ADDR`.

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
