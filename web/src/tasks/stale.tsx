import { Button, Notice } from '@aurimasniekis/ts-x-ui'
import { ApiError, errorMessage } from '@aurimasniekis/ts-x-ui/api'

type Reload = { error: unknown; isFetching: boolean; refetch: () => unknown }

/** The server's messages start in small letters and have no full stop. */
const sentence = (s: string) => s.charAt(0).toUpperCase() + s.slice(1) + (/[.!?]$/.test(s) ? '' : '.')

/** What is still shown, although loading it again failed. */
export const Stale = ({ title, query }: { title: string; query: Reload }) => (
  <Notice
    tone="danger"
    icon
    title={title}
    actions={
      <Button size="sm" loading={query.isFetching} onClick={() => void query.refetch()}>
        Try again
      </Button>
    }
  >
    {query.error instanceof ApiError && query.error.status === 404
      ? 'It was deleted, or you may no longer see it. Copy what you typed if you want to keep it.'
      : `${sentence(errorMessage(query.error))} What you see is what was loaded before.`}
  </Notice>
)

export const StaleTask = ({ query }: { query: Reload }) => <Stale title="The task could not be loaded again" query={query} />
