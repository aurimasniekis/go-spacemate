# Discord

SpaceMate connects to Discord with a bot. It opens the connection itself, so it
needs no public address. One bot can be on several servers.

## Set it up

1. Open <https://discord.com/developers/applications>, **New Application**, and
   name it SpaceMate.
2. Under **Installation**, keep only the server install (Guild Install) and set
   the install link to none. Under **Bot**, turn **Public Bot** off, so that nobody
   else can invite the bot.
3. Under **Bot**, **Privileged Gateway Intents**, turn on **Message Content
   Intent**. Leave the other two off.
4. Under **Bot**, make a token (**Reset Token**) and copy it. Discord shows it
   once. Never paste it into a chat or a task.
5. Enter it under Settings, Discord and turn the connection on. The page says
   whether it is connected and what is missing.
6. Open the invitation link on that page and choose the server. That needs the
   right to manage the server.
7. In Discord, let the bot's role see only the channels it is for. The next
   section says why.
8. Mention the bot once in a channel. The channel appears under Settings,
   Channels with the name of its server, such as "#orbit-dev (Acme)". There you
   [connect it to a space](channel-bindings.md).
9. [Link your account](identity-linking.md) with a code.

## Discord sends every message

Discord sends the bot every message of every channel it can see, not only
mentions. SpaceMate looks whether a message is for it. What is not, it drops at
once: it does not store it, log it or show it to the assistant. So let the bot
see only the channels it is for.

When somebody mentions the bot in a thread, SpaceMate reads that thread and
stores it with the conversation, as in Slack.

## Who may ask

