/**
 * The routes of the HR modules. A module adds its pages here, as children
 * of the signed-in layout, and its menu entries in nav.ts. The list keeps
 * each path's type, so <Link to="/people/$personId"> is checked.
 */
import { createRoute } from '@tanstack/react-router'
import type { layoutRoute } from './router.tsx'
import { Documents } from './documents/Documents.tsx'
import { Directory } from './people/Directory.tsx'
import { Organisation } from './people/Organisation.tsx'
import { MyProfile, NewPerson, PersonPage } from './people/PersonPage.tsx'
import { ReportsPage } from './reports/ReportsPage.tsx'
import { ReviewPage } from './reviews/ReviewPage.tsx'
import { Reviews } from './reviews/Reviews.tsx'

export function moduleRoutes(layout: typeof layoutRoute) {
  const page = <P extends string>(path: P, component: () => React.ReactNode) => createRoute({ getParentRoute: () => layout, path, component })
  return [
    // Person register and organisation (track 1).
    page('/people', Directory),
    page('/people/new', NewPerson),
    page('/people/$personId', PersonPage),
    page('/profile', MyProfile),
    page('/organisation', Organisation),
    // Documents (track 4).
    page('/documents', Documents),
    // Reports (track 5).
    page('/reports', ReportsPage),
    // Reviews and goals (track 4).
    page('/reviews', Reviews),
    page('/reviews/$reviewId', ReviewPage),
  ] as const
}
