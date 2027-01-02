# Where Whisperwell differs from Zulip's API

[coverage.md](coverage.md) lists the operations that work. This page says what
answers differently on purpose. Each roadmap item adds its own differences.

| What | Zulip | Whisperwell | Why |
|---|---|---|---|
| Move notices | Names and links for the channels and topics | Links use channel numbers and a generic label. Move events omit the old channel name for readers who cannot open it | Readers of the two channels can have different access |
| `content_html_diff` | Compares formatted HTML | Compares visible words, marking the changed middle with `highlight_text_deleted` and `highlight_text_inserted` | Escaping the words keeps the HTML valid even across tags. Formatting alone is left out |
| The text before an edit, in the event `update_message` | Always there | Only if `message_edit_history_visibility_policy` is `all` | Hidden history stays hidden from someone who reads events later |
| Several edits before a program asks for events | Each event has the text of its time | Each has the present text | Nobody sees a text again that was replaced |
| Deleting a message | Keeps a copy for recovery | Removes the message and history immediately | A backup is the only way to recover them |
| An operation that we don't have | Does it | 404 with the code `NOT_SUPPORTED`, which Zulip doesn't have | A 5xx answer would make programs try again and again |
| An address that Zulip doesn't have either | 404, sometimes a page | 404 with the code `BAD_REQUEST`, always JSON | A program can always read the answer |
| `zulip_feature_level` | Promises every feature up to that level | 517, although we leave some out | Programs choose what to send by this number, and Zulip's phone app refuses servers below 277 |
| `whisperwell_version` in the server settings | Doesn't exist | The server's real version | So that a program can tell |
| `realm_name`, `realm_icon`, `realm_description` | The organization's | Always the same, until W4. The icon comes from our server, not from gravatar.com | There is nowhere to set them yet, and another company shouldn't learn who uses the server |
| Fetching a key | Returns the account’s key | Each sign-in makes a separate 32-character key. At `/json/` the session chooses the account and the password is still required. Wrong passwords, inactive accounts and unknown addresses get the same refusal | A lost device can be signed out alone. A refusal must not reveal who has an account |
| Replacing a key | Changes the account’s key | Only the caller’s key changes, at `/api/v1/` | A session alone cannot get a lasting key |
| Provider sign-in on a phone | Returns the account’s key | The provider ID is in the path so the app can replace the query. We ask the provider to sign in again and return a separate key to the app without a browser session | Someone else can send a link that starts sign-in |
| Provider logout | No back-channel logout | A signed note ends earlier sessions and phone keys for that issuer and sign-in or subject, including replacement keys. Password sign-ins and script keys stay | Signing out of a provider does not deactivate the account |
| Account recovery | One shared API key | A password reset by link or an administrator removing provider links ends all sessions and keys. Changing the password with the current one leaves keys alone | Someone recovering an account may have lost control of a key too |
| Provider groups | No fixed key lifetime | A provider key ends seven days after sign-in if groups or administrator rights come from a provider, even if that setting starts later. Removing it or replacing the key never extends the week | Limit how long old group information can grant access |
| Desktop sign-in | Can use an external browser | Sign in within the desktop app. We refuse `desktop_flow_otp` | We support the phone handoff only |
| Key lifetime | No time limit | Program keys end after 90 days idle. We allow up to one extra minute because we save use once a minute. The least recently used makes room at 50. Keys made by hand have no such limits and need a password or a provider sign-in within ten minutes | Forgotten devices lose access. Infrequent scripts keep working |
| `/json/` without a session | Some operations work for visitors | 401 | We have no public channels for visitors |
| A request from another site to `/json/` | Needs a CSRF token | Refused by what the browser says about its origin, with the code `CSRF_FAILED` | The same protection as the rest of the server, without a token |
| `method` in a form, instead of the real method | Works | Ignored, and named in `ignored_parameters_unsupported` | A second way to say the same, which hides what a request does |
| The size of a request | 25 MB, and files of 100 MB unless it's set otherwise | 1 MB, or the configured file size (100 MiB unless `WHISPERWELL_MAX_FILE_MIB` says otherwise; 0 turns uploads off) | The limit of the rest of the server. A file is read as a stream |
| Rate limits | For each person | For wrong keys and password attempts | General API limits are still pending |
| The key of someone who is deactivated | "Account is deactivated" | "Invalid API key" | Deactivating someone deletes their keys, so the server no longer knows whose it was |
| `WWW-Authenticate` | `realm="zulip"` | `realm="whisperwell"` | Zulip's name isn't our brand |
| A wrong method | JSON that is sent as HTML, or nothing | JSON, sent as JSON | A program can always read the answer |
| A value that the server settings don't know | Says nothing | Named in `ignored_parameters_unsupported` | As for every other operation |
| Making someone an owner | They keep their password, sessions and keys | Becoming an owner ends the account's password, password links, sessions and keys | An administrator may have got into the account before, for example with a password link |
| The last owner | Only counts owners | Counts those who can sign in: with a password while they are on, or through a provider that is set up | An owner who can't sign in can't help anybody |
| An owner's email address, and bringing an owner back | An administrator can change it with the permission, and bring them back | Only an owner can | Whoever has the address can get into the account |
| Changing the address of an administrator who has a permission from the server | Everyone with the permission can | Only someone with the same permissions, and the permission ends sessions, keys and password links from before. The password and the links to providers stay, and the command says so | They could get into the account, and use a permission that the server didn't give them |
| Statuses and guests | Everyone's, unless the organization limits what guests see | Those of people with whom they share a channel or a conversation. What a program has already heard stays there until it registers again | The rule for who is online |
| Profile fields and guests | Everyone's, unless the organization limits what guests see | Those of people with whom they share a channel or a conversation | The rule for who is online |
| Links in profile fields, and the address of an account elsewhere | HTTP, HTTPS, FTP and FTPS, also with a name and password | HTTP and HTTPS, without them | Browsers no longer open the others. In `https://bank.example@other.example` the name looks like the site |
| An account elsewhere whose name is the site, or a part of it | Any text | A whole HTTP or HTTPS address, or one part of a name, or `… is not a URL` | It could lead to another site, or be a script |
| Data of a field, and answers in one request | Any number | 20,000 bytes with 50 characters for the key of a choice, and 100 answers | Every program gets all of them |
| Links to channels in formatted profile fields | For public channels | None. The name stays as text | A profile is the same for all readers, and some can't open the channel |
| People named in one answer | Any number | Up to 100, or `User IDs is too long (limit: 100 people)` | Every program gets all profiles |
| An administrator changes someone's profile | A message with the old and new values, and one for each answer that is taken away | One message with the names of the fields | The profile shows the new values |
| Answers for a bot | Saved, but shown to nobody | The same, and nobody is told | |
| Pictures of people | Gravatar, or a pattern that is drawn for each person. Random addresses that work without signing in | The same without Gravatar. `client_gravatar` changes nothing: programs always get our address. The organization can't forbid pictures | Gravatar would learn who uses the server |
| Email addresses with capitals | Kept as they were typed | Saved in small letters | One address belongs to one account |
| "The password is too weak." | A guess of how hard it is to find, from 6 characters | Fewer than 12 or more than 128 characters | The rule of the rest of the server |
| Deactivating someone and deleting their messages or profile at the same time | Does it | Refused, until M6 | Leaving it out silently would look as if it was done |
| Deactivating someone with an email to them, when email isn't set up | The email is lost | Refused | The administrator would think that it was sent |
| Groups that a sign-in provider manages | There are none like that | Nobody adds or removes people or groups by hand, and the group can't be deactivated until that ends. Only someone who manages a group can connect it | The next sign-in would undo it. An administrator who could connect any group would get into it that way |
| People in a deactivated group that is inside another | Also in the other one | Not in it | A deactivated group gives nobody a right |
| Full members | Members who have waited as long as the organization says | All members, until W4 | There is no waiting time to set yet |
| Permissions of the organization | In what `POST /register` answers, and changed by `PATCH /realm`, which isn't documented | Nine of them with Zulip's names, defaults and limits, at our own `/whisperwell/1/permissions`. M4 adds them to `POST /register` | There is no `POST /register` yet. The others come with what asks for them |
| Who sends an invitation again, and sees the link of one for several people | Its maker and every administrator | They must also be able to make one like it | Otherwise someone without the permission could use what others made |
| Invitations for owners | Administrators see them, with the link to a shared one | Only owners see, revoke, copy or send them again | An administrator could accept one in someone's place |
| A link for several people that makes owners or administrators | Allowed | Refused | Anyone who gets hold of the link can use it |
| A link for several people without a sign-in provider, when there is no email or passwords are turned off | Is made | Refused, and one from before doesn't work | Nobody could show that an address is theirs |
| `link_url` in the list of invitations | Every administrator gets it | Only someone who could give the role and all groups and channels of the link; others see the invitation without it | They could give an account groups and channels that they can't add people to |
| Sending an invitation again | The same link | A new link, and the old one stops working | The server only keeps a hash of the secret, so nobody can read it from the database |
| How many invitations | No limit on a server of one's own | 100 addresses at once, one email to an address in 5 minutes, and in 24 hours 100 emails for a member and 1,000 for an administrator | Nobody can use the server to flood someone |
| Old messages of a private channel with protected history | Whoever has a row for the message in `zerver_usermessage` | Whoever was in the channel when it arrived there. Rows that come from a reaction, a star or a new account's first messages give nothing, and neither does a move while the account was turned off. | One rule, which costs nothing when a message is sent |
| A new account's combined feed | Starts with some older messages | Starts empty | Those messages can be read in their channels |
| A channel that someone doesn't know of | Sending says that they aren't authorized, with its name for its number, and a list of its messages is empty. For a channel that isn't there both say so | The same answer as for a channel that isn't there | Nobody finds out which channels exist |
| Polls: what stays | Every vote ever made, as it was sent | The last vote of each person for an option, and the last question. Counting them gives the same result. The JSON is written again, without what a program put between | Someone who clicks back and forth doesn't make the poll grow without end |
| Polls: what is accepted | Votes for options that don't exist or repeat another, a second option with the same number or text, and any number and length | Refused. A poll can start with 1,001 options, which is all that Zulip's programs show. People can add 200 options to a poll, and an added option or a new question can have 1,000 characters | Zulip's programs ignore the first, and lose an option by the second |
| `POST /submessage` for a message that isn't a poll, and to-do lists | Its sender can attach any data. `/todo` makes a list | Refused. `/todo` stays text | We only have polls |
| Voting in a poll | Can follow or unmute the topic, if someone has set that for taking part | Changes nothing about the topic | Reactions don't either |
| Search | Matches depend on the server’s search engine | Words match prefixes or English stems. Accents and case are ignored. Chinese, Japanese and Thai use adjacent pairs. Quoted phrases also require the folded text in the body or topic. | PostgreSQL works without another service |
| A search turned around with `negated` | Zulip ignores that, and gives the messages that match | Gives those that don't match | The other filters work that way |
| Search limits | Depend on the server | Up to 32 search terms, 4096 bytes each, 64 words in total and 128 bytes per folded word. Searches time out after five seconds. | Bound the work of a request |
| Search during an upgrade | Depends on the server | Old messages appear in search and link and image filters as indexing proceeds | Keep the database available |
| Pictures in messages that aren't uploaded here | Can use image previews | Image links use common file extensions. | No preview service |
| `sender` and `forged` when sending | Work for programs with a special right | Always refused | Nobody sends in someone else's name |
| `@**topic**` where someone can't read the older messages | Counts and notifies everyone who wrote in the topic | Counts and notifies those whose messages the sender can read | The answer would tell how many people wrote the hidden messages |
| `@*group*` where two names differ only in capitals | Mentions one of them | Mentions neither | Nobody could tell which one |
| Who has read a message | Everyone who marked it, also if they left the channel or never got it | Those who got it and are still in the channel | What someone has read is kept only for channels that they are in |
| Marking everything as read | In parts, `complete` can be false, and programs hear `all` | Always done at once, and programs hear which messages | A message that comes at the same moment stays unread everywhere |
| `POST /messages/flags` for messages that someone may not read | To mark them as unread works, and tells their channel | Refused as if there were none | Nobody should learn that a message exists |
| Unread messages that someone can't read any more, because the channel closed its history | Stay unread, and aren't shown | Become read, and programs hear that | Every program has the same counts |
| Taking back what someone set for a topic, in a private channel that they don't know | Works, so it tells that the channel exists | Refused as if there were none, unless they had set something there | Nobody should learn that a channel exists |
| Leaving a private channel that someone isn't in and doesn't know, or taking someone out of it | Says that they weren't in it, so it tells that the channel exists | Refused as if there were none. Who may not make channels hears the same when they try to join it | Nobody should learn that a channel exists. Whoever may make or rename channels can still find out that a name is taken |
| What is written in a topic while it's being deleted | Deleted too, until nothing is left | Stays, from the moment the request starts. What comes between the click and that moment is deleted | Nobody meant to delete it. The request names the topic and not its messages |
| The name in events after a topic was deleted | As the request spells it | As the topic was spelled | Programs compare names |
| `muted_topics`, the older list with names of channels | Has names of private channels that someone left | Leaves those out, and an event has the list of the moment when it's sent | A new name is for those who are there |
| `recent_private_conversations` | Those in someone's 1,000 newest direct messages | Their 1,000 newest conversations | A long conversation doesn't push out the others |
| `user_topics` of archived channels | Left out, and programs that began meanwhile don't hear of them when the channel is back | They are there | Every program has the same settings |
| Changing a flag that is already so | An event without messages | No event | Nothing changed |
| Numbers of events | From 0 in each queue | From one count for the whole server, so they are large and have gaps. `last_event_id` of `POST /register` isn't -1 | Any server can go on with any queue, also after a restart. Programs may only rely on them growing |
| A number from another queue as `last_event_id` | Refused | Only refused if it's larger than any number given out, or smaller than what was confirmed | A queue is a place in one log, and has no list of its own |
| Losing access to a channel | What is already in the queue still arrives | Whatever hasn't been sent is left out | Rights count when an event is sent |
| `GET /events` without `queue_id`, with `dont_block` | Makes a queue | Refused | Zulip's documentation doesn't have it |
| What `POST /register` answers | Everything about the organization | [register.md](register.md) lists all fields, and which item brings those that are missing | Nothing is made up |
| Someone who can see more or fewer addresses because of a new role | Programs hear nothing | `realm_user` events with those addresses, or with `null` | An address that they may not see any more shouldn't stay on the screen |
| A new group with other groups inside | `user_group` add without them, and then `add_subgroups` | One `user_group` add with everything | Programs end up with the same |
| `restart` | After every start of the server | Only if the server has another version than before | Queues stay through a restart, so programs miss nothing |
| Changes to a group that is turned off, for programs that don't know such groups | They hear of some | They hear of none | They don't know the group |
| Channels that come back from the archive, for programs that don't know archived channels | They hear of the channel, and not that they are in it until they register again | They also hear who is in it, and their own settings of it | Otherwise it would look as if they had left |
| Default channels when someone becomes a guest, or isn't one any more | Programs hear nothing | `default_streams`, empty for guests | It's what they would get if they registered |
| Joining several channels at once | One `subscription` event with all of them | One event for each channel | Programs end up with the same |
| Alert words | Any number. A word before a double quote isn't found, nor one between Chinese, Japanese, Korean or Thai letters | At most 100 for each person. Both are found. Longer words with it still aren't, in languages with spaces | Sending looks for everyone's words. Those languages have no spaces between words |
| Messages saved before formatting | Formatted HTML | Escaped paragraphs and lines | Resolving old names could identify the wrong person |
| Direct message wildcards | To verify against the pin | Channel wildcards mention all active participants. Topic wildcards mention nobody | Direct conversations have no topics |
| URL embeds in previews of a message | May include cached embeds | No embeds | They come after the message was sent |
| People in one direct message | Any number | At most 100 | More belongs in a channel |
| Accepting an invitation whose inviter lost the right to make it | Works | Doesn't work | The inviter may not invite any more, or could no longer give the role, the groups or the channels. It works again if they get the right back. A channel that was archived meanwhile is left out |
| `welcome_message_custom_text` | The Welcome Bot sends it, as a note from the administrators | The Notification Bot sends it, as a note from the administrator who wrote it | People see who welcomes them. There is no other welcome message |
| The channels of a new server | `general` and two about Zulip | Only `general`. Everyone starts in it | The other two are about Zulip |
| `message_retention_days` | Older messages go to an archive, where whoever runs the server can bring them back for 30 days | They are deleted for good. A rule that deletes more than the one before starts a day after it was set | A second place with everyone's deleted messages is what people don't expect. The day is for a wrong number |
| Exports by administrators | The file stays until someone deletes it. Only who asked is told that it's ready. Everything can be exported if the organization allows it | The file goes after 7 days, and only administrators can download it. All administrators are told when one starts. Everything is exported only with a command on the server | An export has much of what people wrote in one file |
| Who agreed to an export of what they can read | Whoever has the setting on, also if administrators turned it on for new people | Only who turned it on | Nobody else can agree for someone |
| Public channels on the web | Can be turned on | Always off | We have no visitors |
| Formulas | KaTeX's MathML, and a second copy as HTML for looking at | The same MathML, without the second copy | That copy needs styles inside the message, which our policy for content refuses. Browsers lay out MathML themselves, with the computer's own font for mathematics, and screen readers use it in both |
| Formulas that take long | Up to the limits of KaTeX | One second and 128 KiB for all formulas of a message. The others stay as their source, in `tex-error`, also if the server is too busy with formulas for three seconds | One message can't keep the server busy |
| `rendered_description` | Has formatting | The text without it, until M3 | Not built yet |
| `announce`, and the messages in a channel about a new channel or person | Sent, if the organization chose a channel or turned them on | `announce` is named in `ignored_parameters_unsupported`, until W4 | The settings for them come with W4 |
| `include_owner_subscribed` for a bot | Also the owner's channels | Named in `ignored_parameters_unsupported` | Someone who gave a bot away could use it to see the new owner's channels |
| Why a group can't be deactivated | Names every channel that uses it | Leaves out channels that the person doesn't know of | It would tell them about private channels |
| Taking others out of several channels at once | Refused if someone administers one and may only remove people from another | Works if each alone would | The same two requests one after the other work in Zulip too |
| A change of a channel or folder with a mistake in it | Saves what comes before the mistake | Saves nothing | Half a change is hard to notice |
| Making an archived channel a default one while changing it | Works | Refused | New accounts would start in a channel that is closed |
| A folder with other capitals, or one that comes back while another has its name | The first is refused, the second works | The first works, the second is refused | Two folders with one name can't be told apart |
| `include_subscribers=partial` | May leave people out of large channels | Always has everyone | Nothing here needs it |
| Channel membership in the web app | The subscription API takes names and can create missing channels | The dialog checks the name by ID before sending a change | Avoid acting on an old name after a rename. The check and the write are separate requests, so a simultaneous rename can still race the write |
| The Notification Bot | In an organization of its own, as `notification-bot@zulip.com` | An account of this server that nobody can change, sign in as, or find in a list of people | There is one organization |
| Messages about channels and invitations | In Zulip's words | In our words, in the reader's language. A link to a channel with `*` and the like in its name works | |
| How long an invitation works | Any number of minutes | From one minute to ten years, or without an end | A number outside that is a mistake |
| Email or password in `PATCH /settings` | Changes a password or requests confirmation of a new address | Rejects the whole request | The existing sign-in flows cannot share this transaction with their limits and session checks |
| `enter_sends` of new accounts | Off | On | Most chat apps send with Enter. The box to write in has a switch for it, and an owner can change it for new accounts |
| Languages and time zones in settings | Zulip's languages, and the usual name of each time zone | The languages of our emails, and any name that Go knows. Only Montreal becomes Toronto | |
| Several missing values | Names the first in Zulip's order | Names the first in the alphabet | It only decides which one is named first |
| Custom emoji | Resized with libvips | PNG, JPEG and GIF input up to 5 MiB. Static pictures become 64 × 64 PNG. Animated GIFs keep their frames up to 128 KiB after resizing, with a PNG still. Names have at most 255 characters. | Go has these decoders built in. To bound memory and work, one picture is decoded at a time, with at most 512 frames and 40 million pixels counting the full canvas for each frame. |
| Reacting in a topic | Can follow it automatically | Off until U3 adds the setting | The default is off |
| A file that is missing, and one someone may not open, including someone signed out | 404, 403, or a redirect to sign in | The same 404 page for all of them | The answer must not say whether a file exists |
| `GET /api/v1/user_uploads/…` for a file that isn't there | An HTML page | JSON, with "File not found" | A program can always read the answer |
| A temporary address after the person is deactivated, or can no longer read the message | Keeps working until it expires | Stops at once. Access is asked again when it's used | A deactivated person loses access at once |
| The name on a temporary address doesn't match | "Invalid filename" | "Invalid token", the same as a bad or expired token | The answer must not say which part was wrong |
| PDF, HTML, SVG, and pictures other than PNG, JPEG, GIF and WebP | Some are shown, including PDF | Downloaded | Showing them would need a weaker policy |
| Previews of pictures | WebP, made after the message is sent. A placeholder stands there until then. Animated ones move | One size, `840x560.jpg`, made while the file is uploaded, so there is no placeholder and no `update_message` for it. It's a JPEG, or a PNG if that is small or something is see-through: the type says which. Animated pictures stand still until they're opened | Go has decoders for PNG, JPEG, GIF and WebP, and writes PNG and JPEG |
| Pictures of more than 40 million pixels, or that would take more than 320 MiB of memory to read, animated WebP, AVIF, HEIC and TIFF | Have a preview up to other limits | A link to the file | The same decoders |
| A picture in a heading, a table or bold text | Shown at the end of the message | Shown below the heading, table or paragraph | It stays in a closed spoiler |
| More than 24 pictures in a message | No previews for links | The same. Those written as `![text](address)` are all shown, and load when they come into view | As in Zulip |
| Previews of linked pages | Only with a picture. Videos play in the message | Without a picture too, if the page describes itself. Its picture's address is then `/external_content/none`. Nothing plays | Issues and documents seldom have a picture, and another site's HTML has no place in messages |
| More than 24 links in a message | None has a preview | The first 5 have one | Long lists of links stay readable |
| Links in spoilers, and pages that ask for a password | Can have a preview | None | It would show what is hidden, or only that one has to sign in |
| `populate_url_embed_data` and the flag `hide_link_previews` | Previews while writing, and hiding them in one message | Not built | Nothing asks for them yet |
| A picture that the sender may not open | Its preview is in the message, and doesn't open | A plain link, the same as for a file that doesn't exist | Nobody learns from a guessed address that there is a picture |
| A file address inside code or a quote | Not tied to the message | Tied to it, until M3 | Addresses are found in the text until the formatter says which links are real |
| The type of plain text | May name a character set | `text/plain`, with no character set | The type comes from the content, and we don't guess a character set |
| Who hears that a file was tied to a message | The person who sent the message | The person who uploaded the file | The list of files is theirs |
| Five uploads at once | Its own message | "You can only upload 5 files at once." | The limit is the same. The words are ours |

