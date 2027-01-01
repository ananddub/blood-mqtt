import { useCallback, useLayoutEffect, useRef, useState, type PointerEvent } from 'react'
import type { Sample } from '@/lib/useBroker'
import { fmt } from '@/lib/utils'
import { Card } from './ui/card'

const SLOTS = 60
const H = 124, TOP = 10, AXIS = 18, GUTTER = 34
const compact = new Intl.NumberFormat('en-US', { notation: 'compact', maximumFractionDigits: 1 })
const clock = (at: number) => new Date(at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })

/** The next round number above the peak, so gridlines read cleanly. */
function ceiling(peak: number) {
  const step = 10 ** Math.floor(Math.log10(Math.max(peak, 4)))
  return [1, 2, 4, 6, 8, 10].map((m) => m * step).find((v) => v >= Math.max(peak, 4))!
}

type Metric = {
  title: string
  key: 'in' | 'out' | 'connections'
  color: string
  form: 'columns' | 'level'
  unit: string
  note: string
}

function Plot({ metric, samples, at, onRead }: { metric: Metric; samples: Sample[]; at?: number; onRead: (at?: number) => void }) {
  const [width, setWidth] = useState(0)
  const observer = useRef<ResizeObserver>(undefined)
  const measure = useCallback((el: HTMLDivElement | null) => {
    observer.current?.disconnect()
    if (!el) return
    observer.current = new ResizeObserver(([entry]) => setWidth(entry.contentRect.width))
    observer.current.observe(el)
  }, [])

  const right = Math.max(0, width - GUTTER)
  const base = H - AXIS
  const slot = right / SLOTS
  // The newest sample is always the rightmost slot.
  const offset = SLOTS - samples.length
  const max = ceiling(Math.max(0, ...samples.map((s) => s[metric.key])))
  const x = (i: number) => (offset + i + 0.5) * slot
  const y = (v: number) => base - (v / max) * (base - TOP)
  const read = samples.findIndex((s) => s.at === at)
  const line = samples.map((s, i) => `${x(i)},${y(s[metric.key])}`).join(' ')

  // A new sample glides the marks one slot left instead of jumping.
  const marks = useRef<SVGGElement>(null)
  const newest = samples.at(-1)?.at
  useLayoutEffect(() => {
    if (matchMedia('(prefers-reduced-motion: reduce)').matches) return
    marks.current?.animate([{ transform: `translateX(${slot}px)` }, { transform: 'none' }], { duration: 700, easing: 'cubic-bezier(0.32, 0.72, 0, 1)' })
  }, [newest])

  const pointer = (e: PointerEvent<SVGSVGElement>) => {
    const i = Math.floor((e.clientX - e.currentTarget.getBoundingClientRect().left) / slot) - offset
    onRead(samples[Math.max(0, Math.min(samples.length - 1, i))]?.at)
  }

  return (
    // Clipped while measuring, so the drawing never holds the card open.
    <div ref={measure} className="relative h-[124px] w-full min-w-0 overflow-hidden">
      {width > 0 && (
        <svg
          width={width}
          height={H}
          role="img"
          tabIndex={0}
          aria-label={`${metric.title} over time. Use the arrow keys to read each sample.`}
          className="block rounded-md text-[10px]"
          style={{ color: metric.color }}
          onPointerMove={pointer}
          onPointerLeave={() => onRead(undefined)}
          onBlur={() => onRead(undefined)}
          onKeyDown={(e) => {
            const step = e.key === 'ArrowLeft' ? -1 : e.key === 'ArrowRight' ? 1 : 0
            if (!step) return
            e.preventDefault()
            onRead(samples[Math.max(0, Math.min(samples.length - 1, (read < 0 ? samples.length : read) + step))]?.at)
          }}
        >
          {[1, 0.5, 0].map((f) => (
            <g key={f}>
              <line x1="0" x2={right} y1={y(max * f)} y2={y(max * f)} stroke={f ? 'var(--color-border)' : 'var(--color-input)'} shapeRendering="crispEdges" />
              <text x={width} y={y(max * f) + 3.5} textAnchor="end" className="fill-muted-foreground">{compact.format(max * f)}</text>
            </g>
          ))}
          {read >= 0 && <rect x={x(read) - slot / 2} y={TOP} width={slot} height={base - TOP} fill="var(--color-muted)" />}
          <g ref={marks}>
          {metric.form === 'columns' ? (
            samples.map((s, i) => {
              const v = s[metric.key]
              if (!v) return null
              const w = Math.max(1, slot - 2)
              const h = Math.max(1.5, base - y(v))
              const r = Math.min(2.5, w / 2, h)
              return <path key={s.at} className="chart-column" fill="currentColor" d={`M${x(i) - w / 2} ${base}v${r - h}q0 ${-r} ${r} ${-r}h${w - 2 * r}q${r} 0 ${r} ${r}v${h - r}z`} />
            })
          ) : samples.length > 1 ? (
            <>
              <polygon fill="currentColor" opacity="0.14" points={`${x(0)},${base} ${line} ${x(samples.length - 1)},${base}`} />
              <polyline fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinejoin="round" points={line} />
            </>
          ) : null}
          </g>
          {samples.length > 1 && (
            <>
              <text x="0" y={H - 4} className="fill-muted-foreground">{clock(samples[0].at - (offset * (samples.at(-1)!.at - samples[0].at)) / (samples.length - 1))}</text>
              <text x={right} y={H - 4} textAnchor="end" className="fill-muted-foreground">{clock(samples.at(-1)!.at)}</text>
            </>
          )}
        </svg>
      )}
      {samples.length < 2 && <p className="absolute inset-0 grid place-items-center pb-4 text-xs text-muted-foreground">Collecting samples…</p>}
    </div>
  )
}

