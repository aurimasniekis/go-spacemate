import * as React from 'react'
import { Card, EmptyState, KbdCombo, NativeSelect, Notice, RelativeTime, Skeleton, Text } from '@aurimasniekis/ts-x-ui'
import { errorMessage } from '@aurimasniekis/ts-x-ui/api'
import { useShortcut } from '@aurimasniekis/ts-x-ui/hooks'
import { Page, SplitLayout } from '@aurimasniekis/ts-x-ui/layouts'
import { asText, searchParams } from '@aurimasniekis/ts-x-ui/router'
import { useQuery } from '@tanstack/react-query'
import { createFileRoute, Link } from '@tanstack/react-router'
import { ClipboardCheck } from 'lucide-react'
import { DecisionDialog, type Decision } from '@/tasks/decide'
import { PriorityLabel, StateBadge } from '@/tasks/meta'
import { spacesQuery, taskQuery, tasksQuery } from '@/tasks/queries'
import { TaskActions, TaskBody, TaskFacts } from '@/tasks/task-view'

export const Route = createFileRoute('/_app/review')({ validateSearch: searchParams({ task: asText, space: asText }), component: ReviewQueue })

function ReviewQueue() {
  const { task: key, space } = Route.useSearch()
  const navigate = Route.useNavigate()
  const spaces = useQuery(spacesQuery)
  const q = useQuery(tasksQuery({ review: true, space, state: ['proposed', 'ready'], sort: '-priority', limit: 100 }))
  const list = q.data?.items ?? []
  const current = useQuery({ ...taskQuery(key ?? ''), enabled: !!key })
  const task = key ? current.data : undefined
  // A decision dialog belongs to the proposal that was open when it was asked for.
  const [asked, setAsked] = React.useState<{ on: string; decision: Decision }>()
  if (asked && asked.on !== key) setAsked(undefined)
  const ask = (decision: Decision) => key && setAsked({ on: key, decision })
  const at = list.findIndex((t) => t.key === key)
  const go = (to: number) => list[to] && void navigate({ search: (old) => ({ ...old, task: list[to]!.key }), replace: true })
  const scope = 'Review queue'
  useShortcut('j', () => go(at + 1), { description: 'Next proposal', scope })
  useShortcut('k', () => go(Math.max(at - 1, 0)), { description: 'Previous proposal', scope })
  const open = !!task && task.access.review && ['proposed', 'ready', 'needs_information'].includes(task.state)
  useShortcut('a', () => ask('approve'), { description: 'Approve (asks first)', scope }, open)
  useShortcut('i', () => ask('question'), { description: 'Ask for information', scope }, open)
  useShortcut('x', () => ask('reject'), { description: 'Reject (asks first)', scope }, open)
  // What comes after a decided proposal; the list no longer has it.
  const decided = (done: boolean) => {
    setAsked(undefined)
    if (done) void navigate({ search: (old) => ({ ...old, task: (list[at + 1] ?? list[at - 1])?.key }), replace: true })
  }
  return (
    <>
    <SplitLayout
      listLabel="Proposals"
      detailLabel="Proposal"
      listWidth={380}
      saveAs="review"
      list={
        <div className="grid grid-cols-1 content-start gap-3 p-4">
          <Page.Header
            title="Review queue"
            description={q.data ? `${list.length}${q.data.next_cursor ? '+' : ''} waiting` : undefined}
            actions={
              <NativeSelect aria-label="Space" value={space ?? ''} onChange={(e) => void navigate({ search: { space: e.target.value || undefined } })}>
                <option value="">All spaces</option>
                {spaces.data?.items?.filter((s) => s.access.review).map((s) => (
                  <option key={s.id} value={s.slug}>
                    {s.name}
                  </option>
                ))}
              </NativeSelect>
            }
          />
          {q.isError && (
            <Notice tone="danger" icon title="The queue could not be loaded">
              {errorMessage(q.error)}
            </Notice>
          )}
          {q.isPending && <Skeleton className="h-48" />}
          {q.data && !list.length && <EmptyState icon={ClipboardCheck} title="Nothing to review" description="New proposals appear here." />}
          <ul className="-mx-2 grid grid-cols-1 gap-0.5">
            {list.map((t) => (
              <li key={t.id}>
                <Link
                  to="/review"
                  search={(old) => ({ ...old, task: t.key })}
                  aria-current={t.key === key ? 'true' : undefined}
                  className="block rounded-md px-2 py-2 text-primary hover:bg-surface-hover aria-[current=true]:bg-nav-active"
                >
                  <span className="flex items-center gap-2 text-meta text-secondary">
                    <PriorityLabel priority={t.priority} iconOnly />
                    <span className="font-mono">{t.key}</span>
                    <span className="min-w-0 flex-1 truncate">{t.requester_name}</span>
                    <RelativeTime value={t.updated_at} />
                  </span>
                  <span className="mt-0.5 line-clamp-2 font-medium">{t.title}</span>
                </Link>
              </li>
            ))}
          </ul>
        </div>
      }
      placeholder={
        <EmptyState
          icon={ClipboardCheck}
          title="Choose a proposal"
          description={
            <>
              <KbdCombo combo="j" /> and <KbdCombo combo="k" /> go through the queue.
            </>
          }
        />
      }
      detail={
        key && (
          // The list can be resized, so the columns follow the width of this pane and not of the window.
          <div className="@container grid grid-cols-1 content-start gap-5 p-4 lg:p-6">
            {current.isError && (
              <Notice tone="danger" icon title="The proposal could not be loaded">
                {errorMessage(current.error)}
              </Notice>
            )}
            {current.isPending && <Skeleton className="h-64" />}
            {task && (
              // Nothing typed about one proposal goes along to the next.
              <React.Fragment key={task.id}>
                <div className="grid gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <Link to="/review" search={{ space }} className="text-accent-fg underline lg:hidden">
                      Back to the queue
                    </Link>
                    <span className="font-mono text-meta text-muted">{task.key}</span>
                    <StateBadge state={task.state} />
                    <Text as="span" size="meta" tone="secondary">
                      {task.space_name}
                    </Text>
                  </div>
                  <Text size="title" asChild>
                    <h2 className="wrap-anywhere">{task.title}</h2>
                  </Text>
                </div>
                <TaskActions task={task} />
                <div className="grid grid-cols-1 items-start gap-5 @4xl:grid-cols-[minmax(0,1fr)_20rem]">
                  <div className="min-w-0 @4xl:col-start-2 @4xl:row-start-1">
                    <Card title="Details" level={3}>
                      <TaskFacts task={task} />
                    </Card>
                  </div>
                  <div className="min-w-0 @4xl:col-start-1 @4xl:row-start-1">
                    <TaskBody task={task} similar />
                  </div>
                </div>
              </React.Fragment>
            )}
          </div>
        )
      }
    />
    {asked && asked.on === key && task && <DecisionDialog key={task.id} task={task} decision={asked.decision} onClose={decided} />}
    </>
  )
}
