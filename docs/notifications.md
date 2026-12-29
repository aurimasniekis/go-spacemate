# Notifications

People hear about their tasks where they asked, and in the web application under
the bell.

| What happened | Requester | Managers of the space | The thread or chat |
| ------------- | --- | --- | --- |
| Proposed | | ✓ | |
| Somebody commented | ✓ | ✓ | |
| A question to the requester | ✓ | | ✓ |
| Approved, rejected, duplicate, moved | ✓ | | ✓ |
| In SpaceMan's inbox, completed | ✓ | | ✓ |
| A reviewer [released a result](task-lifecycle.md#what-came-of-it) | ✓ | | ✓, with the text |
| The delivery or the posting of a result needs a decision | | ✓ | |

Nobody is told about what they did themselves. For each space you choose
which of the usual ones are sent, and each channel can be silent.

A notification is stored together with what it is about, and sent from there. If
Slack, Telegram or Discord is down, it is tried again for a day.

For other systems, see [Pulse and webhooks](pulse.md).
