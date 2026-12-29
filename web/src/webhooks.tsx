import { Text } from '@aurimasniekis/ts-x-ui'
import { useClient } from '@aurimasniekis/ts-x-ui/api'
import { useCan, useFeature } from '@aurimasniekis/ts-x-ui/permissions'
import { webhooksQuery, type Webhook } from '@aurimasniekis/ts-x-ui/webhooks'
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'

// As many as fit a dialog on a phone without scrolling past the buttons.
const shown = 5

/** The host alone: the rest of an address can hold a secret. */
function hostOf(url: string) {
  try {
    return new URL(url).host
  } catch {
    return ''
  }
}

/**
 * The webhooks that go on sending when the account that added them is disabled
 * or deleted. Nothing when there are none, and for who may not manage webhooks.
 */
export function AddedWebhooks({ userID, lead }: { userID: string; lead: string }) {
  const on = useFeature('webhooks')
  const may = useCan('webhooks:manage')
  return on && may ? <List userID={userID} lead={lead} /> : null
}

function List({ userID, lead }: { userID: string; lead: string }) {
  // Asked each time the dialog opens, and once: the dialog is waiting.
  const q = useQuery({ ...webhooksQuery(useClient()), refetchOnMount: 'always', retry: false })
  const enabled = (q.data ?? []).filter((w: Webhook) => w.enabled)
  const theirs = enabled.filter((w) => w.created_by?.id === userID)
  const unknown = enabled.some((w) => w.created_by === null)
  const failed = q.isError && !q.data
  if (!failed && !theirs.length && !unknown) return null
  return (
    <div className="my-2 flex min-w-0 flex-col items-start gap-2">
      {failed && (
        <Text size="meta" tone="secondary" role="alert">
          The webhooks could not be loaded. Any that they added keep sending: look under Webhooks.
        </Text>
      )}
      {theirs.length > 0 && (
        <>
          <Text size="meta" tone="secondary">
            {lead}
          </Text>
          <ul aria-label="Their webhooks" className="flex w-full min-w-0 flex-col gap-1">
            {theirs.slice(0, shown).map((w) => (
              <li key={w.id} className="min-w-0 text-[13px] leading-5 wrap-anywhere">
                <span className="font-medium text-primary">{w.name}</span> <span className="font-mono text-[12px] text-muted">{hostOf(w.url)}</span>
              </li>
            ))}
          </ul>
          {theirs.length > shown && (
            <Text size="meta" tone="secondary">
              And {theirs.length - shown} more.
            </Text>
          )}
        </>
      )}
      {unknown && (
        <Text size="meta" tone="secondary">
          Some webhooks that are on have no known creator.
        </Text>
      )}
      <Link to="/settings/webhooks" className="text-[13px] font-medium text-primary underline pointer-coarse:py-2">
        Open Webhooks
      </Link>
    </div>
  )
}
