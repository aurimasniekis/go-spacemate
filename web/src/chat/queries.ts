import { queryOptions } from '@tanstack/react-query'
import { api, type Schemas } from '@/api'

export type Thread = Schemas['ChatThread']
export type Conversation = Schemas['ChatConversation']

export const conversationsQuery = (space?: string) => queryOptions({ queryKey: ['conversations', 'list', space], queryFn: ({ signal }) => api.get('/conversations', { query: { space }, signal }) })
export const conversationQuery = (id: string) => queryOptions({ queryKey: ['conversations', 'one', id], queryFn: ({ signal }) => api.get('/conversations/{id}', { path: { id }, signal }), retry: false })
export const connectionsQuery = queryOptions({ queryKey: ['connections'], queryFn: ({ signal }) => api.get('/chat-connections', { signal }), refetchInterval: 10_000 })
export const assistantQuery = queryOptions({ queryKey: ['settings', 'assistant-status'], queryFn: ({ signal }) => api.get('/assistant', { signal }), refetchInterval: 15_000 })
