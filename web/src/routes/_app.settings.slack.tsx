import { Code, ExternalLink, Text } from '@aurimasniekis/ts-x-ui'
import { NavLink } from '@aurimasniekis/ts-x-ui/navigation'
import { SectionForm, SettingsPage, SettingsSecretField, SettingsSection, SettingsSwitchField, useSettings } from '@aurimasniekis/ts-x-ui/settings'
import { createFileRoute } from '@tanstack/react-router'
import type { Schemas } from '@/api'
import { ConnectionState } from '@/chat/state'

export const Route = createFileRoute('/_app/settings/slack')({ component: SlackPage })

function SlackPage() {
  const settings = useSettings<Schemas['SettingsSlackValues']>('slack')
  return (
    <SettingsPage title="Slack" description="SpaceMate answers when it is mentioned, in a thread where only one person talks with it, and in its own direct messages.">
      <SettingsSection title="Status">
        <ConnectionState platform="slack" />
      </SettingsSection>
      <SettingsSection title="Connection">
        <SectionForm settings={settings} noun="The Slack connection" secrets={['app_token', 'bot_token']} invalidate={[['connections']]}>
          <SettingsSwitchField name="enabled" label="Connect to Slack" hint="Over a connection this server opens, so Slack needs no way in." />
          <SettingsSwitchField
            name="match_email"
            label="Link people by e-mail address"
            hint={
              <>
                Whoever writes gets the rights of the account with the address Slack has confirmed for them. Needs the scope <Code>users:read.email</Code>. Without this, people link themselves with a code.
              </>
            }
          />
          <SettingsSecretField name="app_token" label="App-level token" placeholder="xapp-…" hint={<>With the scope <Code>connections:write</Code>.</>} />
          <SettingsSecretField name="bot_token" label="Bot token" placeholder="xoxb-…" />
        </SectionForm>
      </SettingsSection>
      <SettingsSection title="Set up the app">
        <ol className="list-decimal space-y-1 pl-5 text-secondary">
          <li>
            Create an app at <ExternalLink href="https://api.slack.com/apps">api.slack.com/apps</ExternalLink> from the manifest <Code>deploy/slack-app-manifest.yaml</Code>.
          </li>
          <li>Under Basic Information, make an app-level token.</li>
          <li>Install the app to your workspace and copy the bot token.</li>
          <li>Invite the bot to a channel and mention it. The channel then appears under Channels.</li>
        </ol>
        <Text className="mt-3 text-secondary">
          While only one person writes in a thread with SpaceMate, they need no mention there. For that, the app needs the events <Code>message.channels</Code> and <Code>message.groups</Code>. Slack does not say which events an app has, so
          this page cannot show that they are missing. In an app made earlier, add them under Event Subscriptions and save.
        </Text>
        <Text className="mt-3">
          <NavLink to="/settings/channels" className="text-accent-fg underline">
            Choose the space of each channel
          </NavLink>
        </Text>
      </SettingsSection>
    </SettingsPage>
  )
}
