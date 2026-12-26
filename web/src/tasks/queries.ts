import type { QueryOf } from '@aurimasniekis/ts-x-ui/api'
import { queryOptions } from '@tanstack/react-query'
import { api, type Schemas } from '@/api'
import type { paths } from '@/api.gen'

export type Task = Schemas['BoardTask']
export type TaskDetail = Schemas['BoardDetail']
export type TaskState = Task['state']
export type Space = Schemas['SpacesVisible']
export type TaskFilter = QueryOf<paths, '/tasks'>

// Keys start with the collection: src/live.ts names it to refresh them all.
export const tasksQuery = (query: TaskFilter) => queryOptions({ queryKey: ['tasks', 'list', query], queryFn: ({ signal }) => api.get('/tasks', { query, signal }), placeholderData: (old) => old })
export const taskQuery = (id: string) => queryOptions({ queryKey: ['tasks', 'one', id], queryFn: ({ signal }) => api.get('/tasks/{id}', { path: { id }, signal }) })
export const similarQuery = (space: string, text: string, except?: string) =>
  queryOptions({ queryKey: ['tasks', 'similar', space, text, except], queryFn: ({ signal }) => api.get('/spaces/{id}/similar-tasks', { path: { id: space }, query: { text, except }, signal }), enabled: !!space && text.trim().length > 3 })
export const overviewQuery = queryOptions({ queryKey: ['overview'], queryFn: ({ signal }) => api.get('/overview', { signal }) })
export const activityQuery = (space?: string) => queryOptions({ queryKey: ['activity', space], queryFn: ({ signal }) => api.get('/activity', { query: { space, limit: 100 }, signal }) })
export const spacesQuery = queryOptions({ queryKey: ['spaces', 'list'], queryFn: ({ signal }) => api.get('/spaces', { signal }) })
export const notificationsQuery = queryOptions({ queryKey: ['notifications'], queryFn: ({ signal }) => api.get('/notifications', { signal }) })

/** What a decision about a task makes stale. The change feed says the same a moment later. */
export const changed = [['tasks'], ['overview'], ['activity']]

export const taskPath = (t: { space_slug: string; key?: string; task_key?: string }) => `/spaces/${t.space_slug}/tasks/${t.key ?? t.task_key}`
