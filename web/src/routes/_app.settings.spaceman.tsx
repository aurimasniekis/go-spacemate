import { Button, Code, KVList, Notice, RelativeTime, Text } from '@aurimasniekis/ts-x-ui'
import { SectionForm, SettingsNumberField, SettingsPage, SettingsSecretField, SettingsSection, SettingsTextField, useSettings } from '@aurimasniekis/ts-x-ui/settings'
import { useQuery } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { api, type Schemas } from '@/api'
import { State } from '@/chat/state'

export const Route = createFileRoute('/_app/settings/spaceman')({ component: SpaceMan })

function SpaceMan() {
  const settings = useSettings<Schemas['SettingsSpaceManValues']>('spaceman')
  const status = useQuery({ queryKey: ['settings', 'spaceman-status'], queryFn: ({ signal }) => api.get('/spaceman/status', { signal }) })
  const s = status.data
  const asking = useQuery({ queryKey: ['settings', 'spaceman-asking'], queryFn: ({ signal }) => api.get('/spaceman/asking', { signal }) })
  const a = asking.data
  return (
    <SettingsPage title="SpaceMan" description="Spaces and documents come from SpaceMan, and approved tasks go into its inbox.">
      <SettingsSection
        title="Status"
        actions={
          <Button size="sm" loading={status.isFetching || asking.isFetching} onClick={() => void Promise.all([status.refetch(), asking.refetch()])}>
            Check again
          </Button>
        }
      >
        <KVList
          items={[
            { label: 'Reading', value: !s ? '…' : !s.configured ? <State tone="neutral">Not set up</State> : s.read_error ? <State tone="danger">Does not work</State> : <State tone="success">Works</State> },
            { label: 'Inbox', value: !s ? '…' : !s.configured ? <State tone="neutral">Not set up</State> : s.inbox_error ? <State tone="danger">Does not work</State> : <State tone="success">Works</State> },
          ]}
        />
        {s?.configured && (s.read_error || s.inbox_error) && (
          <Notice tone="danger" icon title="SpaceMan does not work">
            {[...new Set([s.read_error, s.inbox_error].filter(Boolean))].join('. ')}. Check the address and the tokens below; the server log says more.
          </Notice>
        )}
        {s?.files_note && (
          <Notice tone="warning" icon title="No files for requesters yet">
            {s.files_note}
          </Notice>
        )}
      </SettingsSection>
      <SettingsSection title="Asking a project's space" description="The assistant can ask a space in SpaceMan what the board and the documents do not answer.">
        {a && !a.configured && <Text tone="secondary">Not set up. Store a token for asking below to let the assistant ask.</Text>}
        {a?.configured && (
          <div className="grid gap-3">
            {!a.spaces?.length && <Text tone="secondary">No space is switched on.</Text>}
            {!!a.spaces?.length && <KVList items={a.spaces.map((x) => ({ label: x.name, value: <Asking space={x} /> }))} />}
            <Text size="meta" tone="secondary">
              The check asks nothing. It cannot tell whether inquiries are on in SpaceMan: the first real question does.
            </Text>
          </div>
        )}
      </SettingsSection>
      <SettingsSection title="Connection" description="Separate tokens, so that nothing that reads can also write.">
        <SectionForm settings={settings} noun="The SpaceMan connection" secrets={['read_token', 'inbox_token', 'inquiry_token']} invalidate={[['settings', 'spaceman-status'], ['settings', 'spaceman-asking'], ['spaces']]}>
          <SettingsTextField name="url" label="Address" placeholder="https://spaceman.example.com" type="url" />
          <SettingsSecretField name="read_token" label="Token for reading" hint={<>A viewer grant narrowed to <Code>space:read</Code> and <Code>memory:read</Code>.</>} />
          <SettingsSecretField name="inbox_token" label="Token for the inbox" hint={<>An operator grant narrowed to <Code>inbox:write</Code>, <Code>inbox:read_own</Code>, <Code>queue:read_own</Code>, <Code>attachment:write</Code> (files of tasks) and <Code>attachment:read_own</Code> (files that agents hand over for the requester). The assistant never gets it.</>} />
          {!!a?.open && (
            <Notice tone="warning" icon title={a.open === 1 ? '1 question waits for an answer' : `${a.open} questions wait for an answer`}>
              Another token for asking cannot read {a.open === 1 ? 'that answer, and it is' : 'those answers, and they are'} lost. Let {a.open === 1 ? 'it' : 'them'} finish first.
            </Notice>
          )}
          <SettingsSecretField
            name="inquiry_token"
            label="Token for asking"
            hint={
              <>
                Optional. An operator grant narrowed to <Code>inquiry:ask</Code> and <Code>inquiry:read_own</Code>, one <Code>--grant 'operator:&lt;space-id&gt;+inquiry:ask+inquiry:read_own'</Code> for each space, or <Code>operator:*+inquiry:ask+inquiry:read_own</Code> for all. A new space
                needs a new token, so let open questions finish first.
              </>
            }
          />
          <SettingsNumberField name="max_file_mb" label="Largest file SpaceMan takes" unit="MB" integer hint="SpaceMan does not tell its limit; it is 25 unless somebody changed it there. A task with a larger file waits for a reviewer." />
        </SectionForm>
      </SettingsSection>
    </SettingsPage>
  )
}

const checks = { may: ['success', 'The token may ask'], not_allowed: ['danger', 'The token cannot ask'], refused: ['danger', 'The token is refused'], failed: ['danger', 'Could not be checked'] } as const

function Asking({ space: x }: { space: NonNullable<Schemas['ChatAskingStatus']['spaces']>[number] }) {
  const [tone, words] = checks[x.check]
  return (
    <div className="grid justify-items-start gap-1">
      <State tone={tone}>{words}</State>
      {x.note && (
        <Text size="meta" tone="secondary">
          {x.note}
        </Text>
      )}
      <Text size="meta" tone="secondary">
        {x.last && x.last_at ? (
          <>
            Last question: {x.last}, <RelativeTime value={x.last_at} />
          </>
        ) : (
          'Last question: not known yet'
        )}
      </Text>
    </div>
  )
}
