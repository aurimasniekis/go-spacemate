import * as React from 'react'
import { Badge, Button, Card, Checkbox, Dialog, Field, Notice, RelativeTime, Skeleton, Text, Textarea, formatBytes } from '@aurimasniekis/ts-x-ui'
import { ApiError, errorMessage } from '@aurimasniekis/ts-x-ui/api'
import { Markdown } from '@aurimasniekis/ts-x-ui/markdown'
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query'
import { Lock } from 'lucide-react'
import { api, client, type Schemas } from '@/api'
import { ShownFiles, type StoredFile } from '@/files'
import { changed, type TaskDetail } from './queries'
import { OffBecause } from './task-form'
import { useSenderMutation } from '@/sender'

const longest = 10_000
/** How many files one release takes. */
const most = 20

/** Where a release goes. What is posted is sent with the id of the place that was shown. */
function usePlace(task: TaskDetail, enabled = true) {
  const client = useQueryClient()
  const key = ['tasks', 'place', task.id]
  // The answer says of each file whether it can go there, so it is asked again when they change.
  const files = (task.handed_files ?? []).map((h) => h.file?.id).join()
  const place = useQuery({ queryKey: [...key, task.version, files], queryFn: ({ signal }) => api.get('/tasks/{id}/releases', { path: { id: task.id }, signal }), enabled, placeholderData: keepPreviousData })
  // A refusal may say that the place changed: show the new one.
  return { place, reload: () => client.invalidateQueries({ queryKey: key }) }
}

/** What came of a task: what the requester was told, and for reviewers what SpaceMan wrote. */
export function Outcome({ task }: { task: TaskDetail }) {
  const [telling, setTelling] = React.useState(false)
  const releases = task.releases ?? []
  const handed = task.handed_files ?? []
  if (!task.result && !releases.length && !handed.length) return null
  return (
    <>
      {!!releases.length && (
        <Card title="What came of it" level={3}>
          <ol className="grid grid-cols-1 gap-4">
            {releases.map((r) => (
              <li key={r.id} className="grid grid-cols-1 gap-2">
                <Markdown source={r.text} className="wrap-anywhere" />
                <ShownFiles of={`/tasks/${encodeURIComponent(task.id)}`} files={(r.files ?? []).filter((f) => f.state !== 'withheld').map((f) => f.file)} />
                <Text size="meta" tone="secondary">
                  {r.released_by}, <RelativeTime value={r.created_at} />
                </Text>
                {task.access.review && <Posting task={task} release={r} />}
              </li>
            ))}
          </ol>
        </Card>
      )}
      {task.result && (
        <Card
          title="Result from SpaceMan"
          level={3}
          actions={
            <Badge>
              <Lock className="size-3" aria-hidden="true" /> Only reviewers
            </Badge>
          }
        >
          <div className="grid grid-cols-1 gap-3">
            <Text size="meta" tone="secondary">
              The agents wrote this for their space. The requester does not see it.
            </Text>
            {task.result.secrets_removed && <Text size="meta">Something that looked like a password or a token was removed.</Text>}
            {/* eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- what scrolls must be reachable with the keyboard */}
            <div className="max-h-96 overflow-y-auto" tabIndex={0} role="region" aria-label="Result from SpaceMan">
              <Markdown source={task.result.text} className="wrap-anywhere" />
            </div>
            <div>
              <Button onClick={() => setTelling(true)}>{releases.length ? 'Tell the requester more' : 'Tell the requester'}</Button>
            </div>
          </div>
        </Card>
      )}
      {!!handed.length && <HandedOver task={task} onTell={!task.result && releasable.includes(task.state) ? () => setTelling(true) : undefined} />}
      {telling && <ReleaseDialog task={task} onClose={() => setTelling(false)} />}
    </>
  )
}

/** The states in which something can be released. */
const releasable: TaskDetail['state'][] = ['in_spaceman', 'done', 'archived']

/** The files of a task that were released already. */
const releasedFiles = (task: TaskDetail) => new Set((task.releases ?? []).flatMap((r) => (r.files ?? []).map((f) => f.file.id)))

