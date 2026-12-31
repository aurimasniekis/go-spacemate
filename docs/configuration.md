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
| SpaceMan | its address, two tokens, and one for asking a project's space |
| Assistant | Claude, limits, extra instructions and [questions to a project's space](inquiry-role.md#limits) |
| Files | how large files may be, how many, and how much in all |
| Slack, Telegram, Discord | the bots |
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

SpaceMate keeps files of every type in its database. In the web chat, the button
beside the message box adds them; dropping and pasting work too, and also in the
form of a [task](task-boards.md#files). A message there needs some text. Files
also come from [Slack](slack.md#files-and-pictures),
[Telegram](telegram.md#files-and-pictures) and
[Discord](discord.md#files-and-pictures). What the assistant does with them:
[conversations](conversation-model.md#what-the-assistant-reads). These limits are
under Settings, Files. A lower limit is for new files; what is stored stays.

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
Storing 100 MB took up to about 450 MB of memory. It took less than a second on a
server with an SSD, and about 10 seconds for a text full of credentials. Uploads
that are being checked share room for 100 MB; the others wait their turn.

An upload is written to a temporary file in the data directory first, so a slow
connection takes no memory. It is ended when nothing comes for 30 seconds, or
when it takes longer than a minute plus the time the file needs at 256 kbit/s:
about 12 minutes for 20 MB. One person can upload 3 files at once, and all
uploads together can hold 512 MB on the disk; who is over is told to try again.

A download is sent from a temporary file too. One file at a time is read from
the database, whoever asks and however many. Downloads together hold at most
512 MB on the disk, those of one person 200 MB; the others wait up to 30 seconds.
The data directory therefore needs about 1 GB of room beside the database.

An image needs memory for its pixels, not for its size. Images are opened one at
a time, and only one that has at most 40 megapixels, no side longer than 16,384
pixels and needs at most about 300 MB. Photos of up to 40 megapixels from phones
fit. Large images with 16 bits for each colour, with four colours, or that are
interlaced or progressive reach the limit sooner, and lossless or transparent
WebP at about 8 to 10 megapixels. An image that is not opened is kept as a
download; the metadata of JPEG, PNG and WebP is removed all the same. An image
whose structure is damaged or unusual is kept as it is and not marked as checked.

Credentials are removed from plain text. When data of a private key follows its
first line and the last line is missing, everything up to the end of the text
goes. Otherwise only the first line goes. One word on the line after it that may
be the little that is left of a key, such as a name in code, stays. If a part of
a key may be left, the text is not marked as checked.

Give the server at least 1 GB of memory. In trials with files and images at the
limits, crafted ones too and sent together, it needed up to about 550 MB, and its
limits add up to about 800 MB. The assistant runs Claude Code, which needs memory
of its own: in our trial one process took about 150 MB up to the sign-in, an
answer needs more, and several run at once, as many as Settings, Assistant,
**Answers at the same time** says.

Other systems have limits of their own. A Telegram bot downloads at most 20 MB.
SpaceMan takes 20 files with a task, and files of 25 MB unless its administrator
allows more. Then set the same under Settings, SpaceMan: a task with a larger file
is not sent before a reviewer decided about it.

## Claude Code

`SPACEMATE_CLAUDE_DIR` and `SPACEMATE_CLAUDE_VERSION` say whether and which
Claude Code the server [downloads](claude-headless.md#the-download). They are not
under Settings, because they are about the machine.

## Secrets

Tokens and keys are stored encrypted with the master key. The interface and the
API only say that one is stored. An empty field keeps it.

## How long things are kept

Tasks, approved texts and their history stay. By default, conversations go 90
days after their last message together with their files, what was read of others' messages after 30 days,
notifications after 90 days and the audit log after a year. The files of a task
go 90 days after it was closed; their names stay. A file that a conversation
still shows stays as long as the conversation, and for good when conversations
are kept for good. A file that was added but never
used goes after a day.
