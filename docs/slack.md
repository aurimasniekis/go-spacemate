# Slack

SpaceMate connects to one workspace through Socket Mode: it opens the
connection, so it needs no public address.

## Set it up

1. Open <https://api.slack.com/apps>, **Create New App**, **From a manifest**,
   and paste
   [`deploy/slack-app-manifest.yaml`](https://github.com/aurimasniekis/go-spacemate/blob/main/deploy/slack-app-manifest.yaml).
2. Under **Basic Information**, **App-Level Tokens**, make a token with
   `connections:write`. It starts with `xapp-`.
3. **Install** the app. Under **OAuth & Permissions** copy the bot token. It
   starts with `xoxb-`.
4. Enter both under Settings, Slack. The page says whether it is connected and
   which permissions are missing.
5. Invite the bot to a channel and mention it once. The channel appears under
   Settings, Channels, where you [connect it to a space](channel-bindings.md).

## Permissions

| Scope | For |
| ----- | --- |
| `app_mentions:read` | hearing a mention |
| `channels:history`, `groups:history` | reading the thread of a mention, in public and private channels |
| `im:history` | direct messages |
| `channels:read`, `groups:read`, `users:read` | names of channels and people |
| `users:read.email` | [linking people by e-mail address](identity-linking.md); optional |
| `chat:write` | answering |
| `commands` | `/spacemate` and the shortcut |
| `reactions:write` | the reaction that shows it is working; optional |

The app does not subscribe to the messages of channels. Slack only sends it
mentions and direct messages.

## Use it

| | |
| --- | --- |
| `@SpaceMate why is the sync slow?` | asks; the answer is in the thread |
| `@SpaceMate make a task of this` | proposes what the thread agreed on |
| the shortcut **Create a task** on a message | proposes from that message; only you see the answer |
| `/spacemate status ORB-42` | only you see the answer |
| a direct message | works without a mention |

How threads work: [Slack threads](slack-thread-model.md).

## Slack's limits

Slack allows apps that are distributed outside the Marketplace very few
requests for the messages of a thread. An app you create in your own workspace,
as above, is not affected. When Slack asks to wait, SpaceMate waits; if that
takes too long, it says that it could not read the whole thread.

Files and pictures are not read.
