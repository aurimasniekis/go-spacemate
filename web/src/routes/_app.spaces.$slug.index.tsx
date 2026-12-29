import * as React from 'react'
import { Avatar, Button, Drawer, EmptyState, Notice, RelativeTime, SearchInput, Segmented, Select, Skeleton } from '@aurimasniekis/ts-x-ui'
import { errorMessage } from '@aurimasniekis/ts-x-ui/api'
import { Board } from '@aurimasniekis/ts-x-ui/board'
import { useDebounced, useShortcut } from '@aurimasniekis/ts-x-ui/hooks'
import { ListLayout, Page } from '@aurimasniekis/ts-x-ui/layouts'
import { NavLink } from '@aurimasniekis/ts-x-ui/navigation'
import { asBoolean, asOneOf, asText, searchParams } from '@aurimasniekis/ts-x-ui/router'
import { DataTable, type Column } from '@aurimasniekis/ts-x-ui/tables'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { ClipboardList, Columns3, Eye, List, MessageSquare, Paperclip, Plus } from 'lucide-react'
import { api } from '@/api'
import { DecisionDialog, type Decision } from '@/tasks/decide'
import { columns, DeliveryBadge, Labels, options, priorities, PriorityLabel, SpaceMark, StateBadge, states, TypeLabel, types, undecided } from '@/tasks/meta'
import { changed, spacesQuery, taskPath, taskQuery, tasksQuery, type Space, type Task, type TaskState } from '@/tasks/queries'
import { TaskDialog } from '@/tasks/task-form'
import { StaleTask } from '@/tasks/stale'
import { describe, TaskActions, TaskBody, TaskFacts } from '@/tasks/task-view'
import { useSenderMutation } from '@/sender'

const stateNames = Object.keys(states) as TaskState[]

export const Route = createFileRoute('/_app/spaces/$slug/')({
  // Everything the page shows is in the address, so a view can be shared.
  validateSearch: searchParams({ view: asOneOf(['board', 'list']), q: asText, type: asOneOf(Object.keys(types) as Task['type'][]), priority: asOneOf(Object.keys(priorities) as Task['priority'][]), state: asOneOf(stateNames), mine: asBoolean, cursor: asText, task: asText }),
  component: OneSpace,
})

// The page stays with its space by ID: the address of a space may change while it
// is shown, and another space may take it over. A board keeps nothing of another space.
function OneSpace() {
  const { slug } = Route.useParams()
  const navigate = Route.useNavigate()
  const spaces = useQuery(spacesQuery)
  const list = spaces.data?.items
  // The space shown last, and the addresses it was shown under.
  const [held, setHeld] = React.useState<{ space: Space; slugs: string[] }>()
  const named = list?.find((s) => s.slug === slug)
  // An earlier address, as Back finds it, means this space while no other has it.
  const mine = held && (held.slugs.at(-1) === slug || (!named && held.slugs.includes(slug))) ? held.space : undefined
  const space = mine ? list?.find((s) => s.id === mine.id) : named
  const last = space ?? mine
  const release = React.useCallback(() => setHeld(undefined), [])
  if (last && (held?.space !== last || held.slugs.at(-1) !== slug))
    setHeld({ space: last, slugs: [...(held?.space.id === last.id ? held.slugs.filter((s) => s !== slug) : []), slug] })
  const moved = space && space.slug !== slug ? space.slug : undefined
  React.useEffect(() => {
    // What is open and typed stays, so an unsaved form does not hold this up.
    if (moved) void navigate({ to: '/spaces/$slug', params: { slug: moved }, search: true, replace: true, ignoreBlocker: true })
  }, [moved, navigate])
  return <SpacePage key={last?.id ?? slug} space={space} last={last} loading={spaces.isPending} onDone={release} />
}

/**
 * The board of `space`. `last` is what it was, when it is gone while shown;
 * `onDone` says that nothing of it is open any more.
 */
