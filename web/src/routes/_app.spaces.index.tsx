import { Badge, Button, Card, EmptyState, Skeleton, Text } from '@aurimasniekis/ts-x-ui'
import { QueryBoundary } from '@aurimasniekis/ts-x-ui/api'
import { ListLayout, Page } from '@aurimasniekis/ts-x-ui/layouts'
import { NavLink } from '@aurimasniekis/ts-x-ui/navigation'
import { useCan } from '@aurimasniekis/ts-x-ui/permissions'
import { useQuery } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { Layers } from 'lucide-react'
import { SpaceMark } from '@/tasks/meta'
import { overviewQuery, spacesQuery } from '@/tasks/queries'

export const Route = createFileRoute('/_app/spaces/')({ component: Spaces })

function Spaces() {
  const q = useQuery(spacesQuery)
  const overview = useQuery(overviewQuery)
  const manages = useCan('spaces:manage')
  const counts = (id: string) => overview.data?.spaces?.find((s) => s.space_id === id)?.counts ?? {}
  const manage = manages && (
    <Button asChild>
      <NavLink to="/settings/spaces">Manage spaces</NavLink>
    </Button>
  )
  return (
    <ListLayout header={<Page.Header title="Spaces" description="Each space has a board of its own." actions={manage} />}>
      <QueryBoundary query={q} title="The spaces could not be loaded" loading={<Skeleton className="h-40" />} isEmpty={(d) => !d.items?.length} empty={<EmptyState icon={Layers} title="No spaces" description="Ask an administrator to add you to one." action={manage} />}>
        {(d) => (
          <ul className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
            {d.items?.map((s) => {
              const c = counts(s.id)
              return (
                <li key={s.id}>
                  <NavLink to={`/spaces/${s.slug}`} className="block h-full text-primary">
                    <Card className="h-full p-4 hover:bg-surface-hover">
                      <div className="flex items-center gap-2">
                        <SpaceMark name={s.name} color={s.color} />
                        <Text size="item" className="min-w-0 flex-1 truncate">
                          {s.name}
                        </Text>
                        {s.enabled ? <span className="font-mono text-meta text-muted">{s.task_prefix}</span> : <Badge>Off</Badge>}
                      </div>
                      <Text tone="secondary" truncate={2} className="mt-2">
                        {s.description || 'No description.'}
                      </Text>
                      <Text size="meta" tone="muted" className="mt-3">
                        {(c.proposed ?? 0) + (c.ready ?? 0) + (c.needs_information ?? 0)} open proposals, {(c.accepted ?? 0) + (c.in_spaceman ?? 0)} in SpaceMan, {c.done ?? 0} done
                      </Text>
                    </Card>
                  </NavLink>
                </li>
              )
            })}
          </ul>
        )}
      </QueryBoundary>
    </ListLayout>
  )
}
