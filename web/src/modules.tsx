/**
 * The routes of the HR modules. A module adds its pages here, as children
 * of the signed-in layout, and its menu entries in nav.ts. The list keeps
 * each path's type, so <Link to="/people/$personId"> is checked.
 */
import { createRoute } from '@tanstack/react-router'
import type { layoutRoute } from './router.tsx'
import { Approvals } from './absence/Approvals.tsx'
import { Calendar } from './absence/Calendar.tsx'
import { MyAbsence } from './absence/MyAbsence.tsx'
import { Documents } from './documents/Documents.tsx'
import { Directory } from './people/Directory.tsx'
import { ImportPeople } from './people/Import.tsx'
import { ChecklistPage } from './onboarding/ChecklistPage.tsx'
import { Checklists } from './onboarding/Checklists.tsx'
import { MyTasks } from './onboarding/MyTasks.tsx'
import { TemplatePage, Templates } from './onboarding/Templates.tsx'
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
    page('/people/import', ImportPeople),
    page('/people/$personId', PersonPage),
    page('/profile', MyProfile),
    page('/organisation', Organisation),
    // Absence and leave (track 2).
    page('/absence', MyAbsence),
    page('/absence/calendar', Calendar),
    page('/absence/approvals', Approvals),
    // On- and offboarding (track 3).
    page('/onboarding', Checklists),
    page('/onboarding/my-tasks', MyTasks),
    page('/onboarding/checklists/$checklistId', ChecklistPage),
    page('/onboarding/templates', Templates),
    page('/onboarding/templates/$templateId', TemplatePage),
    // Documents (track 4).
    page('/documents', Documents),
    // Reports (track 5).
    page('/reports', ReportsPage),
    // Reviews and goals (track 4).
    page('/reviews', Reviews),
    page('/reviews/$reviewId', ReviewPage),
  ] as const
}
