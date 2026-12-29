import * as React from 'react'
import { Badge, Button, Dialog, EmptyState, Field, Input, NativeSelect, Notice, Skeleton, SwitchRow } from '@aurimasniekis/ts-x-ui'
import { errorMessage, QueryBoundary } from '@aurimasniekis/ts-x-ui/api'
import { useConfirm } from '@aurimasniekis/ts-x-ui/notifications'
import { SettingsList, SettingsPage, SettingsRow, SettingsSection } from '@aurimasniekis/ts-x-ui/settings'
import { useQuery } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { AtSign, Hash } from 'lucide-react'
import { api } from '@/api'
import { connectionsQuery } from '@/chat/queries'
import { accessLevels, levelLabel, type Channel, type ChannelInput } from '@/spaces/meta'
import { sources } from '@/tasks/meta'
import { spacesQuery } from '@/tasks/queries'
import { useSenderMutation } from '@/sender'

export const Route = createFileRoute('/_app/settings/channels')({ component: Channels })

const blank: ChannelInput = { platform: 'slack', installation: '', channel_id: '', topic_id: '', name: '', space_id: '', enabled: true, allow_proposals: true, allow_foreign: false, reply_triggers: false, notify: true, inquiry_access: 'board_only' }

/** What the platforms call the IDs of a channel. */
const ids: Record<ChannelInput['platform'], { installation: string; channel: string; examples: [installation: string, channel: string] }> = {
  slack: { installation: 'Workspace ID', channel: 'Channel ID', examples: ['T…', 'C…'] },
  telegram: { installation: 'Bot ID', channel: 'Chat ID', examples: ['123456', '-100…'] },
  discord: { installation: 'Application ID', channel: 'Channel ID', examples: ['1234567890…', '1234567890…'] },
}

const inputOf = (c: Channel): ChannelInput => ({
  platform: c.platform, installation: c.installation, channel_id: c.channel_id, topic_id: c.topic_id, name: c.name, space_id: c.space_id, enabled: c.enabled, allow_proposals: c.allow_proposals, allow_foreign: c.allow_foreign,
  reply_triggers: c.reply_triggers, members_only: c.members_only, notify: c.notify, inquiry_access: c.inquiry_access,
})

function Channels() {
  const q = useQuery({ queryKey: ['channels'], queryFn: ({ signal }) => api.get('/channels', { signal }) })
  const spaces = useQuery(spacesQuery)
  const [edited, setEdited] = React.useState<Channel | 'new'>()
  const spaceName = (id?: string) => spaces.data?.items?.find((s) => s.id === id)?.name
  return (
    <SettingsPage
      title="Channels"
      description="A channel belongs to one space. SpaceMate tells nothing in a channel without one."
      actions={
        <Button variant="primary" onClick={() => setEdited('new')}>
          Add a channel
        </Button>
      }
    >
      <SettingsSection title="Channels" bare>
        <QueryBoundary query={q} title="The channels could not be loaded" loading={<Skeleton className="h-16" />} isEmpty={(d) => !d.items?.length} empty={<EmptyState icon={Hash} title="No channels yet" description="Mention SpaceMate in a channel, and it appears here." />}>
          {(d) => (
            <SettingsList label="Channels">
              {d.items?.map((c) => (
                <SettingsRow
                  key={c.id}
                  title={
                    <>
                      {c.name || c.channel_id} {!c.space_id ? <Badge tone="warning">No space</Badge> : !c.enabled && <Badge>Off</Badge>}
                    </>
                  }
                  description={[sources[c.platform], spaceName(c.space_id), c.space_id && `Tells: ${levelLabel(c.inquiry_access).toLowerCase()}`, c.topic_id && `Topic ${c.topic_id}`]}
                  actions={
                    <Button size="sm" aria-label={`${c.space_id ? 'Change' : 'Choose a space for'} ${c.name || c.channel_id}`} onClick={() => setEdited(c)}>
                      {c.space_id ? 'Change' : 'Choose a space'}
                    </Button>
                  }
                />
              ))}
            </SettingsList>
          )}
        </QueryBoundary>
      </SettingsSection>
      <People />
      {edited && <ChannelDialog channel={edited === 'new' ? undefined : edited} onClose={() => setEdited(undefined)} />}
    </SettingsPage>
  )
}