function SpacePage({ space, last, loading, onDone }: { space?: Space; last?: Space; loading: boolean; onDone: () => void }) {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const [creating, setCreating] = React.useState(false)
  const [text, setText] = React.useState(search.q ?? '')
  const words = useDebounced(text, 250)
  const ask = (patch: Partial<typeof search>) => void navigate({ search: (old) => ({ ...old, cursor: undefined, ...patch }), replace: true })
  React.useEffect(() => {
    if ((search.q ?? '') !== words) ask({ q: words || undefined })
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only typing asks
  }, [words])
  const mayPropose = !!space?.access.propose && space.enabled
  useShortcut('c', () => setCreating(true), { description: 'New task', scope: 'Board' }, mayPropose)
  const view = search.view ?? 'board'
  const filter = { space: space?.id, q: search.q, type: search.type, priority: search.priority, mine: search.mine }
  const show = (t: Task) => void navigate({ search: (old) => ({ ...old, task: t.key }) })
  // When the space goes, only the drawer that is open then stays, until it is
  // closed: none is opened from what was loaded before.
  const [kept, setKept] = React.useState(search.task)
  if (space ? kept !== search.task : kept !== undefined && kept !== search.task) setKept(space ? search.task : undefined)
  const drawer = space || (last && search.task === kept) ? search.task : undefined
  const gone = !space && !!last
  const done = gone && !creating && !drawer
  React.useEffect(() => {
    if (done) onDone()
  }, [done, onDone])
  const client = useQueryClient()
  React.useEffect(() => {
    if (!gone) return
    // Nothing loaded before is to be read again, under this address or the next:
    // not the tasks of closed drawers, and the open one once it is closed.
    const forget = () => client.removeQueries({ queryKey: ['tasks', 'one'], type: 'inactive' })
    forget()
    return forget
  }, [gone, drawer, client])
  const page = space ? (
    <ListLayout
      // The columns need every bit of the screen.
      className="max-w-none"
      header={
        <Page.Header
          title={space.name}
          heading={
            <span className="flex items-center gap-2">
              <SpaceMark name={space.name} color={space.color} /> {space.name}
            </span>
          }
          description={space.description}
          back={{ to: '/spaces', label: 'Spaces' }}
          actions={
            mayPropose && (
              <Button variant="primary" onClick={() => setCreating(true)}>
                <Plus aria-hidden="true" /> New task
              </Button>
            )
          }
        />
      }
      toolbar={
        <div className="flex w-full flex-wrap items-center gap-2">
          <SearchInput aria-label="Search tasks" placeholder="Search tasks" className="w-full sm:w-56" value={text} onValueChange={setText} />
          <Filter label="Type" value={search.type} options={options(types)} onChange={(type) => ask({ type })} />
          <Filter label="Priority" value={search.priority} options={options(priorities)} onChange={(priority) => ask({ priority })} />
          {view === 'list' && <Filter label="State" value={search.state} options={options(states)} onChange={(state) => ask({ state })} />}
          <Button size="sm" variant={search.mine ? 'secondary' : 'ghost'} aria-pressed={!!search.mine} onClick={() => ask({ mine: search.mine ? undefined : true })}>
            Mine
          </Button>
          <Segmented
            className="ml-auto"
            label="Layout"
            size="sm"
            value={view}
            onValueChange={(v) => ask({ view: v === 'board' ? undefined : v })}
            options={[
              { value: 'board', label: 'Board', icon: <Columns3 aria-hidden="true" />, iconOnly: true },
              { value: 'list', label: 'List', icon: <List aria-hidden="true" />, iconOnly: true },
            ]}
          />
        </div>
      }
    >
      {!space.enabled && (
        <Notice tone="warning" icon title="This space is off">
          Its tasks can be read. Nothing new is accepted.
        </Notice>
      )}
      {view === 'board' ? <SpaceBoard filter={filter} review={space.access.review} onOpen={show} /> : <SpaceList filter={{ ...filter, state: search.state ? [search.state] : undefined, cursor: search.cursor }} onOpen={show} />}
    </ListLayout>
  ) : loading ? (
    <Skeleton className="m-6 h-64" />
  ) : (
    <EmptyState icon={ClipboardList} title="There is no such space" description="It does not exist, or you are not a member." />
  )
  // Beside the page, not in it: what is typed in them stays when the space goes.
  return (
    <>
      {page}
      {creating && last && <TaskDialog spaces={[last]} space={last.id} onClose={() => setCreating(false)} onSaved={show} />}
      {drawer && last && <TaskDrawer id={drawer} onClose={() => void navigate({ search: (old) => ({ ...old, task: undefined }) })} />}
    </>
  )
}

