# W4, second part: Settings

Item: [W4](../../paths/w4-search-settings.md). Settled by Claude on the maintainer's standing instruction, not read by them yet. The search page follows with M7.

## Which of Zulip's settings we show

A setting is on a page only if it changes something here today. The server keeps all of Zulip's settings, because other programs use them. Notifications come with N1, typing notices and profiles with U3.

- **Your account, Preferences:** Enter sends, the 24-hour clock, whether others see that you're online and what you have read, and who sees your email address.
- **Administration, Messages:** whether people may edit, how long they may edit and delete, and what others see of earlier versions.
- **A channel's page,** for those who manage it: who can write there. For administrators also whether new people are added to it.
- **Theme and language** stay in the header, and the theme belongs to the browser. Someone can want a dark phone and a light desk.

Dropped from the web app: font size and line height (the browser's zoom does it), the emoji style, a wide layout, the left user list, the start page, and the counters' many ways.

## How it works

- Each change is saved at once, as on the permissions page. If the server refuses, the old value comes back with a message beside it.
- What changes elsewhere appears through live events.
- Off, the 24-hour clock leaves times to the language, so nobody in Germany gets AM and PM from a setting that they never touched. Zulip shows AM and PM then.
- Time limits are a list: 2 and 10 minutes, an hour, a day, a week, none. Another limit, set by a program, is shown as it is.
