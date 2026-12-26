import { Code, Text } from '@aurimasniekis/ts-x-ui'
import { NavLink } from '@aurimasniekis/ts-x-ui/navigation'
import { SectionForm, SettingsPage, SettingsSecretField, SettingsSection, SettingsSwitchField, useSettings } from '@aurimasniekis/ts-x-ui/settings'
import { createFileRoute } from '@tanstack/react-router'
import type { Schemas } from '@/api'
import { ConnectionState } from '@/chat/state'

export const Route = createFileRoute('/_app/settings/telegram')({ component: TelegramPage })

function TelegramPage() {
  const settings = useSettings<Schemas['SettingsTelegramValues']>('telegram')
  return (
    <SettingsPage title="Telegram" description="SpaceMate answers in private chats, and in groups when it is mentioned or gets a command.">
      <SettingsSection title="Status">
        <ConnectionState platform="telegram" />
      </SettingsSection>
      <SettingsSection title="Connection">
        <SectionForm settings={settings} noun="The Telegram connection" secrets={['token']} invalidate={[['connections']]}>
          <SettingsSwitchField name="enabled" label="Connect to Telegram" hint="This server asks Telegram for messages, so it needs no public address." />
          <SettingsSecretField name="token" label="Bot token" />
        </SectionForm>
      </SettingsSection>
      <SettingsSection title="Set up the bot">
        <ol className="list-decimal space-y-1 pl-5 text-secondary">
          <li>
            Write <Code>/newbot</Code> to @BotFather and copy the token. Use a bot of its own: two programs cannot share one.
          </li>
          <li>Add the bot to a group and mention it. The group then appears under Channels.</li>
          <li>Without privacy mode the bot also reads messages between mentions and knows more of the discussion.</li>
        </ol>
        <Text className="mt-3">
          <NavLink to="/settings/channels" className="text-accent-fg underline">
            Choose the space of each group
          </NavLink>
        </Text>
      </SettingsSection>
    </SettingsPage>
  )
}