function Filter<V extends string>({ label, value, options, onChange }: { label: string; value: V | undefined; options: { value: V; label: string }[]; onChange: (v: V | undefined) => void }) {
  return (
    <Select
      className="w-36"
      aria-label={label}
      value={value ?? 'all'}
      onValueChange={(v) => onChange(v === 'all' ? undefined : (v as V))}
      options={[{ value: 'all', label: `Any ${label.toLowerCase()}` }, ...options]}
    />
  )
}

type Filters = Parameters<typeof tasksQuery>[0]

const boardLimit = 200

function SpaceBoard({ filter, review, onOpen }: { filter: Filters; review: boolean; onOpen: (t: Task) => void }) {
  const q = useQuery(tasksQuery({ ...filter, state: columns, limit: boardLimit, sort: '-updated_at' }))
  const [decision, setDecision] = React.useState<{ task: Task; decision: Decision }>()
  // A move that opens a dialog is only settled there: until then the promise of the card is open, and a refusal puts it back.
  const settle = React.useRef<(ok: boolean) => void>(undefined)
  const ready = useSenderMutation({ mutationFn: (t: Task) => api.post('/tasks/{id}/ready', { path: { id: t.id }, body: { revision: t.revision, version: t.version } }), success: 'It is ready for review.', invalidate: changed })
  const tasks = q.data?.items ?? []
  const move = ({ card, to }: { card: Task; to: string }) => {
    if (to === card.state) return undefined
    if (!undecided.includes(card.state)) return Promise.reject(new Error('SpaceMan decides how this task goes on'))
    if (to === 'ready') return ready.mutateAsync(card)
    const next: Decision = to === 'needs_information' ? 'question' : 'approve'
    return new Promise<void>((resolve, reject) => {
      settle.current = (ok) => (ok ? resolve() : reject(new Error('cancelled')))
      setDecision({ task: card, decision: next })
    })
  }
  return (
    <>
      {q.isError && (
        <Notice tone="danger" icon title={q.data ? 'The board could not be loaded again' : 'The board could not be loaded'} className="mb-3">
          {errorMessage(q.error)}
        </Notice>
      )}
      {!q.data && !q.isError && <Skeleton className="h-96" />}
      {q.data?.next_cursor && (
        <Notice tone="info" className="mb-3">
          The board shows the {boardLimit} tasks that changed last. Use the list or a filter to find older ones.
        </Notice>
      )}
      {q.data && (
        <Board
          label="Tasks"
          // They share the width, and scroll only when they would get too narrow.
          classNames={{ column: 'md:w-auto md:min-w-44 md:flex-1' }}
          columns={columns.map((id) => ({ id, title: states[id].label, cards: tasks.filter((t) => t.state === id), locked: !['needs_information', 'ready', 'accepted'].includes(id) }))}
          cardId={(t) => t.id}
          cardLabel={describe}
          renderCard={(t) => <TaskCard task={t} onOpen={() => onOpen(t)} />}
          onMove={review ? move : undefined}
        />
      )}
      {decision && (
        <DecisionDialog
          {...decision}
          onClose={(done) => {
            settle.current?.(done)
            setDecision(undefined)
          }}
        />
      )}
    </>
  )
}

