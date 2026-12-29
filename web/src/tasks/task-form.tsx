import * as React from 'react'
import { Button, Dialog, Notice, Text } from '@aurimasniekis/ts-x-ui'
import { ApiError, errorMessage } from '@aurimasniekis/ts-x-ui/api'
import { serverSubmit, useAppForm } from '@aurimasniekis/ts-x-ui/forms'
import { useDebounced } from '@aurimasniekis/ts-x-ui/hooks'
import { NavLink, UnsavedChangesGuard } from '@aurimasniekis/ts-x-ui/navigation'
import { useCan } from '@aurimasniekis/ts-x-ui/permissions'
import { useStore } from '@tanstack/react-form'
import { useQuery } from '@tanstack/react-query'
import { api, type Schemas } from '@/api'
import { about, AttachButton, AttachList, takesFiles, useAttachments, type StoredFile } from '@/files'
import { options, priorities, StateBadge, types } from './meta'
import { changed, similarQuery, taskPath, type Space, type Task, type TaskDetail } from './queries'
import { useSender, useSenderMutation } from '@/sender'

type Values = { space: string; title: string; description: string; type: Task['type']; priority: Task['priority']; labels: string[]; acceptance_criteria: string }

/** A title short enough to be named in a message. */
const short = (title: string) => {
  const c = Array.from(title.trim())
  return c.length <= 60 ? c.join('') : `${c.slice(0, 59).join('')}…`
}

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
export function TaskDialog({ task: given, space, spaces, onClose, onSaved }: { task?: TaskDetail; space?: string; spaces: Space[]; onClose: () => void; onSaved?: (t: Task) => void }) {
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
  const had = task?.files ?? []
  const [removed, setRemoved] = React.useState<string[]>([])
  const files = useAttachments({ kept: had.map((f) => f.id).filter((id) => !removed.includes(id)), had: had.length })
  const save = useSenderMutation({
    mutationFn: (v: Values): Promise<Task> => {
      const body = { ...inputOf(v), file_ids: files.ids }
      return (task ? api.put('/tasks/{id}', { path: { id: task.id }, body, ifMatch: task.etag }) : api.post('/spaces/{id}/tasks', { path: { id: v.space }, body })).catch(files.explain)
    },
    success: (t: Task) => (task ? `${t.key} was saved.` : `${t.key} waits for review.`),
    invalidate: changed,
    silentErrors: true, // the form shows it
  })
  const sender = useSender()
  const form = useAppForm({
    defaultValues: valuesOf(task, space ?? (spaces.length === 1 ? spaces[0]!.id : '')),
    ...serverSubmit(async (values: Values) => {
      const say = sender()
      const saved = await save.mutateAsync(values).catch((e: unknown) => {
        // The dialog was closed meanwhile, and the text with it: only a toast can still say so.
        // That the session had ended is nothing to say once it has not.
        const ended = e instanceof ApiError && e.status === 401
        const why = ended ? '' : ` ${errorMessage(e)}`
        if (!open.current) say(task ? `${task.key} was not saved. Edit it again.${why}` : `“${short(values.title)}” was not proposed. Propose it again.${why}`, 'error', ended)
        throw e
      })
      if (!open.current) return
      onSaved?.(saved)
      onClose()
    }, ['title', 'description', 'type', 'priority', 'labels', 'acceptance_criteria']),
  })
  // While it is being saved the form is locked: what is typed or added then would be left out.
  const saving = useStore(form.store, (s) => s.isSubmitting)
  useKeptPage()
  // Locking the form takes the focus from the field or button that sent. It goes
  // back there; a field the server refused takes it from there.
  const sentFrom = React.useRef<Element | null>(null)
  React.useLayoutEffect(() => {
    const el = sentFrom.current
    if (saving || !el) return
    sentFrom.current = null
    // Nobody moved it elsewhere: it fell to the page, or to the dialog around the form.
    const lost = document.activeElement === document.body || document.activeElement?.getAttribute('role') === 'dialog'
    if (el instanceof HTMLElement && el.isConnected && lost) el.focus()
  }, [saving])
  const stale = !save.isPending && !save.isSuccess && given?.etag !== task?.etag
  const dirty = useStore(form.store, (s) => (!s.isDefaultValue || !!removed.length || !!files.items.length) && !s.isSubmitting && !s.isSubmitted)
  const values = useStore(form.store, (s) => s.values)
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <Dialog.Content
        size="lg"
        title={task ? `Edit ${task.key}` : 'New task'}
        description={task ? 'A change makes a new revision, which is reviewed again.' : 'A person reviews every proposal before anything happens.'}
        footer={
          <form.AppForm>
            {/* Here and not in the form, which scrolls: why the button is off is always seen. */}
            {files.reason && <OffBecause>{files.reason}</OffBecause>}
            <Button variant="ghost" onClick={onClose}>
              Cancel
            </Button>
            <form.SubmitButton form="task-form" disabled={!files.ready}>{task ? 'Save' : 'Propose'}</form.SubmitButton>
          </form.AppForm>
        }
        {...takesFiles((added) => !saving && files.add(added))}
      >
        <UnsavedChangesGuard when={dirty} />
        <form.AppForm>
          <form.FormRoot id="task-form" onSubmit={() => (sentFrom.current = document.activeElement)}>
            <fieldset disabled={saving} className="flex min-w-0 flex-col gap-(--space-form)">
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
              <TaskFiles had={had} removed={removed} onRemoved={setRemoved} files={files} />
            </fieldset>
          </form.FormRoot>
        </form.AppForm>
      </Dialog.Content>
    </Dialog>
  )
}

