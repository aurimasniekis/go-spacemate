import * as React from 'react'
import { Button, EmptyState, IconButton, Input, NativeSelect, Notice, Skeleton, Text } from '@aurimasniekis/ts-x-ui'
import { errorMessage, QueryBoundary } from '@aurimasniekis/ts-x-ui/api'
import { useConfirm } from '@aurimasniekis/ts-x-ui/notifications'
import { useCan } from '@aurimasniekis/ts-x-ui/permissions'
import { SectionForm, SettingsField, SettingsFields, SettingsList, SettingsPage, SettingsRow, SettingsSelectField, SettingsSwitchField, SettingsTextArea, SettingsTextField, type SettingsResource } from '@aurimasniekis/ts-x-ui/settings'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { Plus, Trash2, Users } from 'lucide-react'
import { api, type Schemas } from '@/api'
import { FormSection } from '@/form-section'
import { accessLevels, memberRoles, type SpaceInput } from '@/spaces/meta'
import { useSenderMutation } from '@/sender'

export const Route = createFileRoute('/_app/settings/spaces/$id')({ component: SpaceSettingsPage })

// What was changed for one space never goes along to another.
function SpaceSettingsPage() {
  const { id } = Route.useParams()
  return <SpaceSettings key={id} id={id} />
}

type Space = Schemas['SpacesSpace']

const notices: { key: keyof Schemas['SpacesNotify']; label: string }[] = [
  { key: 'created', label: 'Tell reviewers about new proposals' },
  { key: 'question', label: 'Tell the requester about a question' },
  { key: 'approved', label: 'Tell the requester about the approval' },
  { key: 'rejected', label: 'Tell the requester about a rejection' },
  { key: 'delivered', label: 'Tell the requester that SpaceMan has it' },
  { key: 'completed', label: 'Tell the requester when it is done' },
]

const inputOf = (s: Space): SpaceInput => ({
  upstream_id: s.upstream_id, slug: s.slug, name: s.name, description: s.description, icon: s.icon, color: s.color, task_prefix: s.task_prefix, enabled: s.enabled, participation: s.participation,
  allow_proposals: s.allow_proposals, inquiry_access: s.inquiry_access, instructions: s.instructions, knowledge: s.knowledge, notifications: s.notifications,
})

