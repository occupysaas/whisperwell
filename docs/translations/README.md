# Translations

The texts of the web app and the emails are in `web/src/locales/`, one file for
each of 31 languages. Give every new text to all of them.

No person who speaks these languages has reviewed them yet. Two AI models from
different companies work on them instead, as in Gidora:

1. **Claude writes** each new text, with the words that the language already uses.
2. **Codex verifies** it: it translates the text back without looking at the
   English, knowing only where the text appears, and then compares the meanings.
3. **A program checks** what a program can. `npm run check:locales` in `web/`
   refuses missing placeholders, other words for an agreed term, informal
   address, wrong numbers and quotation marks, and English left in place.

Corrections from people who speak a language are very welcome and win over all three.

When a review finds a mistake that could come back, add a rule to
[`translation-rules.json`](../../web/scripts/translation-rules.json). When a new
term appears, such as "channel", add the agreed word for it there. If a text could be
read in two ways, explain it in `web/src/locales/notes.json`.

In `web/`:

- `npm run missing -- pl` lists the texts that a language lacks or whose English changed.
- `npm run reviewed -- pl key1 key2` marks texts as checked against today's English.
- `npm run check:locales` checks every language.

English, German, French, Brazilian Portuguese and Hebrew must be complete, or the
check fails. In the others a missing text appears in English.
