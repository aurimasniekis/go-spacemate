# What is left

SpaceMate does what these pages describe. This page is honest about the rest.

## Not there yet

- **Files that agents made** stay in SpaceMan. Only the text of a result can be
  released to the requester.
- **What the assistant can open** are pictures and plain text. It cannot look into
  PDFs, office documents, audio or video.
- **Files of real workspaces.** Taking files from Slack and Telegram is tested
  against imitations of both, not with a real workspace or bot yet.
- **Proposals from the public**, without an account or a channel, are not
  possible.
- **Slack over HTTP.** Only Socket Mode, and one workspace.
- **Telegram supergroups.** A group that becomes one must be connected again.

- **Compressing proxies.** Saving fails behind them, see
  [Installation](installation.md#behind-a-proxy). The fix belongs in go-x's
  `humakit`, where it is being worked on.

## Where it needs SpaceMan

| Need | Today | What would be better |
| ---- | ----- | -------------------- |
| Questions about code and progress | documents that agents wrote | a read-only role that answers a question from outside, for one space, with sources, without starting work |
| News about an inbox item | asking every minute | an event when its status changes |
| Finding an item again | reading the list of its own items | a filter by correlation |

## What was checked, and how

| Part | Checked with |
| ---- | ------------ |
| Boards, permissions, delivery, restarts | tests against the whole server |
| Delivery, an outage, progress until done | a real SpaceMan, on the same machine |
| Files for SpaceMan, results of agents | a server that pretends to be SpaceMan |
| The interface | a browser, on a desktop and a phone, with accessibility checks |
| The assistant | tests with a pretended Claude, and a few questions to the real one |
| Slack and Telegram | servers that pretend to be them |

Uploading files to a real SpaceMan has not been tried yet. Slack and Telegram have not been tried with real workspaces and bots yet.
