# Issues from Gidora or Jira

Each issue gets a topic in the channel you choose, such as `DEMO-1: Slow page`. What happens to it later
goes to the same topic, also if someone renames or resolves the topic here, or changes the title there.

## Set it up

1. Here: in **Your account > Bots**, create a bot **For messages from another tool**, with the tool **Gidora** (or
   **Jira**) and a channel. Copy the address.
2. In Gidora: in the administration, open **Webhooks**, create one with that address, and choose the
   events from the table. A JQL filter such as `project = DEMO` limits it to some issues.
3. Choose **Test** there. A message in the topic "Gidora" says that it works.

Gidora only sends to addresses that it can reach and is allowed to. See its own guide to webhooks.

## Which events become messages

| Event | Gidora | Jira |
|---|---|---|
| Issue created, issue deleted | Yes | Yes |
| Issue updated | If the status, assignee, title, priority or due date changed | Always |
| Comment created | Yes | Yes |
| Comment updated, comment deleted | If you ask for it | Yes |
| Sprint started, sprint closed | Yes, in a topic for the sprint | No |
| Files, work logs, projects and others | No | No |

To choose others for Gidora, add `only_events` to the address. Then an update says everything that changed:

```
&only_events=["jira:issue_*","comment_*"]
```

`exclude_events` leaves out some, and `topic` puts everything in one topic.

## What never becomes a message

- Comments that only some people can read there, and internal ones of Jira's service desk
- Issues with a security level

A webhook sees what its owner sees, and the channel has other readers. This also holds for private channels.

Everything else that it sends is there for everyone in the channel. So choose a private channel for a project that not
everyone can see, or leave the project out with JQL.

## Names

People are mentioned, without a notification, if their profile here has a field for their Atlassian account with the
same account ID as there. Jira sometimes sends email addresses, and then those are enough. Otherwise
it's the name that they have there.

Comments keep their bold text, lists, links and code. Signs that someone typed themselves, such as `**`, can
also turn into formatting here.

The signature that Gidora and Jira can add isn't checked. The address is the secret.
