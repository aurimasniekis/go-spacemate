import type { Schemas } from '@/api'

export type SpaceInput = Schemas['SpacesInput']
export type Channel = Schemas['SpacesBinding']
export type ChannelInput = Schemas['SpacesBindingInput']
type Access = SpaceInput['inquiry_access']

export const accessLevels: { value: Access; label: string }[] = [
  { value: 'disabled', label: 'Nothing' },
  { value: 'board_only', label: 'The board' },
  { value: 'project_summary', label: 'Board and project summary' },
  { value: 'documentation', label: 'Also documentation' },
  { value: 'technical_read_only', label: 'Also technical documents' },
]
export const levelLabel = (v: string) => accessLevels.find((l) => l.value === v)?.label ?? v

export const memberRoles = [
  { value: 'viewer', label: 'Viewer: reads and asks' },
  { value: 'contributor', label: 'Contributor: also proposes' },
  { value: 'manager', label: 'Manager: also reviews' },
] as const

/** prefixOf suggests the start of task keys: "Go Kit" is GK, "Orbit" is ORB. */
export function prefixOf(name: string) {
  const words = name.toUpperCase().split(/[^A-Z0-9]+/).filter(Boolean)
  const p = words.length > 1 ? words.map((w) => w[0]).join('').slice(0, 5) : (words[0] ?? '').slice(0, 3)
  return /^[A-Z][A-Z0-9]+$/.test(p) ? p : 'SM'
}

export const newSpace = (d: Pick<Schemas['SpacesDiscovered'], 'id' | 'name' | 'slug' | 'description'>): SpaceInput => ({
  upstream_id: d.id, slug: d.slug, name: d.name, description: d.description, task_prefix: prefixOf(d.name), enabled: true, participation: 'members_only', allow_proposals: true, inquiry_access: 'board_only',
  notifications: { created: true, question: true, approved: true, rejected: true, delivered: false, completed: true },
})
