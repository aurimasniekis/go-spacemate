# Connect SpaceMan

SpaceMate uses SpaceMan's public API and nothing else: not its database, its
files or its terminals.

## Two tokens

Make two API tokens in SpaceMan and enter both under Settings, SpaceMan.

| Token | Role | Narrowed to | Used for |
| ----- | ---- | ----------- | -------- |
| Reading | viewer | `space:read`, `memory:read` | listing spaces, and the documents you select |
| Inbox | operator | `inbox:write`, `inbox:read_own`, `queue:read_own` | approved tasks, and what became of them |

They must be different. What answers questions only gets the first one, so it
could not file work even if everything else failed. The page checks both.

## How a task gets there

1. A reviewer approves. The approval and the delivery are stored together, so
   one cannot exist without the other.
2. SpaceMate creates an item in the space's inbox. The item has a correlation
   such as `spacemate:tsk_…:1`, for the task and the approved revision.
3. It then asks every minute what became of the item, and of the task SpaceMan
   linked to it, for 180 days.

| Shown | Means |
| ----- | ----- |
| Waiting to be sent, Being sent | on its way |
| Trying again | SpaceMan could not be reached, is busy or refused the token. It tries again by itself, at most ten minutes apart. |
| Uncertain | it may have arrived. SpaceMate looks for the correlation before it sends again. |
| Delivered | SpaceMan has it |
| Not delivered | SpaceMan refused it; a person must look at it |
| Needs a decision | see below |

SpaceMan answers the same key with the same item for 24 hours. Within that time
sending again is safe. Later, SpaceMate stops and asks.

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

## When SpaceMan is down

Boards, reviews and approvals go on. Approved tasks wait. The assistant answers
from the board and says that it cannot read the documents.
