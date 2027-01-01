# Moving from Zulip

To move from one Whisperwell to another, read [Moving to another Whisperwell](moving.md) first.

Whisperwell takes over a whole organization from a Zulip server: people, groups, channels,
messages, files, reactions and polls, and what each person has read, starred, followed and
muted. Everyone can read what they could read before, and nothing else.

Links to messages, channels and files keep working, because their numbers stay the same. If
Whisperwell gets the old server's address, links in other places work too.

**Whisperwell isn't ready for production yet.** Keep your Zulip server until you are sure
that you have everything.

## What you need

- A Zulip server with version 13. Upgrade an older one first.
- An empty Whisperwell. An import into a server that is in use isn't possible.
- Space in the database for all messages and files. With `WHISPERWELL_S3_URL`, the files
  move to the bucket once the server runs.
- A way for people to sign in, as passwords aren't in an export: either
  [email](../README.md), so that they can ask for a new password, or a sign-in service.

## How to do it

1. On the Zulip server, as the user `zulip`:

   ```bash
   /home/zulip/deployments/current/manage.py export --deactivate-realm -r ''
   ```

   `--deactivate-realm` closes the organization, so nobody writes something that the export
   misses. To try it first, leave that out. If the organization has a subdomain, write it
   between the quotes.

2. Unpack the `.tar.gz` that this makes on the computer with Whisperwell. It has everybody's
   private messages, so put it where only you can read it, and delete it afterwards.

3. Stop Whisperwell, but not its database, and import the folder:

   ```bash
   docker compose up -d --wait db
   docker compose stop whisperwell
   docker compose run --rm -v /path/to/the/folder:/export:ro whisperwell import-zulip /export
   ```

   If the program can't read the folder, add `--user "$(id -u)"` after `--rm`. With Podman without
   root it's `--user 0`, which is you on that computer. The command asks
   for a password for the first owner. To choose another owner, put
   `-owner them@example.com` before the folder.

4. Read what it says in the end: what is in the database now, and what didn't come along.

5. Start Whisperwell with `docker compose up -d`, and sign in as that owner. Everyone else
   chooses "Forgot your password?" or your sign-in service.

If the import stops, run the same command again. It goes on after the last step that is done, and stores the files again if it stopped among them.
If the folder was damaged, unpack it once more and begin again with an empty database.
Whisperwell doesn't start on half of an import. To begin again from nothing, use a new, empty
database.

## What is different afterwards

- **Bots need new keys:** Administration > Bots.
- **Bots that answer from another server** come along turned off, with their address. Turn one on
  and make a new key for it: that also shows the new token and the signing secret for its service.
  The address has to begin with `https://`, unless `WHISPERWELL_WEBHOOK_SITES` has it.
- **Bots that run inside Zulip** come along turned off.
- **Not built here yet, so left out:** scheduled messages, saved snippets, and playgrounds for
  code. To-do lists are shown as text.
- **Rules that delete old messages** come along, and count from a day after the server's first start
  with the import. Until then an owner can change them, in Administration > Messages and in each
  channel's settings. Messages in Zulip's archive aren't in an export.
- **Channels that anyone on the internet could read** need an account now.
- **Whether administrators may export what someone can read** is off for everyone, also for those who
  agreed to it in Zulip. Whoever still wants it turns it on in Your account > Preferences.
- **Invitations** that wait for an answer have to be sent again.
- **Texts are formatted again** by Whisperwell. A mention still means the person that it meant
  when it was written.
- Pictures from Gravatar aren't in an export. Those people get a pattern, and can choose a
  picture.
- **An export with only the data of people who agreed** needs one of the owners among them, and a
  public one needs an owner whose address administrators may see. It has
  every message that they could read, also from people who didn't agree, and the messages of
  public channels. The accounts of those who didn't agree are off.
- **A waiting period for new members** isn't built here yet, so people who come later are full
  members at once. If someone was still waiting, what was for full members is for a group named
  "full members at the import" now. Change that when you like.
