import { Notice } from '@aurimasniekis/ts-x-ui'
import { errorMessage } from '@aurimasniekis/ts-x-ui/api'

/** A task that is still shown, although loading it again failed. */
export const StaleTask = ({ error }: { error: unknown }) => (
  <Notice tone="danger" icon title="The task could not be loaded again">
    {errorMessage(error)} What you see is what was loaded before.
  </Notice>
)
