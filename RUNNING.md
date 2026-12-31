# Signing people out through a provider

Register the site's public address followed by `/whisperwell/1/oidc/logout`
as the main provider's OpenID Connect back-channel logout URI. For another
provider, add its ID, for example `/whisperwell/1/oidc/logout/work`.
Ask the provider to include the session ID (`sid`) in ID and logout tokens
if it supports signing out one device. Keep the clocks in sync.

A signed logout with a session ID ends that sign-in. With only a subject
(`sub`), it ends all earlier sign-ins through that provider. This includes
phones. A note may be up to ten minutes old or one minute ahead.

**Deactivate the account when someone leaves.** Signing out at the provider
leaves password sign-ins, other providers and API tokens made by hand working.
Deactivation ends all of them and prevents signing in again.

Resetting a password by link or having an administrator remove provider links
also ends all sessions and API tokens. Changing your password with the current
one leaves your tokens working. Use **Sign out everywhere else** on your
account page to end them.
