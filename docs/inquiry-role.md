# What the assistant may tell

A space has a level, and so has every channel. In a channel the lower one
counts, because everybody there reads the answer.

| Level | The assistant may use |
| ----- | --------------------- |
| Nothing | it does not answer; commands work |
| The board | tasks, their status and discussions |
| Board and project summary | also documents marked "summary" |
| Also documentation | also documents marked "documentation" |
| Also technical documents | also documents marked "technical" |

## Documents

SpaceMan's roles keep notes and documents in their memory. Under Settings,
Spaces you choose which files the assistant may read, such as `README.md` or
`docs/*.md` of the role `lead`, and from which level. What you did not choose
does not exist for it. A pattern stays within one directory.

Agents write these files. The assistant is told that they can be out of date,
and names the ones it used. SpaceMate adds the names of the documents it really
read below the answer.

What looks like a credential is removed from documents, from what its tools return and from its answers.

## Asking the project's space

A space in SpaceMan can read the project's files. When the board and the
documents do not have the answer, or when somebody wants it, the assistant asks
the space. It needs a [token for asking](spaceman-integration.md#three-tokens);
without one it cannot. SpaceMate has not yet been tried with a real SpaceMan for
this.

Asking starts no task and changes nothing in the project. SpaceMate makes the
call itself: the assistant never sees the token and cannot choose the space, the
level or where the answer goes. It gets one question for each request.

### Who can ask

- A member of the space, and an account that manages spaces, asks at once.
- Somebody else in an open Slack or Discord channel or Telegram group can have
  the question shown. A member allows it, see [below](#when-a-member-has-to-allow-it).
- Nobody can, where the level is below **Board and project summary**, where
  part of the discussion could not be read, or while the conversation has an open
  question.
- A direct message can go from one project to another. An open question stays:
  its answer still comes, and until then another project is not asked there.
- After a channel was moved to another space, the first question there cancels
  the one that is still open for the old space.

### What goes to SpaceMan

The question, at the level of the space, the channel and the client, whichever
is lowest. With a question of a member also a short background that the
assistant writes, and, for a question that follows up, the question before with
its answer. Credentials are removed. Files and pictures are not sent.

The assistant words the question, so something of the discussion that the
question does not need can reach the people who run the space. HTML, comments
and characters that show as nothing are taken out before it is kept or sent. The
question is shown under the answer. In a direct message, and in a channel that
was moved to another space, what was said about another space is left out.

### When a member has to allow it

The bot shows the question and says that a member of the space can allow it with
a reaction: ✅, or the emoji of Settings, Assistant. **What the member allows is
the shown text, and only that is sent**: no background and no earlier question or
answer. It is shown as a block of code, so that nothing in it is formatted,
hidden or folded.

A question is offered only when all of it fits in that one message: at most 1,000
characters in at most 20 lines, without three backticks in a row. Emoji and
`<` and `@` count for more, so a question made mostly of them has to be
shorter. Otherwise the assistant is told to ask a shorter one.

The one who reacts must have a linked, active account that is a member of the
space. Other reactions do nothing. One reaction sends exactly that question,
once. Everything is checked again then, and the level stays that of the asker and
the channel. It waits 24 hours. One person has at most one question waiting, a
channel at most five. A reaction allows a question only: a task is still approved
by a reviewer on the web.

### While it waits

In Slack, Discord and Telegram the message of whoever asked gets a reaction while
the question is with the project's space: ⏳, and 👀 in Telegram, which does not
let a bot react with ⏳. It is taken away when the question ends, however it ends,
also if that happened while SpaceMate was not running. It is only a sign: it
allows nothing, and the answer does not depend on it. A slash command has no
message, so nothing is shown.

It needs what reacting needs on the platform. In Slack that is the permission
`reactions:write`. In Discord the bot needs **Add Reactions** and **Read Message
History**; everybody on a server has Add Reactions unless somebody took it away,
and the invitation link does not ask for it. A Telegram group may not allow the
reaction. Where it is refused, nothing is shown.

### The answer

It comes later, usually within minutes, in the same conversation, thread or
topic, and mentions who asked. After a slash command it comes as a direct
message. On the web there is also an entry under the bell.

It is posted as it is, as a quote under **From the project's space**, with up to
five files it names. No model runs when it arrives, so nothing in it can make the
assistant do something. It is text that a model wrote: it can be wrong.

Before it is posted, SpaceMate looks again. Whoever may not see it any more does
not get it, and a channel that was moved, turned off or left gets nothing. A
space can hold an answer back until a person in SpaceMan checked it, which can
take three days; that is said once.

| What happens | What is said |
| ------------ | ------------ |
| The space declines, fails or does not get to it within an hour | why, in words |
| SpaceMan is not reachable | the question is sent again for ten minutes, then it says that it is not certain it arrived |
| SpaceMan takes no questions for the space, or refuses | that it was not asked |
| **Cancel the question** on the web, under the waiting question | the conversation says that it was canceled; only the question is canceled, and an answer that is being made goes on |
| Stop on the web while an answer is being made, or `cancel` in a direct message | the answer and the question are canceled, and the conversation on the web says so of the question |

### Limits

| Under Settings, Assistant | Default |
| ------------------------- | ------- |
| Questions of a person in an hour | 3 |
| Questions from a channel in an hour | 5 |
| All questions in an hour | 10 |

0 means no limit here; SpaceMan has limits of its own. A token for asking counts
its questions of an hour over all its spaces. The board and the documents still
answer when a limit is reached.

### What is kept

The audit log records who asked and who allowed it, never what was asked or
answered. Deleting a conversation erases the text of its questions. A
conversation with an open question is not removed by the
[retention](configuration.md#how-long-things-are-kept).
