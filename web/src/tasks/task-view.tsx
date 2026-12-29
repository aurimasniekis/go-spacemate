import * as React from 'react'
import { Avatar, Button, Card, Code, ExternalLink, Input, KVList, DropdownMenu, Notice, RelativeTime, Text, Textarea, Timeline } from '@aurimasniekis/ts-x-ui'
import { useAppMutation } from '@aurimasniekis/ts-x-ui/api'
import { Markdown } from '@aurimasniekis/ts-x-ui/markdown'
import { useConfirm } from '@aurimasniekis/ts-x-ui/notifications'
import { useQuery } from '@tanstack/react-query'
import { MoreHorizontal } from 'lucide-react'
import { api } from '@/api'
import { ShownFiles } from '@/files'
import { DecisionDialog, type Decision } from './decide'
import { DeliveryBadge, Labels, PriorityLabel, sources, StateBadge, states, TypeLabel, undecided, upstreamLabel } from './meta'
import { changed, spacesQuery, type Task, type TaskDetail } from './queries'
import { Outcome } from './release'
import { Similar, TaskDialog } from './task-form'

/** The buttons of a task for whoever looks at it. */
export function TaskActions({ task }: { task: TaskDetail }) {
  const [decision, setDecision] = React.useState<Decision>()
  const [editing, setEditing] = React.useState(false)
  const spaces = useQuery(spacesQuery)
  const confirm = useConfirm()
  const { review } = task.access
  const open = undecided.includes(task.state)
  const act = useAppMutation({
    mutationFn: (what: 'ready' | 'archive' | 'reopen' | 'withdraw'): Promise<unknown> => {
      const path = { id: task.id }
      const body = { revision: task.revision, version: task.version }
      if (what === 'withdraw') return api.post('/tasks/{id}/withdraw', { path })
      if (what === 'ready') return api.post('/tasks/{id}/ready', { path, body })
      if (what === 'archive') return api.post('/tasks/{id}/archive', { path, body })
      return api.post('/tasks/{id}/reopen', { path, body })
    },
    success: `${task.key} was changed.`,
    invalidate: changed,
  })
  const withdraw = async () => (await confirm({ title: `Withdraw ${task.key}?`, description: 'Nobody reviews it any more. It stays readable.', confirmLabel: 'Withdraw' })) && act.mutate('withdraw')
  const more: { label: string; run: () => void }[] = []
  if (review && open) {
    more.push({ label: 'Edit and approve', run: () => setDecision('edit') })
    if (task.state !== 'ready') more.push({ label: 'Mark as ready for review', run: () => act.mutate('ready') })
    more.push({ label: 'Mark as a duplicate', run: () => setDecision('duplicate') }, { label: 'Move to another space', run: () => setDecision('move') })
  }
  if (open && (task.mine || review)) more.push({ label: 'Edit the proposal', run: () => setEditing(true) })
  if (open && task.mine) more.push({ label: 'Withdraw', run: () => void withdraw() })
  if (review && ['rejected', 'duplicate', 'withdrawn', 'archived'].includes(task.state)) more.push({ label: 'Reopen', run: () => act.mutate('reopen') })
  if (review && ['done', 'rejected', 'duplicate', 'withdrawn'].includes(task.state)) more.push({ label: 'Archive', run: () => act.mutate('archive') })
  return (
    <div className="flex flex-wrap items-center gap-2">
      {review && open && (
        <>
          <Button variant="primary" onClick={() => setDecision('approve')}>
            Approve and send
          </Button>
          <Button onClick={() => setDecision('question')}>Ask</Button>
          <Button onClick={() => setDecision('reject')}>Reject</Button>
        </>
      )}
      {more.length > 0 && (
        <DropdownMenu>
          <DropdownMenu.Trigger asChild>
            <Button variant="ghost" size="icon" aria-label="More actions" loading={act.isPending}>
              <MoreHorizontal aria-hidden="true" />
            </Button>
          </DropdownMenu.Trigger>
          <DropdownMenu.Content align="end">
            {more.map((m) => (
              <DropdownMenu.Item key={m.label} onSelect={m.run}>
                {m.label}
              </DropdownMenu.Item>
            ))}
          </DropdownMenu.Content>
        </DropdownMenu>
      )}
      {decision && <DecisionDialog task={task} decision={decision} onClose={() => setDecision(undefined)} />}
      {editing && <TaskDialog task={task} spaces={spaces.data?.items ?? []} onClose={() => setEditing(false)} />}
    </div>
  )
}

