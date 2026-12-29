import * as React from 'react'
import { Button, Dialog, EmptyState, Field, Input, NativeSelect, Notice, Skeleton } from '@aurimasniekis/ts-x-ui'
import { errorMessage, QueryBoundary } from '@aurimasniekis/ts-x-ui/api'
import { CheckboxGroup } from '@aurimasniekis/ts-x-ui'
import { NavLink } from '@aurimasniekis/ts-x-ui/navigation'
import { SettingsList, SettingsPage, SettingsRow, SettingsSection } from '@aurimasniekis/ts-x-ui/settings'
import { useQuery } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { KeyRound } from 'lucide-react'
import { api, type Schemas } from '@/api'
import { accessLevels } from '@/spaces/meta'
import { spacesQuery } from '@/tasks/queries'
import { useSenderMutation } from '@/sender'

export const Route = createFileRoute('/_app/settings/clients')({ component: Clients })

type Token = Schemas['WebapiTokenInfo']

/** As the server has it, see ClientPolicy in internal/spaces. */
const mostPerHour = 100_000

/** Why a written limit cannot be saved. Nothing is 0, which is no limit. */
function limitError(written: string) {
  const t = written.trim()
  if (t.startsWith('-')) return 'Enter 0 for no limit, or a larger number.'
  if (!/^\d*$/.test(t)) return 'Enter a whole number, or 0 for no limit.'
  if (Number(t) > mostPerHour) return `Enter ${mostPerHour.toLocaleString('en-US')} or less.`
  return undefined
}

function Clients() {
  const q = useQuery({ queryKey: ['tokens'], queryFn: ({ signal }) => api.get('/auth/tokens', { signal }) })
  const [token, setToken] = React.useState<Token>()
  return (
    <SettingsPage title="Client access" description="An API token can do what you can do. Narrow it here before you give it to a script or an assistant. No token can approve a task.">
      <SettingsSection title="Tokens" bare>
        <QueryBoundary
          query={q}
          title="Your tokens could not be loaded"
          loading={<Skeleton className="h-16" />}
          isEmpty={(d) => !d?.length}
          empty={
            <EmptyState
              icon={KeyRound}
              title="No tokens yet"
              action={
                <Button asChild>
                  <NavLink to="/settings/tokens">Make a token</NavLink>
                </Button>
              }
            />
          }
        >
          {(d) => (
            <SettingsList label="Tokens">
              {d?.map((t) => (
                <SettingsRow
                  key={t.id}
                  title={t.name}
                  description={t.hint}
                  actions={
                    <Button size="sm" onClick={() => setToken(t)}>
                      Limit
                    </Button>
                  }
                />
              ))}
            </SettingsList>
          )}
        </QueryBoundary>
      </SettingsSection>
      {token && <PolicyDialog token={token} onClose={() => setToken(undefined)} />}
    </SettingsPage>
  )
}

function PolicyDialog({ token, onClose }: { token: Token; onClose: () => void }) {
  const q = useQuery({ queryKey: ['policy', token.id], queryFn: ({ signal }) => api.get('/clients/{id}/policy', { path: { id: token.id }, signal }), gcTime: 0 })
  const spaces = useQuery(spacesQuery)
  const [draft, setDraft] = React.useState<Partial<Schemas['SpacesClientPolicy']>>({})
  const save = useSenderMutation({
    mutationFn: (body: Schemas['SpacesClientPolicy']) => api.put('/clients/{id}/policy', { path: { id: token.id }, body }),
    success: `${token.name} was limited.`,
    invalidate: [['policy']],
    silentErrors: true,
  })
  // The limit as written, so that nothing is read from it that was not typed.
  const [written, setWritten] = React.useState<string>()
  const v = q.data && { ...q.data, ...draft }
  const limit = written ?? String(q.data?.requests_per_hour ?? 0)
  const wrong = limitError(limit)
  const fields = React.useRef<HTMLDivElement>(null)
  const send = () => {
    if (!v || !fields.current) return
    if (wrong) return fields.current.querySelector<HTMLInputElement>('[aria-invalid="true"]')?.focus()
    save.mutate({ space_ids: v.space_ids, inquiry_access: v.inquiry_access, requests_per_hour: Number(limit.trim()) }, { onSuccess: onClose })
  }
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <Dialog.Content
        title={`Limit ${token.name}`}
        footer={
          <>
            <Button variant="ghost" onClick={onClose}>
              Cancel
            </Button>
            <Button variant="primary" disabled={!v} loading={save.isPending} onClick={send}>
              Save
            </Button>
          </>
        }
      >
        {(q.isError || save.isError) && (
          <Notice tone="danger" icon title="That did not work">
            {errorMessage(q.error ?? save.error)}
          </Notice>
        )}
        {v ? (
          <div ref={fields} className="grid gap-4">
            <fieldset className="grid gap-2">
              <legend className="mb-1 font-medium">Spaces</legend>
              <CheckboxGroup label="Spaces" options={(spaces.data?.items ?? []).map((s) => ({ value: s.id, label: s.name }))} value={v.space_ids ?? []} onValueChange={(space_ids) => setDraft({ ...draft, space_ids })} />
              <p className="text-meta text-secondary">Choose none to allow all your spaces.</p>
            </fieldset>
            <Field label="The assistant may tell it" hint="Never more than the space allows">
              {(p) => (
                <NativeSelect {...p} value={v.inquiry_access} onChange={(e) => setDraft({ ...draft, inquiry_access: e.target.value as typeof v.inquiry_access })}>
                  {accessLevels.map((l) => (
                    <option key={l.value} value={l.value}>
                      {l.label}
                    </option>
                  ))}
                </NativeSelect>
              )}
            </Field>
            <Field label="Questions and proposals in an hour" hint="0 or empty: no limit" error={wrong}>
              {(p) => <Input {...p} inputMode="numeric" autoComplete="off" value={limit} onChange={(e) => setWritten(e.target.value)} />}
            </Field>
          </div>
        ) : (
          <Skeleton className="h-40" />
        )}
      </Dialog.Content>
    </Dialog>
  )
}
