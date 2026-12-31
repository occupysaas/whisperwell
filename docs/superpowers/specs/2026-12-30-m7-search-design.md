# M7: Search and filters

Item: [M7](../../paths/m7-search.md). Settled by Claude on the maintainer's standing instruction, not read by them yet.

## The open question: PostgreSQL is enough

Measured on 2026-12-30 through the server, with ten million made-up messages of 4 to 24 words in 5 channels and in direct messages. The word of rank r has a chance of about 1/r. PostgreSQL 18 with its usual settings, on one computer with an NVMe disk, one search at a time, the middle of three times. The index of the words had 500 MB.

| Search | Time |
|---|---|
| A rare word, a word in about 1 of 1,000 messages, a frequent word, a word in half of all messages, or no match | 59 to 175 ms |
| Two frequent words | 163 ms |
| A rare or common word in a channel with 10,000 messages | 38 to 241 ms |
| In a topic, or among starred messages | 9 to 14 ms |
| A word in half of all messages, together with a rare one | 1.6 s, and up to 3.6 s on a busy computer |
| A phrase of two frequent words that hardly anybody wrote | 4 s, with only the first matches |

The first search for something also reads from the disk and took up to half a second. PostgreSQL's own plan for one query took over 15 s for a rare word, because it expects matches soon and walks through all messages from the newest. So a search does this:

1. In at most 50 channels and conversations, or among someone's flagged messages: look through the newest 2,000 messages there. If there are no more, that's the answer.
2. Look through the newest 50,000 messages of the server. A frequent word has enough matches there.
3. If that gives too few, find all matches with the index and take the newest of them. The index also has the channel or conversation of each message, so that a small one is found quickly.

If the third step takes too long, the answer has what the second one found and says that there may be more.

The last two rows of the table read very many matches. With ten million messages we accept that. The page then asks for fewer or other words.

Searches together use at most half of the connections to the database, so that others don't wait for them.

For M6: a message that moves to another channel has to be indexed again in the same transaction, because the index has its channel.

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
