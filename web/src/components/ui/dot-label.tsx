import type { ReactNode } from 'react'
import { cn } from '@/lib/utils'

const DOT = { success: 'bg-primary', warning: 'bg-warning', danger: 'bg-danger', muted: 'bg-muted-foreground/50' }
export type DotTone = keyof typeof DOT

/** How every status reads in tables and lists: a small coloured dot, then plain text. */
export function DotLabel({ tone, children, className }: { tone: DotTone; children: ReactNode; className?: string }) {
  return (
    <span className={cn('inline-flex max-w-full min-w-0 items-center gap-1.5', className)}>
      <span aria-hidden className={cn('size-1.5 shrink-0 rounded-full', DOT[tone])} />
      <span className="truncate">{children}</span>
    </span>
  )
}
