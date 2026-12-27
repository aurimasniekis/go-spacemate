import { SettingsLayout } from '@aurimasniekis/ts-x-ui/settings'
import { createFileRoute, Outlet } from '@tanstack/react-router'
import { settings } from '@/settings'

export const Route = createFileRoute('/_app/settings')({
  // Settings are centred, so a scrollbar that only long pages have would move
  // them. A page a pixel taller than the window always has one.
  component: () => (
    <SettingsLayout registry={settings} className="md:min-h-[calc(100dvh+1px)]">
      <Outlet />
    </SettingsLayout>
  ),
})
