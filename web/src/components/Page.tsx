import * as Menu from '@radix-ui/react-dropdown-menu'
import { Check, ChevronDown, Plus, RefreshCw, Search, X, type LucideIcon } from 'lucide-react'
import { useEffect, useRef, type ReactNode } from 'react'
import { useSlidingPill } from '@/lib/useSlidingPill'
import { cn } from '@/lib/utils'
import { Button } from './ui/button'

export function PageHeader({ title, description, action }: { title: string; description: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex shrink-0 flex-wrap items-end justify-between gap-x-4 gap-y-3 pb-1">
      <div className="min-w-0">
        <h1 className="text-2xl font-semibold tracking-[-0.02em] [overflow-wrap:anywhere]">{title}</h1>
        <div className="mt-1 text-xs text-muted-foreground">{description}</div>
      </div>
      {action && <div className="flex shrink-0 items-center gap-2">{action}</div>}
    </div>
  )
}

const ACTION = 'h-9 gap-1.5 px-3.5 text-xs [&_svg]:size-3.5'

export const NewBridge = ({ onClick, disabled }: { onClick: () => void; disabled?: boolean }) => (
  <Button className={ACTION} onClick={onClick} disabled={disabled}><Plus />New Connector</Button>
)

export const Refresh = ({ onClick }: { onClick: () => void }) => (
  <Button className={ACTION} onClick={onClick}><RefreshCw />Refresh</Button>
)

export function Toolbar({ children, onClear }: { children: ReactNode; onClear?: () => void }) {
  return (
    <div className="flex w-full shrink-0 flex-wrap items-center gap-2">
      {children}
      {onClear && (
        <button
          type="button"
          onClick={onClear}
          className="flex h-8 shrink-0 items-center gap-1.5 rounded-lg border border-border bg-card px-2.5 text-[13px] font-medium text-muted-foreground transition-colors duration-150 hover:border-foreground/25 hover:text-foreground"
        >
          <X aria-hidden className="size-3.5 shrink-0" />
          Clear
        </button>
      )}
    </div>
  )
}

/** `/` focuses it from anywhere on the page, Escape empties it. */
export function SearchBox({ value, onChange, placeholder }: { value: string; onChange: (value: string) => void; placeholder: string }) {
  const ref = useRef<HTMLInputElement>(null)
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== '/' || e.metaKey || e.ctrlKey || e.altKey) return
      if (document.activeElement?.matches('input, textarea, select') || document.querySelector('[role="dialog"]')) return
      e.preventDefault()
      ref.current?.focus()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])
  return (
    <label className="flex h-8 min-w-[200px] flex-[1_1_240px] cursor-text items-center gap-2 rounded-lg border border-border bg-card px-2.5 transition-colors duration-150 hover:border-foreground/25 focus-within:border-primary/60 focus-within:ring-2 focus-within:ring-primary/20">
      <Search className="size-3.5 shrink-0 text-muted-foreground" />
      <input
        ref={ref}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => e.key === 'Escape' && onChange('')}
        placeholder={placeholder}
        aria-label={placeholder}
        className="h-full min-w-0 grow bg-transparent text-[13px] outline-none! placeholder:text-muted-foreground"
      />
      <kbd aria-hidden className="text-[11px] text-muted-foreground select-none">/</kbd>
    </label>
  )
}

export type Option<T extends string> = { value: T; label: string; count?: number }

export function Pills<T extends string>({ label, value, options, onChange }: { label: string; value: T; options: Option<T>[]; onChange: (value: T) => void }) {
  const { root, pill } = useSlidingPill<HTMLDivElement>(value)
  return (
    <div ref={root} role="group" aria-label={label} className="relative flex h-8 shrink-0 items-center gap-0.5 rounded-lg border border-border bg-muted/50 p-0.5">
      <span ref={pill} aria-hidden className="sliding-pill rounded-md bg-sidebar-accent shadow-sm" />
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          aria-pressed={value === o.value}
          data-active={value === o.value}
          onClick={() => onChange(o.value)}
          className={cn('relative flex h-full items-center gap-1.5 rounded-md px-2.5 text-xs font-medium transition-colors duration-200', value === o.value ? 'text-foreground' : 'text-muted-foreground hover:text-foreground')}
        >
          {o.label}
        </button>
      ))}
    </div>
  )
}

/** A floating menu rather than the browser's own list, so it can match the panels and animate. */
export function Select<T extends string>({ label, value, options, onChange }: { label: string; value: T; options: Option<T>[]; onChange: (value: T) => void }) {
  return (
    <Menu.Root modal={false}>
      <Menu.Trigger aria-label={label} className="group flex h-8 shrink-0 items-center gap-2 rounded-lg border border-border bg-card pr-2.5 pl-3 text-[13px] font-medium transition-colors duration-150 hover:border-foreground/25 data-[state=open]:border-foreground/30">
        {options.find((o) => o.value === value)?.label}
        <ChevronDown aria-hidden className="size-3.5 text-muted-foreground transition-transform duration-200 group-data-[state=open]:rotate-180" />
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content align="start" sideOffset={6} className="popup-pop z-50 min-w-48 rounded-xl border border-border bg-popover p-1 shadow-[0_0_0_0.5px_rgba(0,0,0,0.04),0_2px_4px_-1px_rgba(0,0,0,0.05),0_12px_28px_-6px_rgba(0,0,0,0.14)]">
          <Menu.RadioGroup value={value} onValueChange={(next) => onChange(next as T)}>
            {options.map((o) => (
              <Menu.RadioItem key={o.value} value={o.value} className="flex cursor-pointer items-center justify-between gap-3 rounded-lg px-2.5 py-1.5 text-[13px] outline-none! transition-colors select-none data-[highlighted]:bg-muted data-[state=checked]:font-medium">
                {o.label}
                <Menu.ItemIndicator><Check className="size-3.5 text-primary" /></Menu.ItemIndicator>
              </Menu.RadioItem>
            ))}
          </Menu.RadioGroup>
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  )
}

export function EmptyState({ icon: Icon, title, text, action }: { icon: LucideIcon; title: string; text: string; action?: ReactNode }) {
  return (
    <div className="flex min-h-[320px] flex-1 flex-col items-center justify-center gap-3 rounded-xl border border-dashed border-border bg-card/40 p-10 text-center">
      <div className="flex size-10 items-center justify-center rounded-xl border border-border bg-background text-muted-foreground">
        <Icon className="size-5" />
      </div>
      <div className="space-y-1">
        <p className="text-sm font-semibold">{title}</p>
        <p className="max-w-sm text-xs text-muted-foreground">{text}</p>
      </div>
      {action}
    </div>
  )
}
