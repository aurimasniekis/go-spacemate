# Permissions

Two things decide: the role of the account, and the membership in a space. Both
are looked up again for every request, so a change counts at once.

## Roles of an account

| Role | May |
| ---- | --- |
| Member | take part in their spaces |
| Reviewer | also review in the spaces they manage |
| Administrator | everything in every space, users and settings |

Disabling or deleting an account does not stop the webhooks it added: they keep
sending. The dialog lists them, and you can change or remove them under Settings,
Webhooks.

## In a space

| | Viewer | Contributor | Manager | Administrator |
| --- | --- | --- | --- | --- |
| Read the board, ask | ✓ | ✓ | ✓ | ✓ |
| Propose, comment | | ✓ | ✓ | ✓ |
| Approve, reject, ask back | | | if Reviewer | ✓ |
| Change the space | | | | ✓ |

Who is not a member gets the same answer as for a space that does not exist.

## Through something else

| Through | Bounded by |
| ------- | ---------- |
| A Slack, Telegram or Discord channel | the channel's settings; never review |
| A direct message | the linked account; never review |
| The assistant | the person who asks, and the place they ask in; never review |
| An API token or MCP client | its owner, the token's permissions, and its limits; never review |

## Limits of a client

Under Settings, Client access you can narrow each of your API tokens: to some
spaces, to how much the assistant may tell it, and to a number of questions and
proposals in an hour.
