import type { AppRoute } from '@/app/types'
import { ComposeProjectView } from './ComposeProjectView'

/** Not a profile tab: the page is reached from the project sub-headers of the Containers tables. */
export const composeProjectRoute: AppRoute = {
  id: 'compose-project',
  path: '/profiles/:name/compose/:project',
  label: 'Compose project',
  element: <ComposeProjectView />,
}
