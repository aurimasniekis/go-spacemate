# Installation

You need a SpaceMan server, and a Claude credential if you want the assistant.
Boards and approvals work without it.

## With Docker

```sh
docker compose up --build
```

`compose.yaml` keeps the data in a volume, listens on this machine only and
runs with a read-only file system and without privileges.

The `Dockerfile` makes two images:

| Target | Contains | Get it |
| ------ | -------- | ------ |
| the default | SpaceMate and nothing else | `docker.io/aurimasniekis/spacemate` and `ghcr.io/aurimasniekis/spacemate`, after the first release |
| `claude` | also Claude Code, for the assistant | build it; `compose.yaml` does. Claude Code may not be passed on in an image. |

Both have the public certificate authorities, so HTTPS addresses work.

## From source

```sh
make web build
./bin/spacemate serve
```

Open <http://127.0.0.1:8090>. For the assistant, install
[Claude Code](claude-headless.md) on the same machine.

## The first administrator

While there is no account, the log has a one-time token for the setup page. Or
set `SPACEMATE_BOOTSTRAP_PASSWORD` before the first start, or run
`spacemate create-admin`.

## Behind a proxy

Set `SPACEMATE_HTTP_EXTERNAL_URL` to the address people open, such as
`https://spacemate.example.com`. Links in Slack and in SpaceMan's inbox use it.
Put the proxy's address into `SPACEMATE_HTTP_TRUSTED_PROXIES`. The proxy must
not buffer `text/event-stream`.

The proxy must let a request to `/api/v1/files` be as large as the limit for one
file and a little more, 20 MB at first, and take as long as a slow connection
needs. nginx, for one, allows 1 MB unless `client_max_body_size` says otherwise.

For now the proxy must also not compress answers of `/api`. Compression weakens
the `ETag` header, and then saving a change is refused as if somebody else had
been faster.

Slack, Telegram and Discord need no public address: SpaceMate opens those
connections. For Discord the server must reach `discord.com`, `*.discord.gg` and
`cdn.discordapp.com` over HTTPS.

## Then

1. [Connect SpaceMan](spaceman-integration.md) under Settings, SpaceMan.
2. [Connect a space](spaces.md) under Settings, Spaces, and add its members.
3. Add the [assistant](claude-headless.md), [Slack](slack.md),
   [Telegram](telegram.md) or [Discord](discord.md) when you want them.

## Upgrade

Replace the binary or the image and start it. The database is brought up to
date at the start, after a snapshot into the data directory. Read the
[changelog](changelog.md) first.

A task with files that was approved before SpaceMate could give SpaceMan files,
and is not delivered yet, goes to SpaceMan **without** its files. If you have
such tasks waiting, let them be delivered first, then update.
