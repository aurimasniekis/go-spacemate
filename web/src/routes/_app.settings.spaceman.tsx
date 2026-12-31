import { Button, Code, KVList, Notice } from '@aurimasniekis/ts-x-ui'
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
  return (
    <SettingsPage title="SpaceMan" description="Spaces and documents come from SpaceMan, and approved tasks go into its inbox.">
      <SettingsSection
        title="Status"
        actions={
          <Button size="sm" loading={status.isFetching} onClick={() => void status.refetch()}>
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
      </SettingsSection>
      <SettingsSection title="Connection" description="Two tokens, so that nothing that reads can also write.">
        <SectionForm settings={settings} noun="The SpaceMan connection" secrets={['read_token', 'inbox_token']} invalidate={[['settings', 'spaceman-status'], ['spaces']]}>
          <SettingsTextField name="url" label="Address" placeholder="https://spaceman.example.com" type="url" />
          <SettingsSecretField name="read_token" label="Token for reading" hint={<>A viewer grant narrowed to <Code>space:read</Code> and <Code>memory:read</Code>.</>} />
          <SettingsSecretField name="inbox_token" label="Token for the inbox" hint={<>An operator grant narrowed to <Code>inbox:write</Code>, <Code>inbox:read_own</Code>, <Code>queue:read_own</Code> and <Code>attachment:write</Code>, which files of tasks need. The assistant never gets it.</>} />
          <SettingsNumberField name="max_file_mb" label="Largest file SpaceMan takes" unit="MB" integer hint="SpaceMan does not tell its limit; it is 25 unless somebody changed it there. A task with a larger file waits for a reviewer." />
        </SectionForm>
      </SettingsSection>
    </SettingsPage>
  )
}