function ChannelDialog({ channel, onClose }: { channel?: Channel; onClose: () => void }) {
  const [v, setV] = React.useState<ChannelInput>(() => (channel ? { ...inputOf(channel), enabled: channel.enabled || !channel.space_id } : blank))
  const set = (patch: Partial<ChannelInput>) => setV((old) => ({ ...old, ...patch }))
  const spaces = useQuery(spacesQuery)
  const connections = useQuery(connectionsQuery)
  const confirm = useConfirm()
  const installation = v.installation || connections.data?.items?.find((c) => c.platform === v.platform)?.installation || ''
  const save = useSenderMutation({
    mutationFn: (): Promise<unknown> => {
      const body = { ...v, installation }
      return channel ? api.put('/channels/{id}', { path: { id: channel.id }, body, ifMatch: channel.etag }) : api.post('/channels', { body })
    },
    success: 'The channel was saved.', invalidate: [['channels']], silentErrors: true,
  })
  const remove = useSenderMutation({ mutationFn: () => api.delete('/channels/{id}', { path: { id: channel!.id } }), success: 'The channel was removed.', invalidate: [['channels']] })
  const { slack, telegram, discord } = { slack: v.platform === 'slack', telegram: v.platform === 'telegram', discord: v.platform === 'discord' }
  const label = ids[v.platform]
  const choose = (platform: ChannelInput['platform']) => set({ platform, installation: '', topic_id: '', allow_foreign: false, reply_triggers: false, members_only: platform === 'discord' })
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <Dialog.Content
        title={channel ? channel.name || channel.channel_id : 'Add a channel'}
        footer={
          <>
            {channel && (
              <Button variant="danger" className="mr-auto" loading={remove.isPending} onClick={async () => (await confirm({ title: 'Remove this channel?', description: 'SpaceMate tells nothing there any more. Conversations and tasks stay.', confirmLabel: 'Remove', tone: 'danger' })) && remove.mutate(undefined, { onSuccess: onClose })}>
                Remove
              </Button>
            )}
            <Button variant="ghost" onClick={onClose}>
              Cancel
            </Button>
            <Button variant="primary" type="submit" form="channel" loading={save.isPending}>
              Save
            </Button>
          </>
        }
      >
        <form
          id="channel"
          className="grid gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            save.mutate(undefined, { onSuccess: onClose })
          }}
        >
          {save.isError && (
            <Notice tone="danger" icon title="The channel was not saved">
              {errorMessage(save.error)}
            </Notice>
          )}
          {!channel && (
            <>
              <Field label="Platform">
                {(p) => (
                  <NativeSelect {...p} value={v.platform} onChange={(e) => choose(e.target.value as ChannelInput['platform'])}>
                    <option value="slack">Slack</option>
                    <option value="telegram">Telegram</option>
                    <option value="discord">Discord</option>
                  </NativeSelect>
                )}
              </Field>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label={label.installation} required>
                  {(p) => <Input {...p} className="font-mono" value={installation} placeholder={label.examples[0]} onChange={(e) => set({ installation: e.target.value.trim() })} />}
                </Field>
                <Field label={label.channel} required>
                  {(p) => <Input {...p} className="font-mono" value={v.channel_id} placeholder={label.examples[1]} onChange={(e) => set({ channel_id: e.target.value.trim() })} />}
                </Field>
              </div>
              {telegram && (
                <Field label="Topic" hint="Empty: the whole group">
                  {(p) => <Input {...p} className="font-mono" value={v.topic_id} onChange={(e) => set({ topic_id: e.target.value.trim() })} />}
                </Field>
              )}
              <Field label="Name">{(p) => <Input {...p} value={v.name} placeholder="#product" onChange={(e) => set({ name: e.target.value })} />}</Field>
            </>
          )}
          <Field label="Space">
            {(p) => (
              <NativeSelect {...p} value={v.space_id ?? ''} onChange={(e) => set({ space_id: e.target.value })}>
                <option value="">None: SpaceMate tells nothing here</option>
                {spaces.data?.items?.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </NativeSelect>
            )}
          </Field>
          <Field label="The most it tells everybody here" hint="Everybody in the channel reads the answers.">
            {(p) => (
              <NativeSelect {...p} value={v.inquiry_access} onChange={(e) => set({ inquiry_access: e.target.value as ChannelInput['inquiry_access'] })}>
                {accessLevels.map((l) => (
                  <option key={l.value} value={l.value}>
                    {l.label}
                  </option>
                ))}
              </NativeSelect>
            )}
          </Field>
          <div className="grid gap-3">
          <SwitchRow label="On" checked={v.enabled} onCheckedChange={(enabled) => set({ enabled })} />
          <SwitchRow label="Accept proposals" checked={v.allow_proposals} onCheckedChange={(allow_proposals) => set({ allow_proposals })} />
          <SwitchRow label="Tell the channel about its tasks" checked={v.notify} onCheckedChange={(notify) => set({ notify })} />
          {(discord || v.members_only) && (
            <SwitchRow
              label="Only members of the space may ask"
              description="Off: whoever is in the channel may ask, if the space allows that. Each question to the assistant costs money."
              checked={!!v.members_only}
              onCheckedChange={(members_only) => set({ members_only })}
            />
          )}
          {slack ? (
            <SwitchRow label="Answer people of other organizations" description="In channels shared over Slack Connect" checked={v.allow_foreign} onCheckedChange={(allow_foreign) => set({ allow_foreign })} />
          ) : (
            <SwitchRow label="A reply to SpaceMate counts as a mention" checked={v.reply_triggers} onCheckedChange={(reply_triggers) => set({ reply_triggers })} />
          )}
          </div>
        </form>
      </Dialog.Content>
    </Dialog>
  )
}

