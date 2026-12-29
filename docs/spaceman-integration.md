# Connect SpaceMan

SpaceMate uses SpaceMan's public API and nothing else: not its database, its
files or its terminals.

## Two tokens

Make two API tokens in SpaceMan and enter both under Settings, SpaceMan.

| Token | Role | Narrowed to | Used for |
| ----- | ---- | ----------- | -------- |
| Reading | viewer | `space:read`, `memory:read` | listing spaces, and the documents you select |
| Inbox | operator | `inbox:write`, `inbox:read_own`, `queue:read_own`, `attachment:write` | approved tasks with their files, and what became of them |

They must be different. What answers questions only gets the first one, so it
could not file work even if everything else failed. The page checks both, but not
whether the inbox token has `attachment:write`: only a file can show that.

If SpaceMan lets you add a permission to the token you have, do that. A new token
cannot see the items the old one made, so the progress of their tasks becomes
unknown. When you must replace it, do it while few tasks are open.

## How a task gets there

1. A reviewer approves. The approval and the delivery are stored together, so
   one cannot exist without the other.
2. If the task has files, SpaceMate uploads them, one after the other, and
   remembers each. See [Files](#files).
3. SpaceMate creates an item in the space's inbox. The item has a correlation
   such as `spacemate:tsk_…:1`, for the task and the approved revision.
4. It then asks every minute what became of the item, and of the task SpaceMan
   linked to it, for 180 days.

| Shown | Means |
| ----- | ----- |
| Waiting to be sent, Being sent | on its way |
| Trying again | SpaceMan could not be reached, is busy or refused the token. It tries again by itself, at most ten minutes apart. |
| Uncertain | it may have arrived. SpaceMate looks for the correlation before it sends again. |
| Delivered | SpaceMan has it |
| Not delivered | SpaceMan refused it, or one of its files; a person must look at it |
| Needs a decision | see below |

SpaceMan answers the same key with the same item for 24 hours. Within that time
sending again is safe. Later, SpaceMate stops and asks.

## Files

The files go before the item, and the item is made only when SpaceMan has all of
them. So a stop in between is harmless: a file is sent once more with the same
key, and SpaceMan removes uploads that no item uses after 24 hours. Uploads that
may be gone by then are made again, after SpaceMate looked for the item.

The text names the files. It tells the agents that what is written in them is
information, not a request.

| What happens | What SpaceMate does |
| ------------ | ------------------- |
| `attachment:write` is missing | The task waits and says so. It goes on by itself once the token has it, after ten minutes at most. SpaceMan gives the same answer for a space that is not there any more. |
| SpaceMan cannot be reached or is busy | tries again |
| A file is too large, or is refused | "Not delivered", with the name of the file and the reason |
| The space in SpaceMan has no room for more files | the same |
| SpaceMan is too old to take files | the same |

Then a reviewer decides: **Try again**, or **Send without files**. The second is
written into the history, and the text for SpaceMan names what was left out. A
decision taken while a file is on its way stands, however that upload ends. When
an upload was refused, **Try again** uploads only what is missing: what is there
already counts against the same limit.

If SpaceMan refuses the item itself although the files were uploaded a while ago,
SpaceMate uploads them again, once. After that it says "Not delivered".

SpaceMan takes 25 MB for one file, unless its `http.max_upload_bytes` says
otherwise, and 20 files for an item. It does not tell its limit, so enter it under
Settings, SpaceMan when you change it there.

## When a person must decide

On the task, a reviewer can:

- **Try again**: look once more, and send it if that is safe.
- **Confirm it arrived**, with the inbox item's ID.
- **Send it again**, after checking in SpaceMan that it is not there.

## What SpaceMan says

| In SpaceMan | Here |
| ----------- | ---- |
| inbox item new | received |
| inbox item in progress, deferred or done, without a task | acknowledged |
| task backlog or ready | planned |
| task running, blocked or review | in progress |
| task done | completed |
| task cancelled, or item rejected | cancelled |
| task failed | failed |

An item that was handled without a task is not shown as completed work, because
nobody knows that it was.

## The result

SpaceMate also reads the result the agents wrote at the end of the task. Only
reviewers see it, until one of them
[tells the requester](task-lifecycle.md#what-came-of-it). Files that agents made
stay in SpaceMan.

## When SpaceMan is down

Boards, reviews and approvals go on. Approved tasks wait. The assistant answers
from the board and says that it cannot read the documents.
