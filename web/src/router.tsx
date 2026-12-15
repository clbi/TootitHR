import { createRootRoute, createRoute, createRouter, Outlet, type RouterHistory } from '@tanstack/react-router'
import { moduleRoutes } from './modules.tsx'
import { Account } from './platform/Account.tsx'
import { AuditLog } from './platform/AuditLog.tsx'
import { Backups } from './platform/Backups.tsx'
import { Home } from './platform/Home.tsx'
import { SetPassword } from './platform/SetPassword.tsx'
import { Settings } from './platform/Settings.tsx'
import { Users } from './platform/Users.tsx'
import { SignedIn } from './platform/SignedIn.tsx'

const rootRoute = createRootRoute({ component: Outlet })

export const layoutRoute = createRoute({ getParentRoute: () => rootRoute, id: 'signed-in', component: SignedIn })

const setPasswordRoute = createRoute({ getParentRoute: () => rootRoute, path: '/set-password', component: SetPassword })

const page = <P extends string>(path: P, component: () => React.ReactNode) => createRoute({ getParentRoute: () => layoutRoute, path, component })

const routeTree = rootRoute.addChildren([
  setPasswordRoute,
  layoutRoute.addChildren([
    page('/', Home),
    page('/account', Account),
    page('/admin/users', Users),
    page('/admin/settings', Settings),
    page('/admin/backups', Backups),
    page('/admin/audit', AuditLog),
    ...moduleRoutes(layoutRoute),
  ]),
])

export function createAppRouter(history?: RouterHistory) {
  return createRouter({ routeTree, history })
}

declare module '@tanstack/react-router' {
  interface Register {
    router: ReturnType<typeof createAppRouter>
  }
}