/** A file dropped beside the dialog would open in place of the page, and what is typed would be lost. */
function useKeptPage() {
  React.useEffect(() => {
    const refuse = (e: DragEvent) => {
      // The dialog has taken what was dropped on it.
      if (e.defaultPrevented || !e.dataTransfer?.types.includes('Files')) return
      e.preventDefault()
      e.dataTransfer.dropEffect = 'none'
    }
    window.addEventListener('dragover', refuse)
    window.addEventListener('drop', refuse)
    return () => {
      window.removeEventListener('dragover', refuse)
      window.removeEventListener('drop', refuse)
    }
  }, [])
}

/** The files of a task in its form: those it has, and those that are added. */
function TaskFiles({ had, removed, onRemoved, files }: { had: StoredFile[]; removed: string[]; onRemoved: (ids: string[]) => void; files: ReturnType<typeof useAttachments> }) {
  const id = React.useId()
  return (
    <section aria-labelledby={id} className="grid grid-cols-1 gap-2">
      <Text size="item" asChild>
        <h3 id={id}>Files</h3>
      </Text>
      <Text size="meta" tone="secondary">
        Everybody who can see the task can open them. You can also drop or paste files here.
      </Text>
      {!!had.length && (
        <ul aria-label="Files of the task" className="grid gap-1">
          {had.map((f) => {
            const out = removed.includes(f.id)
            return (
              <li key={f.id} className="flex min-w-0 items-center gap-2">
                <span className={out ? 'min-w-0 flex-1 text-secondary line-through wrap-anywhere' : 'min-w-0 flex-1 wrap-anywhere'}>{f.name}</span>
                <Text as="span" size="meta" tone="secondary" className="shrink-0">
                  {out ? 'goes when you save' : about(f)}
                </Text>
                <Button size="sm" variant="ghost" aria-label={`${out ? 'Keep' : 'Remove'} ${f.name}`} onClick={() => onRemoved(out ? removed.filter((x) => x !== f.id) : [...removed, f.id])}>
                  {out ? 'Keep' : 'Remove'}
                </Button>
              </li>
            )
          })}
        </ul>
      )}
      <AttachList files={files} inDialog />
      <AttachButton files={files} label />
    </section>
  )
}

/** Why the button beside it is off. In the footer of a dialog; on a phone it is above the buttons. */
export const OffBecause = ({ children }: { children: React.ReactNode }) => (
  <Text size="meta" tone="secondary" role="status" className="wrap-anywhere max-sm:order-last sm:mr-auto sm:min-w-0 sm:flex-1">
    {children}
  </Text>
)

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
