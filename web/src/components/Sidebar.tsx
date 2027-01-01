import { Activity, ClipboardList, FileJson, Gauge, Hash, LayoutDashboard, Lock, Logs, Network, Plug, Radar, Route, ScrollText, ShieldCheck, Users, Workflow, type LucideIcon } from 'lucide-react'
import { useSlidingPill } from '@/lib/useSlidingPill'
import { cn } from '@/lib/utils'

type Item = { id: string; label: string; icon: LucideIcon }

export const GROUPS: { label: string; items: Item[] }[] = [
  {
    label: 'Monitoring',
    items: [
      { id: 'overview', label: 'Overview', icon: LayoutDashboard },
      { id: 'clients', label: 'Clients', icon: Users },
      { id: 'topics', label: 'Topics', icon: Hash },
      { id: 'tracer', label: 'Log Tracer', icon: Logs },
      { id: 'slow', label: 'Slow Subscribers', icon: Gauge },
    ],
  },
  {
    label: 'Integration',
    items: [
      { id: 'integration', label: 'Flow Diagram', icon: Workflow },
      { id: 'bridges', label: 'Bridges & Connectors', icon: Plug },
      { id: 'rules', label: 'Rules', icon: ScrollText },
      { id: 'schemas', label: 'Schema Registry', icon: FileJson },
      { id: 'routing', label: 'Delayed & Rewrite', icon: Route },
      { id: 'gateways', label: 'Gateways', icon: Network },
    ],
  },
  {
    label: 'System',
    items: [
      { id: 'access', label: 'Access Control', icon: Lock },
      { id: 'audit', label: 'Audit Log', icon: ClipboardList },
      { id: 'telemetry', label: 'Telemetry', icon: Radar },
      { id: 'settings', label: 'Auth & Settings', icon: ShieldCheck },
    ],
  },
]

/** 240px wide; an icon rail on phones. */
export function Sidebar({ current, uptime }: { current: string; uptime: string }) {
  const { root, pill } = useSlidingPill<HTMLDivElement>(current)
  return (
    <aside className="flex w-14 shrink-0 flex-col bg-sidebar md:w-64">
      <div className="flex h-12 shrink-0 items-center gap-2.5 px-3 md:px-4">
        <span className="flex size-7 shrink-0 items-center justify-center rounded-lg bg-primary text-primary-foreground">
          <Activity className="size-4" strokeWidth={2.25} />
        </span>
        <span className="hidden min-w-0 leading-tight md:block">
          <span className="block truncate text-sm font-semibold tracking-tight">Blood MQTT</span>
          <span className="block truncate text-[11px] text-muted-foreground">Platform</span>
        </span>
      </div>
      <nav aria-label="Main" className="min-h-0 flex-1 overflow-y-auto px-2 py-3 md:px-3">
        <div ref={root} className="relative space-y-4">
        <span ref={pill} aria-hidden className="sliding-pill rounded-md bg-sidebar-accent" />
        {GROUPS.map((group) => (
          <div key={group.label}>
            <h2 className="mb-1 hidden px-2.5 text-xs text-muted-foreground/60 md:block">{group.label}</h2>
            <ul className="space-y-0.5">
              {group.items.map(({ id, label, icon: Icon }) => (
                <li key={id}>
                  <a
                    href={`#${id}`}
                    title={label}
                    aria-label={label}
                    aria-current={id === current ? 'page' : undefined}
                    data-active={id === current}
                    className={cn(
                      'relative flex h-[30px] items-center justify-center gap-2.5 rounded-md text-[13px] transition-colors duration-150 md:justify-start md:px-2',
                      id === current
                        ? 'font-medium text-foreground [&_svg]:text-primary'
                        : 'text-muted-foreground hover:text-foreground',
                    )}
                  >
                    <Icon className="size-4 shrink-0" strokeWidth={1.7} />
                    <span className="hidden truncate md:block">{label}</span>
                  </a>
                </li>
              ))}
            </ul>
          </div>
        ))}
        </div>
      </nav>
      <div className="hidden h-12 shrink-0 items-center justify-between px-4 text-xs text-muted-foreground md:flex">
        <span>Uptime</span>
        <span className="text-foreground tabular-nums">{uptime}</span>
      </div>
    </aside>
  )
}
