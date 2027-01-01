import { LayoutGrid, List } from 'lucide-react'
import { useState } from 'react'
import { useSlidingPill } from '@/lib/useSlidingPill'
import { cn } from '@/lib/utils'

export type View = 'list' | 'grid'
const VIEWS = [
  { value: 'list', label: 'List view', icon: List },
  { value: 'grid', label: 'Grid view', icon: LayoutGrid },
] as const

/** The chosen view, remembered under `key`. */
export function useStoredView(key: string) {
  const [view, setView] = useState<View>(() => {
    try {
      return localStorage.getItem(key) === 'grid' ? 'grid' : 'list'
    } catch {
      return 'list'
    }
  })
  const pick = (next: View) => {
    setView(next)
    try {
      localStorage.setItem(key, next)
    } catch {
      // Storage may be unavailable in private browsing.
    }
  }
  return [view, pick] as const
}

export function ViewToggle({ view, onChange }: { view: View; onChange: (view: View) => void }) {
  const { root, pill } = useSlidingPill<HTMLDivElement>(view)
  return (
    <div ref={root} role="group" aria-label="View" className="relative flex h-8 shrink-0 items-center gap-0.5 rounded-lg border border-border bg-muted/50 p-0.5">
      <span ref={pill} aria-hidden className="sliding-pill rounded-md bg-sidebar-accent shadow-sm" />
      {VIEWS.map(({ value, label, icon: Icon }) => (
        <button
          key={value}
          type="button"
          aria-label={label}
          title={label}
          aria-pressed={view === value}
          data-active={view === value}
          onClick={() => onChange(value)}
          className={cn('relative flex h-full items-center rounded-md px-2 transition-colors duration-200', view === value ? 'text-foreground' : 'text-muted-foreground hover:text-foreground')}
        >
          <Icon aria-hidden className="size-3.5" />
        </button>
      ))}
    </div>
  )
}
