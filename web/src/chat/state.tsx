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

/** How the connection to a chat platform is. */
export function ConnectionState({ platform }: { platform: 'slack' | 'telegram' }) {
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
          c.installation && { label: platform === 'slack' ? 'Workspace' : 'Bot ID', value: c.installation, mono: true },
          c.state !== 'off' && { label: 'Since', value: <RelativeTime value={c.since} /> },
        ]}
      />
      {c.error && (
        <Notice tone="danger" icon title="It cannot connect">
          {c.error}
        </Notice>
      )}
      {!!c.missing?.length && (
        <Notice tone="warning" icon title="The bot lacks permissions">
          Add {c.missing.join(', ')} to the app and install it again.
        </Notice>
      )}
    </div>
  )
}
