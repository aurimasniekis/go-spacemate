import { Button, KVList, Notice } from '@aurimasniekis/ts-x-ui'
import { useAppMutation } from '@aurimasniekis/ts-x-ui/api'
import { useCan } from '@aurimasniekis/ts-x-ui/permissions'
import { SectionForm, SettingsFields, SettingsNumberField, SettingsPage, SettingsSecretField, SettingsSection, SettingsSelectField, SettingsSwitchField, SettingsTextArea, SettingsTextField, useSettings } from '@aurimasniekis/ts-x-ui/settings'
import { useQuery } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { api, type Schemas } from '@/api'
import { FormSection } from '@/form-section'
import { assistantQuery } from '@/chat/queries'
import { State } from '@/chat/state'

export const Route = createFileRoute('/_app/settings/assistant')({ component: Assistant })

function Assistant() {
  const settings = useSettings<Schemas['SettingsAssistantValues']>('assistant')
  const s = useQuery(assistantQuery).data
  const manages = useCan('settings:manage')
  const test = useAppMutation({ mutationFn: () => api.post('/assistant/test') })
  return (
    <SettingsPage title="Assistant" description="Claude Code answers questions and drafts proposals. It has no shell, no files and no way to approve anything.">
      <SettingsSection
        title="Status"
        actions={
          manages && (
            <Button size="sm" loading={test.isPending} onClick={() => test.mutate()}>
              Ask a test question
            </Button>
          )
        }
      >
        <KVList
          items={[
            { label: 'State', value: !s ? '…' : s.enabled ? <State tone="success">On</State> : <State tone="neutral">Off</State> },
            { label: 'Last 24 hours', value: s ? `${s.requests} requests, ${s.failed} failed` : '…' },
            { label: 'Waiting', value: s?.waiting ?? '…' },
            { label: 'Cost', value: s ? `$${s.cost_usd.toFixed(2)}` : '…' },
          ]}
        />
        {test.data && (
          <Notice tone={test.data.ok ? 'success' : 'danger'} icon title={test.data.ok ? `${test.data.model || 'Claude'} answered` : 'There was no answer'}>
            {test.data.message}
          </Notice>
        )}
      </SettingsSection>
      <SectionForm settings={settings} noun="The assistant" secrets={['credential']} invalidate={[['settings', 'assistant-status']]}>
        <FormSection title="Claude Code">
          <SettingsSwitchField name="enabled" label="Answer with Claude Code" hint="Boards, reviews and delivery work without it." />
          <SettingsSelectField
            name="auth"
            label="Sign in with"
            hint="The sign-in of the server also brings its plugins and settings along. Use it only to try things out."
            options={[
              { value: 'api_key', label: 'An API key' },
              { value: 'oauth_token', label: 'A token of claude setup-token' },
              { value: 'host_login', label: 'The sign-in of the server (for trying out)' },
            ]}
          />
          <SettingsSecretField name="credential" label="API key or token" />
          <SettingsFields>
            <SettingsTextField name="model" label="Model" placeholder="Claude Code's default" mono />
            <SettingsTextField name="binary" label="Program" placeholder="Downloaded, or claude from PATH" mono />
          </SettingsFields>
        </FormSection>
        <FormSection title="Instructions" description="Added to the rules that are built in. Each space can add its own.">
          <SettingsTextArea name="system_prompt" label="For all spaces" minRows={5} placeholder="Answer in the language of the question." />
        </FormSection>
        <FormSection title="Limits">
          <SettingsFields>
            <SettingsNumberField name="timeout_seconds" label="Time for an answer" unit="s" integer />
            <SettingsNumberField name="max_turns" label="Steps for an answer" integer />
            <SettingsNumberField name="max_cost_usd" label="Cost of an answer" unit="$" empty={0} placeholder="No limit" />
            <SettingsNumberField name="concurrency" label="Answers at the same time" integer />
            <SettingsNumberField name="person_hourly_limit" label="Requests of a person in an hour" integer empty={0} placeholder="No limit" />
            <SettingsNumberField name="space_hourly_limit" label="Requests for a space in an hour" integer empty={0} placeholder="No limit" />
            <SettingsNumberField name="max_context_chars" label="Discussion given word by word" unit="characters" integer />
            <SettingsNumberField name="max_answer_chars" label="Length of an answer" unit="characters" integer />
          </SettingsFields>
          <SettingsSwitchField name="summarize_long_talks" label="Summarize long discussions" hint="Off: the oldest part is left out, and the assistant is told so." />
        </FormSection>
        <FormSection title="Questions to a project's space" description="What the assistant asks a space in SpaceMan. It needs the token for asking under Settings, SpaceMan.">
          <SettingsFields>
            <SettingsNumberField name="question_person_limit" label="Questions of a person in an hour" integer empty={0} placeholder="No limit" />
            <SettingsNumberField name="question_channel_limit" label="Questions from a channel in an hour" integer empty={0} placeholder="No limit" />
            <SettingsNumberField name="question_total_limit" label="All questions in an hour" integer empty={0} placeholder="No limit" hint="SpaceMan counts them for the token, over all its spaces." />
            <SettingsTextField name="question_emoji" label="Reaction that allows a question" placeholder="✅" hint="The emoji itself. Where a platform does not have it, the request names the one that counts: 👍 in Telegram for ✅." />
          </SettingsFields>
          <SettingsSwitchField name="question_approval" label="Members can allow the questions of others" hint="In an open channel a member of the space allows it with the reaction. Off: only members ask." />
        </FormSection>
      </SectionForm>
    </SettingsPage>
  )
}
