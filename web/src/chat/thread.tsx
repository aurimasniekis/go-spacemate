import * as React from 'react'
import { Avatar, Badge, Button, Collapsible, ExternalLink, IconButton, Input, Notice, RelativeTime, Spinner, Text, Textarea } from '@aurimasniekis/ts-x-ui'
import { errorMessage, useAppMutation } from '@aurimasniekis/ts-x-ui/api'
import { Markdown } from '@aurimasniekis/ts-x-ui/markdown'
import { NavLink } from '@aurimasniekis/ts-x-ui/navigation'
import { useConfirm } from '@aurimasniekis/ts-x-ui/notifications'
import { useCan } from '@aurimasniekis/ts-x-ui/permissions'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { Bot, Hourglass, Lock, SendHorizontal, Square, Trash2 } from 'lucide-react'
import { api } from '@/api'
import { AttachButton, AttachList, ShownFiles, takesFiles, useAttachments, type Attachments } from '@/files'
import { sources } from '@/tasks/meta'
import { Stale } from '@/tasks/stale'
import { conversationQuery, type Thread } from './queries'
import { useAnswer } from './stream'
import { useSenderMutation } from '@/sender'

/** What the assistant looks at, in the words of people. */
const toolNames: Record<string, string> = {
  list_tasks: 'the board', search_tasks: 'the board', find_similar_tasks: 'similar tasks', get_task: 'a task', get_task_status: 'a task', get_task_discussion: 'a task', get_current_thread: 'the discussion', get_thread_message: 'the discussion',
  get_thread_participants: 'the discussion', get_referenced_task: 'a task', get_space_info: 'the space', get_project_status: 'the project status', get_recent_changes: 'recent changes', search_space_knowledge: 'the documents', read_space_document: 'a document',
  ask_project: 'the question for the project\'s space', create_task_proposal: 'the new proposal', update_task_proposal: 'the proposal', add_task_comment: 'the comment', withdraw_task_proposal: 'the proposal',
}

/** A conversation with everything that was said, and a box to go on when it is mine. */
export function ThreadView({ id, back }: { id: string; back?: React.ReactNode }) {
  const [inspected, setInspected] = React.useState<Thread>()
  const q = useQuery({ ...conversationQuery(id), enabled: !inspected })
  // Why it could not be opened. Kept while it is asked for again: a query
  // without data loses its error meanwhile, and a spinner in its place would
  // take the reason that is being typed.
  const [refused, setRefused] = React.useState<string>()
  const why = q.isError ? errorMessage(q.error) : undefined
  if (why !== undefined && why !== refused) setRefused(why)
  if (inspected) return <Shown thread={inspected} back={back} inspecting />
  // A conversation that is shown, and what is typed in it, stays when only loading it again failed.
  if (q.data) return <Shown thread={q.data} back={back} problem={q.isError ? q : undefined} />
  return refused === undefined ? <Spinner className="m-6" /> : <Closed id={id} back={back} message={refused} onOpen={setInspected} />
}

/** A private conversation of somebody else. Administrators may open it with a reason, which the audit log keeps. */
function Closed({ id, back, message, onOpen }: { id: string; back?: React.ReactNode; message: string; onOpen: (t: Thread) => void }) {
  const may = useCan('conversations:inspect')
  const [reason, setReason] = React.useState('')
  const open = useAppMutation({ mutationFn: () => api.post('/conversations/{id}/inspect', { path: { id }, body: { reason } }) })
  // It scrolls by itself: in a very low window the form is below the bottom bar.
  return (
    <div className="grid h-full content-start gap-4 overflow-y-auto p-6">
      {back}
      <Notice tone="warning" icon title="You cannot see this conversation">
        {message}
      </Notice>
      {may && (
        <form
          className="grid max-w-lg gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            open.mutate(undefined, { onSuccess: onOpen })
          }}
        >
          <Text tone="secondary">You may open it to look into a problem. The audit log records who opened it and why.</Text>
          <div className="flex gap-2">
            <Input aria-label="Reason" placeholder="Reason" value={reason} onChange={(e) => setReason(e.target.value)} />
            <Button type="submit" disabled={reason.trim().length < 3} loading={open.isPending}>
              Open
            </Button>
          </div>
        </form>
      )}
    </div>
  )
}

