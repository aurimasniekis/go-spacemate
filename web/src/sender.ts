import * as React from 'react'
import { useAppMutation, type AppMutationOptions } from '@aurimasniekis/ts-x-ui/api'
import { goxAuth, sessionQuery, stepFor, useAuth } from '@aurimasniekis/ts-x-ui/auth'
import { announce } from '@aurimasniekis/ts-x-ui/notifications'
import { useQueryClient } from '@tanstack/react-query'
import { client } from './api'

const session = sessionQuery(goxAuth(client)).queryKey

/** `ended`: the answer itself says that the session had ended. */
type Say = (message: string, tone: 'success' | 'error', ended?: boolean) => void

// Whether the dialog that asks to sign in again is open. The session in the
// cache can still name the one who was signed in then.
let asking = false

/** For the frame of the signed-in pages, which outlives whoever sends. */
export function useSessionWatch() {
  const { expired } = useAuth()
  React.useEffect(() => {
    asking = expired
    return () => void (asking = false)
  }, [expired])
}

/**
 * An answer can come after somebody else has signed in, and must not tell them
 * what the one before did. Call what this returns when something is sent. It
 * gives back how to say what came of it, which says nothing once somebody else
 * is signed in. While nobody is, as after a session ended, it waits for the next
 * sign-in, and says it only if that is who sent.
 */
export function useSender() {
  const qc = useQueryClient()
  return React.useCallback((): Say => {
    // Read from the session each time: what a closed dialog saw is out of date.
    const signedIn = () => {
      const me = qc.getQueryData(session)
      return stepFor(me) === 'done' ? me?.user?.id : undefined
    }
    const who = signedIn()
    return (message, tone, ended) => {
      if (!who) return
      const now = ended || asking ? undefined : signedIn()
      if (now !== undefined) {
        if (now === who) announce(message, tone)
        return
      }
      // A sign-in stores the session anew.
      const stop = qc.getQueryCache().subscribe((e) => {
        if (e.type !== 'updated' || e.action.type !== 'success' || e.query.queryKey[0] !== session[0]) return
        const next = signedIn()
        if (next === undefined) return
        stop()
        if (next === who) announce(message, tone)
      })
    }
  }, [qc])
}

/** useAppMutation, whose `success` is said only to the one who sent. */
export function useSenderMutation<V = void, D = unknown>({ success, mutationFn, onSuccess, ...o }: AppMutationOptions<V, D>) {
  const sender = useSender()
  const say = React.useRef<Say>(undefined)
  return useAppMutation<V, D>({
    ...o,
    mutationFn: (vars) => {
      say.current = sender()
      return mutationFn(vars)
    },
    onSuccess: (data, vars) => {
      if (success) say.current?.(typeof success === 'function' ? success(data, vars) : success, 'success')
      onSuccess?.(data, vars)
    },
  })
}
