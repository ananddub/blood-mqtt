import * as Menu from '@radix-ui/react-dropdown-menu'
import { MoreVertical, type LucideIcon } from 'lucide-react'
import { Fragment, type ReactNode } from 'react'
import { cn } from '@/lib/utils'

export type CardAction = { label: string; icon: LucideIcon; onSelect: () => void; destructive?: boolean }

function CardMenu({ label, actions }: { label: string; actions: CardAction[] }) {
  return (
    <Menu.Root modal={false}>
      <Menu.Trigger aria-label={`${label} actions`} className="relative z-10 -mr-1.5 flex size-7 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground data-[state=open]:bg-muted data-[state=open]:text-foreground">
        <MoreVertical aria-hidden className="size-4" />
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Content align="end" sideOffset={4} collisionPadding={8} className="popup-pop z-50 w-40 rounded-xl border border-input bg-card p-1 shadow-[0_2px_4px_-1px_rgba(0,0,0,0.3),0_16px_32px_-8px_rgba(0,0,0,0.6)]">
          {actions.map(({ label: text, icon: Icon, onSelect, destructive }) => (
            <Fragment key={text}>
              {destructive && <Menu.Separator className="-mx-1 my-1 h-px bg-border" />}
              <Menu.Item onSelect={onSelect} className={cn('flex cursor-pointer items-center gap-2 rounded-lg px-2.5 py-1.5 text-xs outline-none! select-none data-[highlighted]:bg-muted', destructive && 'text-danger data-[highlighted]:bg-danger/10')}>
                <Icon aria-hidden className="size-3.5" />
                {text}
              </Menu.Item>
            </Fragment>
          ))}
        </Menu.Content>
      </Menu.Portal>
    </Menu.Root>
  )
}

/** OpenOxide's grid card: icon, name and a ⋮ menu, one line of detail, then a quiet status strip. */
export function ResourceCard({ icon, name, subtitle, onOpen, actions, footer, children }: {
  icon: ReactNode
  name: string
  subtitle: string
  onOpen: () => void
  actions: CardAction[]
  footer?: ReactNode
  children: ReactNode
}) {
  return (
    <article className="card-hover group relative flex min-w-0 flex-col overflow-hidden rounded-xl border border-border/70 bg-card/60">
      <div className="flex items-center gap-3 p-4 pb-2">
        <span className="flex size-9 shrink-0 items-center justify-center text-muted-foreground">{icon}</span>
        <div className="min-w-0 flex-1">
          <h2 className="text-sm font-medium">
            {/* The name's hit area stretches over the whole card. */}
            <button type="button" onClick={onOpen} title={name} className="block max-w-full truncate text-left after:absolute after:inset-0 after:rounded-xl">{name}</button>
          </h2>
          <p className="truncate text-xs text-muted-foreground" title={subtitle}>{subtitle}</p>
        </div>
        <CardMenu label={name} actions={actions} />
      </div>
      <div className="min-w-0 flex-1 truncate px-4 pb-3 text-xs text-muted-foreground">{children}</div>
      {footer && <div className="flex min-w-0 items-center justify-between gap-2 border-t border-border/60 bg-muted/20 px-4 py-2 text-[11px] whitespace-nowrap text-muted-foreground transition-colors duration-150 group-hover:bg-muted/40">{footer}</div>}
    </article>
  )
}
