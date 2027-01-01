import { Activity, Clock, Gauge, Layers, Send, User } from 'lucide-react'
import { Table } from '@/components/DataTable'
import { PageHeader } from '@/components/Page'
import { Empty, Failure, clock } from '@/components/Resource'
import { DotLabel } from '@/components/ui/dot-label'
import { api } from '@/lib/api'
import type { BrokerState } from '@/lib/useBroker'
import { useResource } from '@/lib/useResource'
import { duration, fmt } from '@/lib/utils'

export function Slow({ broker: { token } }: { broker: BrokerState }) {
  const { data, error } = useResource(api.slow, token, 2000)
  return (
    <>
      <PageHeader title="Slow Subscribers" description="QoS 1 and 2 clients whose messages back up. The broker does not count dropped QoS 0 messages per client." />
      <Failure text={error} />
      {data?.length ? (
        <Table
          itemLabel="clients"
          columns={[
            { label: 'Client', icon: User },
            { label: 'Queued', icon: Layers, className: 'w-24' },
            { label: 'In flight', icon: Send, className: 'w-24 max-lg:hidden' },
            { label: 'Peak', icon: Gauge, className: 'w-24 max-lg:hidden' },
            { label: 'Backlog', icon: Clock, className: 'w-28 max-lg:hidden' },
            { label: 'Since', icon: Clock, className: 'w-48 max-lg:hidden' },
            { label: 'Status', icon: Activity, className: 'w-32' },
          ]}
          rows={data.map((c) => ({
            key: c.client_id,
            onClick: () => { location.hash = `clients/${encodeURIComponent(c.client_id)}` },
            cells: [
              <span className="block truncate font-medium" title={c.client_id}>{c.client_id}</span>,
              fmt(c.queued),
              fmt(c.inflight),
              fmt(c.peak_queued),
              duration(Math.round(c.backlog_seconds)),
              clock(c.since),
              <DotLabel tone={c.active ? 'danger' : 'muted'}>{c.active ? 'Backing up' : 'Recovered'}</DotLabel>,
            ],
          }))}
        />
      ) : (
        <Empty loaded={!!data} icon={Gauge} title="Nobody is slow" text="Clients appear here when their queue stays full for a few seconds." />
      )}
    </>
  )
}