[parity.md](parity.md) shows the comparison with a real Zulip. `test/parity/differences.json` lists each
place where an answer may differ.

### Bots

| What | Zulip | Whisperwell | Why |
|---|---|---|---|
| The key of a bot | Can be read at any time, and lists of bots have it | Only the answer that makes it has it. `GET /bots/{bot_id}/api_key` says so with an error, and `GET /bots` leaves `api_key` out and has `user_id` | The database has only hashes of keys. A stolen session could read the keys of all bots |
| Guests who have bots from before | Can't do anything with them | Can see them and turn them off | Their keys would go on working, and only an administrator could stop them |
| Who hears of a new bot or key | Nobody | The owner of the bot gets a message | A session may make both, so its person should notice if it wasn't them |
| The role of a bot | Any role that an administrator gives it | Never higher than its owner's. It's lowered together with theirs | Someone who loses their rights would keep them through a bot |
| Bots of a higher role than one's own | An administrator can make a new key for them | Only an owner can | Whoever has the key can do what the bot can |
| Private channels as defaults | Their names go to whoever has the bot in a list | Only to people who know the channel | An administrator can choose one that the owner isn't in |
| How many bots | As many as wanted | 100 active ones for each person | One session can't fill the server |
| Embedded bots | Can be made | "Invalid bot type" | They run Zulip's own Python programs |
| Turning a bot on again | Its old key works | It needs a new key | A key that was turned off stays off |
| A webhook's key at our own addresses | There are none | 403 | It can only send messages |