function SpaceSettings({ id }: { id: string }) {
  const navigate = Route.useNavigate()
  const queryKey = ['spaces', 'settings', id]
  const query = useQuery({ queryKey, queryFn: ({ signal }) => api.getVersioned('/spaces/{id}', { path: { id }, signal }) })
  // The form of a settings section edits any resource with a version.
  const settings: SettingsResource<Space> = {
    query, queryKey, canManage: useCan('spaces:manage'),
    put: async (value, etag) => {
      await api.put('/spaces/{id}', { path: { id }, body: inputOf(value), ifMatch: etag })
      return api.getVersioned('/spaces/{id}', { path: { id } })
    },
  }
  const confirm = useConfirm()
  const remove = useSenderMutation({ mutationFn: () => api.delete('/spaces/{id}', { path: { id } }), success: 'The space was disconnected.', invalidate: [['spaces'], ['overview']] })
  const s = query.data?.data
  return (
    <SettingsPage title={s?.name ?? 'Space'} description="Who takes part, and what they may learn." back={{ to: '/settings/spaces', label: 'Spaces' }}>
      <SectionForm settings={settings} noun="The space" invalidate={[['spaces'], ['overview']]}>
        <FormSection title="Space">
          <SettingsSwitchField name="enabled" label="On" hint="Off: tasks can be read, and nothing new is accepted." />
          <SettingsFields>
            <SettingsTextField name="name" label="Name" maxLength={100} />
            <SettingsTextField name="slug" label="Address" mono />
            <SettingsTextField name="task_prefix" label="Start of task keys" mono hint="It cannot change after the first task." />
            <SettingsTextField name="color" label="Color" mono placeholder="#3b82f6" />
          </SettingsFields>
          <SettingsTextArea name="description" label="Description" minRows={2} />
        </FormSection>
        <FormSection title="Taking part">
          <SettingsSelectField
            name="participation"
            label="Who takes part"
            options={[
              { value: 'members_only', label: 'Members only' },
              { value: 'channel_participants', label: 'Members, and whoever is in a connected channel' },
            ]}
          />
          <SettingsSwitchField name="allow_proposals" label="Accept proposals" />
        </FormSection>
        <FormSection title="Assistant">
          <SettingsSelectField name="inquiry_access" label="The most it may tell" hint="A channel or a token can narrow this, never widen it." options={accessLevels} />
          <SettingsTextArea name="instructions" label="Instructions for this space" minRows={3} placeholder="Call the product Orbit, not the app." />
          <SettingsField<Schemas['SpacesSource'][] | null> name="knowledge" label="Documents" hint="Files of the memory of a SpaceMan role. The assistant reads nothing that is not listed.">
            {({ value, set, locked }) => <Knowledge space={id} value={value ?? []} set={set} locked={locked} />}
          </SettingsField>
        </FormSection>
        <FormSection title="Messages">
          <SettingsField<Schemas['SpacesNotify']> name="notifications" label="Who hears about what">
            {({ value, set, locked }) => (
              <div className="grid gap-2">
                {notices.map((n) => (
                  <label key={n.key} className="flex items-center gap-2">
                    <input type="checkbox" className="size-4 accent-accent-solid" checked={value[n.key]} disabled={locked} onChange={(e) => set({ ...value, [n.key]: e.target.checked })} /> {n.label}
                  </label>
                ))}
              </div>
            )}
          </SettingsField>
        </FormSection>
      </SectionForm>
      <Members space={id} />
      <FormSection title="Disconnect">
        <Text tone="secondary">A space with tasks cannot be removed; switch it off instead. SpaceMan keeps everything either way.</Text>
        <Button
          variant="danger"
          className="justify-self-start"
          loading={remove.isPending}
          onClick={async () => (await confirm({ title: `Disconnect ${s?.name}?`, description: 'Members and channels lose it. Nothing changes in SpaceMan.', confirmLabel: 'Disconnect', tone: 'danger' })) && remove.mutate(undefined, { onSuccess: () => void navigate({ to: '/settings/spaces' }) })}
        >
          Disconnect the space
        </Button>
      </FormSection>
    </SettingsPage>
  )
}

const empty: Schemas['SpacesSource'] = { role: '', pattern: '', level: 'project_summary' }

function Knowledge({ space, value, set, locked }: { space: string; value: Schemas['SpacesSource'][]; set: (v: Schemas['SpacesSource'][]) => void; locked: boolean }) {
  const files = useQuery({ queryKey: ['spaces', 'files', space], queryFn: ({ signal }) => api.get('/spaces/{id}/knowledge-files', { path: { id: space }, signal }), retry: false })
  const change = (i: number, patch: Partial<Schemas['SpacesSource']>) => set(value.map((s, n) => (n === i ? { ...s, ...patch } : s)))
  const roles = [...new Set(files.data?.items?.map((f) => f.role))]
  return (
    <div className="grid gap-2">
      <datalist id="roles">{roles.map((r) => <option key={r} value={r} />)}</datalist>
      <datalist id="files">{files.data?.items?.map((f) => <option key={`${f.role}/${f.path}`} value={f.path} />)}</datalist>
      {value.map((s, i) => (
        <div key={i} className="flex flex-wrap gap-2">
          <Input className="w-32 flex-1 font-mono" aria-label="Role" placeholder="role" list="roles" disabled={locked} value={s.role} onChange={(e) => change(i, { role: e.target.value })} />
          <Input className="w-40 flex-2 font-mono" aria-label="File or pattern" placeholder="docs/*.md" list="files" disabled={locked} value={s.pattern} onChange={(e) => change(i, { pattern: e.target.value })} />
          <NativeSelect className="w-44" aria-label="Who may read it" disabled={locked} value={s.level} onChange={(e) => change(i, { level: e.target.value as typeof s.level })}>
            {accessLevels.slice(2).map((l) => (
              <option key={l.value} value={l.value}>
                {l.label}
              </option>
            ))}
          </NativeSelect>
          <IconButton label="Remove" icon={<Trash2 />} disabled={locked} onClick={() => set(value.filter((_, n) => n !== i))} />
        </div>
      ))}
      <Button size="sm" className="justify-self-start" disabled={locked || value.length >= 50} onClick={() => set([...value, empty])}>
        <Plus aria-hidden="true" /> Add documents
      </Button>
    </div>
  )
}

