import { Activity, ClipboardList, Clock, FileText, Send, User } from 'lucide-react'
import { useState } from 'react'
import { Table } from '@/components/DataTable'
import { PageHeader, SearchBox, Toolbar } from '@/components/Page'
import { Empty, Failure, clock } from '@/components/Resource'
import { DotLabel } from '@/components/ui/dot-label'
import { api } from '@/lib/api'
import type { BrokerState } from '@/lib/useBroker'
import { useResource } from '@/lib/useResource'

export function Audit({ broker: { token } }: { broker: BrokerState }) {
  const { data, error } = useResource(api.audit, token, 5000)
  const [query, setQuery] = useState('')
  const q = query.trim().toLowerCase()
  const rows = (data ?? [])
    .map((e) => ({ ...e, about: Object.entries(e.detail ?? {}).map(([k, v]) => `${k}=${v}`).join(' ') }))
    .filter((e) => `${e.actor} ${e.role} ${e.method} ${e.path} ${e.status} ${e.about}`.toLowerCase().includes(q))
  return (
    <>
      <PageHeader title="Audit Log" description="Every change made through the API, and every one refused. Secrets are never recorded." />
      <Toolbar onClear={q ? () => setQuery('') : undefined}>
        <SearchBox value={query} onChange={setQuery} placeholder="Search actors, paths or details..." />
      </Toolbar>
      <Failure text={error} />
      {rows.length ? (
        <Table
          key={q}
          itemLabel="entries"
          columns={[
            { label: 'Time', icon: Clock, className: 'w-48 max-sm:hidden' },
            { label: 'Actor', icon: User, className: 'w-36' },
            { label: 'Request', icon: Send },
            { label: 'Details', icon: FileText, className: 'w-[28%] max-lg:hidden' },
            { label: 'Result', icon: Activity, className: 'w-24' },
          ]}
          rows={rows.map((e, i) => ({
            key: `${e.time}-${i}`,
            cells: [
              clock(e.time),
              <span className="block truncate" title={`${e.actor} · ${e.role} · ${e.remote}`}>{e.actor} <span className="text-muted-foreground">{e.role}</span></span>,
              <code className="block truncate text-xs" title={`${e.method} ${e.path}`}>{e.method} {e.path}</code>,
              <span className="block truncate text-muted-foreground" title={e.about}>{e.about || '–'}</span>,
              <DotLabel tone={e.status < 300 ? 'success' : 'danger'}>{String(e.status)}</DotLabel>,
            ],
          }))}
        />
      ) : (
        <Empty loaded={!!data} icon={ClipboardList} title={q ? 'No matching entries' : 'Nothing recorded yet'} text={q ? 'Try another search.' : 'Changes to connectors, rules, access and settings appear here.'} />
      )}
    </>
  )
}
