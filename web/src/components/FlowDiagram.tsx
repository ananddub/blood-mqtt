import { ArrowDown, Hash, Waypoints } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import type { Bridge, Stats } from '@/lib/api'
import { KINDS, sources } from '@/lib/kinds'
import { BrandIcon } from './BrandIcon'
import { cn, fmt } from '@/lib/utils'
import { DotLabel } from './ui/dot-label'

// Minimum vertical space per node slot when many topics or bridges stack side by side.
const SLOT = 96
const ROUTER_MIN = 360

type Link = { key: string; from: number; to: number; active: boolean; lit: boolean }

/**
 * Curves across one gutter in normalized 0..100 coordinates.
 * Because Bezier control points scale linearly with Y, preserveAspectRatio="none"
 * keeps every curve locked to its port center at any container height.
 */
function Links({ links, stale }: { links: Link[]; stale: boolean }) {
  return (
    <svg aria-hidden className="hidden h-full w-full @2xl:block" viewBox="0 0 100 100" preserveAspectRatio="none">
      {links.map(({ key, from, to, active, lit }) => {
        const d = `M0,${from} C50,${from} 50,${to} 100,${to}`
        const stroke = active ? 'var(--color-primary)' : 'var(--color-input)'
        return (
          <g key={key} fill="none" stroke={stroke} strokeWidth={lit ? 2.5 : 1.5}>
            <path d={d} vectorEffect="non-scaling-stroke" opacity={lit ? 0.6 : 0.35} />
            <path d={d} vectorEffect="non-scaling-stroke" className={active && !stale ? 'flow-line' : undefined} />
          </g>
        )
      })}
    </svg>
  )
}

const Port = ({ side, active }: { side: 'left' | 'right'; active: boolean }) => (
  <span
    aria-hidden
    className={cn(
      'absolute top-1/2 hidden size-2 -translate-y-1/2 rounded-full ring-2 ring-card @2xl:block',
      side === 'left' ? '-left-1' : '-right-1',
      active ? 'bg-primary' : 'bg-input',
    )}
  />
)

const Column = ({ title, children }: { title: string; children: ReactNode }) => (
  <div className="flex min-h-0 min-w-0 flex-col">
    <h3 className="mb-3 shrink-0 truncate text-xs font-medium text-muted-foreground">{title}</h3>
    <div className="flex flex-col gap-3 @2xl:min-h-(--min-h) @2xl:flex-1 @2xl:gap-0">{children}</div>
  </div>
)

const Slot = ({ children }: { children: ReactNode }) => (
  <div className="flex min-h-0 items-center @2xl:flex-1">{children}</div>
)
const NODE = 'card-hover relative h-[76px] w-full min-w-0 rounded-lg border bg-background text-left'

