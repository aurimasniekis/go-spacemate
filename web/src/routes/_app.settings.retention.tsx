import { RetentionPage, retentionRules } from '@aurimasniekis/ts-x-ui/storage'
import { createFileRoute } from '@tanstack/react-router'

const rules = [...retentionRules, { name: 'task_file_days', label: 'Files of closed tasks', description: 'Their names stay. A file that a conversation still shows stays as long as the conversation.', suggestedDays: 90 }]

export const Route = createFileRoute('/_app/settings/retention')({ component: () => <RetentionPage rules={rules} /> })
