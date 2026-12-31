# Pulse and webhooks

Both announce the same events. An event is stored together with the change it is
about, and sent afterwards. So nothing is announced that did not happen, and
nothing is lost when the receiver is down.

- **Pulse**: start with `SPACEMATE_FEATURES_PULSE=true`, then enter the address
  and the credentials under Settings, Pulse.
- **Webhooks**: start with `SPACEMATE_FEATURES_WEBHOOKS=true`, then add
  receivers under Settings, Webhooks. Each request is signed.

| Event | When |
| ----- | ---- |
| `task.created`, `task.updated`, `task.commented` | a proposal and its discussion |
| `task.ready`, `task.information_requested` | a review goes on |
| `task.approved`, `task.rejected`, `task.duplicate` | a decision |
| `task.moved`, `task.withdrawn`, `task.reopened`, `task.archived` | |
| `task.delivered`, `task.delivery_failed` | SpaceMan has it, or a person must decide |
| `task.progress`, `task.completed` | what SpaceMan says changed |
| `task.released` | a reviewer told the requester what came of it; without the text |
| `inquiry.answered`, `inquiry.failed` | the assistant; with what it cost, without what was said |
| `space_question.proposed`, `.allowed`, `.not_approved`, `.refused` | a question to a project's space that a member has to allow |
| `space_question.asked`, `.answered`, `.declined`, `.failed`, `.expired`, `.canceled` | a question and how it ended; without the words |
| `space_question.not_asked`, `.unclear`, `.lost`, `.withheld` | it did not arrive, may not have, its answer is gone, or may not be told |
| `space.created`, `space.updated`, `space.deleted` | connections of spaces |
| `user.created`, `user.updated`, `user.deleted` | accounts |
| `spaceman.degraded`, `spaceman.recovered` | the connection to SpaceMan |
| `integration.failed`, `integration.recovered` | Slack, Telegram or Discord |

SpaceMate does not listen to events of SpaceMan. It
[asks](spaceman-integration.md) every minute, which needs no second connection.
