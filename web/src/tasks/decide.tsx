import * as React from 'react'
import { Button, Dialog, Input, KVList, Notice, NativeSelect, Select, Skeleton, Text, Textarea, Field } from '@aurimasniekis/ts-x-ui'
import { ApiError, errorMessage, useAppMutation } from '@aurimasniekis/ts-x-ui/api'
import { Markdown } from '@aurimasniekis/ts-x-ui/markdown'
import { useQuery } from '@tanstack/react-query'
import { api, type Schemas } from '@/api'
import { options, priorities, types } from './meta'
import { changed, spacesQuery, type Task } from './queries'

export type Decision = 'approve' | 'edit' | 'question' | 'reject' | 'duplicate' | 'move'

/** What the reviewer looked at: the server refuses a decision about anything else. */
const seen = (t: Task) => ({ revision: t.revision, version: t.version })

/**
 * Whether the dialog has to tell why it did not work. Not for a session that
 * ended: the dialog over the page asks to sign in again, and this notice would
 * still be there afterwards.
 */
const failed = (error: unknown) => !!error && !(error instanceof ApiError && error.code === 'unauthenticated')

/** DecisionDialog asks what a decision needs and carries it out. */
export function DecisionDialog({ task: given, decision, onClose }: { task: Task; decision: Decision; onClose: (done: boolean) => void }) {
  // What is decided is what was shown, also when it changes meanwhile.
  const [task] = React.useState(given)
  const stale = given.revision !== task.revision || given.version !== task.version
  if (decision === 'approve' || decision === 'edit') return <ApproveDialog task={task} stale={stale} edit={decision === 'edit'} onClose={onClose} />
  return <OtherDialog task={task} stale={stale} decision={decision} onClose={onClose} />
}

const Changed = () => (
  <Notice tone="warning" icon title="The task changed while you looked at it">
    Copy what you typed if you want to keep it. Then close this, read the new version and decide again.
  </Notice>
)

function ApproveDialog({ task, stale, edit, onClose }: { task: Task; stale: boolean; edit: boolean; onClose: (done: boolean) => void }) {
  const preview = useQuery({ queryKey: ['tasks', 'approval', task.id, task.version], queryFn: ({ signal }) => api.get('/tasks/{id}/approval', { path: { id: task.id }, signal }), staleTime: Infinity })
  const [priority, setPriority] = React.useState(task.priority)
  const [comment, setComment] = React.useState('')
  const [change, setChange] = React.useState({ title: task.title, description: task.description ?? '', type: task.type, acceptance: (task.acceptance_criteria ?? []).join('\n') })
  const approve = useAppMutation({
    mutationFn: () => {
      const changes: Schemas['BoardInput'] | undefined = edit
        ? { title: change.title, description: change.description, type: change.type, priority: task.priority, labels: task.labels, acceptance_criteria: change.acceptance.split('\n').map((l) => l.trim()).filter(Boolean) }
        : undefined
      return api.post('/tasks/{id}/approval', { path: { id: task.id }, body: { ...seen(task), priority, comment, changes } })
    },
    success: `${task.key} is approved and on its way to SpaceMan.`,
    invalidate: changed,
    silentErrors: true,
  })
  return (
    <Dialog open onOpenChange={(open) => !open && onClose(false)}>
      <Dialog.Content
        size="lg"
        title={edit ? `Edit and approve ${task.key}` : `Approve ${task.key}?`}
        description={`This puts the task into the inbox of ${preview.data?.space_name ?? task.space_name} in SpaceMan, where agents can start on it. It cannot be taken back here.`}
        footer={
          <>
            <Button variant="ghost" onClick={() => onClose(false)}>
              Cancel
            </Button>
            <Button variant="primary" loading={approve.isPending} disabled={stale || !preview.data} onClick={() => approve.mutate(undefined, { onSuccess: () => onClose(true) })}>
              Approve and send
            </Button>
          </>
        }
      >
        <div className="grid gap-4">
          {stale && <Changed />}
          {failed(approve.error) && (
            <Notice tone="danger" icon title="Nothing was sent">
              {errorMessage(approve.error)}
            </Notice>
          )}
          {preview.isError && (
            <Notice tone="danger" icon title="It cannot be approved">
              {errorMessage(preview.error)}
            </Notice>
          )}
          <KVList
            items={[
              { label: 'Task', value: `${task.key}, revision ${task.revision}` },
              { label: 'Goes to', value: preview.data ? `${preview.data.space_name} (${preview.data.upstream_space})` : '…' },
              { label: 'Requested by', value: `${task.requester_name} (not told to SpaceMan)` },
            ]}
          />
          {edit ? (
            <div className="grid gap-3">
              <Field label="Title" required>
                {(p) => <Input {...p} value={change.title} maxLength={200} onChange={(e) => setChange({ ...change, title: e.target.value })} />}
              </Field>
              <Field label="Description">{(p) => <Textarea {...p} value={change.description} minRows={6} onChange={(e) => setChange({ ...change, description: e.target.value })} />}</Field>
              <Field label="Done when" hint="One condition on each line">
                {(p) => <Textarea {...p} value={change.acceptance} minRows={2} onChange={(e) => setChange({ ...change, acceptance: e.target.value })} />}
              </Field>
              <Field label="Type">{(p) => <Select {...p} options={options(types)} value={change.type} onValueChange={(type) => setChange({ ...change, type })} />}</Field>
            </div>
          ) : (
            <section aria-label="What SpaceMan gets" className="rounded-md border border-default p-3">
              <Text size="meta" tone="muted" className="mb-2">
                SpaceMan gets exactly this
              </Text>
              {preview.data ? (
                <>
                  <Text size="item" className="wrap-anywhere">{preview.data.title}</Text>
                  <Markdown source={preview.data.body} className="mt-2" />
                </>
              ) : (
                <Skeleton className="h-24" />
              )}
            </section>
          )}
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label="Priority" hint={`${task.requester_name} suggested ${priorities[task.suggested_priority as Task['priority']]?.label.toLowerCase()}`}>
              {(p) => <Select {...p} options={options(priorities)} value={priority} onValueChange={setPriority} />}
            </Field>
            <Field label="Note" hint="Only reviewers see it">
              {(p) => <Input {...p} value={comment} maxLength={5000} onChange={(e) => setComment(e.target.value)} />}
            </Field>
          </div>
        </div>
      </Dialog.Content>
    </Dialog>
  )
}

