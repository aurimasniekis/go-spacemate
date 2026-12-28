# Configuration

There are two places.

**The file or the environment** hold what the server needs to start: addresses,
the data directory, single sign-on and which modules exist. Use
`spacemate.yaml`, or variables; `spacemate config` prints an example. All of
them are in the [reference](reference/environment.md).

**Settings in the interface** hold everything else. Administrators change them
while the server runs, or [Terraform](terralink.md) does.

| Page | What |
| ---- | ---- |
| Spaces | which SpaceMan spaces people see, and what is allowed there |
| Channels | which chat belongs to which space |
| SpaceMan | its address and two tokens |
| Assistant | Claude, limits and extra instructions |
| Files | how large files may be, how many, and how much in all |
| Slack, Telegram | the bots |
| Webhooks, MCP, Pulse | connections to other systems |
| Retention | how long logs and the files of closed tasks are kept |

<Shot name="settings-assistant" alt="The settings of the assistant with its credential, limits and state" />

## Modules that are off

`mcp`, `pulse` and `webhooks` talk to other systems and are off by default:

```sh
SPACEMATE_FEATURES_MCP=true
SPACEMATE_FEATURES_WEBHOOKS=true
SPACEMATE_FEATURES_PULSE=true
```

## Files

SpaceMate keeps files of every type in its database. These limits are under
Settings, Files. A lower limit is for new files; what is stored stays.

| Limit | At first |
| ----- | -------- |
| One file | 20 MB |
| One person in 24 hours | 200 MB, 0 for no limit |
| All files together | 1024 MB |
| Files of a message | 10 |
| Files of a task | 20 |

When there is no more room, new files are refused. Settings, Storage removes old
ones, but never those of open tasks.

One file can be at most 100 MB, whatever you set. A file is in memory as a whole
while it is checked and stored, and nothing else is saved while it is written.
Storing 100 MB took about 430 MB of memory and 0.8 seconds on a server with an
SSD. Allow for several people adding files at the same time.

An image needs memory for its pixels, not for its size: up to 650 MB for a
moment with 40 megapixels. Images are opened one at a time, and larger ones not
at all: they are kept, but only as a download.

Other systems have limits of their own. A Telegram bot downloads at most 20 MB.
SpaceMan takes 20 files with a task, and files of 25 MB unless its administrator
allows more.

## Secrets

Tokens and keys are stored encrypted with the master key. The interface and the
API only say that one is stored. An empty field keeps it.

## How long things are kept

Tasks, approved texts and their history stay. By default, conversations go 90
days after their last message together with their files, what was read of others' messages after 30 days,
notifications after 90 days and the audit log after a year. The files of a task
go 90 days after it was closed; their names stay. A file that was added but never
sent goes after a day.
