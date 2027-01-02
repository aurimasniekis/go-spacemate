# What is left

SpaceMate does what these pages describe. This page is honest about the rest.

## Not there yet

- **Files that agents hand over** for the requester can be released over the
  API. The dialog of the web application does not offer it yet. A real SpaceMan has
  not handed one over to SpaceMate yet, and no file was posted to a real Slack,
  Discord or Telegram.
- **What the assistant can open** are pictures and plain text. It cannot look into
  PDFs, office documents, audio or video.
- **Files of real workspaces.** Taking files from Slack, Telegram and Discord is
  tested against imitations of them, not with a real workspace, bot or server yet.
- **Proposals from the public**, without an account or a channel, are not
  possible.
- **Slack over HTTP.** Only Socket Mode, and one workspace.
- **Telegram supergroups.** A group that becomes one must be connected again.
- **Discord.** One bot, without buttons or voice. What is written
  while SpaceMate is off for longer than a few minutes gets no answer.
- **Compressing proxies.** Saving fails behind them, see
  [Installation](installation.md#behind-a-proxy). The fix belongs in go-x's
  `humakit`, where it is being worked on.

## Where it needs SpaceMan

| Need | Today | What would be better |
| ---- | ----- | -------------------- |
| Questions about progress | the board | the same kind of answer about progress as about the files |
| Whether a space takes questions | known from the first real question | a way to ask before |
| News about an inbox item | asking every minute | an event when its status changes |
| Finding an item again | reading the list of its own items | a filter by correlation |

## What was checked, and how

| Part | Checked with |
| ---- | ------------ |
| Boards, permissions, delivery, restarts | tests against the whole server |
| Delivery, an outage, progress until done | a real SpaceMan, on the same machine |
| Files for SpaceMan, results of agents | a server that pretends to be SpaceMan |
| Asking a project's space, and allowing a question with a reaction | servers that pretend to be SpaceMan and the chats |
| The interface | a browser, on a desktop and a phone, with accessibility checks |
| The assistant | tests with a pretended Claude, and a few questions to the real one |
| Slack, Telegram and Discord | servers that pretend to be them |

Uploading files to a real SpaceMan and asking a real one has not been tried yet. Slack, Telegram and Discord have not been tried with real workspaces, bots and
servers yet.

For Discord, this is taken from its documentation or assumed, and must be looked at
with a real server:

- a mention brings its files also without the Message Content Intent
- commands arrive with the intents that SpaceMate asks for
- Create Public Threads is enough to start a thread from a message
- 1,900 characters, counted as UTF-16, always fit into a message
- an invisible character keeps `@everyone` from looking like a mention; that it
  notifies nobody does not depend on it
- how long a session and the address of a file live
- that the protection against a second message holds for one with files; SpaceMate
  does not rely on it

For Slack: that files that were uploaded show up at once in the thread, also in a
direct message and in a channel shared with another company.
- what a bot token looks like, and the names of the pages in the developer portal
