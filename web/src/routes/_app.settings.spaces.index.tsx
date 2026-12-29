import * as React from 'react'
import { Badge, Button, Dialog, EmptyState, Field, Input, Notice, Skeleton } from '@aurimasniekis/ts-x-ui'
import { errorMessage, QueryBoundary } from '@aurimasniekis/ts-x-ui/api'
import { NavLink } from '@aurimasniekis/ts-x-ui/navigation'
import { SettingsList, SettingsPage, SettingsRow, SettingsSection } from '@aurimasniekis/ts-x-ui/settings'
import { useQuery } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { Layers, Orbit } from 'lucide-react'
import { api, type Schemas } from '@/api'
import { levelLabel, newSpace } from '@/spaces/meta'
import { SpaceMark } from '@/tasks/meta'
import { spacesQuery } from '@/tasks/queries'
import { useSenderMutation } from '@/sender'

export const Route = createFileRoute('/_app/settings/spaces/')({ component: SpacesSettings })

function SpacesSettings() {
  const connected = useQuery(spacesQuery)
  // Without a connection there is nothing to ask.
  const status = useQuery({ queryKey: ['settings', 'spaceman-status'], queryFn: ({ signal }) => api.get('/spaceman/status', { signal }) })
  const configured = status.data?.configured
  const found = useQuery({
    enabled: !!configured,
     queryKey: ['spaces', 'discovered'], queryFn: ({ signal }) => api.get('/spaceman/spaces', { signal }), retry: false })
  const [adding, setAdding] = React.useState<Schemas['SpacesDiscovered']>()
  return (
    <SettingsPage title="Spaces" description="Nobody sees a space of SpaceMan until you connect it here.">
      <SettingsSection title="Connected spaces" bare>
        <QueryBoundary query={connected} title="The spaces could not be loaded" loading={<Skeleton className="h-16" />} isEmpty={(d) => !d.items?.length} empty={<EmptyState icon={Layers} title="No space is connected" description="Choose one below." />}>
          {(d) => (
            <SettingsList label="Connected spaces">
              {d.items?.map((s) => (
                <SettingsRow
                  key={s.id}
                  icon={<SpaceMark name={s.name} color={s.color} />}
                  title={
                    <>
                      {s.name} {!s.enabled && <Badge>Off</Badge>}
                    </>
                  }
                  description={[<span key="p" className="font-mono">{s.task_prefix}</span>, s.participation === 'members_only' ? 'Members only' : 'Members and channels', `Assistant tells: ${levelLabel(s.inquiry_access).toLowerCase()}`]}
                  actions={
                    <Button asChild size="sm">
                      <NavLink to={`/settings/spaces/${s.id}`} aria-label={`Change ${s.name}`}>
                        Change
                      </NavLink>
                    </Button>
                  }
                />
              ))}
            </SettingsList>
          )}
        </QueryBoundary>
      </SettingsSection>
      <SettingsSection title="More in SpaceMan" bare>
        {configured === false ? (
          <EmptyState
            icon={Orbit}
            title="SpaceMan is not connected"
            action={
              <Button asChild>
                <NavLink to="/settings/spaceman">Connect SpaceMan</NavLink>
              </Button>
            }
          />
        ) : found.isError ? (
          <Notice
            tone="warning"
            icon
            title="SpaceMan did not tell its spaces"
            actions={
              <Button asChild size="sm">
                <NavLink to="/settings/spaceman">Open the connection</NavLink>
              </Button>
            }
          >
            {errorMessage(found.error)}
          </Notice>
        ) : (
          <QueryBoundary query={found} loading={<Skeleton className="h-16" />} isEmpty={(d) => !d.items?.some((s) => !s.connected_as)} empty={<EmptyState icon={Orbit} title="No other spaces" description="The token for reading sees no space that is not connected already." />}>
            {(d) => (
              <SettingsList label="More in SpaceMan">
                {d.items?.filter((s) => !s.connected_as).map((s) => (
                  <SettingsRow
                    key={s.id}
                    title={s.name}
                    description={[s.description || s.slug, s.state]}
                    actions={
                      <Button size="sm" aria-label={`Connect ${s.name}`} onClick={() => setAdding(s)}>
                        Connect
                      </Button>
                    }
                  />
                ))}
              </SettingsList>
            )}
          </QueryBoundary>
        )}
      </SettingsSection>
      {adding && <ConnectDialog found={adding} onClose={() => setAdding(undefined)} />}
    </SettingsPage>
  )
}

function ConnectDialog({ found, onClose }: { found: Schemas['SpacesDiscovered']; onClose: () => void }) {
  const navigate = Route.useNavigate()
  const [v, setV] = React.useState(() => newSpace(found))
  const save = useSenderMutation({ mutationFn: () => api.post('/spaces', { body: v }), success: `${v.name} is connected.`, invalidate: [['spaces'], ['overview']], silentErrors: true })
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <Dialog.Content
        title={`Connect ${found.name}`}
        description="Only members see it. You add them next."
        footer={
          <>
            <Button variant="ghost" onClick={onClose}>
              Cancel
            </Button>
            <Button variant="primary" type="submit" form="connect" loading={save.isPending}>
              Connect
            </Button>
          </>
        }
      >
        <form
          id="connect"
          className="grid gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            save.mutate(undefined, { onSuccess: (s) => void navigate({ to: '/settings/spaces/$id', params: { id: s.id } }) })
          }}
        >
          {save.isError && (
            <Notice tone="danger" icon title="The space was not connected">
              {errorMessage(save.error)}
            </Notice>
          )}
          <Field label="Name" required>
            {(p) => <Input {...p} value={v.name} maxLength={100} onChange={(e) => setV({ ...v, name: e.target.value })} />}
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Address" required hint={`/spaces/${v.slug}`}>
              {(p) => <Input {...p} value={v.slug} className="font-mono" onChange={(e) => setV({ ...v, slug: e.target.value.toLowerCase() })} />}
            </Field>
            <Field label="Start of task keys" required hint={`Such as ${v.task_prefix || 'ORB'}-42. It cannot change after the first task.`}>
              {(p) => <Input {...p} value={v.task_prefix} className="font-mono" onChange={(e) => setV({ ...v, task_prefix: e.target.value.toUpperCase() })} />}
            </Field>
          </div>
        </form>
      </Dialog.Content>
    </Dialog>
  )
}