### Outgoing webhooks

| What | Zulip | Whisperwell | Why |
|---|---|---|---|
| Addresses | Any, over HTTP too. A proxy can keep the local network closed | HTTPS on the internet, and sites in `WHISPERWELL_WEBHOOK_SITES` | Each request has a message and the token in it. Nobody should reach into the server's network with a bot |
| The token | Can be read at any time, and lists of bots have it | Shown once, and `""` after that | As for keys |
| A signature | None | A secret of its own, and the headers of Standard Webhooks | The token travels with each request, and doesn't show that nobody changed it |
| Commands | None | A bot can have one, and `trigger` is `command` then | `/deploy staging` is easier to remember than a name |
| A mention in a private channel | Calls a bot that isn't in it | Only if the bot can open the channel, or its owner is in it | The message would leave the server for someone who can't read it |
| Direct messages in Slack's format | Refused, with a message | The channel's name is `directmessage`, as in Slack | So they work |
| The right to write the answer | Isn't checked | The bot needs it | The same rules for everyone |
| `widget_content` in an answer | Makes a widget | Ignored | Only polls exist here, and people ask those |
| A service that fails | The conversation shows its status, and the owner gets what it answered | The conversation says only that there's no answer. The owner gets the reason without what the service said, at most once an hour | An error page can have secrets in it |
| Tries | Three more without a connection or answer, each soon after the other | After 5 seconds, 30 seconds and 2 minutes, also for the status 429, 502, 503 and 504, and never after 10 minutes | A service that starts again needs a moment |
| A new key | Leaves the token | Ends token and secret too | They are shown together |

