import * as React from 'react'
import { Button, Card, EmptyState, MetricCard, Notice, RelativeTime, Skeleton, Text } from '@aurimasniekis/ts-x-ui'
import { displayName, useAuth } from '@aurimasniekis/ts-x-ui/auth'
import { DashboardLayout, Page } from '@aurimasniekis/ts-x-ui/layouts'
import { NavLink } from '@aurimasniekis/ts-x-ui/navigation'
import { useCan } from '@aurimasniekis/ts-x-ui/permissions'
import { useQuery } from '@tanstack/react-query'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { Layers, Plus } from 'lucide-react'
import { SpaceMark, states } from '@/tasks/meta'
import { overviewQuery, spacesQuery, taskPath, type Task, type TaskState } from '@/tasks/queries'
import { TaskDialog } from '@/tasks/task-form'
import { TaskLine } from '@/tasks/task-view'

export const Route = createFileRoute('/_app/')({ component: Home })

function Home() {
  const { me } = useAuth()
  const overview = useQuery(overviewQuery)
  const spaces = useQuery(spacesQuery)
  const manages = useCan('spaces:manage')
  const reviews = useCan('tasks:review')
  const navigate = useNavigate()
  const [creating, setCreating] = React.useState(false)
  const open = (spaces.data?.items ?? []).filter((s) => s.access.propose && s.enabled)
  const d = overview.data
  const sum = (...of: TaskState[]) => (d?.spaces ?? []).reduce((n, s) => n + of.reduce((m, state) => m + (s.counts[state] ?? 0), 0), 0)
  return (
    <DashboardLayout
      header={
        <Page.Header
          title="Home"
          description={`Welcome, ${displayName(me)}.`}
          actions={
            open.length > 0 && (
              <Button variant="primary" onClick={() => setCreating(true)}>
                <Plus aria-hidden="true" /> New task
              </Button>
            )
          }
        />
      }
      metrics={
        <>
          {reviews && <MetricCard label="To review" value={d?.to_review ?? '…'} />}
          <MetricCard label="Needs information" value={d ? sum('needs_information') : '…'} />
          <MetricCard label="In SpaceMan" value={d ? sum('accepted', 'in_spaceman') : '…'} />
          <MetricCard label="Done" value={d ? sum('done') : '…'} />
        </>
      }
    >
      {overview.isError && (
        <Notice tone="danger" icon title="The overview did not load" className="lg:col-span-full">
          Reload the page to try again.
        </Notice>
      )}
      {!d && !overview.isError && <Skeleton className="h-40 lg:col-span-full" />}
      {d && !d.spaces?.length && (
        <Card className="lg:col-span-full">
          <EmptyState
            icon={Layers}
            title="No spaces yet"
            description={manages ? 'Connect SpaceMan, then choose which of its spaces people here work with.' : 'Ask an administrator to add you to a space.'}
            action={
              manages && (
                <Button asChild variant="primary">
                  <NavLink to="/settings/spaces">Connect a space</NavLink>
                </Button>
              )
            }
          />
        </Card>
      )}
      {!!d?.needs?.length && <Tasks title="Waiting for your answer" tasks={d.needs} />}
      {!!d?.deliveries?.length && <Tasks title="Approved, not in SpaceMan yet" tasks={d.deliveries} />}
      {!!d?.spaces?.length && (
        <Card title="Spaces">
          <ul className="-mx-2 grid min-w-0 grid-cols-1">
            {d.spaces.map((s) => (
              <li key={s.space_id}>
                <NavLink to={`/spaces/${s.slug}`} className="flex items-center gap-2 rounded-sm px-2 py-1.5 text-primary hover:bg-surface-hover">
                  <SpaceMark name={s.name} color={s.color} />
                  <span className="min-w-0 flex-1 truncate">{s.name}</span>
                  <Text as="span" size="meta" tone="muted">
                    {(['proposed', 'ready', 'in_spaceman'] as const).filter((k) => s.counts[k]).map((k) => `${s.counts[k]} ${states[k].label.replace('In S', 'in S').replace('Proposed', 'proposed').replace('Ready', 'ready')}`).join(', ') || 'Nothing open'}
                  </Text>
                </NavLink>
              </li>
            ))}
          </ul>
        </Card>
      )}
      {!!d?.mine?.length && <Tasks title="Your latest tasks" tasks={d.mine} />}
      {!!d?.activity?.length && (
        <Card
          title="Activity"
          className="lg:col-span-full"
          actions={
            <Button asChild size="sm" variant="ghost">
              <NavLink to="/activity">All activity</NavLink>
            </Button>
          }
        >
          <ul className="grid grid-cols-1 gap-2">
            {d.activity.slice(0, 8).map((a) => (
              <li key={a.id} className="flex items-baseline gap-2">
                <span className="min-w-0 flex-1 truncate">
                  <span className="font-medium">{a.author}</span> <span className="text-secondary">{a.kind === 'activity' ? a.body : a.kind === 'question' ? 'asked about' : 'commented on'}</span>{' '}
                  <NavLink to={taskPath(a)} className="text-primary underline decoration-subtle underline-offset-4 hover:decoration-current">
                    <span className="font-mono text-meta">{a.task_key}</span> {a.task_title}
                  </NavLink>
                </span>
                <Text as="span" size="meta" tone="muted" className="shrink-0">
                  <RelativeTime value={a.created_at} />
                </Text>
              </li>
            ))}
          </ul>
        </Card>
      )}
      {creating && <TaskDialog spaces={open} onClose={() => setCreating(false)} onSaved={(t) => void navigate({ to: taskPath(t) })} />}
    </DashboardLayout>
  )
}

const Tasks = ({ title, tasks }: { title: string; tasks: Task[] }) => (
  <Card title={title}>
    <ul className="-mx-2 grid min-w-0 grid-cols-1">
      {tasks.map((t) => (
        <li key={t.id}>
          <NavLink to={taskPath(t)} className="block rounded-sm px-2 text-primary py-1.5 hover:bg-surface-hover">
            <TaskLine task={t} />
          </NavLink>
        </li>
      ))}
    </ul>
  </Card>
)