Strangers can often join a Discord server, and each question costs money. So in a
newly connected Discord channel **only members of the space** may ask. An
administrator can open the channel to everybody there: turn off **Only members of
the space may ask** under Settings, Channels. This only has an effect if the space takes part
with [whoever is in the channel](channel-bindings.md#who-may-use-it).

The limits for each person and each space under Settings, Assistant hold in any
case.

## Allowing a question

Somebody who is no member of a space can have a question for the
[project's space](inquiry-role.md#when-a-member-has-to-allow-it) shown in a
channel that is open to everybody. A member allows it with a reaction. SpaceMate
asks Discord for the reactions of servers, which is not a privileged intent, so
there is nothing to turn on.

## Permissions

| Permission | For |
| ---------- | --- |
| View Channels | seeing the channels it is for |
| Send Messages | saying why it cannot answer in a thread |
| Read Message History | reading the thread of a mention, and [going on without one](#without-a-mention) |
| Create Public Threads | starting a thread for an answer |
| Send Messages in Threads | answering |
| Attach Files | posting files that a reviewer [releases](integration-contracts.md#releases-with-files); without it the text is posted |

The invitation link asks for exactly these. A bot that was invited earlier keeps
what it had: give its role **Attach Files**, or invite it again. The bot needs no administrator rights
and cannot mention everybody. To show that a
[question waits](inquiry-role.md#while-it-waits) it reacts with ⏳, which needs
**Add Reactions**; everybody on a server has it unless somebody took it away.

### Without the Message Content Intent

The bot then still hears mentions, direct messages and commands, and answers
them. Every message of a thread needs a mention. But in a thread it does not see what others wrote. The assistant is told
so, and proposes no task from a discussion it cannot read. Settings, Discord says
that the switch is off. After turning the switch on or off in Discord, turn the
connection off and on under Settings, Discord. If somebody turns the switch off
while the bot is connected, the connection stops at its next new sign-in and
stays stopped until you do that.

## Use it

| | |
| --- | --- |
| `@SpaceMate why is the sync slow?` | asks; the answer is in a thread |
| `@SpaceMate make a task of this` | proposes what the thread agreed on |
| the next message in that thread | needs no mention while you are the only person in it |
| **Create a task**, in the menu of a message under **Apps** | proposes from that message; only you see the answer |
| `/spacemate status ORB-42` | only you see the answer |
| a direct message | works without a mention |

- A mention at the top of a channel starts a thread, and the answer is in it. In a
  thread or a post of a forum, the answer is there.
- The bot's role has the same name as the bot. A mention of either counts, if it
  is written in the text.
- A reply to the bot without a mention counts everywhere only if you turn that
  on for the channel. Otherwise it is a message like any other.
- An edited message is no new request.
- An answer starts with a mention of whoever asked and notifies nobody else.
- A long answer comes in up to 8 messages. If sending fails half way, SpaceMate
  sends it again. Discord drops the messages it got in the last few minutes; after
  a longer failure the first ones can appear twice.
- The bot asks Discord nothing about the text of a message. A channel that is
  mentioned reads "#channel". Only the channel of the request, or its thread, can
  keep its name, so that nobody learns of another channel this way.
- If the answer to a command takes longer than about 15 minutes, it comes as a
  direct message.
- If the bot may not start a thread, it does not answer openly in the channel. It
  says which permission is missing.
- For a direct message you must share a server with the bot and allow direct
  messages from members of the server.

## Without a mention

In a thread that SpaceMate takes part in, and that only one person has written
in, the next messages of that person are requests without a mention. This needs
the Message Content Intent and Read Message History.

- The message the thread was started from counts: in a thread under somebody
  else's message there are two people.
- As soon as another person has written, everybody needs a mention, for good,
  also if what they wrote is deleted later.
- SpaceMate looks in the thread itself, so this holds for what was written while
  it was not running. If it cannot read the thread, a mention is needed. It cannot
  know of a message that was written and deleted before it could see it.
- A message that mentions another person or a role, `@everyone` or `@here`, and
  not SpaceMate, is never a request. Neither is an edit, a message of a bot or a
  system message. A reply that pings another person mentions them.
- The thread is read after the message was taken, so it delays nothing else. A
  message needs a mention if the thread cannot be read within 10 seconds (it is
  then left alone for a minute), if 10 messages of the thread already wait, if it
  waited 30 seconds, or if the server stops first. A message that waits to be
  answered gets no answer once a second person has written.
- A mention does not wait for them: it is taken at once, so its answer can come
  before the one to an earlier message without a mention.
- Rights and limits are the same as with a mention. Who may not use SpaceMate in
  the channel is told so for a mention, and not for what they write after it:
  that is not read, stored or counted against a limit.
- SpaceMate asks Discord about a message only in a thread it takes part in.

## Files and pictures

Send them with the mention, in the thread, or in a direct message. SpaceMate
fetches the files of the request, of the message a shortcut was used on, and the
newest 10 of the thread before it, up to 50 MB, when somebody who has access asks.
Files come only from Discord's own file host. Pictures that Discord shows for a
link are not fetched. What is not taken is named under the answer. The
[limits](configuration.md#files) are the same as on the web.

`/spacemate` cannot have files. Send them with a mention.

A reviewer can [release files](task-lifecycle.md#files) that agents made. Discord
takes at most 20 MB for one file from a bot. The bot needs **Attach Files**.

## When the connection ends

Discord ends connections regularly. SpaceMate connects again and gets what came
in between; nobody hears of it unless it takes longer than a minute.

A short restart of SpaceMate loses nothing either. Discord keeps messages for it
for a few minutes. **What is written while SpaceMate is off for longer gets no
answer.** Ask again then.

To answer, SpaceMate has to hear from Discord which channel a message is in.
While Discord fails to say that, later messages wait, and after a minute Settings,
Discord says so. If it keeps failing for 5 minutes although Discord answers
otherwise, SpaceMate drops that one message and logs it, without its text.
For the next 5 minutes, another message that needs the same answer gets one
attempt and is dropped in the same way if that fails, until Discord answers.

Discord resets the token of a bot that signs in more than 1,000 times in 24 hours.
SpaceMate stops before that and says when it goes on.

## What it cannot do

It does not listen in voice channels or offer buttons. It sends only files that a
reviewer releases. Discord does
not tell bots e-mail addresses, so people can only be linked with a code.