### Incoming webhooks

Three of Zulip's: `/api/v1/external/slack_incoming`, `/api/v1/external/github` and
`/api/v1/external/jira`, with the same options and the same texts. `/api/v1/external/gidora` is our
own: Jira's format, with fewer events unless the address asks for more
([guide](../integrations/gidora.md)).

| What | Zulip | Whisperwell | Why |
|---|---|---|---|
| Keys that work in the address | Those of all accounts | Only those of webhook bots | Addresses end up in the settings and logs of other tools |
| Mentions in GitHub's titles, names and commits | Notify people | Don't | Anyone can write in a public repository |
| GitHub's requests as a form | Refused | Work | It's what GitHub does unless someone changes it |
| A link without a domain name in Slack's format, such as `<http://localhost:3000>` | Stays as it is | Works | Tools inside a network have such addresses |
| A block that Slack added later | The message is refused | Everything else is sent | |
| Formatted text (`rich_text`) in Slack's format | The blocks before it, and `text` | Only `text` | `text` has all of it already |
| `text` beside attachments in Slack's format | Left out | Stands first | Many tools write there what happened, and only the details in the attachment |
| Links in two columns in Slack's format | Broken if they have a label | Work | |
| GitHub's reviews that someone changed or dismissed | "submitted" | "edited", "dismissed" | |
| Sponsors on GitHub, and reviews that a team is asked for | Refused, because the requests aren't what it expects | Work | |
| Tags on GitHub that now stand elsewhere | "removed" | "moved" | |
| The topic of an issue in Jira | Its key and title, so a new title starts a second topic | The topic where the bot's last message about it is now | So all about an issue stays together, also after the topic was renamed or resolved |
| Jira's comments that only some people can read, internal ones of a service desk, and issues with a security level | Everyone in the channel can read them | Left out | A webhook sees more than the people in the channel |
| Jira's comments as documents | Refused | Become Markdown | Gidora sends them, as version 3 of Jira's API has them |
| A delivery from Jira that comes again | A second message | Nothing, if it's the last one about that issue | The answer to the first got lost |
| People in Jira's comments (`[~name]`) | The first one whose name fits, or whose address begins that way | Only one with exactly that name | A wrong person is worse than none |
| Someone who changed or deleted another person's comment in Jira | Its author "updated their comment" | "updated a comment by" its author | |
| Code in Jira's comments | Signs such as `*` and `[` in it are changed too | Stays as it is | |
| Events of Jira without a person, or issues without a priority | Refused | Work | |
| Fields that were emptied in Jira | "to **None**" | "to nothing" | |
| Long texts and those of several lines that changed in Jira | In the message | Only that they changed | |
| When something is wrong | The bot's owner hears of channels that don't exist, and of requests that aren't JSON | Also of channels that the bot can't write in, and of requests from the wrong tool. At most once an hour for each bot | |
| The largest request | 25 MB | 5 MiB | |

