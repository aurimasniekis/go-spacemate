import { Card, EmptyState, RelativeTime, Skeleton } from '@aurimasniekis/ts-x-ui'
import { DetailLayout, Page } from '@aurimasniekis/ts-x-ui/layouts'
import { useQuery } from '@tanstack/react-query'
import { createFileRoute, Navigate } from '@tanstack/react-router'
import { ClipboardList } from 'lucide-react'
import { taskPath, taskQuery } from '@/tasks/queries'
import { TaskActions, TaskBody, TaskFacts } from '@/tasks/task-view'

export const Route = createFileRoute('/_app/spaces/$slug/tasks/$key')({ component: TaskPage })

function TaskPage() {
  const { slug, key } = Route.useParams()
  const q = useQuery(taskQuery(key))
  const t = q.data
  if (q.isError) return <EmptyState icon={ClipboardList} title="There is no such task" description="It does not exist, or you may not see it." />
  if (!t) return <Skeleton className="m-6 h-96" />
  // A task that moved has another key and space; its old address still finds it.
  if (t.key !== key || t.space_slug !== slug) return <Navigate to={taskPath(t)} replace />
  return (
    <DetailLayout
      header={<Page.Header title={`${t.key} ${t.title}`} heading={<span className="whitespace-normal wrap-anywhere">{t.title}</span>} back={{ to: `/spaces/${slug}`, label: t.space_name }} breadcrumbs={[{ label: t.space_name, to: `/spaces/${slug}` }, { label: t.key }]} actions={<TaskActions task={t} />} />}
      aside={
        <div className="grid gap-4">
          <Card title="Details" level={2}>
            <TaskFacts task={t} />
          </Card>
          {!!t.reviews?.length && (
            <Card title="Decisions" level={2}>
              <ul className="grid gap-2">
                {t.reviews.map((r, i) => (
                  <li key={i}>
                    {r.reviewer_name}: {r.decision.replaceAll('_', ' ')}, revision {r.revision}
                    <span className="text-meta text-muted">
                      {' '}
                      <RelativeTime value={r.created_at} />
                    </span>
                    {r.comment && <p className="text-secondary">{r.comment}</p>}
                  </li>
                ))}
              </ul>
            </Card>
          )}
        </div>
      }
    >
      <TaskBody task={t} similar />
    </DetailLayout>
  )
}
