import * as React from 'react'
import { Button, EmptyState, NativeSelect, Notice, RelativeTime, Skeleton, Text, cn } from '@aurimasniekis/ts-x-ui'
import { ApiError, errorMessage, useAppMutation } from '@aurimasniekis/ts-x-ui/api'
import { Page, SplitLayout } from '@aurimasniekis/ts-x-ui/layouts'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate, useRouter } from '@tanstack/react-router'
import { Lock, MessagesSquare, Plus } from 'lucide-react'
import { api } from '@/api'
import { useAttachments } from '@/files'
import { useSender } from '@/sender'
import { sources } from '@/tasks/meta'
import { spacesQuery } from '@/tasks/queries'
import { conversationQuery, conversationsQuery } from './queries'
import { keepForBox, MessageBox, ThreadView } from './thread'
import { unsentPart } from './unsent'

/** The conversations beside the open one, or beside a new one. */
export function Conversations({ id, space, draft }: { id?: string; space?: string; draft?: boolean }) {
  const q = useQuery(conversationsQuery())
  const list = q.data?.items ?? []
  const back = (
    <Link to="/conversations" className="text-accent-fg underline lg:hidden">
      All conversations
    </Link>
  )
  const detail = id ? <ThreadView key={id} id={id} back={back} /> : draft || space ? <NewConversation space={space} back={back} /> : undefined
  // A conversation fills the window between the bars, so that it scrolls inside
  // and the message box stays in view. On a phone the layout does not do that
  // itself, and the list alone scrolls with the page. `data-fill` takes the
  // room the page otherwise leaves below.
  return (
    <div data-fill="" className={cn('md:h-[calc(100dvh-var(--shell-top,0px))]', detail && 'max-md:h-[calc(100dvh-var(--shell-top,0px)-var(--tabbar-height)-var(--shell-above-tabs,0px)-env(safe-area-inset-top)-env(safe-area-inset-bottom))]')}>
    <SplitLayout
      className={detail && 'h-full'}
      listLabel="Conversations"
      detailLabel="Conversation"
      listWidth={320}
      saveAs="conversations"
      list={
        <div className="grid grid-cols-1 content-start gap-3 p-4">
          <Page.Header
            title="Conversations"
            actions={
              <Button asChild size="sm">
                <Link to="/conversations" search={{ draft: true }}>
                  <Plus aria-hidden="true" /> New
                </Link>
              </Button>
            }
          />
          {q.isError && (
            <Notice tone="danger" icon title="The conversations could not be loaded">
              {errorMessage(q.error)}
            </Notice>
          )}
          {q.isPending && <Skeleton className="h-48" />}
          {q.data && !list.length && <EmptyState icon={MessagesSquare} title="No conversations yet" description="Ask the first question." />}
          <ul className="-mx-2 grid grid-cols-1 gap-0.5">
            {list.map((c) => (
              <li key={c.id}>
                <Link to="/conversations/$id" params={{ id: c.id }} aria-current={c.id === id ? 'true' : undefined} className="block rounded-md px-2 py-2 text-primary hover:bg-surface-hover aria-[current=true]:bg-nav-active">
                  <span className="flex items-center gap-1.5 font-medium">
                    <span className="min-w-0 flex-1 truncate">{c.title || 'Conversation'}</span>
                    {c.private && <Lock className="size-3 shrink-0 text-muted" role="img" aria-label="Private" />}
                  </span>
                  <Text as="span" size="meta" tone="secondary" className="flex gap-1">
                    <span className="min-w-0 flex-1 truncate">
                      {c.space_name || 'No space'}, {c.channel || sources[c.platform]}
                    </span>
                    {c.working ? 'Answering' : <RelativeTime value={c.updated_at} />}
                  </Text>
                </Link>
              </li>
            ))}
          </ul>
        </div>
      }
      placeholder={<NewConversation space={space} />}
      detail={detail}
    />
    </div>
  )
}

/** How long a sent message waits for the page of its conversation. */
const readyWithin = 5_000

const examples = ['What is being worked on right now?', 'Is something like this already proposed?', 'Help me write a proposal']

const notSent = 'The question was not sent'

/** The first message of a conversation. Coming back to it after a send, as with "New", gives an empty box. */
function NewConversation(props: { space?: string; back?: React.ReactNode }) {
  const [round, again] = React.useReducer((n: number) => n + 1, 0)
  return <FirstMessage key={round} {...props} onAgain={again} />
}

