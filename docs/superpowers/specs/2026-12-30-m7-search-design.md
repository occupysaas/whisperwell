# M7: Search and filters

Item: [M7](../../paths/m7-search.md). Settled by Claude on the maintainer's standing instruction, not read by them yet.

## The open question: PostgreSQL is enough

Measured on 2026-12-30 with ten million made-up messages in 500 channels, 4 to 24 words each, in which the word of rank r has a chance of about 1/r. PostgreSQL 18 with its usual settings, on one computer with an NVMe disk and a warm cache, one search at a time. The index had 448 MB, beside 2.8 GB of messages.

| Search | One query, as PostgreSQL plans it | In two steps |
|---|---|---|
| A rare word | over 15 s | 63 ms |
| A word in about 1 of 2,500 messages | 1 s | 283 ms |
| A word in half of all messages | under 1 ms | under 1 ms |
| Two frequent words | 0.2 to 0.8 s | 234 ms |
| A frequent word, for someone with two small channels | 164 to 284 ms | 215 ms |

The one query is slow because PostgreSQL expects matches soon and walks through all messages from the newest. So a search does this:

1. Look through the newest 50,000 messages before the anchor. A frequent word has enough matches there.
2. If that gives too few, find all matches with the index, in a materialized part of the query, and take the newest of them.

After an anchor it does the same in the other direction. A search ends after 5 seconds with an error that says so.

## What matches

- The words that a reader sees: the text without HTML, and the topic. Not the addresses behind links.
- Capitals and accents make no difference. All words have to be there, in any order.
- **A word matches where it begins**, so `deploy` finds `deployment`. For English, a word also matches its other forms, as in Zulip: `deployed` finds `deploy`.
- Chinese, Japanese and Thai have no spaces, so each two neighbouring characters count as a word. One character alone is found too. Zulip doesn't find these without an extension of PostgreSQL.
- Text in quotation marks has to be there as it is, apart from capitals and accents.
- Signs alone, such as `!!!`, find nothing.

Go splits the text, for messages and for searches alike, and PostgreSQL adds the English stems. The words are saved with the message in a `tsvector` with a GIN index, in the same transaction, so a new or edited message can be found at once, and a deleted one can't. Messages from before the update get theirs in small steps after the server starts. Until that is done, older ones are missing, and the log says how far it is.

## What someone finds

Only what they may read, by the same function as everywhere else. Search never says how many matches there are elsewhere, and an error never depends on a message that someone can't read. A search in a channel looks at everything there that they may read. Without a channel or `channels:public` it looks at what they received, as in Zulip.

## The rest of Zulip's filters

- `search`, also several and negated, together with all other filters. `match_content` and `match_subject` have the matches marked with `<span class="highlight">`, in HTML that stays valid.
- `has:link`, `has:image`, `is:alerted` and `mentions`, which are refused until now. `is:alerted` finds nothing until there are alert words.
- `GET /messages/matches_narrow`.

## Not here

The page to search from (W4), search inside files, ranking by relevance: the newest comes first, as in Zulip.
