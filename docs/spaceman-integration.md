# Connect SpaceMan

SpaceMate uses SpaceMan's public API and nothing else: not its database, its
files or its terminals.

## Three tokens

Make two API tokens in SpaceMan and enter both under Settings, SpaceMan. A third
one is optional.

| Token | Role | Narrowed to | Used for |
| ----- | ---- | ----------- | -------- |
| Reading | viewer | `space:read`, `memory:read` | listing spaces, and the documents you select |
| Inbox | operator | `inbox:write`, `inbox:read_own`, `queue:read_own`, `attachment:write`, `attachment:read_own` | approved tasks with their files, what became of them, and [files handed over for the requester](#files-for-the-requester) |
| Asking, optional | operator | `inquiry:ask`, `inquiry:read_own` | [asking a project's space](inquiry-role.md#asking-the-project-s-space) |

They must be different. What answers questions reads with the first one, and can
only ask with the third, so it could not file work even if everything else
failed. The page checks them, but not whether the inbox token has
`attachment:write` or `attachment:read_own`: only a file can show that. Do not
add `queue:read` or `attachment:read`, which open the whole space.

SpaceMan cannot add a permission to a token that exists, so a new permission
needs a new token. A new token cannot see the items the old one made: the
progress of their tasks becomes unknown, and no file handed over for them arrives
any more. Files that are already here stay. Replace the token while few tasks are
open, and let those finish first if you can.

## The token for asking

It needs a grant for each space that may be asked:

```sh
spaceman token create spacemate-asker --expires-in-days 90 \
  --grant 'operator:<space-id>+inquiry:ask+inquiry:read_own' \
  --grant 'operator:<another-space-id>+inquiry:ask+inquiry:read_own'
```

`operator:*+inquiry:ask+inquiry:read_own` grants every space, also new ones.
Each space still has to have inquiries turned on in SpaceMan. SpaceMan's hourly
limit counts per token, over all its spaces.

The grants of a token cannot be changed: a new space needs a new token. A new
token cannot read the answers to questions the old one asked, so let open
questions finish first. The settings page says how many there are.

The page checks the token for each space without asking anything. It tells
whether the token may ask; a missing permission and an unknown space look the
same, and with a `*` grant a mistyped space ID passes. Whether inquiries are on
is known only from a real question, so the page shows what became of the last
one. When SpaceMan refuses the token, SpaceMate stops asking until it is
replaced.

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
[tells the requester](task-lifecycle.md#what-came-of-it).

## Files for the requester

An agent can hand a file over for whoever asked for a task. This needs SpaceMan
0.1.35 or later and `attachment:read_own`. SpaceMate takes in exactly those
files; others that agents made stay in SpaceMan. Only reviewers see them, with
their captions, on the task, until one of them
[releases](integration-contracts.md#releases-with-files) a file with the text for
the requester.

- It looks when it asks what became of a task: every minute while the task is
  open. After a task is done, for 30 days: every ten minutes when it has such
  files, every hour when it has none. Later only tasks with files are looked at,
  every 12 hours, until 180 days after the delivery.
- Each file is fetched once and checked against the size and hash SpaceMan gave.
  The limits under Settings, Files hold as for uploads. The files that a space
  hands over in 24 hours count against the limit for one person, and those of one
  task against the limit for a task.
- A SpaceMan after 0.1.35 also lists what was taken back. SpaceMate deletes its
  copy of such a file at its next look, if the list of files in the same answer
  can be read too. It forgets that a file was taken back
  after about a day, if nothing else uses it: after more than 30 days, when a
  task is only looked at every 12 hours, one that is missed stays as below.
- A file that SpaceMan only no longer lists is hidden at the next look, kept for
  7 days, and then deleted. It returns if it is listed again in that time.
  SpaceMan keeps a file for at least 30 days after the hand-over, so later than
  that a missing file changes nothing here.
- A file that was released stays with its task, whatever is taken back later. It
  leaves the list of files to release.
- Before a release, SpaceMate asks again. A file that is not listed then is not
  released. When SpaceMan cannot be asked, or no longer links the item to a task,
  nothing with that file is released; the text can go without it.
- An answer that cannot say what is there changes nothing: a list that cannot be
  read, an older SpaceMan, or a task that is no longer linked to the one the file
  was handed over for.
- A download that does not fit is tried three more times, after a minute, ten
  minutes and an hour. A file handed over again is fetched again, unless the same
  content is still here.
- The content is kept as long as that of other task files.

| What happens | What SpaceMate does |
| ------------ | ------------------- |
| SpaceMan is older than 0.1.35 | nothing; Settings, SpaceMan says so |
| `attachment:read_own` is missing | the task names the file and the permission, and SpaceMate tries again about every hour |
| SpaceMan says that a listed file is not there | the same: the next try waits until SpaceMan lists it again |
| SpaceMan cannot be reached | tries again, at most an hour apart |
| A file is over a limit, or there is no room | the task names the file and the reason, and it is tried again every hour |
| What arrives is not what was announced | tried again, then not taken |

A file that could not be fetched for 30 days is given up. While SpaceMan still
lists it, or when it lists it again, it has one more try, at most once a day.

## When SpaceMan is down

Boards, reviews and approvals go on. Approved tasks wait. The assistant answers
from the board and says that it cannot read the documents. Questions that wait
for an answer are looked up again later.
