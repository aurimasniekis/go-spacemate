import * as React from 'react'
import { useAppMutation, type AppMutationOptions } from '@aurimasniekis/ts-x-ui/api'
import { goxAuth, sessionQuery, stepFor } from '@aurimasniekis/ts-x-ui/auth'
import { announce } from '@aurimasniekis/ts-x-ui/notifications'
import { useQueryClient } from '@tanstack/react-query'
import { client } from './api'

const session = sessionQuery(goxAuth(client)).queryKey

type Say = (message: string, tone: 'success' | 'error') => void

/**
 * An answer can come after somebody else has signed in, and must not tell them
 * what the one before did. Call what this returns when something is sent. It
 * gives back how to say what came of it, which says nothing once somebody else,
 * or nobody, is signed in.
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
    return (message, tone) => {
      if (who && signedIn() === who) announce(message, tone)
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
