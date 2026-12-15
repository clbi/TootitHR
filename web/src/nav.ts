/**
 * The main menu. Each HR module adds its entries here; `show` hides an entry
 * from people who cannot use it (for example HR-only pages).
 */
import type { LucideIcon } from 'lucide-react'
import { ChartColumn, FileText, Home, ListChecks, MessagesSquare, Network, UserPlus, UserRound, Users } from 'lucide-react'
import type { Me } from './lib/api.ts'

export type NavItem = {
  label: string
  icon: LucideIcon
  to: string
  /** Menu group: main (default), hr (HR staff) or admin. */
  group?: 'main' | 'hr' | 'admin'
  show?: (me: Me) => boolean
}

/** HR staff. Admin alone gives no access to HR data. */
export const isHR = (me: Me) => me.hr

export const navItems: NavItem[] = [
  { label: 'Start', icon: Home, to: '/' },
  { label: 'Min profil', icon: UserRound, to: '/profile' },
  { label: 'Personal', icon: Users, to: '/people' },
  { label: 'Organisation', icon: Network, to: '/organisation' },
  { label: 'Mina uppgifter', icon: ListChecks, to: '/onboarding/my-tasks' },
  { label: 'On- och offboarding', icon: UserPlus, to: '/onboarding' },
  { label: 'Dokument', icon: FileText, to: '/documents' },
  { label: 'Samtal och mål', icon: MessagesSquare, to: '/reviews' },
  { label: 'Rapporter', icon: ChartColumn, to: '/reports', group: 'hr', show: isHR },
]
