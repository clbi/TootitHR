/**
 * The routes of the HR modules. A module adds its pages here, as children
 * of the signed-in layout, and its menu entries in nav.ts.
 */
import { createRoute, type AnyRoute } from '@tanstack/react-router'
import { Documents } from './documents/Documents.tsx'
import { ReportsPage } from './reports/ReportsPage.tsx'
import { ReviewPage } from './reviews/ReviewPage.tsx'
import { Reviews } from './reviews/Reviews.tsx'

export function moduleRoutes(layout: AnyRoute): AnyRoute[] {
  const page = (path: string, component: () => React.ReactNode) => createRoute({ getParentRoute: () => layout, path, component })
  return [page('/documents', Documents), page('/reports', ReportsPage), page('/reviews', Reviews), page('/reviews/$reviewId', ReviewPage)]
}
