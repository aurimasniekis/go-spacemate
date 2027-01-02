# Telegram

SpaceMate asks Telegram for messages, so it needs no public address.

## Set it up

1. Talk to [@BotFather](https://t.me/BotFather), send `/newbot`, and copy the
   token.
2. Enter it under Settings, Telegram.
3. For a group: add the bot. The group appears under Settings, Channels, where
   you [connect it to a space](channel-bindings.md).

Leave the bot's privacy mode on. Then Telegram only sends it what is addressed
to it.

A bot with a webhook belongs to another program. SpaceMate says so and leaves it
alone; make a bot of its own.

## Direct messages

[Link your account](identity-linking.md) first, then choose a project with
`/space orbit`. Write what you need, without a mention. `/new` starts again.

## Groups and topics

The bot answers a mention or a command. It also answers replies to its own
messages if you turn that on for the group. A topic can belong to another space
than its group.

Telegram gives bots no history. In a group the assistant knows what was said to
it, what it answered, and the message somebody replied to. So to turn a message
into a task, reply to it and mention the bot.

## Allowing a question

Somebody who is no member of a space can have a question for the
[project's space](inquiry-role.md#when-a-member-has-to-allow-it) shown in a
group. A member allows it with a reaction. Telegram tells a bot about reactions
only when it is an administrator of the group, so make it one. Settings,
Telegram names the groups where it is not. There only members ask. Telegram does
not allow ✅ as a reaction: 👍 counts instead, and the message says so.

## Files and pictures

Photos, documents, voice messages, audio and video are taken with a request, and
from the message it replies to. The assistant sees pictures and reads plain text;
it cannot listen or watch. Telegram gives bots files of at most 20 MB. What is not
taken is named under the answer. The [limits](configuration.md#files) are the same
as on the web.

In a direct message a picture alone is enough, and an album is one request.
SpaceMate waits 2 seconds for the next picture of it. One that comes later still
stays with the message, for your next request. A caption that comes after the
answer has started gets an answer of its own.

In a group with privacy mode on, Telegram only sends the picture that has the
mention or the command, not the others of an album. Send several pictures in a
direct message or in the web chat.

A reviewer can [release files](integration-contracts.md#releases-with-files) that
agents made. The bot needs no permission of its own for that, unless the group
forbids its members to send files. Telegram takes files of at most 50 MB from a
bot, and photos up to 10 MB: a larger picture goes as a document.

## When a group becomes a supergroup

Telegram gives it a new ID then, and SpaceMate sees a new group. Connect it
again under Settings, Channels.
