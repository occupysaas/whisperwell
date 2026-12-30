# Zulip's security notices from before our version

Zulip published these before 13.5, so the code that we port has their fixes. The same
mistake can still come back when we write a part anew. **Whoever designs an item reads the notices
about its part**, and the design says which ones and what keeps us from the mistake.
What each was about is said in our words; the links have Zulip's.

`scripts/upstream` reads this list too. If Zulip withdraws one, write `, withdrawn` at the end of its line.
Later notices are in [upstream.md](upstream.md#answers).

## Sign-in and accounts

- [GHSA-gfjf-c5f3-846x](https://github.com/zulip/zulip/security/advisories/GHSA-gfjf-c5f3-846x): an address that the provider says is not verified, as the text "false"
- [GHSA-xw9h-9rcm-hx4m](https://github.com/zulip/zulip/security/advisories/GHSA-xw9h-9rcm-hx4m): the provider's `email_verified` was not read
- [GHSA-qxfv-j6vg-5rqc](https://github.com/zulip/zulip/security/advisories/GHSA-qxfv-j6vg-5rqc): sign-in methods that were turned off still worked
- [GHSA-7p62-pjwg-56rv](https://github.com/zulip/zulip/security/advisories/GHSA-7p62-pjwg-56rv): an account through LDAP together with another way to sign in
- [GHSA-5xg8-xhfj-4hm6](https://github.com/zulip/zulip/security/advisories/GHSA-5xg8-xhfj-4hm6): an answer told whether an address has an account
- [GHSA-6v98-m5x5-phqj](https://github.com/zulip/zulip/security/advisories/GHSA-6v98-m5x5-phqj): the API still worked for someone being deactivated
- [GHSA-q5gx-377v-w76f](https://github.com/zulip/zulip/security/advisories/GHSA-q5gx-377v-w76f): a secret compared in a time that depends on it

## Invitations

- [GHSA-xgvh-hg6v-gwjm](https://github.com/zulip/zulip/security/advisories/GHSA-xgvh-hg6v-gwjm): a link for several people went around single sign-on
- [GHSA-6xmj-2wcm-p2jc](https://github.com/zulip/zulip/security/advisories/GHSA-6xmj-2wcm-p2jc): a link for several people worked in another organization
- [GHSA-wj76-pcqr-mf9f](https://github.com/zulip/zulip/security/advisories/GHSA-wj76-pcqr-mf9f): an invitation worked after its time
- [GHSA-87p9-wprh-7rm6](https://github.com/zulip/zulip/security/advisories/GHSA-87p9-wprh-7rm6): inviting into channels that the inviter can't add people to
- [GHSA-mrvp-96q6-jpvc](https://github.com/zulip/zulip/security/advisories/GHSA-mrvp-96q6-jpvc): the same, when only some may add people to channels

## People, roles and bots

- [GHSA-fphq-r53h-f8qj](https://github.com/zulip/zulip/security/advisories/GHSA-fphq-r53h-f8qj): giving a bot away let its owner into private channels
- [GHSA-c3cp-ggg5-9xw5](https://github.com/zulip/zulip/security/advisories/GHSA-c3cp-ggg5-9xw5): who may change a bot's role
- [GHSA-wj5v-8mqg-gvqw](https://github.com/zulip/zulip/security/advisories/GHSA-wj5v-8mqg-gvqw): typing notices told IDs and addresses of hidden people
- [GHSA-vwqp-7j32-xfg5](https://github.com/zulip/zulip/security/advisories/GHSA-vwqp-7j32-xfg5): guests saw profiles of hidden people
- [GHSA-3m37-hwq6-jrj8](https://github.com/zulip/zulip/security/advisories/GHSA-3m37-hwq6-jrj8): visitors who aren't signed in read profile fields
- [GHSA-fcgx-q63f-7gw4](https://github.com/zulip/zulip/security/advisories/GHSA-fcgx-q63f-7gw4): profile fields deleted from another organization
- [GHSA-56qv-8823-6fq9](https://github.com/zulip/zulip/security/advisories/GHSA-56qv-8823-6fq9): script in a profile

## Channels and messages

- [GHSA-42mq-rxcr-wj72](https://github.com/zulip/zulip/security/advisories/GHSA-42mq-rxcr-wj72): a forged sender in a direct message to several people
- [GHSA-7w3h-65w5-m522](https://github.com/zulip/zulip/security/advisories/GHSA-7w3h-65w5-m522): later edits shown after a move to a private channel
- [GHSA-5r8f-gq2h-fcgp](https://github.com/zulip/zulip/security/advisories/GHSA-5r8f-gq2h-fcgp): guests read new messages of channels that they aren't in
- [GHSA-jp8f-mvv6-89cr](https://github.com/zulip/zulip/security/advisories/GHSA-jp8f-mvv6-89cr): the history of edits shown against the setting
- [GHSA-rqg7-xfqg-v7q5](https://github.com/zulip/zulip/security/advisories/GHSA-rqg7-xfqg-v7q5): who may make which kind of channel
- [GHSA-x8cx-3hq5-4wj9](https://github.com/zulip/zulip/security/advisories/GHSA-x8cx-3hq5-4wj9): events told the names of private channels
- [GHSA-478x-rfqr-w4jf](https://github.com/zulip/zulip/security/advisories/GHSA-478x-rfqr-w4jf): messages stayed readable after a move to a private channel
- [GHSA-c9wc-65fh-9x8p](https://github.com/zulip/zulip/security/advisories/GHSA-c9wc-65fh-9x8p): someone who left still saw facts about a channel
- [GHSA-q3wg-jm9p-35fj](https://github.com/zulip/zulip/security/advisories/GHSA-q3wg-jm9p-35fj): someone who left could edit and delete
- [GHSA-m5j3-jp59-6f3q](https://github.com/zulip/zulip/security/advisories/GHSA-m5j3-jp59-6f3q): edits of old messages sent to new subscribers

## Writing and showing messages

- [GHSA-m257-w4r5-5rmf](https://github.com/zulip/zulip/security/advisories/GHSA-m257-w4r5-5rmf): a preview of any size could stop the server
- [GHSA-4h36-mqfq-42jg](https://github.com/zulip/zulip/security/advisories/GHSA-4h36-mqfq-42jg): a pattern for links that takes forever
- [GHSA-4r83-8f94-hrph](https://github.com/zulip/zulip/security/advisories/GHSA-4r83-8f94-hrph): script in the tooltip of a topic
- [GHSA-fc77-h3jc-6mfv](https://github.com/zulip/zulip/security/advisories/GHSA-fc77-h3jc-6mfv): script in a tooltip

## Files

- [GHSA-m6r3-3498-4vwm](https://github.com/zulip/zulip/security/advisories/GHSA-m6r3-3498-4vwm): anyone with the link could delete a file
- [GHSA-6c7c-7xjc-qm48](https://github.com/zulip/zulip/security/advisories/GHSA-6c7c-7xjc-qm48): the address of a file was enough to get it
- [GHSA-f7qf-999g-f6h9](https://github.com/zulip/zulip/security/advisories/GHSA-f7qf-999g-f6h9): paths in uploads reached other files of the server
- [GHSA-fm99-v63h-q6wv](https://github.com/zulip/zulip/security/advisories/GHSA-fm99-v63h-q6wv): a file stayed readable after its messages went
- [GHSA-v36w-q3m9-2xm2](https://github.com/zulip/zulip/security/advisories/GHSA-v36w-q3m9-2xm2): guests got files of channels that they could only join
- [GHSA-f47p-xjqq-g28w](https://github.com/zulip/zulip/security/advisories/GHSA-f47p-xjqq-g28w): files stayed public after public access was turned off
- [GHSA-wm83-3764-5wqh](https://github.com/zulip/zulip/security/advisories/GHSA-wm83-3764-5wqh): uploads from a bucket without the headers that stop scripts

## Link previews and pictures

- [GHSA-63wh-292r-p77f](https://github.com/zulip/zulip/security/advisories/GHSA-63wh-292r-p77f): the picture viewer went around the proxy
- [GHSA-rx59-fqm2-mv9x](https://github.com/zulip/zulip/security/advisories/GHSA-rx59-fqm2-mv9x): links that made previews go around the proxy
- [GHSA-c9j8-628c-f7rm](https://github.com/zulip/zulip/security/advisories/GHSA-c9j8-628c-f7rm): previews that made the server fetch any address
- [GHSA-vg5m-mf9x-j452](https://github.com/zulip/zulip/security/advisories/GHSA-vg5m-mf9x-j452): a picture that went around the proxy

## Notifications by email

- [GHSA-vgf2-vw4r-m663](https://github.com/zulip/zulip/security/advisories/GHSA-vgf2-vw4r-m663): script in the address of a summary

## Exports and imports

- [GHSA-2fx7-3vcm-hg62](https://github.com/zulip/zulip/security/advisories/GHSA-2fx7-3vcm-hg62): an address for uploading that could be guessed
- [GHSA-m9rx-7c4r-chrc](https://github.com/zulip/zulip/security/advisories/GHSA-m9rx-7c4r-chrc): exports with messages of channels that someone had left
- [GHSA-m2g9-5v7r-xqcg](https://github.com/zulip/zulip/security/advisories/GHSA-m2g9-5v7r-xqcg): exports with messages of deleted people
- [GHSA-xm5c-c6mp-3956](https://github.com/zulip/zulip/security/advisories/GHSA-xm5c-c6mp-3956): paths in an import reached other files
- [GHSA-rmhr-5ffq-qcrc](https://github.com/zulip/zulip/security/advisories/GHSA-rmhr-5ffq-qcrc): exports deleted from another organization
- [GHSA-358p-x39m-99mm](https://github.com/zulip/zulip/security/advisories/GHSA-358p-x39m-99mm): facts about private messages in a public export
- [GHSA-58pm-88xp-7x9m](https://github.com/zulip/zulip/security/advisories/GHSA-58pm-88xp-7x9m): private files in a public export

## Running the server

- [GHSA-3x2r-gh27-7h4f](https://github.com/zulip/zulip/security/advisories/GHSA-3x2r-gh27-7h4f): strangers could write into the log
- [GHSA-p663-wxvv-2fjp](https://github.com/zulip/zulip/security/advisories/GHSA-p663-wxvv-2fjp): a port open to all with a known password

## Parts that we don't have

- [GHSA-vhhx-84f7-rc8j](https://github.com/zulip/zulip/security/advisories/GHSA-vhhx-84f7-rc8j): payments
