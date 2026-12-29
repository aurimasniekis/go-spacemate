import { Badge, Chip, tintFor, type BadgeProps } from '@aurimasniekis/ts-x-ui'
import { ArrowDown, ArrowUp, Bug, ChevronsUp, CircleHelp, FileText, Lightbulb, Minus, Search, Sparkles, Wrench } from 'lucide-react'
import type { Task, TaskState } from './queries'

type Tone = BadgeProps['tone']

export const states: Record<TaskState, { label: string; tone: Tone }> = {
  proposed: { label: 'Proposed', tone: 'info' },
  needs_information: { label: 'Needs information', tone: 'warning' },
  ready: { label: 'Ready for review', tone: 'accent' },
  accepted: { label: 'Accepted', tone: 'success' },
  in_spaceman: { label: 'In SpaceMan', tone: 'mcp' },
  done: { label: 'Done', tone: 'success' },
  rejected: { label: 'Rejected', tone: 'danger' },
  duplicate: { label: 'Duplicate', tone: 'neutral' },
  withdrawn: { label: 'Withdrawn', tone: 'neutral' },
  archived: { label: 'Archived', tone: 'neutral' },
}

/** The columns of a board, in order. The other states are only in the list. */
export const columns: TaskState[] = ['proposed', 'needs_information', 'ready', 'accepted', 'in_spaceman', 'done']
export const undecided: TaskState[] = ['proposed', 'needs_information', 'ready']

export const types = {
  feature: { label: 'Feature', icon: Sparkles },
  bug: { label: 'Bug', icon: Bug },
  improvement: { label: 'Improvement', icon: Lightbulb },
  investigation: { label: 'Investigation', icon: Search },
  documentation: { label: 'Documentation', icon: FileText },
  maintenance: { label: 'Maintenance', icon: Wrench },
  other: { label: 'Other', icon: CircleHelp },
} as const

export const priorities = {
  low: { label: 'Low', icon: ArrowDown, tone: 'text-muted' },
  normal: { label: 'Normal', icon: Minus, tone: 'text-muted' },
  high: { label: 'High', icon: ArrowUp, tone: 'text-warning' },
  urgent: { label: 'Urgent', icon: ChevronsUp, tone: 'text-danger' },
} as const

export const options = <K extends string>(of: Record<K, { label: string }>) => (Object.keys(of) as K[]).map((value) => ({ value, label: of[value].label }))

const upstream: Record<Task['upstream_state'], string> = {
  unknown: 'Unknown', received: 'Received', acknowledged: 'Acknowledged', planned: 'Planned', in_progress: 'In progress', completed: 'Completed', cancelled: 'Cancelled', failed: 'Failed',
}
export const upstreamLabel = (s: Task['upstream_state']) => upstream[s]

const deliveries: Record<Task['delivery'], { label: string; tone: Tone }> = {
  not_submitted: { label: 'Not sent', tone: 'neutral' },
  pending: { label: 'Waiting to be sent', tone: 'info' },
  delivering: { label: 'Being sent', tone: 'info' },
  delivered: { label: 'Delivered', tone: 'success' },
  retrying: { label: 'Trying again', tone: 'warning' },
  uncertain: { label: 'Uncertain', tone: 'warning' },
  failed: { label: 'Not delivered', tone: 'danger' },
}

export const sources: Record<string, string> = { web: 'Web', api: 'API', mcp: 'MCP client', slack: 'Slack', telegram: 'Telegram', discord: 'Discord' }

export const StateBadge = ({ state }: { state: TaskState }) => (
  <Badge tone={states[state].tone} dot>
    {states[state].label}
  </Badge>
)

/** How the delivery to SpaceMan goes, when that is worth a word. */
export function DeliveryBadge({ task }: { task: Pick<Task, 'delivery' | 'needs_admin'> }) {
  if (task.needs_admin) return <Badge tone="danger">Needs a decision</Badge>
  return <Badge tone={deliveries[task.delivery].tone}>{deliveries[task.delivery].label}</Badge>
}

export function TypeLabel({ type }: { type: Task['type'] }) {
  const { icon: Icon, label } = types[type]
  return (
    <span className="inline-flex items-center gap-1.5 text-secondary">
      <Icon className="size-3.5" aria-hidden="true" /> {label}
    </span>
  )
}

export function PriorityLabel({ priority, iconOnly }: { priority: Task['priority']; iconOnly?: boolean }) {
  const { icon: Icon, label, tone } = priorities[priority]
  return (
    <span className="inline-flex items-center gap-1" title={iconOnly ? `${label} priority` : undefined}>
      <Icon className={`size-3.5 ${tone}`} aria-hidden="true" />
      <span className={iconOnly ? 'sr-only' : undefined}>
        {label}
        {iconOnly && ' priority'}
      </span>
    </span>
  )
}

export const Labels = ({ labels }: { labels: string[] | null }) => (
  <>
    {labels?.map((l) => (
      <Chip key={l} tone={tintFor(l)}>
        {l}
      </Chip>
    ))}
  </>
)

/** The mark of a space in its own colour. */
export const SpaceMark = ({ name, color }: { name: string; color?: string }) => (
  <span aria-hidden="true" className="inline-flex size-5 shrink-0 items-center justify-center rounded-sm border border-default text-micro font-semibold text-primary" style={color ? { background: `color-mix(in srgb, ${color} 25%, transparent)`, borderColor: color } : undefined}>
    {name.slice(0, 1).toUpperCase()}
  </span>
)
