import * as React from 'react'
import { AuthGuard, UserMenu } from '@aurimasniekis/ts-x-ui/auth'
import { AppShell, useSidebar } from '@aurimasniekis/ts-x-ui/layouts'
import { registerAsyncPaletteEntries, type NavItem } from '@aurimasniekis/ts-x-ui/navigation'
import { useCan } from '@aurimasniekis/ts-x-ui/permissions'
import { RealtimeProvider } from '@aurimasniekis/ts-x-ui/realtime'
import { useQuery } from '@tanstack/react-query'
import { createFileRoute, Outlet } from '@tanstack/react-router'
import { ClipboardList } from 'lucide-react'
import { api } from '@/api'
import { affected } from '@/live'
import { navigation } from '@/navigation'
import { settings } from '@/settings'
import { useSessionWatch } from '@/sender'
import { states } from '@/tasks/meta'
import { Notifications } from '@/tasks/notifications'
import { overviewQuery, taskPath } from '@/tasks/queries'

/** The frame around every signed-in page. Without a session it leads to /sign-in. */
export const Route = createFileRoute('/_app')({
  component: () => (
    <AuthGuard>
      <RealtimeProvider affected={affected}>
        <Frame />
      </RealtimeProvider>
    </AuthGuard>
  ),
})

function Frame() {
  useSessionWatch()
  const reads = useCan('tasks:read')
  const overview = useQuery({ ...overviewQuery, enabled: reads })
  const waiting = overview.data?.to_review ?? 0
  const items = React.useMemo(() => navigation.map((n) => ('to' in n && n.id === 'review' ? ({ ...n, badge: waiting, badgeTone: 'accent' } satisfies NavItem) : n)), [waiting])
  // Keys such as ORB-42 and words lead to tasks from the command palette.
  React.useEffect(() => {
    if (!reads) return
    return registerAsyncPaletteEntries('tasks', async (q, signal) => {
      const found = await api.get('/tasks', { query: { q, limit: 8 }, signal })
      return (found.items ?? []).map((t) => ({ id: `task.${t.id}`, group: 'Tasks', label: `${t.key} ${t.title}`, description: `${t.space_name}, ${states[t.state].label.toLowerCase()}`, icon: ClipboardList, perform: (ctx) => ctx.navigate(taskPath(t)) }))
    })
  }, [reads])
  return (
    <AppShell navigation={items} settings={settings} sidebarFooter={<Me />}>
      <Outlet />
    </AppShell>
  )
}

function Me() {
  const { collapsed, mode } = useSidebar()
  const compact = collapsed && mode !== 'mobile'
  return (
    <div className={compact ? 'grid justify-items-center gap-1' : 'flex items-center gap-1'}>
      <div className="min-w-0 flex-1">
        <UserMenu compact={compact} />
      </div>
      <Notifications />
    </div>
  )
}
