import * as React from 'react'

type Live = { invocation_id: string; delta?: string; tool?: string; done?: boolean }
export type Draft = { invocation?: string; text: string; tool?: string }

const nothing: Draft = { text: '' }

/** next adds what the server said to the answer so far. Another request starts over. */
export function next(d: Draft, l: Live): Draft {
  if (l.done) return nothing
  const same = d.invocation === l.invocation_id ? d : { ...nothing, invocation: l.invocation_id }
  return l.tool ? { ...same, tool: l.tool } : { ...same, tool: undefined, text: same.text + (l.delta ?? '') }
}

/**
 * useAnswer follows an answer while it is made. It is only a preview: the
 * stored message replaces it, so a lost connection loses nothing.
 */
export function useAnswer(id: string, on: boolean, onDone: () => void) {
  const [draft, setDraft] = React.useState(nothing)
  const done = React.useRef(onDone)
  React.useEffect(() => {
    done.current = onDone
  })
  React.useEffect(() => {
    if (!on) return
    const source = new EventSource(`/api/v1/conversations/${encodeURIComponent(id)}/stream`)
    source.addEventListener('answer', (e: MessageEvent<string>) => {
      const l = JSON.parse(e.data) as Live
      setDraft((d) => next(d, l))
      if (l.done) done.current()
    })
    return () => {
      source.close()
      setDraft(nothing)
    }
  }, [id, on])
  return draft
}