function People() {
  const q = useQuery({ queryKey: ['chat-accounts', 'all'], queryFn: ({ signal }) => api.get('/chat-accounts', { signal }) })
  const unlink = useSenderMutation({ mutationFn: (id: string) => api.delete('/chat-accounts/{id}/link', { path: { id } }), success: 'The accounts are not connected any more.', invalidate: [['chat-accounts']] })
  const confirm = useConfirm()
  return (
    <SettingsSection title="People" description="Everybody SpaceMate met in a chat. People connect their account themselves, under Chat accounts." bare>
      <QueryBoundary query={q} title="The people could not be loaded" loading={<Skeleton className="h-16" />} isEmpty={(d) => !d.items?.length} empty={<EmptyState icon={AtSign} title="Nobody yet" />}>
        {(d) => (
          <SettingsList label="People">
            {d.items?.map((a) => (
              <SettingsRow
                key={a.id}
                title={
                  <>
                    {a.display_name || a.external_id} {a.is_foreign && <Badge tone="warning">Other organization</Badge>} {a.is_bot && <Badge>Bot</Badge>}
                  </>
                }
                description={[sources[a.platform], a.user_id ? `Connected to ${a.user_name}` : 'Not connected']}
                actions={
                  a.user_id && (
                    <Button size="sm" aria-label={`Disconnect ${a.display_name}`} onClick={async () => (await confirm({ title: `Disconnect ${a.display_name}?`, description: `In the chat, this account loses the permissions of ${a.user_name}.`, confirmLabel: 'Disconnect' })) && unlink.mutate(a.id)}>
                      Disconnect
                    </Button>
                  )
                }
              />
            ))}
          </SettingsList>
        )}
      </QueryBoundary>
    </SettingsSection>
  )
}
