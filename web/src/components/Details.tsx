import type { ReactNode } from 'react'

export function Details({ rows }: { rows: [string, ReactNode][] }) {
  return (
    <dl className="divide-y divide-border rounded-lg border border-border text-[13px]">
      {rows.map(([label, value]) => (
        <div key={label} className="grid min-h-10 grid-cols-[7.5rem_minmax(0,1fr)] items-center gap-3 px-3 py-2">
          <dt className="text-muted-foreground">{label}</dt>
          <dd className="[overflow-wrap:anywhere]">{value}</dd>
        </div>
      ))}
    </dl>
  )
}