/** Three cards that share one reading, so hovering any chart reads all of them at that moment. */
export function Metrics({ history, totals }: { history: Sample[]; totals: { in?: number; out?: number; sessions?: number } }) {
  const [at, setAt] = useState<number>()
  const samples = history.slice(-SLOTS)
  const slot = samples.find((s) => s.at === at) ?? samples.at(-1)
  const metrics: Metric[] = [
    { title: 'Messages in', key: 'in', color: 'var(--color-series-in)', form: 'columns', unit: 'msg/s', note: `${fmt(totals.in)} total` },
    { title: 'Messages out', key: 'out', color: 'var(--color-series-out)', form: 'columns', unit: 'msg/s', note: `${fmt(totals.out)} total` },
    { title: 'Connections', key: 'connections', color: 'var(--color-series-clients)', form: 'level', unit: '', note: `sessions: ${fmt(totals.sessions)}` },
  ]
  return (
    <div className="grid gap-4 lg:grid-cols-3">
      {metrics.map((m) => {
        const v = slot?.[m.key]
        return (
          <Card key={m.key} className="card-hover flex flex-col gap-1.5 p-3.5 sm:p-4">
            <header className="flex items-start justify-between gap-3">
              <div className="min-w-0">
                <h3 className="text-[13px]/5 font-medium">{m.title}</h3>
                <p className="truncate text-[26px]/8 font-semibold tracking-[-0.02em]">
                  {v === undefined ? '–' : v >= 1000 ? compact.format(v) : Number(v.toFixed(1))}
                  {m.unit && <span className="ml-1 text-base font-medium tracking-normal text-muted-foreground">{m.unit}</span>}
                </p>
              </div>
              <p className="shrink-0 text-right text-xs/5 text-muted-foreground">
                {at && slot ? clock(slot.at) : m.note}
              </p>
            </header>
            <Plot metric={m} samples={samples} at={at} onRead={setAt} />
          </Card>
        )
      })}
    </div>
  )
}