function Members({ space }: { space: string }) {
  const path = { id: space }
  const q = useQuery({ queryKey: ['spaces', 'members', space], queryFn: ({ signal }) => api.get('/spaces/{id}/members', { path, signal }) })
  const mayList = useCan('users:manage')
  const users = useQuery({ queryKey: ['users', 'names'], queryFn: ({ signal }) => api.get('/users', { signal }), enabled: mayList })
  const [user, setUser] = React.useState('')
  const qc = useQueryClient()
  const put = useSenderMutation({
    // A role change must not add somebody who was removed while this list was open.
    mutationFn: (v: { user: string; role: 'viewer' | 'contributor' | 'manager'; change?: boolean }) =>
      api.put('/spaces/{id}/members/{user_id}', { path: { ...path, user_id: v.user }, body: { role: v.role }, ifMatch: v.change ? '*' : undefined }),
    success: 'The members were changed.',
    invalidate: [['spaces']],
    onError: () => void qc.invalidateQueries({ queryKey: ['spaces', 'members', space] }),
  })
  const remove = useSenderMutation({ mutationFn: (id: string) => api.delete('/spaces/{id}/members/{user_id}', { path: { ...path, user_id: id } }), success: 'The member was removed.', invalidate: [['spaces']] })
  const others = users.data?.items?.filter((u) => !q.data?.items?.some((m) => m.user_id === u.id)) ?? []
  return (
    <FormSection title="Members" description="Whoever manages spaces sees all of them without being a member.">
      <QueryBoundary query={q} title="The members could not be loaded" loading={<Skeleton className="h-16" />} isEmpty={(d) => !d.items?.length} empty={<EmptyState icon={Users} title="No members yet" />}>
        {(d) => (
          <SettingsList label="Members">
            {d.items?.map((m) => (
              <SettingsRow
                key={m.user_id}
                title={m.name}
                actions={
                  <>
                    <NativeSelect aria-label={`Role of ${m.name}`} value={m.role} onChange={(e) => put.mutate({ user: m.user_id, role: e.target.value as typeof m.role, change: true })}>
                      {memberRoles.map((r) => (
                        <option key={r.value} value={r.value}>
                          {r.label}
                        </option>
                      ))}
                    </NativeSelect>
                    <IconButton label={`Remove ${m.name}`} icon={<Trash2 />} onClick={() => remove.mutate(m.user_id)} />
                  </>
                }
              />
            ))}
          </SettingsList>
        )}
      </QueryBoundary>
      {users.isError && <Notice tone="danger">{errorMessage(users.error)}</Notice>}
      {others.length > 0 && (
        <div className="flex flex-wrap gap-2">
          <NativeSelect aria-label="Person" value={user} onChange={(e) => setUser(e.target.value)}>
            <option value="">Choose a person</option>
            {others.map((u) => (
              <option key={u.id} value={u.id}>
                {u.display_name || u.username}
              </option>
            ))}
          </NativeSelect>
          <Button disabled={!user} loading={put.isPending} onClick={() => put.mutate({ user, role: 'contributor' }, { onSuccess: () => setUser('') })}>
            Add
          </Button>
        </div>
      )}
    </FormSection>
  )
}
