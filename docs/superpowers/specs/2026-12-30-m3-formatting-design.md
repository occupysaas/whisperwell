# M3: Message formatting

Design for [M3](../../paths/m3-formatting.md), issue #14.

**Status:** drafted by Codex and settled by Claude under the maintainer's standing permission (2026-12-30). The maintainer hasn't read it yet.

## Intent

A message looks the same in the preview, the event and the history. Programs can still ask for the original text. Only sending can mention someone or make them follow a topic. No part of a message can run code in the reader's browser.

## Which Markdown

| Base | What it buys | What we have to do |
|---|---|---|
| CommonMark in Go, for example goldmark | Lists, tables, links and a tree to work on | Replace rules that have already decided where a list, emphasis or a link ends. Extensions alone can't recover lost text |
| **Translate Zulip's rules into Go** (chosen) | We control the order in which they apply | Write the ordinary block and inline rules too. Zulip relies on Python-Markdown for some of them |

At the [pin](../../upstream.md), `underscore_disabled` and `underscore_strong_disabled` leave both kinds of underscores alone. A newline in `tex_inline_prohibited_newline` breaks the line and leaves the dollars. `list_codeblock_interference` and `spoilers_block_quote` test which block owns the next line. These decisions come before writing HTML. This is a reading of the cases. Neither base has been run against them here.

Start with `zerver/lib/markdown/{__init__,fenced_code,priorities}.py`. Translate the message rules only. Derive the missing behavior from the cases and the real server. Keep source positions through block parsing. Parse inlines in Zulip's order, leaving code alone. Look up names in batches. One walk of the finished tree gives the HTML and the sets of mentions.

## How we know it agrees

| Test | What it catches |
|---|---|
| Zulip's fixture alone | Exact whitespace, escaping and many small interactions. It can't tell who receives a flag |
| A real Zulip alone | The whole answer, with rights, settings and events. Hard to tell which rule broke |
| **Both** (chosen) | A small failing example and a check of what programs see |

