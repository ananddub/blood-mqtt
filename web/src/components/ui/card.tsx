import type { ComponentProps, ReactNode } from 'react'
import { cn } from '@/lib/utils'

export function Card({ className, ...props }: ComponentProps<'div'>) {
  return <div className={cn('min-w-0 overflow-hidden rounded-xl border border-border/80 bg-card', className)} {...props} />
}

/** A section title sits above its card, not inside it. */
export function Heading({ title, note, children }: { title: string; note?: ReactNode; children?: ReactNode }) {
  return (
    <div className="flex min-h-8 flex-wrap items-center justify-between gap-x-4 gap-y-1">
      <h2 className="flex items-baseline gap-2 text-[13px] font-medium">
        {title}
        {note !== undefined && <span className="text-xs font-normal text-muted-foreground">{note}</span>}
      </h2>
      {children}
    </div>
  )
}

export const LINK = 'rounded-sm text-xs text-muted-foreground transition-colors hover:text-foreground'
