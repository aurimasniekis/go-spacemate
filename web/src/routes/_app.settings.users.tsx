import * as React from 'react'
import { Field, Input, Text } from '@aurimasniekis/ts-x-ui'
import { useSession } from '@aurimasniekis/ts-x-ui/auth'
import { ConfirmDialog } from '@aurimasniekis/ts-x-ui'
import { UserDialog, UsersPage, useUserActions, type User, type UserDialogProps } from '@aurimasniekis/ts-x-ui/users'
import { createFileRoute } from '@tanstack/react-router'
import type { Schemas } from '@/api'
import { AddedWebhooks } from '@/webhooks'

export const Route = createFileRoute('/_app/settings/users')({ component: Page })

// The questions before disabling and deleting are asked here instead of by the
// library's table, which has no room for what else they should say.
function Page() {
  const actions = useUserActions()
  const [asked, setAsked] = React.useState<{ kind: 'disable' | 'delete'; user: User }>()
  const close = (open: boolean) => !open && setAsked(undefined)
  const name = asked ? asked.user.display_name || asked.user.username : ''
  const webhooks = asked && <AddedWebhooks userID={asked.user.id} lead="Webhooks they added keep sending:" />
  return (
    <>
      <UsersPage
        auditPath="/settings/audit"
        columns={(own) => own.toSpliced(1, 0, { id: 'email', header: 'E-mail', from: 'lg', value: emailOf, sortable: true, cell: (u) => <span className="text-secondary">{emailOf(u)}</span> })}
        rowActions={(user, own) =>
          own.map((a) => {
            const kind = a.label === 'Disable' ? 'disable' : a.label === 'Delete' ? 'delete' : undefined
            return kind ? { ...a, onSelect: () => setAsked({ kind, user }) } : a
          })
        }
        renderDialog={(o) => <Dialog {...o} />}
      />
      <ConfirmDialog
        open={asked?.kind === 'disable'}
        onOpenChange={close}
        title={`Disable ${name}?`}
        description="They are signed out and their API tokens stop working until you enable the account again."
        confirmLabel="Disable"
        onConfirm={() => actions.setDisabled.mutateAsync({ id: asked!.user.id, disabled: true })}
      >
        {webhooks}
      </ConfirmDialog>
      <ConfirmDialog
        open={asked?.kind === 'delete'}
        onOpenChange={close}
        tone="danger"
        title={`Delete ${name}?`}
        description="Their sessions and API tokens go with the account. The audit log keeps what they did."
        confirmLabel="Delete user"
        onConfirm={() => actions.remove.mutateAsync(asked!.user)}
      >
        {webhooks}
      </ConfirmDialog>
    </>
  )
}

/** The library's user does not know the address yet. */
const emailOf = (u: object) => (u as Partial<Schemas['IdentityUser']>).email ?? ''

function Dialog(props: Pick<UserDialogProps, 'user' | 'onClose'>) {
  // The dialog keeps the account it was opened for.
  const [user] = React.useState(props.user)
  const [email, setEmail] = React.useState(user ? emailOf(user.data) : '')
  // Nobody sets their own password here.
  const other = useSession()?.user?.id !== user?.data.id
  return (
    <UserDialog {...props} user={user} toInput={(input) => ({ ...input, email: email.trim() })}>
      {user && other && (
        <Text size="meta" tone="secondary">
          A new password does not end their API tokens: they keep working.
        </Text>
      )}
      {user && other && !user.data.disabled && <AddedWebhooks userID={user.data.id} lead="Webhooks they added keep sending, also when they may not sign in:" />}
      <Field label="E-mail address" hint="Slack can recognize the user by it, if that is on in the Slack settings.">
        {(p) => <Input {...p} type="email" autoComplete="off" value={email} onChange={(e) => setEmail(e.target.value)} />}
      </Field>
    </UserDialog>
  )
}
