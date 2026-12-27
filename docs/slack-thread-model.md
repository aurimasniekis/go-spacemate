# Slack threads

These rules are in the code. No setting turns them off, and with incomplete
settings SpaceMate says less, not more.

1. **Only a mention counts.** In a channel, SpaceMate acts on a new message that
   mentions it, and on nothing else. Not on answers in a thread it wrote in, not
   on edited messages, not on other bots, and not on itself.
2. **The answer goes into the thread.** A mention at the top of a channel starts
   one.
3. **It starts with a mention of whoever asked**, and mentions nobody else.
   Names, `@here` and `@channel` in an answer are written out as text.
4. **It reads the thread when it is asked**, all pages of it, up to the request.
   What came before in the channel, it does not read.
5. **Each request belongs to who wrote it.** Others can continue in the same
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
Nothing before the mention led to an answer.

## When something is missing

If Slack does not give the whole thread, the assistant is told so. It says so,
and proposes nothing.

## News about tasks

When a task that came from a thread is approved, rejected or done, or somebody
has a question, the thread hears about it, if the space and the channel are set
so. The message mentions who asked for the task.