- Bring over `zerver/tests/fixtures/markdown_test_cases.json` as a raw string in a Go test file. That lets the file start with the full [notice](../../../CONTRIBUTING.md#ported-files) and keeps the JSON intact. Keep original notices on every adaptation.
- Run all 205 regular cases against `expected_output`, including backend-only cases and the emoticon setting. The 33 `marked_expected_output` values describe a different renderer. Check `text_content` where given. Expand all 82 link cases as Zulip's tests do. Compare bytes, including classes and spaces.
- Before each feature, record and inspect answers from the pinned server with `test/parity/record`. Regenerate the page. Compare preview, send, both kinds of read, events with and without Markdown, and a fresh registration. Map known identifiers inside HTML and widget data in `clean.go`. Never discard the HTML.
- A deliberate exception names the case, exact expected difference and reason. Keep fixture exceptions beside the test and API exceptions in `test/parity/differences.json`. Explain both in [decisions.md](../../compat/decisions.md). Fail on new, changed or unused exceptions. No skips for whole features.

## What can reach the browser

| Choice | Risk |
|---|---|
| Clean up HTML after joining strings | Every extension has to agree with the browser on where markup ends |
| **Write only from a checked tree** (chosen) | Each new kind of node needs a rule and a test |

One writer escapes text and quoted attribute values, including names, code and errors. Raw HTML is text. There is no node for trusted HTML. Check parent and child kinds too. Never nest links. Reject unknown output from a helper.

- Allow paragraphs, breaks, headings, lists, table parts, blockquotes, emphasis, strikeout, rules, links, code, preformatted text, spans, divisions and times. Each kind has fixed tags and attributes. Only links get `href`. Only times get a normalized `datetime`. Check numeric IDs, language names, emoji codes, accessible labels and each Zulip data attribute separately.
- Classes come from tables for that kind, including Pygments tokens. No arbitrary class, style, id, event handler, form, script, SVG or embedded document. Keep `default-src 'self'`. Serve styles locally. Never compile message text as a Vue template.
- Check the final address after entity decoding and template expansion. Accept the schemes that Zulip accepts except `file:`, local paths starting with a single slash and local fragments. Reject controls, whitespace and scheme-relative addresses. Escape once. Unsafe links stay text. Apply this to topic links too. No fetch.
- Start with M2's 10,000 characters, 32 levels, 20,000 nodes, 2,048 bytes per address and 512 KiB of output. Count during construction. Bound regex sizes, matches and total work across rules. Use Go's linear-time regexp package. Check cancellation in loops and database calls. Give rendering five seconds as at the pin. Kill overdue helper processes. Refuse a failed send atomically. Never return partial HTML.
- Fuzz parsing, serialization, links and helper replies. Reparse output as a browser fragment and check every node, namespace, attribute and address again. Seed with broken fences, entities, mixed-case schemes, fake classes, deep trees and the fixture. Test cancellation with an expired context. Browser tests check the resulting DOM and attempts to execute or fetch. No required timing tests.

## Who is mentioned

Check sending rights first. Resolve only what the sender may know. Missing and hidden names give the same text and no flag. Never expand a private name from a guessed number. A mention grants no access. Only active recipients get rows, including the sender where applicable.

| In the message | Who may use it | What is saved |
|---|---|---|
| `@**Ada**`, also with a number after a vertical bar or just the bar and number | Any sender. A supplied name must match the number. Require a number for ambiguous names | `mentioned` for Ada |
| `@*Team*` | Check the group's `can_mention_group`. Refuse a forbidden mention | `mentioned` for each member, including nested groups, once |
| `#**Tea**`, `#**Tea>Plans**` and message links | Anyone who knows the destination. Check access before filling in a topic or message | A narrow link only |
| `@**all**`, `everyone`, `stream`, `channel` in the same syntax | Up to 15 subscribers, any sender. Above that require `can_mention_many_users_group`, administrators by default | `stream_wildcard_mentioned` for each recipient |
| `@**topic**` | Same test on distinct participants, including this sender. Count authors and, from M8, people who reacted | `topic_wildcard_mentioned` for participants who receive it |

In direct messages there is no channel permission check. Test the channel wildcard against all participants and the topic wildcard against none. Record this edge case before building. Silent forms with an underscore after `@`, inactive people and mentions in quotes stay silent. Code produces none. Test both quote syntaxes, escapes, spoilers and overlaps.

- The pin expands groups into `mentioned` in `zerver/actions/message_send.py`. Don't invent a separate `group_mentioned` on send. Union flags in M5's `message_flags`. Append the older `wildcard_mentioned` once on the wire for either wildcard. Ordinary messages still write no recipient rows. A wildcard costs one per affected person. Insert in bulk.
- **`is:mentioned`** tests any of M5's four mention flags for the reader, even when muted or read. Add a partial index by person and message. Apply it inside the readable ranges before limits, including negation and flag operations. For events, take the reader's send-time flags before matching. Share the body only. Recheck access at delivery.
- **Unread** uses M5's `unread_msgs.mentions` and the details on marking unread. Personal and group mentions count even when muted. Wildcards count only where unmuted. Compare a resumed queue with a fresh registration after muting, leaving and losing history.
- **Follow** defaults on for active human recipients mentioned by name or group. Wildcards alone do nothing. Lock all affected people's topics in number order, including the sender. Apply `follow_own_topic`, then `set_topic` to followed unless explicitly muted or already followed. Recheck after locking. Preserve concurrent manual choices. Send M5's topic events. Only the sender's own policy belongs in the send answer. W4 adds the personal switch.

Test guests, bots, inaccessible groups, changed membership, protected history, 15 versus 16 and two simultaneous sends. Leave `mentions:<person>` to M7. It asks about someone else and needs separate access tests.

## Code and math

| Choice | What the reader gets |
|---|---|
| Have Vue do both | Other clients and API previews miss the result |
| **Render on the server** (chosen) | One result without a browser. The server has to bound the work |

**Code.** Go handles fences, aliases, shebangs, highlighted lines and escaping. Start with Go lexers for the fixture languages. Map tokens to a closed table of Pygments short classes inside Zulip's `codehilite` wrapper. Compare individual spans. Unknown languages get escaped code. A Go lexer cannot promise every Pygments token. Record each gap and extend coverage later.

**Math.** Go recognizes inline double dollars and fenced math. (Zulip shows fenced tex and latex as code, so we do too.) KaTeX itself runs inside the server in a JavaScript engine written in Go (goja), so nothing else has to be installed. It gets only the formula and the display mode, with trust off, fixed macros and limits for expansion, size and time. Its licence and speed are checked first. If it's too slow or can't run KaTeX, the source stays visible, as it does until then.

Choose MathML output for now. Parse it into a separate small tree of allowed math, row, token, fraction, root, script and table elements with checked numeric attributes. Forbid links, foreign HTML, inline styles, SVG and annotations other than the LaTeX source, which Zulip has too. Write it through the same checks. On invalid or unsupported math show escaped source with the error class. Zulip's full KaTeX HTML uses inline styles. Exact layout waits for a safe way to express those styles under this policy. Compare valid, invalid and hostile formulas. Record the HTML differences.

## Other formatting

- **Links.** Match Zulip's punctuation, balanced parentheses, email and local narrow links. Keep topics as text. For `topic_links`, take ordered linkifier matches before bare URLs, resolve overlaps and return text and URL in topic order. Direct messages have none.
- **Linkifiers.** Store ordered patterns and URL templates. Implement the five M3 operations in `api/operations.json`. Members with access can read them. Administrators change them. Validate named captures, template variables and expanded addresses. Reject unsupported patterns and empty matches. Publish `realm_linkifiers` at registration and on change. Reordering is atomic.
- **Emoji.** Use the pin's names, aliases, Unicode sequences and emoticon rules after checking the data's origins in `docs/THIRDPARTY`. Keep its notices. Use Unicode text with Zulip's labels and classes. No image set. Leave unknown names alone. Record differences where a glyph or licensed mapping is missing.
- **Time and spoilers.** Normalize valid timestamps to UTC in `time`. Leave invalid ones as text. Render spoiler header and body separately, including nested quotes. W1 localizes times and supplies the keyboard control and local styles. W2 calls `POST /messages/render` for preview. Neither needs another parser.
- **Polls.** Follow `zerver/lib/widget.py`. Keep the message body. Parse the first line after `/poll` as the question and remaining nonempty lines as options, stripping list markers. Save the initial widget submessage with its sender and return it on reads and events. Treat values as text. Preview creates nothing. Voting, general submessage writes and todo widgets need separate work.
- **`/me `** keeps M2's prefix test and raw text. Compare the HTML and `is_me_message` separately. Render channel and folder descriptions in a restricted mode without notifications or private lookups. Link previews and media fetches are M9.

## Where the result lives

| Choice | Cost |
|---|---|
| Render on every read | A page can have 5,000 messages. A rename can change who an old message appears to mention |
| **Save with the text** (chosen) | More space and a job to update old messages |

Add nullable `rendered_content` and `rendered_content_version` to `messages`. Keep `content` authoritative. Save the body, flags, poll and topic changes in one transaction. The separate insert in `internal/notices` saves it too. Notices never notify through markup.

Reads and events use the same saved body when `apply_markdown` is true. Raw answers stay as they are. Topic links are computed with the rules of the moment, once per distinct topic in an answer. The event cache counts the bytes of the HTML. A preview uses the rights of whoever asks, and saves nothing.

**Old messages keep their HTML when rules change.** It was right when it was written, and rendering again could give an old name to a new person. Only a version that turns out to be unsafe goes on a list in the code. Its messages are shown as escaped text, like those without any HTML, which is what all messages are today. So no job has to rebuild anything. M6 renders again when someone edits.

## Pull requests in order

Each includes its tests, parity cases, notices, API generation and decisions. Paths are under `internal/` unless given from the root.

| | Files |
|---|---|
| 1. The parser, not connected yet: tree, safe writer, blocks, inlines, quotes, spoilers, emoji, time, code, and Zulip's cases | `markup/` |
| 2. Storage, preview, reads, events, mentions with permissions, flags, following, `is:mentioned`, and the web app's styles | `store/migrations`, `messages/`, `notices/`, `events/`, `web/src/messages` |
| 3. Linkifiers and topic links | `markup/linkifiers.go`, `store/migrations`, `server/`, `messages/read.go` |
| 4. Polls as they are sent, and descriptions of channels and folders | `messages/`, `channels/` |
| 5. Math | `markup/math.go` |

## Settled questions

1. **Math** comes last and isn't needed for the other parts.
2. **Emoji:** only names and Unicode sequences whose licence is clear, and no pictures.
3. **Polls:** what is sent, and no voting. Voting needs an item of its own. **Changed on 2026-12-31:** voting comes along. A poll in which nobody can vote isn't much use, and it takes one more operation, `POST /submessage`, and its event. Everyone who can read a poll can vote for several options and add one. Only its author changes the question. Zulip's to-do lists stay out.
4. **Styles** are our own, for Zulip's class names, in both themes.