/** What an agent handed over for the requester. Only reviewers get it. */
function HandedOver({ task, onTell }: { task: TaskDetail; onTell?: () => void }) {
  const released = releasedFiles(task)
  return (
    <Card
      title="Files from SpaceMan"
      level={3}
      actions={
        <Badge>
          <Lock className="size-3" aria-hidden="true" /> Only reviewers
        </Badge>
      }
    >
      <div className="grid grid-cols-1 gap-3">
        <Text size="meta" tone="secondary">
          The agents handed these over for the requester. The requester sees only those that you release.
        </Text>
        <ul aria-label="Files from SpaceMan" className="grid grid-cols-1 gap-3">
          {(task.handed_files ?? []).map((h, i) => (
            <li key={h.file?.id ?? i} className="grid grid-cols-1 gap-1">
              {/* Both are an agent's words, shown as plain text. */}
              {h.caption && <Text className="wrap-anywhere">{h.caption}</Text>}
              {h.file ? (
                <ShownFiles of={`/tasks/${encodeURIComponent(task.id)}`} files={[h.file]} marked />
              ) : (
                <Text size="meta" className="wrap-anywhere">
                  {h.name}, {formatBytes(h.size)}
                </Text>
              )}
              {!h.file && (
                <Text size="meta" tone="secondary">
                  {h.state === 'refused' ? 'Not taken.' : 'Not fetched yet.'} {h.reason}
                </Text>
              )}
              {h.file && released.has(h.file.id) && (
                <Text size="meta" tone="secondary">
                  Released. Everybody who sees the task has it.
                </Text>
              )}
            </li>
          ))}
        </ul>
        {onTell && (
          <div>
            <Button onClick={onTell}>{task.releases?.length ? 'Tell the requester more' : 'Tell the requester'}</Button>
          </div>
        )}
      </div>
    </Card>
  )
}

/** What a state of a released file means, as a sentence about it. */
const fileSays: Record<string, string> = {
  waiting: 'is on its way.',
  posted: 'is posted.',
  unclear: 'may have been posted.',
  failed: 'was not posted.',
  not_posted: 'was not posted.',
  withheld: 'was taken back before it was sent. The requester does not see it.',
}

/** How the posting went, and what a reviewer can do about it. */
function Posting({ task, release: r }: { task: TaskDetail; release: Schemas['BoardRelease'] }) {
  const sent = r.files ?? []
  const states = [r.state, ...sent.map((f) => f.state)]
  const waiting = states.includes('waiting')
  const unclear = states.includes('unclear')
  const open = !waiting && states.some((s) => s === 'unclear' || s === 'failed' || s === 'not_posted')
  const { place, reload } = usePlace(task, open && r.can_post)
  const resolve = useSenderMutation({
    mutationFn: (action: Schemas['BoardReleaseDecision']['action']) => api.post('/tasks/{id}/releases/{release}', { path: { id: task.id, release: r.id }, body: { action, place: place.data?.id ?? '' } }),
    success: 'Noted.',
    invalidate: changed,
    onError: () => void reload(),
  })
  // Each file, unless they all share the fate of the text, which is said once.
  const same = sent.every((f) => f.state === r.state && f.reason === r.reason)
  const files = !same && (
    <ul aria-label="Files of this release" className="grid grid-cols-1 gap-1">
      {sent.map((f) => (
        <li key={f.file.id}>
          <Text size="meta" tone="secondary" className="wrap-anywhere">
            “{f.file.name}” {fileSays[f.state]} {f.state !== 'withheld' && f.reason}
          </Text>
        </li>
      ))}
    </ul>
  )
  if (waiting)
    return (
      <>
        <Text size="meta" tone="secondary">
          On its way to where it was asked for. {r.reason}
        </Text>
        {files}
      </>
    )
  if (!open)
    return (
      <>
        <Text size="meta" tone="secondary">
          Posted where it was asked for.
        </Text>
        {sent.some((f) => f.state !== 'posted') && files}
      </>
    )
  const said = r.state === 'posted'
  return (
    <Notice tone={unclear ? 'danger' : 'warning'} icon title={unclear ? 'It may have been posted' : said ? 'Not every file was posted' : 'It was not posted'}>
      <div className="grid grid-cols-1 gap-2">
        {said ? <p>The text is there.</p> : <p className="wrap-anywhere">{r.reason || 'The conversation in which it was asked for was deleted.'}</p>}
        {files}
        {unclear && <p>Look there first. Posting again could say it twice.</p>}
        {r.can_post && !place.data && place.isError && <p className="wrap-anywhere">Where it would be posted could not be loaded: {errorMessage(place.error).replace(/\.$/, '')}. Reload the page to try again.</p>}
        {r.can_post && place.data && <p className="wrap-anywhere">{place.data.reason ? `It cannot be posted now. ${place.data.reason}` : `Posting it now goes here: ${place.data.where}`}</p>}
        <div className="flex flex-wrap gap-2">
          {unclear && (
            <Button size="sm" disabled={resolve.isPending} onClick={() => resolve.mutate('posted')}>
              It is there
            </Button>
          )}
          {r.can_post && (
            <Button size="sm" disabled={resolve.isPending || !place.data} onClick={() => resolve.mutate('post_again')}>
              {unclear ? 'It is not there, post it' : 'Try again'}
            </Button>
          )}
        </div>
      </div>
    </Notice>
  )
}

