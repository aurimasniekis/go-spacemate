# Architecture

```text
browser ── HTTPS ──▶ one Go process ──▶ one SQLite file (WAL)
                     ├─ /            interface, embedded, strict CSP with a nonce
                     ├─ /api/v1      JSON API, described by api/openapi.yaml
                     ├─ /mcp         the same operations as tools (optional)
                     ├─ /terralink   the same resources for Terraform (optional)
                     └─ workers      jobs, deliveries, conversations, webhooks, Pulse

deliveries    ──▶ SpaceMan, with the inbox token
knowledge     ──▶ SpaceMan, with the reading token
questions     ──▶ SpaceMan, with the token for asking
conversations ──▶ Claude Code, one process for each request
Slack, Telegram, Discord ◀── connections that SpaceMate opens
```

## Who owns what

| Layer | Owner | Example |
| ----- | ----- | ------- |
| Generic server code | go-x | sessions, audit chain, migrations, SSE |
| Generic interface code | ts-x-ui | shell, tables, forms, settings pages |
| Composition | this repository | which modules exist, names, permissions |
| The product | `internal/<domain>`, `web/src/<domain>` | spaces, board, chat |

Something generic that is missing goes to its library, not into this
repository.

## The product

| Package | What it decides |
| ------- | --------------- |
| `internal/spaces` | which spaces exist, who may do what in them and through which channel |
| `internal/board` | tasks, reviews, and the delivery to SpaceMan |
| `internal/chat` | conversations: whose turn it is, what the assistant reads, its tools |
| `internal/files` | what a file is, what is removed from it, the limits, and when it goes |
| `internal/claude` | runs Claude Code for one request, and downloads it when a directory is given |
| `internal/slackbot`, `internal/telegrambot`, `internal/discordbot` | when a message is a request, and how an answer looks there |
| `internal/discord` | a small client for Discord that knows nothing of SpaceMate |
| `internal/spaceman` | the client of SpaceMan's API |

`chat` knows no platform, and the platforms know no tasks. A `Scope` carries who
asks and through what; every tool and every operation asks it again, inside the
transaction, what is allowed.

## Decisions

- **Approval is not a permission of a token.** The rule is in `spaces.Access`:
  no token, channel or tool can hold it.
- **Approval and delivery are one transaction.** A delivery is a stored row, so
  a crash cannot lose one. Before anything is sent a second time, the first is
  looked for by its correlation.
- **Requests are stored before they are acknowledged**, and answers before they
  are sent. An answer may be sent twice after a crash; a task cannot be made
  twice.
- **The Discord client is our own.** The libraries count an event as received
  before it is stored, so one that could not be stored would be lost. It started
  here and can move to go-x.
- **The assistant's limits are its tools**, not its instructions.
- **An answer of a project's space is not read by a model on arrival.** It is
  stored and sent as a quote. A question is stored before it is sent, and its ID
  makes sending it again safe.

- **A module is a value.** `modules.Module` holds the permissions, operations,
  events, settings, jobs and storage of one part. What is off is not in the
  list, so its endpoints do not exist, its jobs do not run and its permissions
  cannot be granted. Hiding a page is only for convenience.
- **One transaction per change.** `store.Record` writes the change feed, the
  audit entry and the outgoing events with the data. Nothing is announced that
  was rolled back.
- **The API is declared once.** An operation has a rule (public, signed in, or
  a permission); the server refuses to start without one. The OpenAPI file, the
  MCP tools and the TypeScript types come from it.
- **Optimistic versions.** Things that are edited have an ETag. A change based
  on an old version answers 412 and the form keeps what was typed.
- **Secrets are never returned.** The API says that one is stored. Leaving it
  out keeps it; removing it is explicit. They are sealed with the master key.
- **Live updates name, they do not carry.** The stream says "user 42 changed"
  and the interface fetches what it shows, so permissions are checked once.
- **SQLite with one writer.** Enough for one server and simple to back up. An
  application that needs several servers needs another store.

## A request

`httpserver` → security headers, request ID, log, metrics → session or token →
CSRF check for sessions → rule of the operation → handler → `store` transaction
→ JSON, or a problem document. Unknown addresses below `/api` answer 404 as a
problem; everything else is the interface.
