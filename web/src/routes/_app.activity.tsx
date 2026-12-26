import { Avatar, EmptyState, NativeSelect, RelativeTime, Skeleton, Text, Timeline } from '@aurimasniekis/ts-x-ui'
import { QueryBoundary } from '@aurimasniekis/ts-x-ui/api'
import { ListLayout, Page } from '@aurimasniekis/ts-x-ui/layouts'
import { Markdown } from '@aurimasniekis/ts-x-ui/markdown'
import { NavLink } from '@aurimasniekis/ts-x-ui/navigation'
import { asText, searchParams } from '@aurimasniekis/ts-x-ui/router'
import { useQuery } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { Activity } from 'lucide-react'
import { activityQuery, spacesQuery, taskPath } from '@/tasks/queries'

export const Route = createFileRoute('/_app/activity')({ validateSearch: searchParams({ space: asText }), component: ActivityPage })

function ActivityPage() {
  const { space } = Route.useSearch()
  const navigate = Route.useNavigate()
  const q = useQuery(activityQuery(space))
  const spaces = useQuery(spacesQuery)
  return (
    <ListLayout
      header={
        <Page.Header
          title="Activity"
          description="What happened to the tasks of your spaces."
          actions={
            <NativeSelect aria-label="Space" value={space ?? ''} onChange={(e) => void navigate({ search: { space: e.target.value || undefined }, replace: true })}>
              <option value="">All spaces</option>
              {spaces.data?.items?.map((s) => (
                <option key={s.id} value={s.slug}>
                  {s.name}
                </option>
              ))}
            </NativeSelect>
          }
        />
      }
    >
      <QueryBoundary query={q} title="The activity could not be loaded" loading={<Skeleton className="h-64" />} isEmpty={(d) => !d.items?.length} empty={<EmptyState icon={Activity} title="Nothing happened yet" description="Proposals, comments and decisions appear here." />}>
        {(d) => (
          <Timeline
            className="max-w-3xl"
            items={(d.items ?? []).map((a) => ({
              id: a.id,
              icon: a.kind === 'activity' ? undefined : <Avatar name={a.author} size="sm" />,
              tone: a.kind === 'question' ? 'warning' : 'neutral',
              title: (
                <>
                  {a.author} <Text as="span" tone="secondary">{a.kind === 'activity' ? a.body : a.kind === 'question' ? 'asked about' : 'commented on'}</Text>{' '}
                  <NavLink to={taskPath(a)} className="text-primary underline decoration-subtle underline-offset-4 hover:decoration-current">
                    <span className="font-mono text-meta">{a.task_key}</span> {a.task_title}
                  </NavLink>
                </>
              ),
              time: <RelativeTime value={a.created_at} />,
              description: a.kind === 'activity' ? undefined : <Markdown source={a.body} />,
            }))}
          />
        )}
      </QueryBoundary>
    </ListLayout>
  )
}