## M3 formatter

New messages and notices keep their HTML at send time. Previews use the same formatter.
Ambiguous names need a user number. Notices never set mention flags.
The formatter gives the HTML of Zulip's own
[fixture](../../internal/markup/fixture_test.go) and of 2,021 more
[texts](../../internal/markup/testdata/zulip.json) that a real Zulip formatted, but for this:

- Formulas show their source until a later part of M3.
- Uploaded pictures are shown. Sound and videos stay links, which the browser plays. `:zulip:` stays text.
- Which part of highlighted code gets which color can differ. The highlighter is another one.
- Zulip can put the end of a quoted block into a paragraph, with an empty line after it.
  Browsers have to repair that. Here the paragraph isn't there.
- A message with more than 32 levels of quotes or lists, or with thousands of cells or
  emoji, is refused.

### Linkifiers

- Go's regexp package rejects a few RE2 constructs, including `\C`. We reject
  those patterns, duplicate group names and patterns that can match empty text.
  The error text can differ. We limit work across searches, including repeated
  searches of the same suffix. There are at most 32 rules, 512 bytes per
  pattern, 16 captures and 2,000 matches per render.
- Templates expand scalar captures. We require a safe address both when checking
  the template and after expansion, including in topics. For example, a rule
  that expands to a scheme-relative address leaves the text alone. Examples,
  reverse templates and each address have a 2,048 byte limit. A rule can have
  up to 16 alternative templates. Edits validate the resulting rule including
  optional fields kept from the previous version.
