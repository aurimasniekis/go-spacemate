import * as React from 'react'
import { Badge, Button, Card, Dialog, Field, Notice, RelativeTime, Skeleton, Text, Textarea, formatBytes } from '@aurimasniekis/ts-x-ui'
import { errorMessage } from '@aurimasniekis/ts-x-ui/api'
import { Markdown } from '@aurimasniekis/ts-x-ui/markdown'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Lock } from 'lucide-react'
import { api, type Schemas } from '@/api'
import { ShownFiles } from '@/files'
import { changed, type TaskDetail } from './queries'
import { OffBecause } from './task-form'
import { useSenderMutation } from '@/sender'

const longest = 10_000

/** Where a release goes. What is posted is sent with the id of the place that was shown. */
function usePlace(task: TaskDetail, enabled = true) {
  const client = useQueryClient()
  const key = ['tasks', 'place', task.id]
  const place = useQuery({ queryKey: [...key, task.version], queryFn: ({ signal }) => api.get('/tasks/{id}/releases', { path: { id: task.id }, signal }), enabled })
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
      {!!handed.length && <HandedOver task={task} />}
      {telling && <ReleaseDialog task={task} onClose={() => setTelling(false)} />}
    </>
  )
}

/** What an agent handed over for the requester. Only reviewers get it. */
function HandedOver({ task }: { task: TaskDetail }) {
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
          The agents handed these over for the requester. The requester does not see them, and SpaceMate cannot send them on yet.
        </Text>
        <ul aria-label="Files from SpaceMan" className="grid grid-cols-1 gap-3">
          {(task.handed_files ?? []).map((h, i) => (
            <li key={h.file?.id ?? i} className="grid grid-cols-1 gap-1">
              {/* Both are an agent's words, shown as plain text. */}
              {h.caption && <Text className="wrap-anywhere">{h.caption}</Text>}
              {h.file ? (
                <ShownFiles of={`/tasks/${task.id}`} files={[h.file]} marked />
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
            </li>
          ))}
        </ul>
      </div>
    </Card>
  )
}

/** How the posting went, and what a reviewer can do about it. */
function Posting({ task, release: r }: { task: TaskDetail; release: Schemas['BoardRelease'] }) {
  const open = r.state !== 'posted' && r.state !== 'waiting'
  const { place, reload } = usePlace(task, open && r.can_post)
  const resolve = useSenderMutation({
    mutationFn: (action: Schemas['BoardReleaseDecision']['action']) => api.post('/tasks/{id}/releases/{release}', { path: { id: task.id, release: r.id }, body: { action, place: place.data?.id ?? '' } }),
    success: 'Noted.',
    invalidate: changed,
    onError: () => void reload(),
  })
  if (r.state === 'posted') return <Text size="meta" tone="secondary">Posted where it was asked for.</Text>
  if (r.state === 'waiting') return <Text size="meta" tone="secondary">On its way to where it was asked for. {r.reason}</Text>
  const unclear = r.state === 'unclear'
  return (
    <Notice tone={unclear ? 'danger' : 'warning'} icon title={unclear ? 'It may have been posted' : 'It was not posted'}>
      <div className="grid gap-2">
        <p className="wrap-anywhere">{r.reason || 'The conversation in which it was asked for was deleted.'}</p>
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
  const release = useSenderMutation({
    mutationFn: () => api.post('/tasks/{id}/releases', { path: { id: task.id }, body: { text, after, place: place.data?.id ?? '' } }),
    success: 'The requester can read it now.',
    invalidate: changed,
    silentErrors: true,
    onError: () => void reload(),
  })
  const length = [...text.trim()].length
  const off =
    (task.releases?.length ?? 0) !== after
      ? 'Somebody released something meanwhile. Copy your text if you need it, close this and read that first.'
      : length > longest
        ? `The text is too long: ${length.toLocaleString('en')} of ${longest.toLocaleString('en')} characters.`
        : ''
  return (
    <Dialog open onOpenChange={(open) => !open && !release.isPending && onClose()}>
      <Dialog.Content
        size="lg"
        title={`Tell the requester of ${task.key}`}
        description="This was written for agents. Take out what is not for the requester. It cannot be taken back."
        footer={
          <>
            {off && !release.isPending && !release.isSuccess && <OffBecause>{off}</OffBecause>}
            <Button variant="ghost" disabled={release.isPending} onClick={onClose}>
              Cancel
            </Button>
            <Button variant="primary" loading={release.isPending} disabled={!!off || !length || !place.data} onClick={() => release.mutate(undefined, { onSuccess: onClose })}>
              Release
            </Button>
          </>
        }
      >
        <div className="grid grid-cols-1 gap-4">
          {release.isError && (
            <Notice tone="danger" icon title="It was not released">
              {errorMessage(release.error)}
            </Notice>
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
        </div>
      </Dialog.Content>
    </Dialog>
  )
}
