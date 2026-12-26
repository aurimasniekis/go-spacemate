import { describe, expect, it } from 'vitest'
import { next } from './stream'

describe('the answer while it is made', () => {
  it('grows, names the tool in use, and ends empty', () => {
    let d = next({ text: '' }, { invocation_id: 'a', delta: 'Hello' })
    d = next(d, { invocation_id: 'a', tool: 'list_tasks' })
    expect(d).toEqual({ invocation: 'a', text: 'Hello', tool: 'list_tasks' })
    d = next(d, { invocation_id: 'a', delta: ' there' })
    expect(d).toEqual({ invocation: 'a', text: 'Hello there', tool: undefined })
    expect(next(d, { invocation_id: 'a', done: true })).toEqual({ text: '' })
  })
  it('starts over with another request', () => {
    expect(next({ invocation: 'a', text: 'old' }, { invocation_id: 'b', delta: 'new' }).text).toBe('new')
  })
})