- Message bodies keep the HTML from when they were sent. Topic links use the
  current order on each read. Like the pinned server, we return an empty
  `realm_filters` at registration and send changes only as `realm_linkifiers`.

## Personal settings

The server applies `email_address_visibility` (initially administrators only), `allow_private_data_export`,
`default_language`, `timezone`, `presence_enabled`, `translate_emoticons`,
`automatically_follow_topics_where_mentioned`, `automatically_follow_topics_policy` and
`automatically_unmute_topics_in_muted_streams_policy`. Sending counts as participation.
All other settings round-trip through state and events. Their effects belong to these items.

| Settings | Where they take effect |
|---|---|
| `resolved_topic_notice_auto_read_policy` | M6 topic resolution |
| `enable_drafts_synchronization` | M10 drafts |
| Desktop, stream, followed topic, wildcard mention, sound and email notification preferences, including batching | The web app tells on the screen and with a sound, the server by email (see below) |
| Push notifications and the count on the icon | P1 phone support |
| Typing, read receipts, emoji, layout, navigation, appearance, time format, compose and sidebar choices | W1–W4 clients. Typing works (our web app says and shows it for new messages, not for edits) |
| `hide_ai_features` | No AI features are planned here |

## Emails about missed messages

- Zulip decides when a message comes whether someone is away. We decide when the email is
  due, by the settings and permissions of that moment. For someone who is active then, it
  waits for up to an hour.
