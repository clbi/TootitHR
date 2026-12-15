import { Link } from '@tanstack/react-router'
import { homeCards } from '../home.tsx'
import { useCurrentUser } from '../lib/api.ts'
import { navItems } from '../nav.ts'
import { Card, PageHeader } from '../ui/ui.tsx'

/** The start page: a greeting, the modules' cards (home.tsx) and shortcuts. */
export function Home() {
  const me = useCurrentUser()
  const first = (me.name || me.email).split(/\s+/)[0]
  const shortcuts = navItems.filter((n) => n.to !== '/' && (!n.show || n.show(me)))
  const cards = homeCards.filter((c) => !c.show || c.show(me))
  return (
    <div className="max-w-5xl space-y-6">
      <PageHeader title={`Hej ${first}!`} description="Välkommen till TootitHR." />
      {cards.length > 0 && (
        <div className="grid items-start gap-4 md:grid-cols-2">
          {cards.map(({ id, component: C }) => (
            <C key={id} />
          ))}
        </div>
      )}
      {shortcuts.length > 0 ? (
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {shortcuts.map(({ label, icon: Icon, to }) => (
            <Link key={to} to={to} className="group">
              <Card className="h-full transition-colors group-hover:border-brand-300">
                <div className="flex items-center gap-3">
                  <span className="flex size-9 items-center justify-center rounded-md bg-brand-50 text-brand-700">
                    <Icon className="size-5" aria-hidden />
                  </span>
                  <span className="font-medium">{label}</span>
                </div>
              </Card>
            </Link>
          ))}
        </div>
      ) : (
        cards.length === 0 && (
        <Card>
          <p className="text-sm text-slate-600">Här kommer du att se din frånvaro, dina uppgifter och genvägar till HR-funktionerna.</p>
        </Card>
        )
      )}
    </div>
  )
}