export function TaskFacts({ task }: { task: TaskDetail }) {
  return (
    <KVList
      items={[
        { label: 'State', value: <StateBadge state={task.state} /> },
        task.duplicate_of && { label: 'Original', value: task.duplicate_of, mono: true },
        { label: 'Type', value: <TypeLabel type={task.type} /> },
        { label: 'Priority', value: <PriorityLabel priority={task.priority} /> },
        { label: 'Requested by', value: task.requester_name },
        { label: 'From', value: task.source_url ? <ExternalLink href={task.source_url}>{sources[task.source] ?? task.source}</ExternalLink> : (sources[task.source] ?? task.source) },
        task.reviewer_name && { label: 'Reviewer', value: task.reviewer_name },
        { label: 'Revision', value: task.approved_revision ? `${task.revision}, approved: ${task.approved_revision}` : task.revision },
        { label: 'Created', value: <RelativeTime value={task.created_at} /> },
        { label: 'Changed', value: <RelativeTime value={task.updated_at} /> },
      ]}
    />
  )
}

/** The task itself: what is wanted, how the delivery goes and what was said. */
export function TaskBody({ task, similar }: { task: TaskDetail; similar?: boolean }) {
  return (
    <div className="grid grid-cols-1 gap-5">
      {task.state === 'needs_information' && task.mine && (
        <Notice tone="warning" icon title="The reviewer has a question">
          Answer it below. The task then goes back to the reviewer.
        </Notice>
      )}
      {!!task.labels?.length && (
        <div className="flex flex-wrap gap-1.5">
          <Labels labels={task.labels} />
        </div>
      )}
      {task.description ? <Markdown source={task.description} /> : <Text tone="muted">No description.</Text>}
      {!!task.acceptance_criteria?.length && (
        <section>
          <Text size="item" className="mb-2">
            Done when
          </Text>
          <ul className="list-disc space-y-1 pl-5 text-secondary wrap-anywhere">
            {task.acceptance_criteria.map((a, i) => (
              <li key={i}>{a}</li>
            ))}
          </ul>
        </section>
      )}
      {!!task.files?.length && (
        <section>
          <Text size="item" className="mb-2">
            Files
          </Text>
          <ShownFiles of={`/tasks/${encodeURIComponent(task.id)}`} files={task.files} marked />
        </section>
      )}
      {similar && task.access.review && undecided.includes(task.state) && <Similar space={task.space_slug} text={task.title} except={task.id} />}
      <Outcome task={task} />
      {task.submitted && <Delivery task={task} />}
      <Discussion task={task} />
    </div>
  )
}

function Delivery({ task }: { task: TaskDetail }) {
  const d = task.submitted!
  const [item, setItem] = React.useState('')
  const confirm = useConfirm()
  const resolve = useAppMutation({ mutationFn: (body: { action: 'retry' | 'confirm' | 'send_again' | 'without_files'; inbox_item_id?: string }) => api.post('/tasks/{id}/delivery', { path: { id: task.id }, body }), success: 'Noted.', invalidate: changed })
  const again = async () =>
    (await confirm({ title: `Send ${task.key} again?`, description: 'Only do this when you looked into the inbox in SpaceMan and it is not there. Otherwise SpaceMan gets it twice.', confirmLabel: 'It is not there, send it' })) && resolve.mutate({ action: 'send_again' })
  const files = d.files ?? []
  const uploaded = files.filter((f) => f.uploaded).length
  // SpaceMan does not take a file: nothing arrived, so there is nothing to look for there.
  const refused = task.access.review && !task.needs_admin && files.length > 0 && (d.state === 'failed' || (d.state === 'retrying' && uploaded < files.length))
  const without = async () =>
    (await confirm({ title: `Send ${task.key} without its files?`, description: `SpaceMan gets the text, which names what is missing: ${files.map((f) => f.name).join(', ')}. The files stay on the task here.`, confirmLabel: 'Send without files' })) && resolve.mutate({ action: 'without_files' })
  return (
    <Card title="SpaceMan" level={3} actions={<DeliveryBadge task={task} />}>
      <div className="grid gap-3">
        <KVList
          items={[
            { label: 'Says', value: d.state === 'delivered' ? upstreamLabel(task.upstream_state) : 'Nothing yet' },
            d.upstream_reason && { label: 'Reason', value: d.upstream_reason },
            files.length > 0 && { label: 'Files', value: d.state === 'delivered' ? `${files.length} sent` : `${uploaded} of ${files.length} uploaded` },
            !!d.checked_at && { label: 'Asked', value: <RelativeTime value={d.checked_at} /> },
            task.access.review && { label: 'Correlation', value: d.correlation_id, mono: true },
            ...(d.references ?? []).map((r) => ({ key: r.id, label: r.kind === 'inbox_item' ? 'Inbox item' : r.kind === 'task' ? 'Task' : r.kind, value: `${r.id}${r.status ? ` (${r.status})` : ''}`, mono: true })),
          ]}
        />
        {task.access.review && d.last_error && d.state !== 'delivered' && (
          <Notice tone={task.needs_admin ? 'danger' : 'warning'} icon title={task.needs_admin ? 'Nobody knows whether it arrived' : d.state === 'failed' ? 'SpaceMan did not take it' : 'The last try failed'}>
            <span className="wrap-anywhere">{d.last_error}</span>
          </Notice>
        )}
        {refused && (
          <div className="flex flex-wrap gap-2">
            <Button loading={resolve.isPending} onClick={() => resolve.mutate({ action: 'retry' })}>
              Try again
            </Button>
            <Button variant="ghost" disabled={resolve.isPending} onClick={() => void without()}>
              Send without files
            </Button>
          </div>
        )}
        {task.access.review && !refused && (task.needs_admin || d.state === 'failed') && (
          <div className="grid gap-2">
            <Text size="meta" tone="secondary">
              Search the inbox of the space in SpaceMan for <Code>{d.correlation_id}</Code>, then say what you found.
            </Text>
            <div className="flex flex-wrap gap-2">
              <Input className="max-w-80 font-mono" aria-label="ID of the inbox item" placeholder="inb_…" value={item} onChange={(e) => setItem(e.target.value.trim())} />
              <Button disabled={!item} onClick={() => resolve.mutate({ action: 'confirm', inbox_item_id: item })}>
                It is there
              </Button>
              <Button onClick={() => void again()}>It is not there</Button>
              <Button variant="ghost" onClick={() => resolve.mutate({ action: 'retry' })}>
                Look again
              </Button>
            </div>
          </div>
        )}
      </div>
    </Card>
  )
}