- Emails show plain text without formatting or pictures, and at most 20 messages of a
  conversation. What a spoiler hides stays hidden.
- With `message_content_in_email_notifications` off, the email names no sender, channel or
  topic.
- Answers arrive through a mailbox that the server reads (`WHISPERWELL_REPLY_ADDRESS`), if
  there is one. They have to come from the account's own address, their files are left out,
  and an address works for 60 days.
- A mention that an edit adds sends an email, but no notification in the browser. As in
  Zulip, alert words send no email, and a message that moves keeps its alerts: nobody gets
  new ones in the other channel.
- The link to turn them off works without signing in. It turns off the three general
  settings and those of single channels.

## Presence

- Switching presence off deletes the stored times for that person or for the whole organization. Zulip keeps them. Switching it back on starts with the next report. Deactivation also clears the times.
- Administrators use the Permissions page and `PUT /whisperwell/1/presence`. Zulip's general operation for changing the organization isn't part of this API.
- Guests see their own presence and that of people with whom they share a current channel or a direct conversation. Zulip makes this restriction optional. A person outside that set looks like an unknown user.
- The server accepts `new_user_input` without keeping an activity history. The only times it needs are the last connection and the last activity.
- A queued event reads the current presence when delivered, like other events here. This lets the server check visibility again and omit someone who switched off.

## Messages sent later

