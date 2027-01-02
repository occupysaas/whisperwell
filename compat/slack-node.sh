#!/usr/bin/env bash
# Asks a running Whisperwell with Slack's libraries for Node (@slack/web-api and @slack/socket-mode, MIT), unchanged: only
# the address and the token are ours. CI runs it. Needs go, curl, node and npm. The library is only
# installed here, without its scripts.
#
# Settings, from the environment:
#   WHISPERWELL_DATABASE_URL  a database that nobody uses
set -euo pipefail
cd "$(dirname "$0")/.."
: "${WHISPERWELL_DATABASE_URL:?}"

address=127.0.0.1:18593
work=$(mktemp -d)
server=
finish() {
	status=$?
	[ -z "$server" ] || kill "$server" || true
	[ "$status" = 0 ] || cat "$work/whisperwell.log" || true
	rm -rf "$work"
	exit "$status"
}
trap finish EXIT

password="correct horse battery $RANDOM"
npm install --prefix "$work" --ignore-scripts --no-audit --no-fund --silent @slack/web-api@8.10.0 @slack/socket-mode@3.2.1
go build -o "$work/whisperwell" ./cmd/whisperwell
WHISPERWELL_ADDR=$address "$work/whisperwell" >"$work/whisperwell.log" 2>&1 &
server=$!
curl -fsS --retry 30 --retry-delay 1 --retry-connrefused "http://$address/healthz"
echo
printf '%s\n' "$password" | "$work/whisperwell" add-user -email slack@example.com -name "Slack Test"
export password

cat >"$work/check.mjs" <<'NODE'
import assert from 'node:assert/strict'
import { LogLevel, WebClient } from '@slack/web-api'
import { SocketModeClient } from '@slack/socket-mode'

const site = process.argv[2]
const signIn = await fetch(`${site}/api/v1/fetch_api_key`, { method: 'POST', body: new URLSearchParams({ username: 'slack@example.com', password: process.env.password }) })
const { api_key: key } = await signIn.json()
const warned = []
const logger = { debug() {}, info() {}, warn: (...text) => warned.push(text.join(' ')), error() {}, setLevel() {}, getLevel: () => LogLevel.WARN, setName() {} }
const slack = new WebClient(key, { slackApiUrl: `${site}/slack/api/`, logger })

const me = await slack.auth.test()
const { channel } = await slack.conversations.create({ name: `library-${Date.now()}` })
const sent = await slack.chat.postMessage({ channel: channel.id, text: 'fallback', username: 'Robot', blocks: [{ type: 'section', text: { type: 'mrkdwn', text: '*Build* 12 <https://example.com|failed>' } }] })
assert.ok(warned.some((text) => text.includes('username has no effect')), warned.join('\n'))
await slack.chat.postMessage({ channel: channel.id, text: `<@${me.user_id}> looks`, thread_ts: sent.ts })
await slack.reactions.add({ channel: channel.id, timestamp: sent.ts, name: 'eyes' })
const uploaded = await slack.filesUploadV2({ channel_id: channel.id, thread_ts: sent.ts, initial_comment: 'The log', file_uploads: [{ filename: 'a.txt', file: Buffer.from('one') }, { filename: 'b.txt', file: Buffer.from('two') }] })
assert.equal(uploaded.files[0].files.length, 2)

const { messages } = await slack.conversations.history({ channel: channel.id })
assert.equal(messages.length, 1)
assert.equal(messages[0].text, '*Build* 12 <https://example.com|failed>')
assert.equal(messages[0].reply_count, 2)
assert.deepEqual(messages[0].reactions.map((one) => one.name), ['eyes'])
// Its pages follow our cursors.
const thread = []
for await (const page of slack.paginate('conversations.replies', { channel: channel.id, ts: sent.ts, limit: 1 })) thread.push(...page.messages)
assert.equal(thread.length, 3)
const file = thread[2].files[0]
const body = await fetch(file.url_private, { headers: { Authorization: `Bearer ${key}` } })
assert.equal(await body.text(), 'one')

await assert.rejects(slack.chat.postMessage({ channel: 'C00000ZZZZ', text: 'x' }), (error) => error.data.error === 'channel_not_found')
await assert.rejects(slack.apiCall('admin.users.list'), (error) => error.data.error === 'unknown_method')
await assert.rejects(new WebClient('xoxb-wrong', { slackApiUrl: `${site}/slack/api/`, logger }).auth.test(), (error) => error.data.error === 'invalid_auth')

// A bot hears of messages over a connection, also after that was interrupted.
const post = async (path, body) => {
  const answer = await fetch(site + path, { method: 'POST', headers: { Authorization: 'Basic ' + btoa(`slack@example.com:${key}`) }, body: new URLSearchParams(body) })
  return answer.json()
}
const made = await post('/api/v1/bots', { short_name: 'socket', full_name: 'Socket' })
const bot = new WebClient(made.api_key, { slackApiUrl: `${site}/slack/api/`, logger })
const signedIn = await fetch(`${site}/whisperwell/1/session`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ email: 'slack@example.com', password: process.env.password }) })
const cookie = signedIn.headers.getSetCookie().map((one) => one.split(';')[0]).join('; ')
const settings = await fetch(`${site}/whisperwell/1/bots/${made.user_id}/slack`, { method: 'POST', headers: { Cookie: cookie, 'Content-Type': 'application/json' }, body: JSON.stringify({ events: ['message.channels', 'app_mention'] }) })
const { appToken } = await settings.json()
assert.ok(appToken, String(settings.status))
await bot.conversations.join({ channel: channel.id })
const socket = new SocketModeClient({ appToken, logger, clientOptions: { slackApiUrl: `${site}/slack/api/` } })
const heard = []
const wakers = []
socket.on('message', async ({ event, ack }) => {
  await ack()
  heard.push(event.text)
  wakers.splice(0).forEach((wake) => wake())
})
const hear = async (text) => {
  const late = setTimeout(() => { console.error('not heard:', text, heard); process.exit(1) }, 20_000)
  while (!heard.includes(text)) await new Promise((wake) => wakers.push(wake))
  clearTimeout(late)
}
await socket.start()
await slack.chat.postMessage({ channel: channel.id, text: 'over the socket' })
await hear('over the socket')
await socket.disconnect()
await slack.chat.postMessage({ channel: channel.id, text: 'while away' })
await socket.start()
await hear('while away')
assert.equal(heard.length, 2)
await socket.disconnect()
console.log("Slack's libraries for Node work with", me.url)
process.exit(0)
NODE
node "$work/check.mjs" "http://$address"
