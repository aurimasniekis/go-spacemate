import { SectionForm, SettingsFields, SettingsNumberField, SettingsPage, SettingsSection, useSettings } from '@aurimasniekis/ts-x-ui/settings'
import { createFileRoute } from '@tanstack/react-router'
import type { Schemas } from '@/api'
import { FormSection } from '@/form-section'

export const Route = createFileRoute('/_app/settings/files')({ component: Files })

function Files() {
  const settings = useSettings<Schemas['SettingsFilesValues']>('files')
  return (
    <SettingsPage title="Files" description="How much people may add to conversations and tasks. A lower limit is for new files; what is stored stays.">
      <SectionForm settings={settings} noun="The limits">
        <FormSection title="Size">
          <SettingsFields>
            <SettingsNumberField name="file_mb" label="One file" unit="MB" integer hint="At most 100 MB." />
            <SettingsNumberField name="person_daily_mb" label="One person in 24 hours" unit="MB" integer empty={0} placeholder="No limit" />
            <SettingsNumberField name="total_mb" label="All files together" unit="MB" integer hint="The database and each of its backups grow by as much." />
          </SettingsFields>
        </FormSection>
        <FormSection title="Number">
          <SettingsFields>
            <SettingsNumberField name="message_files" label="Files of a message" integer />
            <SettingsNumberField name="task_files" label="Files of a task" integer />
          </SettingsFields>
        </FormSection>
      </SectionForm>
      <SettingsSection title="Limits of other systems" description="You can set more here, but it does not change these.">
        <ul className="grid list-disc gap-1 pl-5 text-sm">
          <li>A Telegram bot can download files of at most 20 MB.</li>
          <li>SpaceMan takes at most 20 files with a task, and files of at most 25 MB unless its administrator allows more. The page SpaceMan has to know that too.</li>
        </ul>
      </SettingsSection>
    </SettingsPage>
  )
}