function Shown({ thread: t, back, inspecting, problem }: { thread: Thread; back?: React.ReactNode; inspecting?: boolean; problem?: React.ComponentProps<typeof Stale>['query'] }) {
  const client = useQueryClient()
  const navigate = useNavigate()
  const refresh = () => void client.invalidateQueries({ queryKey: ['conversations'] })
  const draft = useAnswer(t.id, t.working && !inspecting, refresh)
  const end = React.useRef<HTMLDivElement>(null)
  const count = (t.messages?.length ?? 0) + draft.text.length
  React.useEffect(() => {
    end.current?.scrollIntoView({ block: 'nearest' })
  }, [count])
  const cancel = useAppMutation({ mutationFn: () => api.post('/conversations/{id}/cancel', { path: { id: t.id } }), invalidate: [['conversations']] })
  // Only the question: an answer that is being made has Stop.
  const giveUp = useAppMutation({ mutationFn: () => api.post('/conversations/{id}/cancel', { path: { id: t.id }, query: { question: true } }), invalidate: [['conversations']] })
  const log = React.useRef<HTMLDivElement>(null)
  // Two quick presses come before the button shows that it is busy.
  const givingUp = React.useRef(false)
  const cancelQuestion = () => {
    if (givingUp.current) return
    givingUp.current = true
    giveUp.mutate(undefined, {
      // The button goes with the question. To the discussion, not to the box:
      // there a second or held Enter would send what is written.
      onSuccess: () => {
        if (document.activeElement === document.body || log.current?.contains(document.activeElement)) log.current?.focus()
      },
      onSettled: () => {
        givingUp.current = false
      },
    })
  }
  const remove = useSenderMutation({ mutationFn: () => api.delete('/conversations/{id}', { path: { id: t.id } }), success: 'The conversation was deleted.', invalidate: [['conversations']], onSuccess: () => client.removeQueries({ queryKey: conversationQuery(t.id).queryKey }) })
  // Only from the page of the deleted one: this is not called once it has been left.
  const deleteIt = () => remove.mutate(undefined, { onSuccess: () => void navigate({ to: '/conversations', replace: true }) })
  const confirm = useConfirm()
  const people = new Set(t.messages?.filter((m) => m.kind === 'human').map((m) => m.author_id))
  const failed = t.requests?.at(-1)?.state === 'failed' ? t.requests.at(-1) : undefined
  // In a window too low for the header and the box, the whole column scrolls.
  return (
    <div className="flex h-full min-h-0 flex-col overflow-y-auto">
      <header className="flex flex-wrap items-center gap-2 border-b border-subtle px-4 py-3 low:py-1">
        {back}
        <Text size="item" asChild className="min-w-0 flex-1 truncate">
          <h2>{t.title || 'Conversation'}</h2>
        </Text>
        {t.private && (
          <Badge>
            <Lock className="size-3" aria-hidden="true" /> Private
          </Badge>
        )}
        <Text as="span" size="meta" tone="secondary">
          {t.space_name || 'No space'}
          {t.platform !== 'web' && `, ${sources[t.platform]}${t.channel ? ` ${t.channel}` : ''}, ${people.size} ${people.size === 1 ? 'person' : 'people'}`}
        </Text>
        {t.url && t.platform !== 'web' && <ExternalLink href={t.url}>Open in {sources[t.platform]}</ExternalLink>}
        {t.mine && t.platform === 'web' && (
          <IconButton
            label="Delete the conversation"
            icon={<Trash2 />}
            onClick={async () => (await confirm({ title: 'Delete this conversation?', description: 'Its messages and files are gone for good. Tasks it proposed stay, with their files.', confirmLabel: 'Delete', tone: 'danger' })) && deleteIt()}
          />
        )}
      </header>
      {/* eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- what scrolls must be reachable with the keyboard */}
      <div ref={log} className="min-h-0 flex-1 overflow-y-auto" tabIndex={0} role="log" aria-label="Discussion">
        <ol className="mx-auto grid max-w-3xl gap-4 p-4">
          {t.messages?.map((m) => <Message key={m.id} m={m} conversation={t.id} links={!inspecting} external={t.platform !== 'web'} request={t.requests?.find((r) => r.message_id === m.id)} />)}
          {t.question && <Waiting question={t.question} canceling={giveUp.isPending} onCancel={t.mine && t.platform === 'web' && !inspecting ? cancelQuestion : undefined} />}
          {(t.working || draft.text) && (
            <li className="flex gap-3">
              <BotMark />
              <div className="min-w-0 flex-1">
                {draft.text && <Markdown source={draft.text} />}
                <Text size="meta" tone="secondary" className="flex items-center gap-2" role="status">
                  <Spinner className="size-3.5" /> {draft.tool ? `Looking at ${toolNames[draft.tool] ?? draft.tool.replaceAll('_', ' ')}` : draft.text ? 'Writing' : 'Thinking'}
                </Text>
              </div>
            </li>
          )}
        </ol>
        <div className="mx-auto grid max-w-3xl gap-3 px-4 pb-4">
          {problem && !remove.isPending && !remove.isSuccess && <Stale title="The conversation could not be loaded again" query={problem} />}
          {failed && (
            <Notice tone="danger" icon title="There is no answer">
              {failed.error || 'The assistant could not answer. Try again, or tell an administrator.'}
            </Notice>
          )}
          {!!t.tasks?.length && (
            <Notice tone="success" icon title={t.tasks.length === 1 ? 'A task was proposed here' : 'Tasks were proposed here'}>
              {t.tasks.map((k) => (
                <NavLink key={k} to={`/spaces/${t.space_slug}/tasks/${k}`} className="mr-3 font-mono underline">
                  {k}
                </NavLink>
              ))}
            </Notice>
          )}
        </div>
        <div ref={end} />
      </div>
      {t.mine && t.platform === 'web' ? (
        <Composer conversation={t.id} working={t.working} onStop={() => cancel.mutate()} />
      ) : (
        <Text size="meta" tone="secondary" className="border-t border-subtle p-4 text-center">
          {t.platform === 'web' ? 'This is a conversation of somebody else.' : `It goes on in ${sources[t.platform]}. SpaceMate answers there when it is mentioned${t.platform === 'telegram' ? '.' : ', and one person alone in a thread needs no mention.'}`}
        </Text>
      )}
    </div>
  )
}

