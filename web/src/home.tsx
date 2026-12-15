/**
 * The cards on the start page. Each HR module adds its cards here, like
 * menu entries in nav.ts. A card loads its own data and renders nothing
 * when it has nothing to show the person (for example a manager card for
 * someone without reports); `show` hides it without loading anything.
 */
import type { ComponentType } from 'react'
import { ApprovalsCard, MyAbsenceCard } from './absence/HomeCards.tsx'
import type { Me } from './lib/api.ts'
import { HeadcountCard, NewColleaguesCard } from './reports/HomeCards.tsx'

export type HomeCard = {
  id: string
  component: ComponentType
  show?: (me: Me) => boolean
}

export const homeCards: HomeCard[] = [
  { id: 'absence.mine', component: MyAbsenceCard },
  { id: 'absence.approvals', component: ApprovalsCard },
  { id: 'reports.headcount', component: HeadcountCard },
  { id: 'reports.new-colleagues', component: NewColleaguesCard },
]
