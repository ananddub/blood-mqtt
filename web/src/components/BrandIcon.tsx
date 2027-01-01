import { Plug } from 'lucide-react'
import type { Kind } from '@/lib/api'
import { KINDS } from '@/lib/kinds'
import { cn } from '@/lib/utils'

/** The connector's own logo. It is decoration: the kind is always written next to it. */
export function BrandIcon({ kind, className }: { kind: Kind; className?: string }) {
  const logo = KINDS[kind]?.logo
  return logo
    ? <img src={logo} alt="" aria-hidden draggable={false} className={cn('shrink-0 object-contain', className)} />
    : <Plug aria-hidden className={cn('shrink-0 text-muted-foreground', className)} />
}

/** A logo in a soft bordered tile, as in OpenOxide's galleries. */
export function BrandTile({ kind, className }: { kind: Kind; className?: string }) {
  return (
    <span className={cn('flex size-11 shrink-0 items-center justify-center rounded-xl border border-border/70 bg-muted/40', className)}>
      <BrandIcon kind={kind} className="size-6" />
    </span>
  )
}
