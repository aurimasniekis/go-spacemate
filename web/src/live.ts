import type { RealtimeProviderProps } from '@aurimasniekis/ts-x-ui/realtime'

/**
 * Which queries a change makes stale, by the kind of thing that changed. Add a
 * line for every kind the server announces (Kinds of its module).
 */
export const affected: RealtimeProviderProps['affected'] = {
  user: [['users']],
  settings: [['settings'], ['features'], ['connections']],
  webhook: [['webhooks'], ['webhook-deliveries']],
  task: [['tasks'], ['overview'], ['activity']],
  // A task carries the name and address of its space.
  space: [['spaces'], ['overview'], ['tasks']],
  channel: [['channels']],
  conversation: [['conversations']],
  notification: [['notifications']],
}
