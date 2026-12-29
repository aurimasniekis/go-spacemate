import { defineConfig } from 'vitepress'

const repository = 'https://github.com/aurimasniekis/go-spacemate'

export default defineConfig({
  title: 'SpaceMate',
  description: 'Where people and SpaceMan’s agents meet: ask, propose, approve.',
  // GitHub Pages serves a project below /<repository>/. The workflow says where.
  base: `${process.env.DOCS_BASE ?? ''}/`,
  cleanUrls: true,
  lastUpdated: true,
  ignoreDeadLinks: 'localhostLinks',
  head: [['link', { rel: 'icon', type: 'image/svg+xml', href: `${process.env.DOCS_BASE ?? ''}/logo.svg` }]],
  themeConfig: {
    logo: '/logo.svg',
    search: { provider: 'local' },
    nav: [
      { text: 'Guide', link: '/introduction', activeMatch: '^/(?!reference/|tour|installation|changelog)' },
      { text: 'Tour', link: '/tour' },
      { text: 'Install', link: '/installation' },
      { text: 'Reference', link: '/reference/environment', activeMatch: '^/reference/' },
    ],
    sidebar: [
      {
        text: 'Start',
        items: [
          { text: 'What is SpaceMate?', link: '/introduction' },
          { text: 'Try it', link: '/getting-started' },
          { text: 'Tour in pictures', link: '/tour' },
          { text: 'Installation', link: '/installation' },
          { text: 'Configuration', link: '/configuration' },
          { text: 'Environment variables', link: '/reference/environment' },
          { text: 'Connect SpaceMan', link: '/spaceman-integration' },
        ],
      },
      {
        text: 'Work with tasks',
        items: [
          { text: 'Spaces', link: '/spaces' },
          { text: 'Boards', link: '/task-boards' },
          { text: 'Life of a task', link: '/task-lifecycle' },
          { text: 'Approvals', link: '/approvals' },
          { text: 'Notifications', link: '/notifications' },
        ],
      },
      {
        text: 'Assistant and chat',
        items: [
          { text: 'Conversations', link: '/conversation-model' },
          { text: 'Claude Code', link: '/claude-headless' },
          { text: 'What it may tell', link: '/inquiry-role' },
          { text: 'Slack', link: '/slack' },
          { text: 'Slack threads', link: '/slack-thread-model' },
          { text: 'Telegram', link: '/telegram' },
          { text: 'Discord', link: '/discord' },
          { text: 'Channels', link: '/channel-bindings' },
          { text: 'Linking accounts', link: '/identity-linking' },
        ],
      },
      {
        text: 'Connect',
        items: [
          { text: 'MCP', link: '/mcp' },
          { text: 'Pulse and webhooks', link: '/pulse' },
          { text: 'Terraform', link: '/terralink' },
        ],
      },
      {
        text: 'Operate',
        items: [
          { text: 'Security', link: '/security' },
          { text: 'Permissions', link: '/permissions' },
          { text: 'Backup and restore', link: '/backup-restore' },
          { text: 'Troubleshooting', link: '/troubleshooting' },
        ],
      },
      {
        text: 'Build on it',
        collapsed: true,
        items: [
          { text: 'Development', link: '/development' },
          { text: 'Architecture', link: '/architecture' },
          { text: 'Backend modules', link: '/backend-modules' },
          { text: 'Frontend modules', link: '/frontend-modules' },
          { text: 'Customization', link: '/customization' },
          { text: 'Integration contracts', link: '/integration-contracts' },
        ],
      },
      {
        text: 'Project',
        items: [
          { text: 'What is left', link: '/implementation-plan' },
          { text: 'Changelog', link: '/changelog' },
        ],
      },
    ],
    outline: [2, 3],
    socialLinks: [{ icon: 'github', link: repository }],
    editLink: { pattern: `${repository}/edit/main/docs/:path` },
  },
})
