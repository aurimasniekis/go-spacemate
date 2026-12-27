# Approvals

Approving puts work in front of agents. So a person does it, on purpose.

<Shot name="approve" alt="The dialog of an approval with the exact text SpaceMan will get" />

## Who

Somebody signed in to the web application who may review in this space: a
Manager of the space whose account is a Reviewer, or an administrator.

Nobody and nothing else. An API token cannot approve, even an administrator's.
There is no MCP tool for it, and the assistant has none. A chat message that
says "approved" changes nothing. Opening a link changes nothing.

## What

The dialog shows exactly what SpaceMan will get, and where. You can change the
priority and add a note. You can also reword the task: that makes a new revision
in your name, and approves it.

Your approval counts for the text you looked at. If somebody changed it in the
meantime, SpaceMate refuses and shows you the new one.

Who asked for it stays here; SpaceMan is not told. It gets the text, the type,
the labels and a link.

## After

The approval, the text and the delivery are stored in one step, and in the
audit log. Then SpaceMate [delivers it](spaceman-integration.md). It cannot be
taken back here; cancel it in SpaceMan.

## Other decisions

Ask the requester, reject with a reason, mark as a duplicate, or move to
another space. The requester hears about it where they asked.
