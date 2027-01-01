import { useState, type ReactNode } from 'react'
import { Pills, SearchBox, Select, Toolbar } from '@/components/Page'
import type { Bridge, Kind } from './api'
import { KINDS as KIND, sources } from './kinds'

type Status = 'all' | 'active' | 'disabled'
const KINDS: { value: Kind | 'all'; label: string }[] = [
  { value: 'all', label: 'All kinds' },
  ...Object.entries(KIND).map(([value, { label }]) => ({ value: value as Kind, label })),
]

/** The search, status and kind toolbar shared by the Bridges and Flow Diagram pages. */
export function useBridgeFilter(bridges: Bridge[] | undefined, extra?: ReactNode) {
  const [query, setQuery] = useState('')
  const [status, setStatus] = useState<Status>('all')
  const [kind, setKind] = useState<Kind | 'all'>('all')
  const all = bridges ?? []
  const q = query.trim().toLowerCase()
  const shown = all.filter(
    (b) =>
      (status === 'all' || b.active === (status === 'active')) &&
      (kind === 'all' || b.kind === kind) &&
      `${b.name} ${sources(b).join(' ')} ${b.target} ${b.endpoint}`.toLowerCase().includes(q),
  )
  const clear = () => {
    setQuery('')
    setStatus('all')
    setKind('all')
  }
  const toolbar = (
    <Toolbar onClear={q || status !== 'all' || kind !== 'all' ? clear : undefined}>
      <SearchBox value={query} onChange={setQuery} placeholder="Search connectors, topics, or endpoints..." />
      <Pills
        label="Status"
        value={status}
        onChange={setStatus}
        options={[
          { value: 'all', label: 'All', count: all.length },
          { value: 'active', label: 'Active', count: all.filter((b) => b.active).length },
          { value: 'disabled', label: 'Disabled', count: all.filter((b) => !b.active).length },
        ]}
      />
      <Select label="Kind" value={kind} onChange={setKind} options={KINDS} />
      {extra}
    </Toolbar>
  )
  return { shown, toolbar, clear, key: `${q}|${status}|${kind}` }
}