function Discussion({ task }: { task: TaskDetail }) {
  const [text, setText] = React.useState('')
  const send = useAppMutation({ mutationFn: (body: string) => api.post('/tasks/{id}/comments', { path: { id: task.id }, body: { body } }), success: 'Your comment was added.', invalidate: changed })
  const id = React.useId()
  return (
    <section aria-labelledby={id} className="grid grid-cols-1 gap-4">
      <Text size="item" asChild>
        <h3 id={id}>Discussion and history</h3>
      </Text>
      <Timeline
        items={(task.history ?? []).map((e) => ({
          id: e.id,
          tone: e.kind === 'question' ? 'warning' : e.kind === 'comment' ? 'accent' : 'neutral',
          icon: e.kind === 'activity' ? undefined : <Avatar name={e.author} size="sm" />,
          title: e.kind === 'activity' ? <Text as="span" size="meta" tone="secondary">{`${e.author} ${e.body}`}</Text> : `${e.author}${e.kind === 'question' ? ' asked' : ''}`,
          time: <RelativeTime value={e.created_at} />,
          description: e.kind === 'activity' ? undefined : <Markdown source={e.body} />,
        }))}
      />
      {(task.access.propose || task.mine) && (
        <form
          className="grid justify-items-end gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            // What was written while it was on its way stays.
            if (text.trim()) send.mutate(text, { onSuccess: () => setText((now) => (now === text ? '' : now)) })
          }}
        >
          <Textarea aria-label="Comment" placeholder={task.state === 'needs_information' && task.mine ? 'Answer the question' : 'Write a comment'} minRows={2} value={text} onChange={(e) => setText(e.target.value)} />
          <Button type="submit" loading={send.isPending} disabled={!text.trim()}>
            Comment
          </Button>
        </form>
      )}
    </section>
  )
}

/** A task on one line, for lists of other pages. */
export function TaskLine({ task }: { task: Task }) {
  return (
    <span className="flex min-w-0 items-center gap-2">
      <PriorityLabel priority={task.priority} iconOnly />
      <span className="shrink-0 font-mono text-meta text-muted">{task.key}</span>
      <span className="min-w-0 flex-1 truncate">{task.title}</span>
      <span className="hidden shrink-0 sm:inline-flex">
        {task.delivery !== 'not_submitted' && task.delivery !== 'delivered' ? <DeliveryBadge task={task} /> : <StateBadge state={task.state} />}
      </span>
    </span>
  )
}

export const describe = (t: Task) => `${t.key} ${t.title}, ${states[t.state].label}`
