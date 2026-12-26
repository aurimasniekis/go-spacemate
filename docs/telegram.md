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

## When a group becomes a supergroup

Telegram gives it a new ID then, and SpaceMate sees a new group. Connect it
again under Settings, Channels.
