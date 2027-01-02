# Life of a task

```text
proposed ─▶ ready for review ─▶ accepted ─▶ in SpaceMan ─▶ done
```

Before it is accepted, a proposal can also go another way:

```text
needs information ─▶ ready for review, when the requester answers
rejected, duplicate or withdrawn ─▶ archived, or proposed again
```

| State | Means | Who moves it on |
| ----- | ----- | --------------- |
| Proposed | somebody asked for it | a reviewer |
| Needs information | the reviewer asked something | the requester |
| Ready for review | a reviewer finds it complete, or the requester answered | a reviewer |
| Accepted | approved, on its way to SpaceMan | SpaceMate |
| In SpaceMan | in the inbox of the space; work may not have started | SpaceMan |
| Done | SpaceMan completed the task made from it | a reviewer may archive it |
| Rejected, Duplicate, Withdrawn | closed without approval | a reviewer may reopen it |
| Archived | put away | |

"Ready for review" is optional. A reviewer can approve a proposal right away.

What was approved once is never changed or reopened. If something else is
needed, propose a new task.

A proposal can go to another space before it is approved. It gets a new key and
is reviewed again there. Its files go with it: the people of the new space can
open them, and those of the old one no longer can. The discussion stays behind,
because the new space has other readers.

## What came of it

The agents can write a result at the end of a task. They write it for their space
in SpaceMan, so only the reviewers see it on the task here, without anything that
looks like a password or a token. The requester, API tokens and the assistant do
not get it.

A reviewer who is signed in to the web application chooses **Tell the requester**.
The dialog says where the text goes and who can read it there. It starts with the
result: take out what is not for the requester, and release it. This never happens
by itself, and it cannot be taken back.

The text goes only to the place the dialog named. If that changed while the dialog
was open, nothing is released, and you are shown the new one. A release can wait,
for example while Slack is away. SpaceMate then looks once more directly before
posting: if the place changed or is not allowed any more, it does not post, says
why on the task and notifies the managers. **Try again** names where it would go
now.

The text is then on the task, for everybody who can see the task. It is also
posted where the task was asked for: in the web chat, in the thread, or as a direct
message after a slash command. If that is not possible, the dialog and the task say
why:

- the task was not asked for in a chat, or its conversation was deleted
- the task was moved here from another space
- the requester may not see the task any more
- the channel does not belong to the space any more, is turned off, or does not
  want notifications

A release is posted once. When SpaceMate cannot know whether it was, for example
because the server stopped in the middle, it does not post again by itself. The
managers of the space are notified, and a reviewer looks and decides.

### Files

Agents can also hand files over for the requester, see
[files for the requester](spaceman-integration.md#files-for-the-requester). Until
one is released, only reviewers find it on the task.

**Tell the requester** lists the files that are here. Tick those to send: none
is ticked for you. Each one has its size, the agent's caption, a picture or a
download to look at it, and says when it was **not checked for passwords or
tokens**. That is everything but JPEG, PNG, WebP and plain text. A file that the
place cannot take says why and cannot be ticked. A release takes 20 files at
most. The text is always needed. A task without a result can have files released
too, from **Files from SpaceMan** on the task.

Before anything is released, SpaceMate asks SpaceMan whether each file is still
handed over. If one cannot go, nothing is released: what you wrote and ticked
stays, the file is named, and you can release without it.

A released file belongs to the task. Everybody who can see the task can download
it there, also when it is taken back in SpaceMan later. It is posted where the
text goes. When it is not certain that a file or the text arrived, or one was
not posted, reviewers see which and decide: **It is there**, or post what is
missing again. The thread only hears how many files could not be posted.

## Files

The content of a task's files goes 90 days after the task was closed, or as set
under Settings, Retention. When such a task is reopened, its files are shown as
removed. They must be taken out before it can be approved.