export function FlowDiagram({
  bridges,
  stats,
  stale,
  selected,
  onSelect,
}: {
  bridges: Bridge[]
  stats: Stats
  stale: boolean
  selected?: string
  onSelect: (name: string) => void
}) {
  const [hover, setHover] = useState<{ topic?: string; name?: string }>({})
  const topics = [...new Set(bridges.flatMap(sources))]
  const minHeight = Math.max(ROUTER_MIN, Math.max(topics.length, bridges.length) * SLOT)
  const centerPct = (i: number, count: number) => ((i + 0.5) / count) * 100
  const lit = (b: Bridge) => hover.name === b.name || (hover.topic !== undefined && sources(b).includes(hover.topic)) || selected === b.name
  const topicActive = (t: string) => bridges.some((b) => b.active && sources(b).includes(t))
  const anyActive = bridges.some((b) => b.active)
  const hoverProps = (value: { topic?: string; name?: string }) => ({
    onPointerEnter: () => setHover(value),
    onPointerLeave: () => setHover({}),
    onFocus: () => setHover(value),
    onBlur: () => setHover({}),
  })
  const down = <ArrowDown aria-hidden className="mx-auto size-4 text-muted-foreground @2xl:hidden" />
  const counters: [string, number, string][] = [
    ['Matched', stats.matched, ''],
    ['Forwarded', stats.forwarded, 'text-primary'],
    ['Failed', stats.failed, stats.failed ? 'text-danger' : ''],
    ['Dropped', stats.events_dropped, stats.events_dropped ? 'text-warning' : ''],
  ]

  return (
    <div
      className="@container flex min-h-0 flex-1 flex-col bg-[radial-gradient(rgb(255_255_255/0.045)_1px,transparent_1px)] [background-size:20px_20px] p-5 sm:p-6"
      style={{ '--min-h': `${minHeight}px` } as React.CSSProperties}
    >
      <div className="grid flex-1 gap-3 @2xl:grid-cols-[minmax(0,1fr)_minmax(2rem,0.45fr)_minmax(0,1fr)_minmax(2rem,0.45fr)_minmax(0,1.15fr)] @2xl:gap-0">
        <Column title="MQTT topics">
          {!topics.length && (
            <Slot>
              <a href="#rules" className={cn(NODE, 'flex items-center px-3 text-xs text-muted-foreground')}>No topics yet. Add a connector to a rule.</a>
            </Slot>
          )}
          {topics.map((t) => (
            <Slot key={t}>
              <div
                {...hoverProps({ topic: t })}
                className={cn(NODE, 'flex items-center gap-3 px-3', hover.topic === t ? 'border-primary' : 'border-border')}
              >
                <Hash className="size-4 shrink-0 text-primary" />
                <span className="min-w-0">
                  <code className="block truncate text-[13px] font-medium" title={t}>
                    {t}
                  </code>
                  <span className="block truncate text-xs text-muted-foreground">
                    {bridges.filter((b) => sources(b).includes(t)).length} connector(s)
                  </span>
                </span>
                <Port side="right" active={topicActive(t)} />
              </div>
            </Slot>
          ))}
        </Column>

        <div className="flex min-h-0 flex-col @2xl:pt-[28px]">
          <div className="hidden min-h-(--min-h) flex-1 @2xl:block">
            <Links
              stale={stale}
              links={topics.map((t, i) => ({
                key: t,
                from: centerPct(i, topics.length),
                to: 50,
                active: topicActive(t),
                lit: bridges.some((b) => sources(b).includes(t) && lit(b)),
              }))}
            />
          </div>
          {down}
        </div>

        <Column title="Router">
          <Slot>
            <div className="relative w-full min-w-0 rounded-lg border border-primary/40 bg-background p-4">
              <Port side="left" active={anyActive} />
              <Port side="right" active={anyActive} />
              <div className="flex items-center gap-2 text-[13px] font-medium">
                <Waypoints className="size-4 shrink-0 text-primary" />
                <span className="truncate">Topic router</span>
              </div>
              <dl className="mt-3 space-y-1.5 text-xs">
                {counters.map(([label, value, tone]) => (
                  <div key={label} className="flex justify-between gap-2">
                    <dt className="truncate text-muted-foreground">{label}</dt>
                    <dd className={cn('tabular-nums', tone)}>{fmt(value)}</dd>
                  </div>
                ))}
              </dl>
              <p className="mt-3 truncate text-[11px] text-muted-foreground" title="Totals across all connectors">
                All connectors
              </p>
            </div>
          </Slot>
        </Column>

        <div className="flex min-h-0 flex-col @2xl:pt-[28px]">
          <div className="hidden min-h-(--min-h) flex-1 @2xl:block">
            <Links
              stale={stale}
              links={bridges.flatMap((b, i) => (sources(b).length
                ? [{ key: `${i}`, from: 50, to: centerPct(i, bridges.length), active: b.active, lit: lit(b) }]
                : []))}
            />
          </div>
          {down}
        </div>

        <Column title="Sink connectors">
          {bridges.map((b, i) => {
            const label = KINDS[b.kind]?.label ?? b.kind
            const [state, tone] = stale
              ? ['Unknown', 'muted' as const]
              : b.active
                ? ['Active', 'success' as const]
                : ['Disabled', 'warning' as const]
            return (
              <Slot key={i}>
                <button
                  type="button"
                  {...hoverProps({ name: b.name })}
                  onClick={() => onSelect(b.name)}
                  aria-label={`${b.name}, ${label}, ${state}`}
                  className={cn(NODE, 'flex items-center gap-3 px-3', lit(b) ? 'border-primary' : 'border-border')}
                >
                  <Port side="left" active={b.active} />
                  <BrandIcon kind={b.kind} className={cn('size-5', !b.active && 'opacity-50 grayscale')} />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-[13px] font-medium" title={b.name}>
                      {b.name}
                    </span>
                    <span className="block truncate text-xs text-muted-foreground" title={b.endpoint}>
                      {label} · {sources(b).length ? b.endpoint : 'Via Rules'}
                    </span>
                    <span className="flex items-center justify-between gap-2 text-xs text-muted-foreground">
                      <DotLabel tone={tone} className="flex min-w-0">
                        {state}
                      </DotLabel>
                      <span className="shrink-0 tabular-nums" title={b.last_error ?? 'Forwarded / failed'}>
                        <span className="text-primary">{fmt(b.forwarded)}</span> / <span className={b.failed ? 'text-danger' : undefined}>{fmt(b.failed)}</span>
                      </span>
                    </span>
                  </span>
                </button>
              </Slot>
            )
          })}
        </Column>
      </div>
    </div>
  )
}
