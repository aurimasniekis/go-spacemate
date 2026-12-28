import * as React from 'react'
import { Button, Dialog, Notice, Text } from '@aurimasniekis/ts-x-ui'
import { useAppMutation } from '@aurimasniekis/ts-x-ui/api'
import { serverSubmit, useAppForm } from '@aurimasniekis/ts-x-ui/forms'
import { useDebounced } from '@aurimasniekis/ts-x-ui/hooks'
import { NavLink, UnsavedChangesGuard } from '@aurimasniekis/ts-x-ui/navigation'
import { useCan } from '@aurimasniekis/ts-x-ui/permissions'
import { useStore } from '@tanstack/react-form'
import { useQuery } from '@tanstack/react-query'
import { api, type Schemas } from '@/api'
import { options, priorities, StateBadge, types } from './meta'
import { changed, similarQuery, taskPath, type Space, type Task } from './queries'

type Values = { space: string; title: string; description: string; type: Task['type']; priority: Task['priority']; labels: string[]; acceptance_criteria: string }

export const lines = (text: string) => text.split('\n').map((l) => l.trim()).filter(Boolean)

/** `space` is the ID of a space: its address may change while the form is open. */
export function valuesOf(task?: Task, space = ''): Values {
  return {
    space: task?.space_id ?? space, title: task?.title ?? '', description: task?.description ?? '', type: task?.type ?? 'feature', priority: task?.priority ?? 'normal',
    labels: task?.labels ?? [], acceptance_criteria: (task?.acceptance_criteria ?? []).join('\n'),
  }
}

export const inputOf = ({ space: _space, ...v }: Values): Schemas['BoardInput'] => ({ ...v, acceptance_criteria: lines(v.acceptance_criteria) })

/** Proposes a task, or rewords a proposal nobody decided about. */
export function TaskDialog({ task: given, space, spaces, onClose, onSaved }: { task?: Task; space?: string; spaces: Space[]; onClose: () => void; onSaved?: (t: Task) => void }) {
  // The text and its version stay as they were when the dialog opened, so that
  // saving cannot undo a newer change.
  const [task] = React.useState(given)
  // The answer to a save of a closed dialog does nothing to what is open now.
  const open = React.useRef(true)
  React.useEffect(() => {
    open.current = true
    return () => {
      open.current = false
    }
  }, [])
  const save = useAppMutation({
    mutationFn: (v: Values): Promise<Task> =>
      task ? api.put('/tasks/{id}', { path: { id: task.id }, body: inputOf(v), ifMatch: task.etag }) : api.post('/spaces/{id}/tasks', { path: { id: v.space }, body: inputOf(v) }),
    success: (t: Task) => (task ? `${t.key} was saved.` : `${t.key} waits for review.`),
    invalidate: changed,
    silentErrors: true, // the form shows it
  })
  const form = useAppForm({
    defaultValues: valuesOf(task, space ?? (spaces.length === 1 ? spaces[0]!.id : '')),
    ...serverSubmit(async (values: Values) => {
      const saved = await save.mutateAsync(values)
      if (!open.current) return
      onSaved?.(saved)
      onClose()
    }, ['title', 'description', 'type', 'priority', 'labels', 'acceptance_criteria']),
  })
  const stale = !save.isPending && !save.isSuccess && given?.etag !== task?.etag
  const dirty = useStore(form.store, (s) => !s.isDefaultValue && !s.isSubmitting && !s.isSubmitted)
  const values = useStore(form.store, (s) => s.values)
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <Dialog.Content
        size="lg"
        title={task ? `Edit ${task.key}` : 'New task'}
        description={task ? 'A change makes a new revision, which is reviewed again.' : 'A person reviews every proposal before anything happens.'}
        footer={
          <form.AppForm>
            <Button variant="ghost" onClick={onClose}>
              Cancel
            </Button>
            <form.SubmitButton form="task-form">{task ? 'Save' : 'Propose'}</form.SubmitButton>
          </form.AppForm>
        }
      >
        <UnsavedChangesGuard when={dirty} />
        <form.AppForm>
          <form.FormRoot id="task-form">
            {stale && (
              <Notice tone="warning" icon title="The task changed while you were editing">
                Your text cannot be saved over it. Copy what you want to keep, close this and edit again.
              </Notice>
            )}
            <form.FormErrors />
            {!task && spaces.length > 1 && <form.AppField name="space">{(f) => <f.SelectField label="Space" required placeholder="Choose a space" options={spaces.map((s) => ({ value: s.id, label: s.name }))} />}</form.AppField>}
            {!task && <AssistantHint space={spaces.find((s) => s.id === values.space)?.slug} />}
            <form.AppField name="title">{(f) => <f.TextField label="Title" required maxLength={200} placeholder="Short and specific" />}</form.AppField>
            <Similar space={values.space} text={values.title} except={task?.id} />
            <form.AppField name="description">{(f) => <f.TextareaField label="Description" minRows={5} maxLength={50000} hint="What is the problem, and what do you want? Markdown works." />}</form.AppField>
            <div className="grid gap-4 sm:grid-cols-2">
              <form.AppField name="type">{(f) => <f.SelectField label="Type" options={options(types)} />}</form.AppField>
              <form.AppField name="priority">{(f) => <f.SelectField label="Priority" hint="A suggestion; the reviewer decides" options={options(priorities)} />}</form.AppField>
            </div>
            <form.AppField name="acceptance_criteria">{(f) => <f.TextareaField label="Done when" hint="One condition on each line" minRows={2} />}</form.AppField>
            <form.AppField name="labels">{(f) => <f.TagsField label="Labels" hint="Lower-case letters, digits and dashes" />}</form.AppField>
          </form.FormRoot>
        </form.AppForm>
      </Dialog.Content>
    </Dialog>
  )
}

function AssistantHint({ space }: { space?: string }) {
  const on = useCan('assistant:use')
  if (!on || !space) return null
  return (
    <Text size="meta" tone="secondary">
      Not sure how to put it? <NavLink className="text-accent-fg underline" to={`/conversations?space=${encodeURIComponent(space)}&draft=true`}>Draft it with the assistant</NavLink>
    </Text>
  )
}

/** Tasks that may ask for the same. It only advises. */
export function Similar({ space, text, except }: { space: string; text: string; except?: string }) {
  const q = useQuery(similarQuery(space, useDebounced(text, 400), except))
  const list = (q.data?.items ?? []).slice(0, 3)
  if (!list.length || text.trim().length < 4) return null
  return (
    <Notice tone="info" title="These may ask for the same">
      <ul className="mt-1 grid grid-cols-1 gap-1">
        {list.map((t) => (
          <li key={t.id} className="flex items-center gap-2">
            <NavLink to={taskPath(t)} className="min-w-0 truncate underline">
              <span className="font-mono">{t.key}</span> {t.title}
            </NavLink>
            <StateBadge state={t.state} />
          </li>
        ))}
      </ul>
    </Notice>
  )
}