| What | Zulip | Whisperwell | Why |
|---|---|---|---|
| A message whose time came | The server keeps a row of it, and a change says "Scheduled message was already sent" | The row goes, and a change says that it doesn't exist | Nothing needs the row any more |
| Changing only the topic | It isn't checked before the message is sent | It's checked at once, like every other change of the place | The person is still there to choose another |
| `rendered_content` | As it was when the message was planned | As it would look now | Names and links in it can change |
| The text of a reminder | "You requested a reminder for the following message", with "said" and the channel | Our own words, in the person's language. The note and the message are quotations of their own | The bot speaks like in its other messages |
| Saving an empty list of drafts | An event that adds none | No event | Nothing changed |
| The number of drafts on the server | No limit | 1,000 for each person | One person can't fill the database |
| A reminder of a message that the person can't read any more | It has the text as it was when the reminder was made | It says so, with the note, and nothing of the message | Someone who lost access or whose message was deleted shouldn't get it again |

## Import from Slack (I2)

Zulip's importer turns Slack's export into the format of Zulip's own export, and so does ours. What differs:

| What | Zulip | Whisperwell | Why |
|---|---|---|---|
| A token of Slack's API | Needed | Not used | An export has all but custom emoji, and nobody has to make an app in Slack |
| Threads | Topics only if asked for | Always topics | That is what topics are for |
| The first message of a thread | Ends with the name of the topic | Ends with a link to it | So a topic with odd signs can be opened too |
| Threads whose first message is missing | "No channel message" | "(the first message is missing)" | Says what happened |
| Text in code | Mentions and marks are changed there too | Stays | It's code |
| Messages with more than 10,000 characters | Stay as they are | Divided | No message here can be longer |
| Messages of apps with blocks | Only the text if one of the blocks is formatted text | Always the blocks | Slack shows those too |
| Previews of links | Added to the message | Left out | The link is there |
| Bots | Work on | Are turned off | Their keys and programs are Slack's |
| Files | Fetched during the import, and it stops if one fails | Fetched first. One that fails is named in its message | Old files are often gone |

## Slack's methods (S2)

What a program for Slack gets here, where Slack does something else. [The guide](../slack-programs.md) has what matters to users.

| What | Slack | Whisperwell | Why |
|---|---|---|---|
| A message outside a thread | Stands in the channel | Is in general chat, or in a topic named after its first words where a channel has no general chat | There is no other place without a topic |
| The first answer to it | Begins a thread | Begins a topic, with a link to the message | So people find what it's about |
| An answer in direct messages | Is in a thread | Is an ordinary message with a link | There are no topics |
| Two messages with the same `ts` | Can't happen | After an import it can. Neither is found | Nothing wrong is changed |
| Arguments that we can't follow | | It's done without, with a warning | Most only change how a message looks |
| Status of an error | 200 | 200, but 429 for too many requests | As the libraries expect |
| `missing_scope` | If the token lacks a permission | Never | Keys have what their account may do |
| A name for the workspace | Its own | Whisperwell | Organizations have no name here |
| `is_general` | One channel | Each channel that new people are added to | |
| The text of a message with files | Without them | With links to them | They are part of the text here |

## Slack's events (S3)

| What | Slack | Whisperwell | Why |
|---|---|---|---|
| Who sets it up | The app's settings at Slack | The bot's owner and administrators, in the bot's settings | There are no apps here |
| Tries | After a moment, a minute and 5 minutes | After a second, a minute and 5 minutes | The same |
| A program that often fails | Is turned off | Stays on. Its bot's owner gets a message | Nobody has to turn it on again after an outage |
| Events that wait | | Are dropped after an hour | Old news helps nobody, and the list can't grow without end |
| What a program may hear | What was so when it happened | What is so when it's sent | Who was removed hears no more |
| `message_changed` | Has the old text too | Without it | The bot may not be allowed to see old versions |
| `user_change` | One for each change | One for several changes at almost the same time | It has the person as they are now |
| A deleted message | | Only programs whose bot could read it hear of it | Its time alone would say that it was there |
| A message that moves to another topic | Can't happen | No event, also if the text changes in the same step | Slack has no word for it |
| A topic that is deleted, and deleting old messages by rule | | No events | It can be thousands |
| A connection | Renewed every few hours | Lasts until the server stops or the keys change | No need |

## Slack's buttons and forms (S4)

| What | Slack | Whisperwell | Why |
|---|---|---|---|
| Messages with buttons in Zulip's format | | The text stays as it was. The buttons stand beside it in `whisperwell_parts`, which Zulip's apps ignore | Search, email and exports need only the text |
| Changing and deleting them | Bots always can | Only the bot itself, also after the time limits. Nobody else gets more time | An approval can come after days |
| `trigger_id` | 3 seconds | 10 seconds | An answer over a slow line counts from the click |
| A form for a window that was closed | Isn't shown | The same, and the program isn't told | The server doesn't know which windows are open |
| Messages for one person | Can have buttons | Only text, with a warning | They aren't saved, so there is nothing to check a click against |
| `views.publish` | The Home tab | `unknown_method` | Bots have no page here |
