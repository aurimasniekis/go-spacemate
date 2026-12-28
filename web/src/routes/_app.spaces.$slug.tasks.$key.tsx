import * as React from 'react'
import { Card, EmptyState, RelativeTime, Skeleton } from '@aurimasniekis/ts-x-ui'
import { DetailLayout, Page } from '@aurimasniekis/ts-x-ui/layouts'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { ClipboardList } from 'lucide-react'
import { taskPath, taskQuery } from '@/tasks/queries'
import { StaleTask } from '@/tasks/stale'
import { TaskActions, TaskBody, TaskFacts } from '@/tasks/task-view'

export const Route = createFileRoute('/_app/spaces/$slug/tasks/$key')({ component: TaskPage })

function TaskPage() {
  const { slug, key } = Route.useParams()
  const q = useQuery(taskQuery(key))
  const t = q.data
  const client = useQueryClient()
  const navigate = Route.useNavigate()
  // A task that moved has another key and space; its old address still finds it.
  // The page stays as it is, with what was typed, while the address follows.
  const moved = t && (t.key !== key || t.space_slug !== slug)
  React.useEffect(() => {
    if (!moved) return
    // What is cached under the new address may be newer than this answer.
    const to = taskQuery(t.key).queryKey
    client.setQueryData(to, (old) => (old && old.version >= t.version ? old : t))
    void client.invalidateQueries({ queryKey: to, exact: true })
    void navigate({ to: taskPath(t), replace: true, ignoreBlocker: true })
  }, [moved, t, client, navigate])
  // What is shown, and typed, stays when only loading it again failed.
  if (!t) return q.isError ? <EmptyState icon={ClipboardList} title="There is no such task" description="It does not exist, or you may not see it." /> : <Skeleton className="m-6 h-96" />
  return (
    <DetailLayout
      key={t.id}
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
      {q.isError && <StaleTask error={q.error} />}
      <TaskBody task={t} similar />
    </DetailLayout>
  )
}