/** The question to the project's space that has no answer yet. No model is at work: the answer comes as a message of its own. */
function Waiting({ question: q, canceling, onCancel }: { question: NonNullable<Thread['question']>; canceling: boolean; onCancel?: () => void }) {
  const title = q.state === 'approval' ? 'Waiting for a member of the space to allow a question' : q.state === 'asking' ? "Asking the project's space" : "Waiting for the project's space"
  return (
    <li className="grid gap-1 rounded-md border border-dashed border-default px-3 py-2" aria-label={title}>
      <Text size="meta" tone="secondary" className="flex items-center gap-2" role="status">
        <Hourglass className="size-3.5 shrink-0" aria-hidden="true" /> {title}
      </Text>
      <p className="whitespace-pre-wrap wrap-anywhere">{q.question}</p>
      {q.held && (
        <Text size="meta" tone="secondary">
          Somebody checks the answer first. That can take up to three days.
        </Text>
      )}
      {onCancel && (
        <Button size="sm" className="justify-self-start" loading={canceling} onClick={onCancel}>
          Cancel the question
        </Button>
      )}
    </li>
  )
}

const BotMark = () => (
  <span aria-hidden="true" className="flex size-5 shrink-0 items-center justify-center rounded-full bg-accent-soft text-accent-fg">
    <Bot className="size-3.5" />
  </span>
)

