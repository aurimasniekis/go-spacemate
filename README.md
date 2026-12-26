# SpaceMate

The place where people and [SpaceMan](https://github.com/aurimasniekis/go-spaceman)'s
agents meet. People ask about a project and propose work on the web, in Slack or
in Telegram. A person reviews every proposal. Only then does it go to the inbox
of the project's space in SpaceMan.

![The board of a space, with proposals in every state](docs/public/screenshots/board.png)

- **Boards.** Every SpaceMan space you connect gets a board: propose, discuss, ask back, approve, follow.
- **Approval by a person.** Only a signed-in reviewer can approve, on the web, and only the text they looked at. No chat message, API token or model can.
- **An assistant.** Claude Code answers questions from the board and from documents you select, and turns a discussion into a proposal. It has no shell, no files and no way to approve.
- **Slack and Telegram.** Mention it in a thread and it reads that thread. What is not addressed to it, it leaves alone.
- **Delivery you can trust.** An approved task reaches SpaceMan once, also after an outage or a restart. When that is uncertain, a person decides.
- **Connected.** API, MCP server, webhooks, Pulse and Terraform through TerraLink.

One Go binary with the interface inside, and one SQLite file.

| Review | Ask |
| --- | --- |
| ![The review queue with a proposal open](docs/public/screenshots/review.png) | ![A question about the project and its answer with a source](docs/public/screenshots/chat.png) |
| **Approve exactly what SpaceMan gets** | **A Slack thread that became a proposal** |
| ![The approval dialog shows the text SpaceMan will get](docs/public/screenshots/approve.png) | ![A Slack thread as SpaceMate read it](docs/public/screenshots/slack-thread.png) |

## Try it

With Go 1.27, Node 24 and pnpm 11:

```sh
make demo
```

This starts it on <http://localhost:8098> with made-up projects, a pretended
SpaceMan and a pretended Slack, and prints how to sign in. Everything is gone
when you stop it. The answers of the assistant are scripted;
`make demo DEMO_FLAGS=-claude` uses the Claude Code you are signed in to.

## Run it

```sh
docker compose up --build
```

Open <http://localhost:8090>. The log has a one-time token for the setup page.
Then connect SpaceMan, connect a space, and add the assistant, Slack or Telegram
when you want them: [Installation](docs/installation.md).

Back up the data directory **with its master key**; without the key stored
secrets are lost. See [Backup and restore](docs/backup-restore.md).

## Documentation

| | |
| --- | --- |
| Start | [Installation](docs/installation.md), [Configuration](docs/configuration.md), [Connect SpaceMan](docs/spaceman-integration.md) |
| Use | [Spaces](docs/spaces.md), [Boards](docs/task-boards.md), [Life of a task](docs/task-lifecycle.md), [Approvals](docs/approvals.md), [Notifications](docs/notifications.md) |
| Assistant | [Conversations](docs/conversation-model.md), [Claude Code](docs/claude-headless.md), [What it may tell](docs/inquiry-role.md) |
| Chat | [Slack](docs/slack.md), [Slack threads](docs/slack-thread-model.md), [Telegram](docs/telegram.md), [Channels](docs/channel-bindings.md), [Linking accounts](docs/identity-linking.md) |
| Connect | [MCP](docs/mcp.md), [Pulse and webhooks](docs/pulse.md), [Terraform](docs/terralink.md) |
| Operate | [Security](docs/security.md), [Permissions](docs/permissions.md), [Backup](docs/backup-restore.md), [Troubleshooting](docs/troubleshooting.md) |
| Develop | [Development](docs/development.md), [Architecture](docs/architecture.md), [What is left](docs/implementation-plan.md) |

## Develop

```sh
make dev      # http://127.0.0.1:5173, without data; sign in as admin / development-only
make docs-dev # the documentation site
make check    # lint, race tests, and types, lint and tests of the interface
make web build e2e   # a browser against the real binary
make gen      # after a change of the API
```

Licensed under the [Apache License 2.0](LICENSE). See [NOTICE](NOTICE).
