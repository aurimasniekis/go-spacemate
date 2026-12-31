import { Button, Popover, RelativeTime, Text } from '@aurimasniekis/ts-x-ui'
import { useAppMutation } from '@aurimasniekis/ts-x-ui/api'
import { NavLink } from '@aurimasniekis/ts-x-ui/navigation'
import { useQuery } from '@tanstack/react-query'
import { Bell } from 'lucide-react'
import { api } from '@/api'
import { notificationsQuery, taskPath } from './queries'

/** The bell: what happened to my tasks, what waits for me, and answers that came later. */
export function Notifications() {
  const q = useQuery(notificationsQuery)
  const read = useAppMutation({ mutationFn: () => api.post('/notifications/read'), invalidate: [['notifications']] })
  const list = q.data?.items ?? []
  const unread = list.filter((n) => !n.read).length
  return (
    <Popover>
      <Popover.Trigger asChild>
        <Button variant="ghost" size="icon" className="relative" aria-label={unread ? `Notifications, ${unread} unread` : 'Notifications'}>
          <Bell aria-hidden="true" />
          {unread > 0 && <span aria-hidden="true" className="absolute top-1.5 right-1.5 size-2 rounded-full bg-accent-solid" />}
        </Button>
      </Popover.Trigger>
      <Popover.Content align="end" className="w-80 max-w-[90vw] p-0">
        <div className="flex items-center justify-between border-b border-subtle px-3 py-2">
          <Text size="item">Notifications</Text>
          <Button size="sm" variant="ghost" disabled={!unread} onClick={() => read.mutate()}>
            Mark all as read
          </Button>
        </div>
        {list.length === 0 ? (
          <Text tone="muted" className="p-4">
            Nothing yet. Answers to your proposals appear here.
          </Text>
        ) : (
          <ul className="max-h-96 overflow-y-auto">
            {list.slice(0, 30).map((n) => (
              <li key={n.id} className="border-b border-subtle last:border-0">
                <NavLink to={n.conversation_id ? `/conversations/${encodeURIComponent(n.conversation_id)}` : taskPath(n)} className="block px-3 py-2 text-primary hover:bg-surface-hover">
                  <span className={n.read ? 'text-secondary' : 'font-medium'}>{n.text}</span>
                  <Text size="meta" tone="muted" as="div">
                    <RelativeTime value={n.created_at} />
                  </Text>
                </NavLink>
              </li>
            ))}
          </ul>
        )}
      </Popover.Content>
    </Popover>
  )
}
