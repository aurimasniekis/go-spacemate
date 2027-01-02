import { Code, ExternalLink, Text } from '@aurimasniekis/ts-x-ui'
import { NavLink } from '@aurimasniekis/ts-x-ui/navigation'
import { SectionForm, SettingsPage, SettingsSecretField, SettingsSection, SettingsSwitchField, useSettings } from '@aurimasniekis/ts-x-ui/settings'
import { useQuery } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import type { Schemas } from '@/api'
import { connectionsQuery } from '@/chat/queries'
import { ConnectionState } from '@/chat/state'

export const Route = createFileRoute('/_app/settings/discord')({ component: DiscordPage })

/** View Channels, Send Messages, Read Message History, Create Public Threads, Send Messages in Threads and Attach Files. */
const permissions = '309237746688'

function DiscordPage() {
  const settings = useSettings<Schemas['SettingsDiscordValues']>('discord')
  const application = useQuery(connectionsQuery).data?.items?.find((c) => c.platform === 'discord')?.installation
  return (
    <SettingsPage title="Discord" description="SpaceMate answers mentions, threads where only one person talks with it, its command and its own direct messages. It leaves everything else alone.">
      <SettingsSection title="Status">
        <ConnectionState platform="discord" />
      </SettingsSection>
      <SettingsSection title="Connection">
        <SectionForm settings={settings} noun="The Discord connection" secrets={['token']} invalidate={[['connections']]}>
          <SettingsSwitchField name="enabled" label="Connect to Discord" hint="Over a connection this server opens, so Discord needs no way in." />
          <SettingsSecretField name="token" label="Bot token" />
        </SectionForm>
      </SettingsSection>
      <SettingsSection title="Set up the bot">
        <ol className="list-decimal space-y-1 pl-5 text-secondary">
          <li>
            Create an application at <ExternalLink href="https://discord.com/developers/applications">discord.com/developers</ExternalLink>. Under Installation, set the install link to none. Under Bot, turn Public Bot off and Message Content Intent on.
          </li>
          <li>Make a token there, enter it above and turn the connection on. After changing the Message Content Intent in Discord, turn the connection off and on.</li>
          <li>
            {application ? (
              <>
                <ExternalLink href={`https://discord.com/oauth2/authorize?client_id=${encodeURIComponent(application)}&scope=bot&permissions=${permissions}`}>Invite the bot to a server</ExternalLink>. You can invite it to more than one.
              </>
            ) : (
              'Once it is connected, the link that invites the bot to a server appears here.'
            )}
          </li>
          <li>In Discord, let the bot see only the channels it is for. Discord sends it every message there. SpaceMate drops what is not for it and stores none of it.</li>
          <li>
            Mention the bot in a channel, or use <Code>/spacemate</Code> there. The channel then appears under Channels.
          </li>
        </ol>
        <Text className="mt-3 text-secondary">While only one person writes in a thread with SpaceMate, they need no mention there. That needs the Message Content Intent.</Text>
        <Text className="mt-3 text-secondary">In a new channel only members of the space may ask, because strangers can often join a Discord server. An administrator can open a channel to everybody there.</Text>
        <Text className="mt-3">
          <NavLink to="/settings/channels" className="text-accent-fg underline">
            Choose the space of each channel
          </NavLink>
        </Text>
      </SettingsSection>
    </SettingsPage>
  )
}