function ReleaseDialog({ task, onClose }: { task: TaskDetail; onClose: () => void }) {
  // What is released is what was written here, also when the result changes meanwhile.
  const [after] = React.useState(task.releases?.length ?? 0)
  const [text, setText] = React.useState(task.result?.text ?? '')
  const { place, reload } = usePlace(task)
  // What was ticked, as it was looked at then: a file that changes is refused.
  const [picked, setPicked] = React.useState<Record<string, { name: string; sha256: string }>>({})
  const here = (task.handed_files ?? []).flatMap((h) => (h.file?.state === 'stored' ? [{ file: h.file, caption: h.caption }] : []))
  const chosen = here.flatMap(({ file }) => (picked[file.id] ? [{ id: file.id, sha256: picked[file.id]!.sha256 }] : []))
  const lost = Object.entries(picked).filter(([id]) => !here.some((h) => h.file.id === id))
  const reasons = new Map(place.data?.files?.map((f) => [f.id, f.reason]))
  const toggle = (id: string, to?: { name: string; sha256: string }) =>
    setPicked((now) => {
      const next = { ...now }
      if (to) next[id] = to
      else delete next[id]
      return next
    })
  const release = useSenderMutation({
    mutationFn: (files: Schemas['BoardChosenFile'][]) => api.post('/tasks/{id}/releases', { path: { id: task.id }, body: { text, after, place: place.data?.id ?? '', files } }),
    success: 'The requester can read it now.',
    invalidate: changed,
    silentErrors: true,
    onError: () => void reload(),
  })
  const length = [...text.trim()].length
  // Why the present choice, without these files, cannot be released.
  const why = (without: string[]) => {
    if ((task.releases?.length ?? 0) !== after) return 'Somebody released something meanwhile. Copy your text if you need it, close this and read that first.'
    if (length > longest) return `The text is too long: ${length.toLocaleString('en')} of ${longest.toLocaleString('en')} characters.`
    const gone = lost.find(([id]) => !without.includes(id))
    if (gone) return `“${gone[1].name}” is not there any more. Take it out of your choice.`
    const unfit = here.find((h) => picked[h.file.id] && !without.includes(h.file.id) && reasons.get(h.file.id))
    return unfit ? `“${unfit.file.name}” cannot go there. Take it out of your choice.` : ''
  }
  const off = why([])
  // The files a refusal is about, named by their place in what was sent.
  const about = release.error instanceof ApiError ? release.error.fields.filter((f) => /^body\.files\[\d+\]$/.test(f.field)) : []
  const refused = about.flatMap((f) => release.variables?.[Number(f.field.slice('body.files['.length, -1))]?.id ?? [])
  const unchecked = about.some((f) => f.message === 'not_checked')
  // What is ticked now, not what was sent: the screen says what goes.
  const rest = chosen.filter((f) => !refused.includes(f.id))
  const without = () => {
    setPicked((now) => Object.fromEntries(Object.entries(now).filter(([id]) => !refused.includes(id))))
    release.mutate(rest, { onSuccess: onClose })
  }
  const ready = !off && !!length && !!place.data
  const readyWithout = !why(refused) && !!length && !!place.data
  // The refusal is above what was scrolled to: the focus takes the reader there.
  const refusal = React.useRef<HTMLDivElement>(null)
  React.useEffect(() => {
    if (release.error) refusal.current?.focus()
  }, [release.error])
  return (
    <Dialog open onOpenChange={(open) => !open && !release.isPending && onClose()}>
      <Dialog.Content
        size="lg"
        title={`Tell the requester of ${task.key}`}
        description={task.result ? 'This was written for agents. Take out what is not for the requester. It cannot be taken back.' : 'Write what the requester should read. It cannot be taken back.'}
        footer={
          <>
            {off && !release.isPending && !release.isSuccess && <OffBecause>{off}</OffBecause>}
            <Button variant="ghost" disabled={release.isPending} onClick={onClose}>
              Cancel
            </Button>
            <Button variant="primary" loading={release.isPending} disabled={!ready} onClick={() => release.mutate(chosen, { onSuccess: onClose })}>
              Release
            </Button>
          </>
        }
      >
        <div className="grid grid-cols-1 gap-4">
          {release.isError && (
            <div ref={refusal} tabIndex={-1}>
              <Notice tone="danger" icon title="It was not released">
                <div className="grid grid-cols-1 justify-items-start gap-2">
                  <p className="wrap-anywhere">{errorMessage(release.error)}</p>
                  {!!refused.length && (
                    <Button size="sm" disabled={!readyWithout || release.isPending} onClick={without}>
                      {unchecked && !rest.length ? 'Release without files' : refused.length === 1 ? 'Release without it' : 'Release without them'}
                    </Button>
                  )}
                </div>
              </Notice>
            </div>
          )}
          {place.isError ? (
            <Notice tone="danger" icon title="Where it would be posted could not be loaded">
              {errorMessage(place.error)}
            </Notice>
          ) : !place.data ? (
            <Skeleton className="h-16" />
          ) : place.data.reason ? (
            <Notice tone="warning" icon title="It is only shown on the task, not posted">
              {place.data.reason} Everybody who can see the task can read it there.
            </Notice>
          ) : (
            <Notice tone="info" icon title="Where it goes">
              <p className="wrap-anywhere">{place.data.where}</p>
              <p>Everybody who can see the task can read it there too.</p>
            </Notice>
          )}
          <Field label="What the requester reads" hint="Markdown. Passwords and tokens that are recognized are removed." required>
            {(p) => <Textarea {...p} value={text} minRows={8} disabled={release.isPending} onChange={(e) => setText(e.target.value)} />}
          </Field>
          {!!(task.handed_files?.length || lost.length) && (
            <fieldset className="grid min-w-0 grid-cols-1 gap-3" disabled={release.isPending}>
              <legend className="mb-1 font-medium">Files to send with it</legend>
              <Text size="meta" tone="secondary">
                The agents handed these over. Everybody who can see the task can download what you send, also if it is taken back in SpaceMan later.
              </Text>
              <ul aria-label="Files to send with it" className="grid grid-cols-1 gap-4">
                {here.map(({ file, caption }) => (
                  <Choice
                    key={file.id}
                    task={task}
                    file={file}
                    caption={caption}
                    checked={!!picked[file.id]}
                    full={chosen.length >= most}
                    reason={reasons.get(file.id) ?? ''}
                    before={releasedFiles(task).has(file.id)}
                    disabled={release.isPending}
                    onChange={(on) => toggle(file.id, on ? { name: file.name, sha256: file.sha256 } : undefined)}
                  />
                ))}
                {lost.map(([id, f]) => (
                  <li key={id} className="flex flex-wrap items-center gap-2">
                    <Text className="min-w-0 wrap-anywhere">“{f.name}” is not there any more.</Text>
                    <Button size="sm" onClick={() => toggle(id)}>
                      Take it out
                    </Button>
                  </li>
                ))}
              </ul>
              {here.length < (task.handed_files?.length ?? 0) && (
                <Text size="meta" tone="secondary">
                  Not every file handed over is here, so not every one can be sent. The task says why.
                </Text>
              )}
              {chosen.length >= most && <Text size="meta">One release takes {most} files. Send the others with another one.</Text>}
            </fieldset>
          )}
        </div>
      </Dialog.Content>
    </Dialog>
  )
}

