import * as React from 'react'
import { Badge, KVList, Notice, RelativeTime } from '@aurimasniekis/ts-x-ui'
import { useQuery } from '@tanstack/react-query'
import { connectionsQuery } from './queries'

export const State = ({ tone, children }: { tone: 'neutral' | 'success' | 'warning' | 'danger'; children: React.ReactNode }) => (
  <Badge tone={tone} dot>
    {children}
  </Badge>
)

const words = { off: ['neutral', 'Off'], connecting: ['warning', 'Connecting'], connected: ['success', 'Connected'], error: ['danger', 'Does not work'] } as const

const installations = { slack: 'Workspace', telegram: 'Bot ID', discord: 'Application ID' }

/** How the connection to a chat platform is. */
export function ConnectionState({ platform }: { platform: keyof typeof installations }) {
  const q = useQuery(connectionsQuery)
  const c = q.data?.items?.find((x) => x.platform === platform)
  if (!c) return <KVList items={[{ label: 'State', value: q.isError ? 'Unknown' : '…' }]} />
  const [tone, label] = words[c.state]
  return (
    <div className="grid gap-3">
      <KVList
        items={[
          { label: 'State', value: <State tone={tone}>{label}</State> },
          c.name && { label: 'Bot', value: c.name },
          c.installation && { label: installations[platform], value: c.installation, mono: true },
          c.state !== 'off' && { label: 'Since', value: <RelativeTime value={c.since} /> },
        ]}
      />
      {c.error && (
        <Notice tone="danger" icon title="It cannot connect">
          {c.error}
        </Notice>
      )}
      {!!c.missing?.length && platform === 'discord' && (
        <Notice tone="warning" icon title="The bot cannot read the discussions it is asked about">
          Turn on {c.missing.join(', ')} under Bot in Discord’s developer portal. Then turn the connection off and on again here. Until then every message in a thread needs a mention.
        </Notice>
      )}
      {!!c.missing?.length && platform === 'slack' && (
        <Notice tone="warning" icon title="The bot lacks permissions">
          Add {c.missing.join(', ')} to the app and install it again.
          {c.missing.includes('reactions:read') &&
            ' Subscribe it to the event reaction_added too. Without them only members of a space can ask it from Slack.'}
        </Notice>
      )}
      {!!c.missing?.length && platform === 'telegram' && (
        <Notice tone="warning" icon title="Only members can ask the project’s space in some groups">
          Make the bot an administrator of {c.missing.join(', ')}. Telegram tells only administrators about reactions.
        </Notice>
      )}
    </div>
  )
}
