# M9: Link previews

Issue: [#20](https://github.com/occupysaas/whisperwell/issues/20). The maintainer asked
for work on my own recommendations, so Claude settled this design. The maintainer
hasn't read it.

## What it is for

Someone links a page, and the others see what it is about without opening it: the
title, a few words and a picture.

## Decisions

**Off by default, as in Zulip.** An administrator turns it on for everyone with
`inline_url_embed_preview`. When it's on, our server opens each page that people link.
The site then learns that someone here has its address, and a link that works only once
(to confirm something, for example) is used up. The setting says so.

**Nobody sees what a stranger couldn't.** The server opens pages without signing in
anywhere, so a preview holds only what the site shows to everyone. A page that needs
signing in stays a plain link. This is also the rule for Gidora, Sophidora and
Servidora: their public pages have previews, and the others don't. Previews for each
reader, with what that person may open there, need those apps to ask us who reads. That
belongs to B3.

**Only the internet, and sites that are listed.** `internal/outbound` refuses addresses
in local networks, for each redirect too. Only ports 80 and 443 are used. Our other apps
often are in the local network: whoever runs the server lists them in
`WHISPERWELL_PREVIEW_SITES`, such as `https://gidora.example.com`. Listing a site says
that everyone here, guests too, may see what it shows without signing in.

**The page is opened after the message was sent.** Sending never waits. The message
changes once when the preview is there, with an `update_message` that has
`rendering_only`. A failed page is tried once, and its link stays as it is.

## Approaches

1. **Add the preview to the saved HTML, at its end** (chosen). Zulip puts previews there
   too, so programs for Zulip can show them, and the message isn't formatted again.
2. Format the whole message again, as Zulip does. That could change mentions and names
   long after the message was sent.
3. Keep previews apart and let our app draw them. No program for Zulip would see them.

## Which links

Links to `http` and `https` addresses of other sites, at most 2,000 characters long,
without a name or password in them. At most 5 in a message: with more, the first 5. None
from quotes and spoilers, in messages of bots and notices, or in messages from before.

## What is read

At most 5 redirects and the first 2 MiB of HTML, in 10 seconds with the picture. The title and description come
from `og:title` and `og:description`, otherwise from `<title>` and
`<meta name="description">`. They're plain text on one line of at most 200 and 400
characters. A page has a preview if it has a title, and a description or a picture.
Pages with a field for a password in what was read have none, because they ask to sign in.

The picture is `og:image`: at most 5 MiB, read by the decoders of uploaded files, and
saved again as a new small one. The limits for the work are those for uploads. Readers get it from our server, so the other site never
sees them. Its address can't be guessed, and it needs a session or an API key.

Each page is opened at most once an hour. Each server works on four messages at a time.
Others that link the same page wait for the answer.

## Different from Zulip

- Zulip shows no preview without a picture. Ours does, with an empty picture for
  programs, because issues and documents seldom have one.
- No oEmbed: it brings other sites' HTML into messages, which our page rules forbid.
- Not built: previews while writing (`populate_url_embed_data`), hiding them in one
  message (`hide_link_previews`), and playing videos.

## Data

- `link_pages`: what was read, or that nothing was. Unused ones go after a day.
- `link_jobs`: messages whose links wait. Each message has one, and an edit replaces it.
  Several servers can work at once. One that stops leaves its messages to
  the others, and after five tries that didn't finish a message gets no previews.
- `message_link_pages`: which message uses which page. It goes with the message, and the
  pages' pictures stay as long as it does.

## Tests

Without the internet: a test site on this computer, which is listed. Refusals are tested
with addresses that lead to this computer without being listed, directly and by redirect.
