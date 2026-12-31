# M8: Reactions, emoji and files

Design for [M8](../../paths/m8-reactions-files.md), issue #19.

**Status:** settled by Claude under the maintainer's standing permission (2026-12-30). The maintainer hasn't read it yet.

## Intent

People react to messages, add their own emoji and share files. A file opens only for whoever uploaded it and whoever can read a message that has it, at the moment they ask.

## Files

### Who may open one

| Choice | What it means |
|---|---|
| Keep a "public" mark on each file, as Zulip does | Fast, but every change of a channel or message has to reset it. Zulip's weaknesses with files came from places like this |
| **Ask A1's rule each time** (chosen) | One query by `may_read` over the messages that have the file. Nothing goes stale |

- `message_files` ties messages to files. A row is written in the transaction that sends the message.
- **Only someone who may open a file can tie it to a message.** Otherwise, writing the address of someone else's file would give access to it. An address that isn't theirs stays plain text, and the sender isn't told whether it exists.
- Until M3 is connected, addresses are found in the text of the message. Then the formatter says which links there are, so that code and quotes are treated as Zulip does.
- A missing file and one that someone may not open give the same answer. Zulip tells them apart. This is recorded as a difference.
- When a message moves or its channel changes, nothing has to be done. When it's deleted (M6), its rows go too.

### Addresses

- `/user_uploads/<organization>/<random>/<name>`, with 144 random bits. The name is cleaned for the address, and the original is kept for display.
- `GET /api/v1/user_uploads/…` gives an address that works for 60 seconds without signing in, for apps that open files in another program. Its token is random, and only its hash is stored. Access is asked when it's made.
- `/user_uploads/download/…` always downloads.

### What a browser may do with a file

- Pictures (PNG, JPEG, GIF, WebP), sound, video and plain text are shown. **Everything else is downloaded**, including PDF, HTML and SVG. Zulip shows PDFs. They would need a weaker policy.
- The type of a picture comes from its content, never from the sender. Every answer has `nosniff`, a policy that allows nothing (`default-src 'none'; sandbox`) and `Cache-Control: private, no-cache`: a browser may keep a file, but asks each time whether the reader still may see it.
- Ranges work, so that video can be moved forward.

### Limits

| | Zulip | Whisperwell |
|---|---|---|
| One file | 100 MiB, can be changed | The same: `WHISPERWELL_MAX_FILE_MIB`. 0 turns uploads off |
| All files | No limit on one's own server | The same, or `WHISPERWELL_FILES_QUOTA_MIB` |
| Files in no message | Deleted after 5 weeks | The same |

An upload is read as a stream and stored in pieces of 1 MiB, so its size isn't held in memory. Uploads don't fall under the time limit of other requests, but one that stops for a minute ends. A person can have 5 uploads at the same time.

### Operations and events

`POST /user_uploads`, `GET /user_uploads/…`, `GET /attachments`, `DELETE /attachments/{id}` (only one's own), events of the type `attachment` to the owner, and in the state: `max_file_upload_size_mib`, `realm_upload_quota_mib`. The filter `has:attachment` works from then on. Resumable uploads (`tus`) aren't documented in Zulip's API, so they're left out.

## Pictures

| Choice | What it means |
|---|---|
| libvips, as in Zulip | More formats and WebP output, but a C library in the image, and a history of weaknesses |
| **Go's own decoders** (chosen) | PNG, JPEG, GIF and WebP. Memory-safe, nothing to install. Other formats are files to download |

- One size, as in Zulip: at most 840 × 560, as JPEG, or PNG if something is see-through. `server_thumbnail_formats` says so. Animated GIFs show their first frame, and the original when opened. Go's decoder can't read animated WebP, so it stays a link.
- The size in pixels is read before decoding. More than 40 million is a file without a preview, and so is one that would take more than 320 MiB to read, such as a large progressive JPEG without reduced colours. One picture is decoded at a time.
- The preview is made while uploading, before the file counts as arrived. So a picture has one from the start, or none.
- A preview has the same rule for access as its file.
- Location and camera data stay in the original, as in Zulip. Previews don't have them.
- Messages show pictures with Zulip's markup (`message_inline_image`), written by M3's safe writer.

## Emoji

- Names and Unicode sequences come from the table that M3 brings.
- **Own emoji:** members add them (`can_add_custom_emoji_group`), and administrators or whoever added one turn it off. Turned-off ones stay visible in old messages and reactions. Only administrators can replace a built-in name.
- The picture is fitted to 64 × 64 PNG. Animated GIFs keep their frames, up to 128 KiB after resizing. It's kept in the table of emoji, as it's small.
- Its address is random and works without signing in, as in Zulip, because apps and emails show it.
- Operations: `GET /realm/emoji`, `POST` and `DELETE /realm/emoji/{name}`, the event `realm_emoji`, and in the state `realm_emoji` and `realm_can_add_custom_emoji_group`.

## Reactions

- One row per message, person and emoji. The first name used for an emoji on a message stays, as in Zulip.
- Someone may react if they may read the message and its channel isn't archived. The check and the row are in one transaction, which locks the message.
- Events go to `audience(message)`, whose access is asked again on delivery. Reading a message gives all its reactions in the order they were added, loaded once for a page.
- Reacting to a topic can follow it, by M5's rules. The setting is off as in Zulip until U3 adds it.
- `has:reaction` works from then on.

## Checks

- One table of tests for files: owner, reader, someone who left, someone who joined later in a channel with protected history, guest, deactivated person, someone signed out, and an address copied into another message. Each asks for the file, its download, its preview and its temporary address.
- Uploads: too large, stopped halfway, wrong type, HTML that claims to be a picture, names with odd characters, several at once.
- Hostile pictures: huge sizes in the header, cut off, wrong headers, and a fuzz test.
- Comparison with a real Zulip for every operation and event.
- Browser tests come with W2, which builds what people see.

## Pull requests

1. Files: storing, access, addresses, limits, events, `has:attachment`.
2. Reactions and own emoji (after M3's formatter is merged).
3. Previews, and pictures in messages (after M3 is connected).
