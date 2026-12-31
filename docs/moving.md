# Moving to another Whisperwell

An export has a server's people, groups, channels, messages, files, reactions and polls, and what
each person has read, starred, followed and muted. Another, empty Whisperwell can import it.

It isn't a backup. For that, copy the whole database, and the bucket if you use one.

**Whisperwell isn't ready for production yet.** Keep the old server until you are sure that you
have everything.

## Everything, on the server

Stop the server first, so that nobody writes something that the export misses. Its database has to
keep running. Then:

```bash
docker compose stop whisperwell
docker compose run --rm -T whisperwell export - > export.tar.gz
```

Without a container it's `whisperwell export export.tar.gz`, which makes a file that only you can
read. With `>`, your shell decides who can read it: write `umask 077` before it.

The file has everybody's private messages. Put it where only you can read it, and delete it
afterwards.

If the command ends with an error, the file isn't complete. Delete it.

## Some of it, in the app

Administrators choose in Administration > Export:

- **Only public channels.**
- **Also what people who agreed can read**: their direct messages, and the private channels that they
  are in. People agree in Your account > Preferences. Messages from people who didn't agree are in
  it too. What is written to their bots isn't, unless they can read it themselves.

Whoever hides their address from administrators has a made-up one in these files, and their account
is off on the new server. A new server needs an owner to begin with, so the address of at least one
owner has to be visible to administrators.

All administrators are told when someone starts an export. The file is deleted after 7 days, and
only administrators can download it until then. With a bucket, the file stays there for as long as
other deleted files do. Files that someone deletes while an export is made are left out.

There can be 5 exports in 7 days. If there are more than 250,000 messages, or more than 20 GiB of
files and earlier exports, only the command can do it. For public channels, only their messages
count. Otherwise all on the server do.

## Into the new server

Unpack the file, and follow [Moving from Zulip](import-from-zulip.md#how-to-do-it) from step 3. The
folder is `whisperwell-export`.

## What isn't in an export

- **Passwords, sessions and keys.** Everyone chooses "Forgot your password?" or the sign-in service,
  and bots need new keys.
- **The settings of sign-in services**, and which groups come from them. The new server gets its
  own.
- **Invitations** that wait for an answer.
- **The history** in Administration, and earlier exports.
- **Whether the server shows who is online.** Set it again in Administration > Permissions.

The format is the one of Zulip 13, but we haven't tried to import our exports into Zulip.
