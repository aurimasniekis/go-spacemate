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
| Slack, Telegram | the bots |
| Webhooks, MCP, Pulse | connections to other systems |
| Retention | how long conversations, logs and notifications are kept |

<Shot name="settings-assistant" alt="The settings of the assistant with its credential, limits and state" />

## Modules that are off

`mcp`, `pulse` and `webhooks` talk to other systems and are off by default:

```sh
SPACEMATE_FEATURES_MCP=true
SPACEMATE_FEATURES_WEBHOOKS=true
SPACEMATE_FEATURES_PULSE=true
```

## Secrets

Tokens and keys are stored encrypted with the master key. The interface and the
API only say that one is stored. An empty field keeps it.

## How long things are kept

Tasks, approved texts and their history stay. By default, conversations go 90
days after their last message, what was read of others' messages after 30 days,
notifications after 90 days and the audit log after a year.
