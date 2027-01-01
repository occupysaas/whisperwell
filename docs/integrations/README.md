# Messages from the rest of the suite

| App | How it writes to a channel |
|---|---|
| Gidora | [Works now](gidora.md) |
| Sophidora, Servidora, SalesCompel, SereneHR, Greetwell | Can't send yet. Below is what they need |

Any other program that can send to Slack's incoming webhooks, to Zulip, or in Jira's or GitHub's format
works too.

## Make the address

In **Your account > Bots**, choose **Create bot** and the kind **For messages from another tool**. Then
choose the tool and the channel, and copy the address. It's shown once. Whoever has it can write as the
bot, so it belongs in the settings of the app and nowhere else.

## For those who build the other side

Send a `POST` with JSON to the address for **Another tool (Slack format)**, and add the topic to it:

```
https://chat.example.com/api/v1/external/slack_incoming?api_key=KEY&stream=Support&topic=T-1042%3A%20Can%27t%20sign%20in
```

```json
{"text": "*New ticket* from the website: <https://help.example.com/tickets/1042|T-1042>"}
```

`*bold*`, `_italic_`, `~struck~` and `<address|label>` are Slack's signs. An answer with the status 200 means that
it arrived, or that the address has a wrong channel and the bot's owner was told. Try again after 429 and 5xx, with
a pause that grows.

**One topic for each record.** Put its number first, then its title: `T-1042: Can't sign in`. Up to 60
characters are kept. Save the topic with the record when you first write, and use the same
one later, also when the title changes.

**Few messages by default.** A channel that gets every small change is one that people mute. Start with what
someone has to act on, and let administrators choose more:

| App | On by default |
|---|---|
| Sophidora | A page is published. A comment asks someone something |
| Servidora | A ticket is opened, gets an answer from outside, is late, or is solved |
| SalesCompel | A deal is won or lost, or moves to another owner |
| Greetwell | A visitor has arrived |
| SereneHR | Something waits for an approval |

**Only what everyone in the channel may know.** The channel has other readers than the record. Leave out records
and comments that only some people can open, and send a link instead of the content if you aren't sure.

**No mentions.** Write names as plain text. People who have to act get a notice from the app itself.

### SereneHR

It sends that something waits, and a link:

```json
{"text": "A request waits for approval: <https://hr.example.com/requests/88|open it>"}
```

It never sends a person's name together with a kind of leave, a reason or dates. It also never sends pay, health,
performance, or the end of an employment, not even to a private channel. Its topics have no names either.
