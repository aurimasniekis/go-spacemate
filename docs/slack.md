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
| `channels:history`, `groups:history` | reading the thread of a mention and [going on without one](#without-a-mention), in public and private channels |
| `im:history` | direct messages |
| `channels:read`, `groups:read`, `users:read` | names of channels and people |
| `users:read.email` | [linking people by e-mail address](identity-linking.md); optional |
| `chat:write` | answering |
| `commands` | `/spacemate` and the shortcut |
| `files:read` | opening files and pictures of a request and its thread; without it all else works |
| `files:write` | posting files that a reviewer [releases](integration-contracts.md#releases-with-files); without it the text is posted |
| `reactions:write` | the reactions that show it is working, or that a [question waits](inquiry-role.md#while-it-waits); optional |
| `reactions:read` | hearing a member [allow a question](#allowing-a-question) of somebody else; optional |

## Without a mention

In a thread that SpaceMate takes part in and that only one person writes in, what
that person writes next needs no mention: [Slack threads](slack-thread-model.md).

For this the app subscribes to the events `message.channels` and
`message.groups`, so **Slack sends SpaceMate every message of the public and
private channels the bot is in**. It looks whether a message is for it. What is
not, it drops at once: it does not store it, log it or show it to the assistant.
It asks Slack about a message only in a thread it takes part in. So invite the
bot only to channels it is for. When it cannot read a thread in time, a mention
is needed: see [Slack threads](slack-thread-model.md).

An app that was installed earlier needs both events: add them under **Event
Subscriptions**, **Subscribe to bot events**, and save. Slack's documentation
says that events the app has the permissions for arrive as soon as the
subscription is changed, so it need not be installed again; if Slack asks you to,
do it. Without the events everything works as before: every message needs a
mention. Slack does not tell the app which events it has, so Settings, Slack
cannot show that they are missing.

## Use it

| | |
| --- | --- |
| `@SpaceMate why is the sync slow?` | asks; the answer is in the thread |
| `@SpaceMate make a task of this` | proposes what the thread agreed on |
| the next message in that thread | needs no mention while you are the only person in it |
| the shortcut **Create a task** on a message | proposes from that message; only you see the answer |
| `/spacemate status ORB-42` | only you see the answer |
| a direct message | works without a mention |

How threads work: [Slack threads](slack-thread-model.md).

## Allowing a question

Somebody who is no member of a space can have the assistant show a question for
the project's space in a channel. A member allows it by reacting to that message
with ✅, or the emoji of Settings, Assistant. The app needs the permission
`reactions:read` and the event `reaction_added`. An app that was installed
earlier needs both: add them under **OAuth & Permissions** and **Event
Subscriptions**, and install the app again. Without them only members ask.
Settings, Slack shows a missing permission. It cannot see a missing event.

## Slack's limits

Slack allows apps that are distributed outside the Marketplace very few
requests for the messages of a thread. An app you create in your own workspace,
as above, is not affected. When Slack asks to wait, SpaceMate waits; if that
takes too long, it says that it could not read the whole thread.

## Files and pictures

Send them with the mention, in the thread, or in a direct message, where a
picture alone is enough, as in a thread that needs no mention. SpaceMate fetches the files of the request, of the
message a shortcut was used on, and the newest 10 of the thread before it, up to
50 MB, when somebody who has access asks. It waits at most 30 seconds. What it
does not take, such as a file that is only linked from another service, it names
under the answer with the reason. The [limits](configuration.md#files) are the
same as on the web.

The files of the request go with a task made from it, also with the shortcut
when the assistant is turned off. SpaceMate names the files of the task under its
answer, or says how many there are. `/spacemate` cannot have files, because Slack
does not send them with a command.

A reviewer can [release files](task-lifecycle.md#files) that agents made. They
follow the text as a second message in the thread, or in the direct message after
a command.

An app that was installed earlier needs the permissions `files:read` and
`files:write`: add them under **OAuth & Permissions** and install the app again.
Settings, Slack shows whether one is missing.
