import { createSettingsRegistry } from '@aurimasniekis/ts-x-ui/settings'
import { Activity, AtSign, Blocks, Bot, Files, Gamepad2, Hash, Layers, MonitorCog, Orbit, Send, MessageSquare, CalendarClock, HardDrive, Info, KeyRound, Palette, Radio, ScrollText, ShieldCheck, SlidersHorizontal, Timer, UserRound, Users, UsersRound, Webhook } from 'lucide-react'

/**
 * The settings pages. Remove the ones the application does not need together
 * with their route in src/routes, and add your own the same way. The command
 * palette (⌘K) finds every page, and the `sections` by their titles.
 */
export const settings = createSettingsRegistry({
  groups: [
    { id: 'account', label: 'Your account' },
    { id: 'application', label: 'Application' },
    { id: 'integrations', label: 'Integrations' },
    { id: 'system', label: 'System' },
  ],
  pages: [
    { id: 'account', group: 'account', to: '/settings/account', label: 'Account', icon: UserRound, description: 'Who you are and what you may do', sections: ['Profile', 'What you may do'] },
    { id: 'security', group: 'account', to: '/settings/security', label: 'Security', icon: ShieldCheck, description: 'Password, two-factor sign-in and sessions', keywords: ['password', '2fa', 'totp', 'sessions'], sections: ['Password', 'Two-factor authentication', 'Sessions'] },
    { id: 'tokens', group: 'account', to: '/settings/tokens', label: 'API tokens', icon: KeyRound, description: 'Access for scripts and assistants' },
    { id: 'appearance', group: 'account', to: '/settings/appearance', label: 'Appearance', icon: Palette, description: 'Dark or light, and how dense', keywords: ['theme', 'dark', 'light'], sections: ['Mode', 'Density', 'Accent', 'Theme'] },
    { id: 'clients', group: 'account', to: '/settings/clients', label: 'Client access', icon: MonitorCog, description: 'Which spaces each of your API tokens may use', keywords: ['token', 'mcp', 'policy'], sections: ['Tokens'] },
    { id: 'chat-accounts', group: 'account', to: '/settings/chat-accounts', label: 'Chat accounts', icon: AtSign, description: 'Connect your Slack, Telegram and Discord accounts', keywords: ['link', 'slack', 'telegram', 'discord'], sections: ['Connected accounts', 'Connect an account'] },
    { id: 'general', group: 'application', to: '/settings/general', label: 'General', icon: SlidersHorizontal, description: 'Name and time zone', permission: 'settings:read', sections: ['Installation'] },
    { id: 'spaces', group: 'application', to: '/settings/spaces', label: 'Spaces', icon: Layers, description: 'Which SpaceMan spaces people work with, and who', permission: 'spaces:manage', keywords: ['members', 'knowledge'], sections: ['Connected spaces', 'More in SpaceMan'] },
    { id: 'channels', group: 'application', to: '/settings/channels', label: 'Channels', icon: Hash, description: 'Which chat belongs to which space', permission: 'spaces:manage', sections: ['Channels', 'People'] },
    { id: 'files', group: 'application', to: '/settings/files', label: 'Files', icon: Files, description: 'How large files may be, and how many', permission: 'settings:read', keywords: ['upload', 'attachment', 'image', 'quota'], sections: ['Size', 'Number', 'Limits of other systems'] },
    { id: 'users', group: 'application', to: '/settings/users', label: 'Users', icon: Users, description: 'Who can sign in', permission: 'users:manage' },
    { id: 'roles', group: 'application', to: '/settings/roles', label: 'Roles', icon: UsersRound, description: 'What each role may do', permission: 'users:manage', sections: ['Roles', 'Effective permissions'] },
    { id: 'audit', group: 'application', to: '/settings/audit', label: 'Audit log', icon: ScrollText, description: 'Who did what', permission: 'audit:read' },
    { id: 'spaceman', group: 'integrations', to: '/settings/spaceman', label: 'SpaceMan', icon: Orbit, description: 'Where approved tasks go', permission: 'settings:read', sections: ['Status', "Asking a project's space", 'Connection'] },
    { id: 'assistant', group: 'integrations', to: '/settings/assistant', label: 'Assistant', icon: Bot, description: 'Answers with Claude Code', permission: 'settings:read', keywords: ['claude', 'ai', 'prompt'], sections: ['Status', 'Claude Code', 'Instructions', 'Limits', "Questions to a project's space"] },
    { id: 'slack', group: 'integrations', to: '/settings/slack', label: 'Slack', icon: MessageSquare, description: 'Answer mentions in Slack', permission: 'settings:read', sections: ['Status', 'Connection', 'Set up the app'] },
    { id: 'telegram', group: 'integrations', to: '/settings/telegram', label: 'Telegram', icon: Send, description: 'Answer in Telegram', permission: 'settings:read', sections: ['Status', 'Connection', 'Set up the bot'] },
    { id: 'discord', group: 'integrations', to: '/settings/discord', label: 'Discord', icon: Gamepad2, description: 'Answer mentions in Discord', permission: 'settings:read', sections: ['Status', 'Connection', 'Set up the bot'] },
    { id: 'webhooks', group: 'integrations', to: '/settings/webhooks', label: 'Webhooks', icon: Webhook, description: 'Tell other systems what happens', permission: 'webhooks:read', feature: 'webhooks', sections: ['Webhooks', 'Latest deliveries', 'Addresses', 'Receiving deliveries'] },
    { id: 'mcp', group: 'integrations', to: '/settings/mcp', label: 'MCP', icon: Blocks, description: 'Tools for assistants', permission: 'mcp:read', feature: 'mcp', keywords: ['ai', 'assistant'], sections: ['Connect', 'Tools', 'Activity'] },
    { id: 'pulse', group: 'integrations', to: '/settings/pulse', label: 'Pulse', icon: Radio, description: 'Publish to the event bus', permission: 'settings:read', feature: 'pulse', sections: ['Connection', 'Settings', 'Security'] },
    { id: 'terraform', group: 'integrations', to: '/settings/terraform', label: 'Terraform', icon: Blocks, description: 'Manage this server as code', permission: 'terralink:manage', feature: 'terralink', keywords: ['terralink'], sections: ['Connect', 'Resources'] },
    { id: 'storage', group: 'system', to: '/settings/storage', label: 'Storage', icon: HardDrive, description: 'What takes up space', permission: 'storage:read', sections: ['Usage', 'Clean up storage'] },
    { id: 'retention', group: 'system', to: '/settings/retention', label: 'Retention', icon: Timer, description: 'How long history is kept', permission: 'settings:read', sections: ['Keep history for'] },
    { id: 'jobs', group: 'system', to: '/settings/jobs', label: 'Background jobs', icon: CalendarClock, description: 'What the server does on its own', permission: 'jobs:read' },
    { id: 'health', group: 'system', to: '/settings/health', label: 'Health', icon: Activity, description: 'Whether everything works', permission: 'system:read', sections: ['Overview', 'Checks'] },
    { id: 'about', group: 'system', to: '/settings/about', label: 'About', icon: Info, description: 'Version and licences', sections: ['Version'] },
  ],
})
