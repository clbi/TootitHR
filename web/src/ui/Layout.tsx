import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Link, Outlet, useRouterState } from '@tanstack/react-router'
import clsx from 'clsx'
import { DatabaseBackup, LogOut, Menu, ScrollText, Settings2, UserCog, X } from 'lucide-react'
import { useEffect, useState } from 'react'
import { navItems, type NavItem } from '../nav.ts'
import { useApi, useCurrentUser, type Me } from '../lib/api.ts'
import { AppLogo } from './AppLogo.tsx'
import { RunningVersion } from './RunningVersion.tsx'

const adminNav: NavItem[] = [
  { label: 'Användare', icon: UserCog, to: '/admin/users', show: (me) => me.admin },
  { label: 'Granskningslogg', icon: ScrollText, to: '/admin/audit', show: (me) => me.admin || me.hr },
  { label: 'Backup', icon: DatabaseBackup, to: '/admin/backups', show: (me) => me.admin },
  { label: 'Inställningar', icon: Settings2, to: '/admin/settings', show: (me) => me.admin },
]

function NavLinks({ items, me, label }: { items: NavItem[]; me: Me; label: string }) {
  const visible = items.filter((n) => !n.show || n.show(me))
  if (visible.length === 0) return null
  return (
    <nav className="space-y-0.5 px-2 py-2" aria-label={label}>
      {label !== 'Huvudmeny' && <p className="px-2.5 py-1 text-xs font-medium uppercase tracking-wide text-slate-400">{label}</p>}
      {visible.map(({ label, icon: Icon, to, exact }) => (
        <Link
          key={to}
          to={to}
          className="flex items-center gap-2.5 rounded-md px-2.5 py-1.5 text-sm text-slate-700 hover:bg-slate-100"
          activeOptions={{ exact: exact ?? to === '/' }}
          activeProps={{ className: 'bg-brand-50 text-brand-700 font-medium' }}
        >
          <Icon className="size-4" aria-hidden />
          {label}
        </Link>
      ))}
    </nav>
  )
}

/** The signed-in frame: menu to the left, header on top, the page in the middle. */
export function Layout() {
  const me = useCurrentUser()
  const client = useApi()
  const qc = useQueryClient()
  const pathname = useRouterState({ select: (s) => s.location.pathname })
  // The mobile drawer remembers the path it was opened on, so it closes when the user navigates.
  const [navOpenAt, setNavOpenAt] = useState<string | null>(null)
  const navOpen = navOpenAt === pathname
  const setNavOpen = (open: boolean) => setNavOpenAt(open ? pathname : null)

  useEffect(() => {
    if (!navOpen) return
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && setNavOpenAt(null)
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [navOpen])

  const signOut = useMutation({
    mutationFn: async () => {
      await client.POST('/auth/logout')
    },
    onSettled: () => {
      qc.clear()
      window.location.href = '/'
    },
  })

  const group = (g: NavItem['group']) => navItems.filter((n) => (n.group ?? 'main') === g)

  return (
    <div className="flex h-full">
      {navOpen && <div className="fixed inset-0 z-30 bg-slate-900/40 lg:hidden" onClick={() => setNavOpen(false)} aria-hidden />}
      <aside
        id="main-nav"
        className={clsx(
          'fixed inset-y-0 left-0 z-40 flex w-64 shrink-0 flex-col overflow-y-auto border-r border-slate-200 bg-white transition-transform lg:static lg:z-auto lg:w-60 lg:translate-x-0',
          navOpen ? 'translate-x-0 shadow-xl' : '-translate-x-full',
        )}
      >
        <div className="flex h-14 shrink-0 items-center gap-2 px-4">
          <Link to="/">
            <AppLogo />
          </Link>
          <button onClick={() => setNavOpen(false)} className="ml-auto rounded-md p-2 text-slate-500 hover:bg-slate-100 lg:hidden" title="Stäng menyn">
            <X className="size-5" aria-hidden />
            <span className="sr-only">Stäng menyn</span>
          </button>
        </div>
        <div className="flex-1">
          <NavLinks items={group('main')} me={me} label="Huvudmeny" />
          <div className="border-t border-slate-200">
            <NavLinks items={group('hr')} me={me} label="HR" />
          </div>
          <div className="border-t border-slate-200">
            <NavLinks items={[...group('admin'), ...adminNav]} me={me} label="Administration" />
          </div>
        </div>
        <div className="px-2 pb-3">
          <RunningVersion />
        </div>
      </aside>
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-14 shrink-0 items-center gap-2 border-b border-slate-200 bg-white px-2 sm:gap-4 sm:px-6">
          <button
            onClick={() => setNavOpen(true)}
            className="rounded-md p-2 text-slate-600 hover:bg-slate-100 lg:hidden"
            aria-controls="main-nav"
            aria-expanded={navOpen}
            title="Meny"
          >
            <Menu className="size-5" aria-hidden />
            <span className="sr-only">Öppna menyn</span>
          </button>
          <div className="ml-auto flex shrink-0 items-center gap-1 text-sm">
            <Link to="/account" title="Mitt konto" className="rounded-md px-2 py-1 text-slate-700 hover:bg-slate-100 sm:mr-2" data-testid="current-user">
              <span className="hidden sm:inline">{me.name || me.email}</span>
              <span className="inline-flex size-7 items-center justify-center rounded-full bg-brand-100 text-xs font-semibold text-brand-700 sm:hidden" aria-label={me.name}>
                {initials(me.name || me.email)}
              </span>
            </Link>
            <button onClick={() => signOut.mutate()} title="Logga ut" className="rounded-md p-2 text-slate-500 hover:bg-slate-100">
              <LogOut className="size-4" aria-hidden />
              <span className="sr-only">Logga ut</span>
            </button>
          </div>
        </header>
        <main className="flex-1 overflow-auto p-4 sm:p-6 lg:p-8">
          <Outlet />
        </main>
      </div>
    </div>
  )
}

function initials(name: string) {
  const parts = name.trim().split(/\s+/).filter(Boolean)
  return ((parts[0]?.[0] ?? '') + (parts.length > 1 ? parts[parts.length - 1][0] : '')).toUpperCase() || '?'
}