function Message({ m, conversation, links, external, request }: { m: NonNullable<Thread['messages']>[number]; conversation: string; links: boolean; external: boolean; request?: NonNullable<Thread['requests']>[number] }) {
  const files = <ShownFiles of={links ? `/conversations/${encodeURIComponent(conversation)}` : undefined} files={m.files ?? []} />
  // A release is a notice, and brings its files.
  if (m.role === 'notice')
    return (
      <li className="rounded-md border border-subtle px-3 py-2 text-secondary">
        <Markdown source={m.text} />
        {files}
      </li>
    )
  const answer = m.role === 'answer'
  const context = m.role === 'context'
  return (
    <li className="flex gap-3">
      {answer ? <BotMark /> : <Avatar name={m.author} size="sm" />}
      <div className="min-w-0 flex-1">
        <div className="mb-0.5 flex flex-wrap items-center gap-2">
          <span className="font-medium">{answer ? 'SpaceMate' : m.author}</span>
          <Text as="span" size="meta" tone="muted">
            <RelativeTime value={m.at} />
          </Text>
          {external && m.role === 'trigger' && <Badge tone="accent">Asked SpaceMate</Badge>}
          {m.from === 'project_space' && <Badge tone="accent">From the project's space</Badge>}
          {context && <Badge>Read along</Badge>}
        </div>
        <Markdown source={m.text} className={context ? 'text-secondary' : undefined} />
        {files}
        {request && (request.tools?.length || request.history_note) ? (
          <Collapsible title={<Text as="span" size="meta" tone="secondary">How it was answered</Text>} className="mt-1">
            <Text size="meta" tone="secondary">
              {!!request.tools?.length && `Used ${request.tools.map((x) => x.replaceAll('_', ' ')).join(', ')}. `}
              {request.duration_ms > 0 && `Took ${(request.duration_ms / 1000).toFixed(1)} s. `}
              {request.history_note}
            </Text>
          </Collapsible>
        ) : null}
      </div>
    </li>
  )
}

type Kept = { text: () => string; focus: boolean }

// What was written on while the first message of a conversation was on its way,
// until the box of that conversation takes it.
const unsent = new Map<string, Kept>()

// The router loads the whole page again when the code of the next one is gone,
// as after an update of the server. What waits here outlives that.
const storedAs = 'unsent-messages'
try {
  const stored = JSON.parse(sessionStorage.getItem(storedAs) ?? '[]') as [string, string, boolean][]
  sessionStorage.removeItem(storedAs)
  for (const [id, text, focus] of stored) unsent.set(id, { text: () => text, focus })
} catch {
  // The browser keeps nothing: the text is lost only when the page is loaded again.
}
window.addEventListener('pagehide', () => {
  try {
    // A page that came back as it was left still has what it stored before.
    if (!unsent.size) return sessionStorage.removeItem(storedAs)
    sessionStorage.setItem(storedAs, JSON.stringify([...unsent].map(([id, k]) => [id, k.text(), k.focus])))
  } catch {
    // As above.
  }
})

/** Hands what is written, and whether the box had the focus, to the message box of a conversation that is about to open. */
export const keepForBox = (conversation: string, kept: Kept) => unsent.set(conversation, kept)

function Composer({ conversation, working, onStop }: { conversation: string; working: boolean; onStop: () => void }) {
  const [kept] = React.useState(() => unsent.get(conversation))
  const [text, setText] = React.useState(() => kept?.text() ?? '')
  const box = React.useRef<HTMLTextAreaElement>(null)
  // Before the next key: without the focus it would act as a shortcut. Only
  // when the box before had it and nothing else has taken it since.
  React.useLayoutEffect(() => {
    unsent.delete(conversation)
    const el = box.current
    if (!kept?.focus || !el || document.activeElement !== document.body) return
    el.focus()
    el.setSelectionRange(el.value.length, el.value.length)
  }, [conversation, kept])
  const files = useAttachments()
  const client = useQueryClient()
  const send = useAppMutation({
    mutationFn: (sent: { text: string; file_ids: string[] }) => api.post('/conversations/{id}/messages', { path: { id: conversation }, body: sent }).catch(files.explain),
    invalidate: [['conversations']],
    // The message may have arrived although the answer did not.
    onError: () => void client.invalidateQueries({ queryKey: ['conversations'] }),
  })
  // What was written or added while it was on its way stays.
  const go = () => {
    const sent = { text, file_ids: files.ids }
    send.mutate(sent, {
      onSuccess: () => {
        setText((now) => (now === sent.text ? '' : now))
        files.sent(sent.file_ids)
      },
    })
  }
  return <MessageBox ref={box} text={text} onText={setText} files={files} busy={send.isPending} working={working} onStop={onStop} onSend={go} />
}

/** The box to write in: Enter sends, Shift and Enter starts a line. */
export function MessageBox({ ref, text, onText, files, filesClosed, busy, disabled, working, onSend, onStop }: { ref?: React.Ref<HTMLTextAreaElement>; text: string; onText: (t: string) => void; files: Attachments; filesClosed?: boolean; busy?: boolean; disabled?: boolean; working?: boolean; onSend: () => void; onStop?: () => void }) {
  const can = !!text.trim() && files.ready && !disabled
  const go = () => can && !busy && onSend()
  const add = (list: FileList) => !filesClosed && files.add(list)
  return (
    <form
      className="border-t border-subtle p-3 low:py-1.5"
      onSubmit={(e) => {
        e.preventDefault()
        go()
      }}
      {...takesFiles(add)}
    >
      <AttachList files={files} />
      {!!files.items.length && !text.trim() && (
        <Text size="meta" tone="secondary" className="mx-auto mb-2 max-w-3xl">
          Write a message to send the files.
        </Text>
      )}
      {/* Outside the list, which scrolls: why Send is off is always seen. */}
      {files.reason && (
        <Text size="meta" tone="secondary" role="status" className="mx-auto mb-2 max-w-3xl break-words">
          {files.reason}
        </Text>
      )}
      <div className="mx-auto flex max-w-3xl items-end gap-2">
        <AttachButton files={files} disabled={filesClosed} />
        <Textarea
          ref={ref}
          aria-label="Message"
          placeholder="Ask about the project, or describe what you need"
          minRows={1}
          maxRows={10}
          // In a low window the box leaves room for what is around it.
          className="max-h-[max(3rem,30dvh)]"
          value={text}
          onChange={(e) => onText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
              e.preventDefault()
              go()
            }
          }}
        />
        {working && onStop && <IconButton label="Stop" icon={<Square />} onClick={onStop} />}
        <Button type="submit" variant="primary" size="icon" aria-label="Send" loading={busy} disabled={!can}>
          <SendHorizontal aria-hidden="true" />
        </Button>
      </div>
    </form>
  )
}
