import * as React from 'react'
import { Button, EmptyState, NativeSelect, Notice, RelativeTime, Skeleton, Text } from '@aurimasniekis/ts-x-ui'
import { errorMessage, useAppMutation } from '@aurimasniekis/ts-x-ui/api'
import { Page, SplitLayout } from '@aurimasniekis/ts-x-ui/layouts'
import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate } from '@tanstack/react-router'
import { Lock, MessagesSquare, Plus } from 'lucide-react'
import { api } from '@/api'
import { sources } from '@/tasks/meta'
import { spacesQuery } from '@/tasks/queries'
import { conversationsQuery } from './queries'
import { MessageBox, ThreadView } from './thread'

/** The conversations beside the open one, or beside a new one. */
export function Conversations({ id, space, draft }: { id?: string; space?: string; draft?: boolean }) {
  const q = useQuery(conversationsQuery())
  const list = q.data?.items ?? []
  const back = (
    <Link to="/conversations" className="text-accent-fg underline lg:hidden">
      All conversations
    </Link>
  )
  return (
    <SplitLayout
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
      detail={id ? <ThreadView key={id} id={id} back={back} /> : draft || space ? <NewConversation space={space} back={back} /> : undefined}
    />
  )
}

const examples = ['What is being worked on right now?', 'Is something like this already proposed?', 'Help me write a proposal']

function NewConversation({ space: given, back }: { space?: string; back?: React.ReactNode }) {
  const spaces = useQuery(spacesQuery)
  const navigate = useNavigate()
  const list = (spaces.data?.items ?? []).filter((s) => s.enabled)
  const [chosen, setChosen] = React.useState(given)
  const [text, setText] = React.useState(given ? 'I want to propose a task: ' : '')
  const space = list.find((s) => s.slug === chosen) ?? list[0]
  // Once shown, the choice stays, however the list of spaces changes.
  if (space && !chosen) setChosen(space.slug)
  const start = useAppMutation({
    mutationFn: () => api.post('/conversations', { body: { space_id: space!.id, text } }),
    invalidate: [['conversations']],
    silentErrors: true,
  })
  if (spaces.data && !list.length) return <EmptyState icon={MessagesSquare} title="No spaces yet" description="Conversations are about a space. Ask an administrator to add you to one." />
  return (
    <div className="flex h-full flex-col">
      {back && <div className="p-4 lg:hidden">{back}</div>}
      <div className="grid flex-1 content-center justify-items-center gap-4 p-6 text-center">
        <Text size="title" asChild>
          <h2>What do you want to know or change?</h2>
        </Text>
        <Text tone="secondary" className="max-w-md">
          SpaceMate answers from the board and the documents the space shares. It can propose tasks; people decide about them.
        </Text>
        <label className="flex items-center gap-2 text-secondary">
          Space
          <NativeSelect value={space?.slug ?? ''} onChange={(e) => setChosen(e.target.value)}>
            {list.map((s) => (
              <option key={s.id} value={s.slug}>
                {s.name}
              </option>
            ))}
          </NativeSelect>
        </label>
        <div className="flex flex-wrap justify-center gap-2">
          {examples.map((e) => (
            <Button key={e} size="sm" onClick={() => setText(e)}>
              {e}
            </Button>
          ))}
        </div>
        {start.isError && (
          <Notice tone="danger" icon title="The question was not sent">
            {errorMessage(start.error)}
          </Notice>
        )}
      </div>
      <MessageBox text={text} onText={setText} busy={start.isPending} onSend={() => space && start.mutate(undefined, { onSuccess: (c) => void navigate({ to: '/conversations/$id', params: { id: c.id } }) })} />
    </div>
  )
}
