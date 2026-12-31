# Slack threads

These rules are in the code. No setting turns them off, and with incomplete
settings SpaceMate says less, not more.

1. **A mention counts.** In a channel, SpaceMate acts on a new message that
   mentions it. Without a mention it acts only as rule 2 says. Never on edited or
   deleted messages, on other bots, on system messages, or on itself.
2. **One person needs to mention it once.** In a thread that SpaceMate takes part
   in, and that only one person has written in, the next messages of that person
   are requests too. The first message, above the thread, counts: in a thread
   under somebody else's message there are two people. A message that mentions
   another person or group, and not SpaceMate, is never a request. As soon as
   another person has written, everybody needs a mention, for good, also if what
   they wrote is deleted later. SpaceMate looks in the thread itself, so this
   holds for what was written while it was not running. If it cannot read the
   thread, a mention is needed. It cannot know of a message that was written and
   deleted before it could see it.

   The thread is read after the message was taken, so it delays nothing else. A
   message then needs a mention, and gets no answer without one, if the thread
   cannot be read within 10 seconds (it is then left alone for a minute), if 10
   messages of the thread already wait, if it waited 30 seconds, or if the server
   stops first. The server log says so for all but the last. A message that waits
   to be answered gets no answer either once a second person has written.

   A mention does not wait for them: it is taken at once, so its answer can come
   before the one to an earlier message without a mention.
3. **The answer goes into the thread.** A mention at the top of a channel starts
   one.
4. **It starts with a mention of whoever asked**, and mentions nobody else.
   Names, `@here` and `@channel` in an answer are written out as text.
5. **It reads the thread when it is asked**, all pages of it, up to the request.
   What came before in the channel, it does not read.
6. **Each request belongs to who wrote it.** Others can continue in the same
   thread with a mention of their own, and with their own rights.

<Shot name="slack-thread" alt="A Slack thread as SpaceMate read it, with the proposal it became" />

An example:

> **Petra** The finance team asks for their items in a spreadsheet again.\
> **Jonas** We only have JSON. One row for each item would be enough for them.\
> **Petra** Careful with the separator, they use a comma as decimal sign.\
> **Jonas** @SpaceMate please propose a task for the CSV export\
> **SpaceMate** @Jonas I proposed ORB-10. I left one question open: which
> separator to use.

The proposal is Jonas's. It contains what Petra said, as part of what is wanted.
Nothing before the mention led to an answer. If Jonas had asked in a thread of
his own, he could have gone on there without a mention, until somebody else wrote
in it.

Rights, limits and approvals are the same with and without a mention. Who may not
use SpaceMate in the channel is told so for a mention, and not for what they
write after it: that is not read, stored or counted against a limit. An answer that only its person sees, as after a shortcut or
`/spacemate`, is no part in a thread.

## When something is missing

If Slack does not give the whole thread, the assistant is told so. It says so,
and proposes nothing.

## News about tasks

When a task that came from a thread is approved, rejected or done, or somebody
has a question, the thread hears about it, if the space and the channel are set
so. The message mentions who asked for the task.
