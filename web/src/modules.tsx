/**
 * The routes of the HR modules. A module adds its pages here, as children
 * of the signed-in layout, and its menu entries in nav.ts.
 */
import { createRoute, type AnyRoute } from '@tanstack/react-router'
import { Documents } from './documents/Documents.tsx'
import { ChecklistPage } from './onboarding/ChecklistPage.tsx'
import { Checklists } from './onboarding/Checklists.tsx'
import { MyTasks } from './onboarding/MyTasks.tsx'
import { TemplatePage, Templates } from './onboarding/Templates.tsx'
import { ReportsPage } from './reports/ReportsPage.tsx'

export function moduleRoutes(layout: AnyRoute): AnyRoute[] {
  const page = (path: string, component: () => React.ReactNode) => createRoute({ getParentRoute: () => layout, path, component })
  return [
    page('/documents', Documents),
    page('/reports', ReportsPage),
    page('/onboarding', Checklists),
    page('/onboarding/my-tasks', MyTasks),
    page('/onboarding/checklists/$checklistId', ChecklistPage),
    page('/onboarding/templates', Templates),
    page('/onboarding/templates/$templateId', TemplatePage),
  ]
}