const texts = {
  question: { title: 'Ask for information', label: 'What do you need to know?', button: 'Ask', done: 'The question was sent.', hint: 'The requester is told, also in the chat they wrote from.' },
  reject: { title: 'Reject', label: 'Why?', button: 'Reject', done: 'The proposal was rejected.', hint: 'The requester reads this.' },
  duplicate: { title: 'Mark as a duplicate', label: 'Key of the original', button: 'Mark as duplicate', done: 'Marked as a duplicate.', hint: 'Such as ORB-12' },
  move: { title: 'Move to another space', label: 'Space', button: 'Move', done: 'The task moved.', hint: 'It gets a new key and is reviewed again there. Discussion that the other space may not see stays behind.' },
}

function OtherDialog({ task, stale, decision, onClose }: { task: Task; stale: boolean; decision: keyof typeof texts; onClose: (done: boolean) => void }) {
  const t = texts[decision]
  const [text, setText] = React.useState('')
  const spaces = useQuery({ ...spacesQuery, enabled: decision === 'move' })
  const act = useAppMutation({
    mutationFn: (): Promise<unknown> => {
      const path = { id: task.id }
      switch (decision) {
        case 'question':
          return api.post('/tasks/{id}/question', { path, body: { ...seen(task), comment: text } })
        case 'reject':
          return api.post('/tasks/{id}/reject', { path, body: { ...seen(task), comment: text } })
        case 'duplicate':
          return api.post('/tasks/{id}/duplicate', { path, body: { ...seen(task), of: text.trim().toUpperCase() } })
        case 'move':
          return api.post('/tasks/{id}/move', { path, body: { ...seen(task), space_id: text } })
      }
    },
    success: t.done,
    invalidate: changed,
    silentErrors: true,
  })
  // The dialog's own decision changes the task too.
  const outdated = stale && !act.isPending && !act.isSuccess
  return (
    <Dialog open onOpenChange={(open) => !open && onClose(false)}>
      <Dialog.Content
        title={`${t.title}: ${task.key}`}
        description={task.title}
        classNames={{ description: 'wrap-anywhere' }}
        footer={
          <>
            <Button variant="ghost" onClick={() => onClose(false)}>
              Cancel
            </Button>
            <Button variant={decision === 'reject' ? 'danger' : 'primary'} type="submit" form="decision" loading={act.isPending} disabled={outdated || (!text.trim() && decision !== 'reject')}>
              {t.button}
            </Button>
          </>
        }
      >
        <form
          id="decision"
          className="grid gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            if (outdated) return
            act.mutate(undefined, { onSuccess: () => onClose(true) })
          }}
        >
          {outdated && <Changed />}
          {failed(act.error) && (
            <Notice tone="danger" icon title="That did not work">
              {errorMessage(act.error)}
            </Notice>
          )}
          <Field label={t.label} hint={t.hint} required={decision !== 'reject'}>
            {(p) =>
              decision === 'duplicate' ? (
                <Input {...p} value={text} onChange={(e) => setText(e.target.value)} className="font-mono" />
              ) : decision === 'move' ? (
                <NativeSelect {...p} value={text} onChange={(e) => setText(e.target.value)}>
                  <option value="">Choose a space</option>
                  {spaces.data?.items?.filter((s) => s.id !== task.space_id && s.access.propose).map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.name}
                    </option>
                  ))}
                </NativeSelect>
              ) : (
                <Textarea {...p} value={text} minRows={3} maxLength={5000} onChange={(e) => setText(e.target.value)} />
              )
            }
          </Field>
        </form>
      </Dialog.Content>
    </Dialog>
  )
}
