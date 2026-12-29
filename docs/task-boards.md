# Boards

Every space has a board with a column for each state, or a list. Search and
filters are in the address, so you can send a link to what you see.

<Shot name="task" alt="A task opened next to the board" />

A card opens next to the board. It has the description, what must be true when
it is done, what SpaceMan says, and the discussion with the whole history.

## Propose

**New task** asks for a title and a type. While you type it shows tasks that may
ask for the same. You can also propose from [Slack](slack.md),
[Telegram](telegram.md), [Discord](discord.md), a [conversation](conversation-model.md) or an
[MCP client](mcp.md). All of them make the same kind of proposal.

You can reword or withdraw your proposal until it is approved. Each new wording
is a revision, and the old ones are kept.

## Files

The form of a proposal takes files of any type: choose, drop or paste them. The
[limits](configuration.md#files) are set for the server. Who asked for the task
and the reviewers can add and remove files until it is decided, with **Edit the
proposal**. Everybody who can see the task can open them. Pictures are shown,
everything else is a download.

Files are part of a revision. Adding or removing one makes a new revision, which
is reviewed again. A file that is removed is deleted at once, unless a
conversation still shows it; earlier revisions keep its name and size.

A file that SpaceMate could not check for passwords and location data says "not
checked". After the approval SpaceMan [gets the files](spaceman-integration.md#files)
with the task.

## The columns

Cards move when something happens to the task. A reviewer can also drag a card
that is not decided yet, or use the arrows on it:

| To | Does |
| -- | ---- |
| Needs information | asks for the question first |
| Ready for review | marks it as ready |
| Accepted | opens the approval; nothing is approved before you confirm the text |

After the approval SpaceMan decides how a task goes on, so nobody can move it.

The columns share the width of the window. Only a narrow window scrolls.

## Find things

`Ctrl K` or `⌘ K` finds pages and tasks. The review queue has keys: `j` and `k`
to go up and down, `a` to approve, `i` to ask, `x` to reject.
