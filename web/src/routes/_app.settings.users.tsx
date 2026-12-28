import * as React from 'react'
import { Field, Input } from '@aurimasniekis/ts-x-ui'
import { UserDialog, UsersPage, type UserDialogProps } from '@aurimasniekis/ts-x-ui/users'
import { createFileRoute } from '@tanstack/react-router'
import type { Schemas } from '@/api'

export const Route = createFileRoute('/_app/settings/users')({
  component: () => (
    <UsersPage
      auditPath="/settings/audit"
      columns={(own) => own.toSpliced(1, 0, { id: 'email', header: 'E-mail', from: 'lg', value: emailOf, sortable: true, cell: (u) => <span className="text-secondary">{emailOf(u)}</span> })}
      // The address belongs to the user, so the field starts again with the user.
      renderDialog={(o) => <Dialog key={o.user?.data.id ?? ''} {...o} />}
    />
  ),
})

/** The library's user does not know the address yet. */
const emailOf = (u: object) => (u as Partial<Schemas['IdentityUser']>).email ?? ''

function Dialog(props: Pick<UserDialogProps, 'user' | 'onClose'>) {
  const [email, setEmail] = React.useState(props.user ? emailOf(props.user.data) : '')
  return (
    <UserDialog {...props} toInput={(input) => ({ ...input, email: email.trim() })}>
      <Field label="E-mail address" hint="Slack can recognize the user by it, if that is on in the Slack settings.">
        {(p) => <Input {...p} type="email" autoComplete="off" value={email} onChange={(e) => setEmail(e.target.value)} />}
      </Field>
    </UserDialog>
  )
}
