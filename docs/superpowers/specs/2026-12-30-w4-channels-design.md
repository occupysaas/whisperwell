# W4, first part: Channels in the web app

Item: [W4](../../paths/w4-search-settings-admin.md). Settled by Claude on the maintainer's standing instruction, not read by them yet. This part comes first so that people can try the app. Search and the other settings follow.

- **Channels** in the sidebar, beside the list of channels, opens a large dialog with an address of its own (`/channels`, `/channels/12`). It lists the channels that someone may see, with a search field,
  and tabs for all and mine. Each has its name, what it is about, how many people, whether it is private, and **Join** or **Leave**.
- **New channel**, for those with the permission: name, description, public or private, for private ones whether new people read older messages, and who is in it (search for people and groups). It then opens the channel.
- **A channel's page** in the dialog: name, description, who can read, members with adding and removing, **Mute**, **Pin**, and archiving. Each only if the server allows it, by the same groups that the server checks. Everything else about a channel waits for the rest of W4.
- Leaving a private channel, archiving and making a channel private ask first and say what follows.
- What others change appears at once through live events. Someone who loses the right to see a channel no longer sees it, also if its page is open.
- Refusals from the server show in words beside what was tried. Nothing appears done before the server agrees.
- Everything by keyboard and for screen readers, in all languages and both directions, and at a phone's width. It uses the shared parts in `web/src/ui`.