/** A file that can be ticked to go with a release, with what a reviewer should know before. */
function Choice({ task, file, caption, checked, full, reason, before, disabled, onChange }: { task: TaskDetail; file: StoredFile; caption: string; checked: boolean; full: boolean; reason: string; before: boolean; disabled: boolean; onChange: (on: boolean) => void }) {
  const id = React.useId()
  const of = `/tasks/${encodeURIComponent(task.id)}` as const
  const picture = file.kind === 'image'
  return (
    <li className="grid grid-cols-[auto_minmax(0,1fr)] items-start gap-x-3 gap-y-1">
      <Checkbox id={id} className="mt-0.5" checked={checked} disabled={disabled || (!checked && (!!reason || full))} aria-describedby={`${id}-about`} onCheckedChange={(v) => onChange(v === true)} />
      <label htmlFor={id} className="min-w-0 break-all">
        {file.name} <span className="text-muted">{formatBytes(file.size)}</span>
      </label>
      <div id={`${id}-about`} className="col-start-2 grid min-w-0 grid-cols-1 gap-1">
        {/* An agent's words, shown as plain text. */}
        {caption && <Text className="wrap-anywhere">{caption}</Text>}
        {reason && <Text size="meta">Cannot go there. {reason}</Text>}
        {!file.checked && (
          <Text size="meta" tone="secondary">
            Not checked for passwords or tokens. Look at it before you send it.
          </Text>
        )}
        {!!file.secrets_removed && (
          <Text size="meta" tone="secondary">
            {file.secrets_removed === 1 ? '1 credential was' : `${file.secrets_removed} credentials were`} removed from it.
          </Text>
        )}
        {before && (
          <Text size="meta" tone="secondary">
            Released before.
          </Text>
        )}
        {picture ? (
          <ShownFiles of={of} files={[file]} />
        ) : (
          <a href={client.url(`${of}/files/${encodeURIComponent(file.id)}`)} download={file.name} className="justify-self-start py-1 text-accent-fg underline">
            Download to look at it<span className="sr-only">: {file.name}</span>
          </a>
        )}
      </div>
    </li>
  )
}