function TaskCard({ task: t, onOpen }: { task: Task; onOpen: () => void }) {
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <div className="flex items-center gap-2 text-meta text-muted">
        <span className="font-mono">{t.key}</span>
        <PriorityLabel priority={t.priority} iconOnly />
      </div>
      <NavLink
        to={taskPath(t)}
        className="line-clamp-3 font-medium text-primary hover:underline"
        onClick={(e: React.MouseEvent) => {
          // A plain click opens the drawer; with a modifier the browser opens the page.
          if (e.metaKey || e.ctrlKey || e.shiftKey) return
          e.preventDefault()
          onOpen()
        }}
      >
        {t.title}
      </NavLink>
      {!!t.labels?.length && (
        <div className="flex flex-wrap gap-1">
          <Labels labels={t.labels} />
        </div>
      )}
      <div className="flex flex-wrap items-center gap-2 text-meta">
        <TypeLabel type={t.type} />
        {t.comments > 0 && (
          <span className="inline-flex items-center gap-1 text-muted">
            <MessageSquare className="size-3.5" aria-hidden="true" /> {t.comments} <span className="sr-only">comments</span>
          </span>
        )}
        {t.file_count > 0 && (
          <span className="inline-flex items-center gap-1 text-muted">
            <Paperclip className="size-3.5" aria-hidden="true" /> {t.file_count} <span className="sr-only">files</span>
          </span>
        )}
        <span className="ml-auto inline-flex items-center gap-2">
          {t.approved_revision > 0 && t.delivery !== 'delivered' && <DeliveryBadge task={t} />}
          <Avatar name={t.requester_name} size="sm" />
        </span>
      </div>
    </div>
  )
}

const listColumns: Column<Task>[] = [
  { id: 'key', header: 'Key', cell: (t) => <span className="font-mono text-meta whitespace-nowrap">{t.key}</span> },
  { id: 'title', header: 'Title', rowHeader: true, cell: (t) => <span className="line-clamp-2">{t.title}</span> },
  { id: 'state', header: 'State', cell: (t) => <StateBadge state={t.state} /> },
  { id: 'type', header: 'Type', from: 'lg', cell: (t) => <TypeLabel type={t.type} /> },
  { id: 'priority', header: 'Priority', from: 'md', cell: (t) => <PriorityLabel priority={t.priority} /> },
  { id: 'requester', header: 'Requested by', from: 'lg', cell: (t) => t.requester_name },
  { id: 'updated_at', header: 'Changed', from: 'sm', align: 'right', cell: (t) => <RelativeTime value={t.updated_at} /> },
]

function SpaceList({ filter, onOpen }: { filter: Filters; onOpen: (t: Task) => void }) {
  const navigate = Route.useNavigate()
  const q = useQuery(tasksQuery({ ...filter, limit: 50 }))
  return (
    <DataTable
      label="Tasks"
      mode="server"
      columns={listColumns}
      rows={q.data?.items ?? undefined}
      rowId={(t) => t.id}
      rowLabel={(t) => `${t.key} ${t.title}`}
      // Dimmed only while these are the rows of another question. A reload
      // behind the scenes, as after a live update, leaves them readable.
      busy={q.isPlaceholderData}
      error={q.error}
      // Also said above rows that are shown, when only loading them again failed.
      errorTitle={q.data ? 'The tasks could not be reloaded' : 'The tasks could not be loaded'}
      onRetry={() => q.refetch()}
      onRowClick={onOpen}
      rowActions={(t) => [{ label: 'Open the page', icon: <Eye />, onSelect: () => void navigate({ to: taskPath(t) }) }]}
      cursor={{ hasPrevious: !!filter?.cursor, hasNext: !!q.data?.next_cursor, onPrevious: () => window.history.back(), onNext: () => void navigate({ search: (old) => ({ ...old, cursor: q.data?.next_cursor }) }) }}
      empty={<EmptyState icon={ClipboardList} title="No tasks found" description="Try other words or remove a filter." />}
    />
  )
}

function TaskDrawer({ id, onClose }: { id: string; onClose: () => void }) {
  const q = useQuery(taskQuery(id))
  const t = q.data
  return (
    <Drawer open onOpenChange={(open) => !open && onClose()}>
      <Drawer.Content
        width={640}
        title={t ? `${t.key} ${t.title}` : id}
        actions={
          t && (
            <Button asChild size="sm" variant="ghost">
              <NavLink to={taskPath(t)}>Open the page</NavLink>
            </Button>
          )
        }
      >
        {t ? (
          <div key={t.id} className="grid gap-5">
            {q.isError && <StaleTask query={q} />}
            <TaskActions task={t} />
            <TaskFacts task={t} />
            <TaskBody task={t} similar />
          </div>
        ) : q.isError ? (
          <Notice tone="danger" icon title="The task could not be loaded">
            {errorMessage(q.error)}
          </Notice>
        ) : (
          <Skeleton className="h-64" />
        )}
      </Drawer.Content>
    </Drawer>
  )
}
