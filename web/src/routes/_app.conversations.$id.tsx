import { createFileRoute } from '@tanstack/react-router'
import { Conversations } from '@/chat/conversations'

export const Route = createFileRoute('/_app/conversations/$id')({ component: Page })

function Page() {
  return <Conversations id={Route.useParams().id} />
}
