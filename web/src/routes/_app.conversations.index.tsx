import { asBoolean, asText, searchParams } from '@aurimasniekis/ts-x-ui/router'
import { createFileRoute } from '@tanstack/react-router'
import { Conversations } from '@/chat/conversations'

export const Route = createFileRoute('/_app/conversations/')({ validateSearch: searchParams({ space: asText, draft: asBoolean }), component: Page })

function Page() {
  return <Conversations {...Route.useSearch()} />
}
