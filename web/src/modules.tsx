/**
 * The routes of the HR modules. A module adds its pages here, as children
 * of the signed-in layout, and its menu entries in nav.ts.
 */
import { createRoute, type AnyRoute } from '@tanstack/react-router'
import { Approvals } from './absence/Approvals.tsx'
import { Calendar } from './absence/Calendar.tsx'
import { MyAbsence } from './absence/MyAbsence.tsx'
import { Documents } from './documents/Documents.tsx'
import { ReportsPage } from './reports/ReportsPage.tsx'

export function moduleRoutes(layout: AnyRoute): AnyRoute[] {
  const page = (path: string, component: () => React.ReactNode) => createRoute({ getParentRoute: () => layout, path, component })
  return [
    page('/absence', MyAbsence),
    page('/absence/calendar', Calendar),
    page('/absence/approvals', Approvals),
    page('/documents', Documents),
    page('/reports', ReportsPage),
  ]
}
