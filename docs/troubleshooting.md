# Troubleshooting

Settings, Health shows the database, SpaceMan, Slack, Telegram and Discord. Each
settings page also says what is wrong with its own connection.

## SpaceMan

| What you see | What to do |
| ------------ | ---------- |
| "SpaceMan could not be reached" | The message says why when it can: the name, the certificate, a refused connection or no answer in time. The server log has the cause. |
| A token is refused | Make a new one with the [role and permissions](spaceman-integration.md) shown on the page. Tokens expire. |
| A space is missing in the list | The reading token has no access to it. |
| A task says "Trying again" | Look at its last error. It goes on by itself when SpaceMan answers. |
| A task needs a decision | Search the inbox in SpaceMan for the correlation shown on the task, then confirm it or send it again. |

## The assistant

| What you see | What to do |
| ------------ | ---------- |
| "is not installed on the server" | Set `SPACEMATE_CLAUDE_DIR` so that it is [downloaded](claude-headless.md#the-download), or install Claude Code and enter its path. |
| "Claude Code … is being downloaded" | Wait, and ask again. |
| "Claude Code could not be downloaded" | **Try it** shows the cause: `downloads.claude.ai` cannot be reached, the disk is full, the directory cannot be written, or there is no such version. SpaceMate tries again by itself. |
| It cannot answer right now | Press **Try it** under Settings, Assistant; it shows the reason. |
| It says it has no access to that | Raise the level of the space and of the channel, and choose [documents](inquiry-role.md). |
| It does not know a document | Look at the pattern: `docs/*.md` does not match `docs/api/x.md`. |

## Asking a project's space

| What you see | What to do |
| ------------ | ---------- |
| The assistant never asks | Is a token for asking stored under Settings, SpaceMan? Is the level **Board and project summary** or higher, for the space and the channel? Is whoever asks a member? |
| "This token can't ask in this space" | Check the space ID and the token's [grants](spaceman-integration.md#the-token-for-asking). |
| "inquiries are off in SpaceMan" | Turn them on for the space in SpaceMan. SpaceMate tries again after ten minutes. |
| The token is refused | Make a new one. SpaceMate asks nothing until then. |
| "The answer of the project's space got lost" | The token was replaced while the question was open, or SpaceMan no longer knows it. Ask again. |
| A reaction does nothing | Is the reaction the one the message names? Is whoever reacts a member with a [linked account](identity-linking.md)? Slack needs `reactions:read` and the event `reaction_added`; in Telegram the bot must be an administrator of the group. |

## Slack

| What you see | What to do |
| ------------ | ---------- |
| No reaction to a mention | Is it connected under Settings, Slack? Is the bot in the channel? Did you edit an old message? Only new ones count. |
| A thread needs a mention for every message | Has another person written in it? Does the app have the events `message.channels` and `message.groups`? See [without a mention](slack.md#without-a-mention). |
| "not connected to a space yet" | Settings, Channels. |
| It cannot read the thread | The page names the missing permission. Install the app again after adding it. |

## Telegram

| What you see | What to do |
| ------------ | ---------- |
| The bot has a webhook | It belongs to another program. Make another bot. |
| Another program uses the bot | Two servers must not share a token. |
| A group stopped working | It became a supergroup. Connect the new one. |

## Discord

| What you see | What to do |
| ------------ | ---------- |
| No reaction to a mention | Is it connected under Settings, Discord? May the bot see the channel? Was SpaceMate off for longer than a few minutes? Then ask again. |
| A thread needs a mention for every message | Has another person written in it? Is the Message Content Intent on, and may the bot read the history? See [without a mention](discord.md#without-a-mention). |
| "You cannot use SpaceMate in this channel" | At first only members of the space may ask in a Discord channel. [Link your account](identity-linking.md), or open the channel under Settings, Channels. |
| It says that part of the discussion is missing | Turn on the [Message Content Intent](discord.md#without-the-message-content-intent), and check the permission Read Message History. |
| "I lack the permission …" | Give it to the bot's role in Discord, for the channel too. |
| "the bot token is not valid" | It was replaced in Discord. Make a new one and enter it. |
| "too many new connections" | It goes on by itself at the time shown. Look in the log for why the connection breaks so often. |
| `/spacemate` is not offered | Restart the Discord app. Discord shows new commands after a while. |

## Saving

| What you see | What to do |
| ------------ | ---------- |
| Every change is refused because "the resource changed" | A proxy or CDN compresses `/api`. Turn that off, see [Installation](installation.md#behind-a-proxy). |

## Logs and metrics

The log is JSON, one line for each event, without tokens or message texts.
`SPACEMATE_LOG_LEVEL=debug` says more. An error in the interface shows a request
ID that is also in the log.

`/metrics` has, among others:

| Metric | |
| ------ | --- |
| `spacemate_task_deliveries` | approved tasks by delivery state |
| `spacemate_task_deliveries_undecided` | a person must decide: alert on this |
| `spacemate_assistant_answer_seconds` | by platform and outcome |
| `spacemate_assistant_cost_usd_total` | by platform |
| `spacemate_space_questions` | questions to projects' spaces that are kept, by state |
