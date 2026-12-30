// Takes the pictures of the README. It fills an empty server with made-up people and
// conversations, so never run it against a real one:
//   node scripts/screenshots.mjs http://127.0.0.1:8080 ada@example.com PASSWORD ../docs/screenshots
import { chromium } from '@playwright/test'

const [site, email, password, folder] = process.argv.slice(2)
const browser = await chromium.launch()
const anonymous = () => browser.newContext({ baseURL: site, viewport: { width: 1280, height: 800 }, deviceScaleFactor: 2 })

async function ask(who, method, path, form) {
  const answer = await who.request[method](path.startsWith('/whisperwell') ? path : `/json${path}`, form && (path.startsWith('/whisperwell') ? { data: form } : { [method === 'get' ? 'params' : 'form']: form }))
  if (!answer.ok()) throw new Error(`${path}: ${await answer.text()}`)
  return answer.status() === 204 ? undefined : answer.json()
}

const ada = await anonymous()
await ask(ada, 'post', '/whisperwell/1/session', { email, password })
const people = { ada }
for (const name of ['Mei Tanaka', 'Noam Levy', 'Rosa Marín', 'Omar Diaz', 'Ines Prado']) {
  const first = name.split(' ')[0].toLowerCase()
  await ask(ada, 'post', '/invites', { invitee_emails: `${first}@example.com`, stream_ids: '[]', notify_referrer_on_join: 'false' })
  const { invites } = await ask(ada, 'get', '/invites')
  const { token } = await ask(ada, 'post', `/whisperwell/1/invitation/${invites.find((i) => i.email === `${first}@example.com`).id}/link`)
  people[first] = await anonymous()
  await ask(people[first], 'post', '/whisperwell/1/join', { token, name, password })
}
const { members } = await ask(ada, 'get', '/users')
const id = (first) => members.find((m) => m.full_name.toLowerCase().startsWith(first)).user_id
const everyone = JSON.stringify(Object.keys(people).map(id))

const channels = {}
for (const [name, description] of [['design', 'How it looks and feels'], ['engineering', 'Building and running it'], ['kitchen', 'Lunch, plants and birthdays'], ['support', 'Questions from customers']]) {
  channels[name] = (await ask(ada, 'post', '/channels/create', { name, description, subscribers: everyone })).id
}
const say = async (who, channel, topic, content) => (await ask(people[who], 'post', '/messages', { type: 'channel', to: String(channels[channel]), topic, content })).id
const tell = (who, to, content) => ask(people[who], 'post', '/messages', { type: 'direct', to: JSON.stringify(to.map(id)), content })

await say('omar', 'kitchen', 'Friday lunch', 'Noodles or dumplings on Friday?')
await say('rosa', 'kitchen', 'Friday lunch', 'Dumplings :heart:')
await say('ines', 'support', 'Export takes too long', 'A customer with 40,000 rows waits about a minute. Is that expected?')
await say('noam', 'support', 'Export takes too long', 'No. I can look at it this afternoon.')
await say('omar', 'engineering', 'Release 2.4', 'All checks pass. I’ll tag it after lunch.')
await say('noam', 'engineering', 'Release 2.4', 'The migration takes 3 seconds on a copy of our data:\n```sql\nALTER TABLE orders ADD COLUMN shipped_at timestamptz;\n```')
await say('mei', 'engineering', 'Flaky upload test', 'It failed again tonight. The test waits for a fixed time, so I’m changing it to wait for the event.')
await say('mei', 'design', 'New onboarding', 'I tried the first three screens with five people. **What I saw:**\n\n1. Everyone found *Create a project* at once\n2. Three of five skipped the tour\n3. Nobody noticed the link to import')
await say('rosa', 'design', 'New onboarding', 'Then let’s drop the tour, and put the import where they look first.')
const plan = await say('noam', 'design', 'New onboarding', '> Nobody noticed the link to import\n\nWe could offer it on the empty project page:\n\n| Page | Before | After |\n|---|---|---|\n| Welcome | Tour | Create a project |\n| Empty project | Nothing | Import or start |')
const last = await say('mei', 'design', 'New onboarding', 'I like it. @**Ada Bello** can you check the wording? The plan is in #**engineering>Release 2.4**.')
for (const [who, message, emoji] of [['ada', plan, 'thumbs_up'], ['rosa', plan, 'thumbs_up'], ['omar', last, 'tada']]) await ask(people[who], 'post', `/messages/${message}/reactions`, { emoji_name: emoji })
await tell('rosa', ['ada'], 'Do you have ten minutes before the review?')
await tell('mei', ['ada', 'noam'], 'I moved our call to 15:00.')

async function shoot(name, path, { theme = 'light', width = 1280, height = 800, ready } = {}) {
  const page = await ada.newPage()
  await page.setViewportSize({ width, height })
  await page.addInitScript((t) => {
    localStorage.setItem('whisperwell.locale', 'en')
    localStorage.setItem('whisperwell.theme', t)
  }, theme)
  await page.goto(path)
  await page.getByText(ready).first().waitFor()
  await page.evaluate(() => document.fonts.ready)
  await page.screenshot({ path: `${folder}/${name}.png`, animations: 'disabled' })
  await page.close()
}
// The inbox first, as opening a conversation marks it as read.
await shoot('inbox', '/', { ready: 'Friday lunch' })
await shoot('dark', `/channel/${channels.engineering}`, { theme: 'dark', ready: 'All checks pass' })
await shoot('conversation', `/channel/${channels.design}?topic=New+onboarding`, { ready: 'check the wording' })
await shoot('phone', `/channel/${channels.design}?topic=New+onboarding`, { width: 390, height: 780, ready: 'check the wording' })
await browser.close()
