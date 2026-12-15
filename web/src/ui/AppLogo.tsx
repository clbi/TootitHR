import clsx from 'clsx'

/** The app's logo and name. */
export function AppLogo({ size = 'md', className }: { size?: 'md' | 'lg'; className?: string }) {
  return (
    <span className={clsx('flex min-w-0 items-center gap-2 font-semibold text-brand-800', size === 'lg' && 'text-lg', className)}>
      <img src="/favicon.svg" alt="" className={size === 'lg' ? 'size-8' : 'size-7'} />
      <span className="truncate">TootitHR</span>
    </span>
  )
}