function FirstMessage({ space: given, back, onAgain }: { space?: string; back?: React.ReactNode; onAgain: () => void }) {
  const spaces = useQuery(spacesQuery)
  const navigate = useNavigate()
  const router = useRouter()
  const client = useQueryClient()
  const box = React.useRef<HTMLTextAreaElement>(null)
  const list = (spaces.data?.items ?? []).filter((s) => s.enabled)
  // The ID of the chosen space: its name and address may change.
  const [chosen, setChosen] = React.useState<string>()
  const [text, setText] = React.useState(given ? 'I want to propose a task: ' : '')
  const files = useAttachments()
  // As it is now, for when the answer to a send comes.
  const written = React.useRef(text)
  const write = (t: string) => {
    written.current = t
    setText(t)
  }
  // The first choice is the space of the address, else the first one. After it
  // nothing but the person chooses another.
  const first = given ? list.find((s) => s.slug === given) : list[0]
  if (!chosen && first) setChosen(first.id)
  const space = chosen ? list.find((s) => s.id === chosen) : first
  const missing = !!spaces.data && !space
  // False once "New" or another page has taken the place of this box.
  const here = React.useRef(false)
  React.useEffect(() => {
    here.current = true
    return () => void (here.current = false)
  }, [])
  const sender = useSender()
  const say = React.useRef<ReturnType<typeof sender>>(undefined)
  const start = useAppMutation({
    mutationFn: async (sent: { text: string; file_ids: string[] }) => {
      say.current = sender()
      const c = await api.post('/conversations', { body: { space_id: space!.id, ...sent } }).catch(files.explain)
      // This box stays, and stays busy, until the next page can be shown at
      // once: nothing typed meanwhile is lost. The message is sent, so a page
      // that could not be readied is no error. An answer that never comes does
      // not keep the box busy without end.
      const ready = Promise.allSettled([router.preloadRoute({ to: '/conversations/$id', params: { id: c.id } }), client.prefetchQuery(conversationQuery(c.id))])
      let limit: number | undefined
      await Promise.race([ready, new Promise<void>((done) => (limit = window.setTimeout(done, readyWithin)))])
      window.clearTimeout(limit)
      return c
    },
    // Not waited for: the list may take its time.
    onSuccess: () => void client.invalidateQueries({ queryKey: ['conversations'] }),
    silentErrors: true,
    // Here, not with `mutate`, whose callbacks are not called once the box is
    // gone. An ended session or another user is told about by itself.
    onError: (e) => {
      // It may have arrived although the answer did not: the list shows it.
      void client.invalidateQueries({ queryKey: ['conversations'] })
      if (here.current || (e instanceof ApiError && (e.status === 401 || e.code === 'user_changed'))) return
      say.current?.(`${notSent}. ${errorMessage(e)}`, 'error')
    },
  })
  // Also after the answer: this box is shown until the code of the next page has come.
  const sent = start.isPending || start.isSuccess
  React.useEffect(() => {
    if (!sent) return
    // The address is that of a new conversation again, but this box belongs to
    // the message that was sent.
    return router.subscribe('onResolved', ({ toLocation }) => {
      if (toLocation.pathname === '/conversations') onAgain()
    })
  }, [sent, router, onAgain])
  // This is not called once the page has been left, so nobody is pulled back.
  const send = (sent: string) =>
    start.mutate({ text: sent, file_ids: files.ids }, {
      onSuccess: (c) => {
        // Read when the next box takes it: typing may still go on here.
        keepForBox(c.id, { text: () => unsentPart(written.current, sent), focus: document.activeElement === box.current })
        void navigate({ to: '/conversations/$id', params: { id: c.id } })
      },
    })
  if (spaces.data && !list.length) return <EmptyState icon={MessagesSquare} title="No spaces yet" description="Conversations are about a space. Ask an administrator to add you to one." />
  return (
    <div className="flex h-full flex-col">
      {back && <div className="p-4 lg:hidden">{back}</div>}
      <div className="grid min-h-0 flex-1 content-center-safe justify-items-center gap-4 overflow-y-auto p-6 text-center">
        <Text size="title" asChild>
          <h2>What do you want to know or change?</h2>
        </Text>
        <Text tone="secondary" className="max-w-md">
          SpaceMate answers from the board and the documents the space shares. It can propose tasks; people decide about them.
        </Text>
        <label className="flex items-center gap-2 text-secondary">
          Space
          <NativeSelect value={space?.id ?? ''} onChange={(e) => setChosen(e.target.value)}>
            {missing && (
              <option value="" disabled>
                Choose a space
              </option>
            )}
            {list.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </NativeSelect>
        </label>
        <div className="flex flex-wrap justify-center gap-2">
          {examples.map((e) => (
            <Button key={e} size="sm" onClick={() => write(e)}>
              {e}
            </Button>
          ))}
        </div>
        {missing && (
          <Notice tone="warning" icon title="Choose a space">
            The space of this conversation is not available. Your text is still here; choose another space to send it.
          </Notice>
        )}
        {start.isError && (
          <Notice tone="danger" icon title={notSent}>
            {errorMessage(start.error)}
          </Notice>
        )}
      </div>
      <MessageBox ref={box} text={text} onText={write} files={files} filesClosed={sent} busy={sent} disabled={!space} onSend={() => space && send(text)} />
    </div>
  )
}
