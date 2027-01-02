# Moving from Slack

Whisperwell takes over the people, channels, messages, threads, reactions and files of a Slack
workspace, from the export that Slack makes.

**Whisperwell isn't ready for production yet, and this was only tried with a made-up export.** Keep
your Slack workspace until you are sure that you have everything.

## What Slack puts in an export

That depends on your plan. Look at [Slack's own page about exports](https://slack.com/help/articles/201658943-Export-your-workspace-data) first.

- Most exports have only **public channels**. For private channels and conversations, Slack has to allow
  a larger export. Without that, they can't come along.
- On free plans, **older messages** are missing.

Whisperwell doesn't get around these limits. Before it starts, the command says what the export has.

## What you need

- An export, the `.zip` file, made by an owner or administrator. Don't unpack it.
- An empty Whisperwell. An import into a server that is in use isn't possible.
- Space for the files. They aren't in the export. The command fetches them from Slack, with the addresses
  in it. Those stop working when someone ends the export's access in Slack, or deletes the workspace.
- A way for people to sign in, as with [moving from Zulip](import-from-zulip.md#what-you-need).

## How to do it

1. Turn the export into a folder that Whisperwell can read. Nothing is changed in Slack, and no
   database is needed:

   ```bash
   docker compose run --rm --no-deps --user "$(id -u)" -v /path/to/it:/slack whisperwell \
     convert-slack /slack/export.zip /slack/converted
   ```

   With Podman without root it's `--user 0`, which is you on that computer. To leave out files and pictures of people, and ask
   Slack for nothing, put `-no-files` after `convert-slack`.

2. Read what it says: what the export has, from when its messages are, and what doesn't come along. To
   try again, delete the new folder first.

3. Import the folder `/path/to/it/converted`, from step 3 of [moving from Zulip](import-from-zulip.md#how-to-do-it) on. The
   command is the same one, `import-zulip`.

4. Delete the folder and the export. They have everybody's messages.

## What it looks like afterwards

- **Topics:** every message here has a topic. What was outside of threads is in the topic "imported from
  Slack" of its channel.
- **Threads** become topics of their own, named after the day and the first words, such as
  "2024-05-22 Who has the keys?". The first message stays in "imported from Slack", with a link to its
  replies. In direct messages there are no topics, so replies are where they were written.
- **Long messages**, with more than 10,000 characters, become several.
- **Messages of apps** have what Slack shows of them, without their buttons.
- **People** keep their name, address, role, job title, phone number and picture. The workspace's first
  owner gets the password in step 3. Guests stay guests.
- **Accounts that are turned off:** whoever was turned off in Slack, people without an address in the
  export, people from other workspaces, and bots. Their messages are there.
- **Two accounts with one address** are one person now.
- **Everything is read.** Slack doesn't export who read what.
- **New people join** the channel that was "general" in Slack.

## What doesn't come along

- Custom emoji, and reactions with them. They aren't in an export. Skin tones, and whether a man or a woman shrugs.
- Canvases, lists, posts, pins, bookmarks, reminders and user groups. Names of groups stay in the text.
- That someone joined or left a channel, and what a message said before it was edited.
- Apps and their webhooks. Make [new ones](integrations/README.md).
- Files that are deleted, or that Slack doesn't give out any more. The message says so. Links to files elsewhere,
  such as at Google, stay links.
- Settings, such as who may write in a channel. Everything is as on a new server.
