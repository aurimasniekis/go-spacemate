import type { Navigation } from '@aurimasniekis/ts-x-ui/navigation'
import { Activity, ClipboardCheck, House, Layers, MessagesSquare, Settings } from 'lucide-react'

/**
 * The pages of the sidebar, the phone's tab bar, the command palette and the
 * "g" shortcuts. Entries whose permission or module (feature) is missing are
 * hidden; the server checks again. The frame adds the number of proposals
 * that wait to the review queue.
 */
export const navigation: Navigation = [
  { id: 'home', label: 'Home', to: '/', icon: House, shortcut: 'g h' },
  { id: 'review', label: 'Review queue', to: '/review', icon: ClipboardCheck, shortcut: 'g r', permission: 'tasks:review' },
  { id: 'conversations', label: 'Conversations', to: '/conversations', icon: MessagesSquare, shortcut: 'g c', permission: 'assistant:use' },
  { id: 'spaces', label: 'Spaces', to: '/spaces', icon: Layers, shortcut: 'g p', permission: 'tasks:read' },
  { id: 'activity', label: 'Activity', to: '/activity', icon: Activity, shortcut: 'g a', permission: 'tasks:read', secondary: true },
  { id: 'settings', label: 'Settings', to: '/settings', icon: Settings, shortcut: 'g s' },
]
