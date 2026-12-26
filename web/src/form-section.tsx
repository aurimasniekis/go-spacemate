import * as React from 'react'
import { SettingsSection } from '@aurimasniekis/ts-x-ui/settings'

/** FormSection is a part of a settings form that has several: the form only spaces what is directly in it. */
export const FormSection = ({ children, ...props }: React.ComponentProps<typeof SettingsSection>) => (
  <SettingsSection {...props}>
    <div className="grid gap-4">{children}</div>
  </SettingsSection>
)
