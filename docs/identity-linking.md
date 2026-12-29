# Linking accounts

SpaceMate must know who writes to it in Slack, Telegram or Discord. The same name is not
enough. A code always works; in Slack an e-mail address can do it too.

## With a code

1. On the web, open Settings, Chat accounts and make a code.
2. Send it to the bot in a direct message: `/link CODE` in Telegram,
   `/spacemate link CODE` in Slack, `link CODE` in Discord.

The code works once and for ten minutes. A new code replaces the old one.

From then on you have the rights of your account there, except that you cannot
review in a chat. What you proposed is yours on the web too.

## By e-mail address, in Slack

An administrator can turn on **Link people by e-mail address** under Settings,
Slack. It is off at first. Whoever then writes to the bot is linked to the
account with the same address, without a code.

- The app needs the scope `users:read.email`. The manifest asks for it. If you
  made the app before, add the scope and install the app again; the Slack page
  says when it is missing.
- Administrators set the address of an account under Settings, Users. An account
  made by a first single sign-on gets the address the provider has verified.
  Nobody can set their own: they could take over somebody else's Slack account.
- Slack must have confirmed the address. Bots and people of other organizations
  are never linked this way.
- The link stays when an address changes or the setting is turned off.

Whoever can change addresses in your Slack workspace can then act as the account
with that address, except that nobody can review in a chat.

## Separate them

You can separate the accounts on the same page. Administrators see and separate
all of them under Settings, Channels. The address does not link them again; only
a code does. When an account is disabled, its chat
accounts lose their rights at once.
