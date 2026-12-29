import { Button, Code, CopyButton, EmptyState, Notice, RelativeTime, Skeleton } from '@aurimasniekis/ts-x-ui'
import { QueryBoundary, useAppMutation } from '@aurimasniekis/ts-x-ui/api'
import { useConfirm } from '@aurimasniekis/ts-x-ui/notifications'
import { SettingsList, SettingsPage, SettingsRow, SettingsSection } from '@aurimasniekis/ts-x-ui/settings'
import { useQuery } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { AtSign } from 'lucide-react'
import { api } from '@/api'
import { sources } from '@/tasks/meta'
import { useSenderMutation } from '@/sender'

export const Route = createFileRoute('/_app/settings/chat-accounts')({ component: ChatAccounts })

function ChatAccounts() {
  const q = useQuery({ queryKey: ['chat-accounts', 'mine'], queryFn: ({ signal }) => api.get('/me/chat-accounts', { signal }) })
  const code = useAppMutation({ mutationFn: () => api.post('/me/chat-accounts/codes') })
  const unlink = useSenderMutation({ mutationFn: (id: string) => api.delete('/me/chat-accounts/{id}', { path: { id } }), success: 'The account is not connected any more.', invalidate: [['chat-accounts']] })
  const confirm = useConfirm()
  return (
    <SettingsPage title="Chat accounts" description="A connected account has your spaces and permissions in the chat. Without one, SpaceMate only knows a name.">
      <SettingsSection title="Connected accounts" bare>
        <QueryBoundary query={q} title="Your accounts could not be loaded" loading={<Skeleton className="h-16" />} isEmpty={(d) => !d.items?.length} empty={<EmptyState icon={AtSign} title="No account connected" description="Make a code below and send it to SpaceMate." />}>
          {(d) => (
            <SettingsList label="Connected accounts">
              {d.items?.map((a) => (
                <SettingsRow
                  key={a.id}
                  title={a.display_name || a.external_id}
                  description={[sources[a.platform] ?? a.platform, <RelativeTime key="at" value={a.updated_at} />]}
                  actions={
                    <Button size="sm" onClick={async () => (await confirm({ title: `Disconnect ${a.display_name}?`, description: 'In the chat, SpaceMate then only knows the name.', confirmLabel: 'Disconnect' })) && unlink.mutate(a.id)}>
                      Disconnect
                    </Button>
                  }
                />
              ))}
            </SettingsList>
          )}
        </QueryBoundary>
      </SettingsSection>
      <SettingsSection title="Connect an account" description="The code works once and only for a few minutes. Send it from the account you want to connect, in a private message.">
        {code.data ? (
          <Notice tone="success" title="Send this to SpaceMate">
            <ul className="mt-1 grid gap-2">
              <li className="flex flex-wrap items-center gap-2">
                Telegram: <Code>/link {code.data.code}</Code> <CopyButton iconOnly text={`/link ${code.data.code}`} />
              </li>
              <li className="flex flex-wrap items-center gap-2">
                Slack: <Code>/spacemate link {code.data.code}</Code> <CopyButton iconOnly text={`/spacemate link ${code.data.code}`} />
              </li>
              <li className="flex flex-wrap items-center gap-2">
                Discord: <Code>link {code.data.code}</Code> <CopyButton iconOnly text={`link ${code.data.code}`} />
              </li>
              <li>
                It ends <RelativeTime value={code.data.expires_at} />.
              </li>
            </ul>
          </Notice>
        ) : (
          <Button variant="primary" className="justify-self-start" loading={code.isPending} onClick={() => code.mutate()}>
            Make a code
          </Button>
        )}
      </SettingsSection>
    </SettingsPage>
  )
}
