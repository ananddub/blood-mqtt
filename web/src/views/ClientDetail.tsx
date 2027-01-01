import { Activity, FileText, Gauge, Hash, Layers, Ruler, UserX } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { api } from '@/lib/api'
import { Table } from '@/components/DataTable'
import { EmptyState, PageHeader, Pills, Refresh } from '@/components/Page'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { DotLabel } from '@/components/ui/dot-label'
import type { BrokerState } from '@/lib/useBroker'
import { useClientDetail } from '@/lib/useClientDetail'
import { cn, fmt } from '@/lib/utils'

const Fact = ({ label, value, className }: { label: string; value: ReactNode; className?: string }) => (
  <div className={cn('min-w-0', className)}>
    <dt className="text-xs text-muted-foreground">{label}</dt>
    <dd className="mt-1 text-[13px] font-medium tabular-nums [overflow-wrap:anywhere]">{value}</dd>
  </div>
)

const back = () => {
  location.hash = 'clients'
}

export function ClientDetail({ id, broker: { token, stats } }: { id: string; broker: BrokerState }) {
  const { client: detail, missing, error, refresh } = useClientDetail(id, token)
  const [tab, setTab] = useState<'subscriptions' | 'messages'>('subscriptions')
  const [failure, setFailure] = useState('')
  const kick = async () => {
    setFailure('')
    try {
      await api.kick(id)
      await refresh()
    } catch (e) {
      setFailure(e instanceof Error ? e.message : String(e))
    }
  }
  // Until the first answer, show what the client list already knows.
  const client = detail ?? (missing ? undefined : stats?.clients.find((c) => c.client_id === id))
  const messages = detail?.messages

  if (!client) {
    return (
      <EmptyState
        icon={UserX}
        title={!token ? 'Sign in to see this client' : missing ? 'Unknown client' : error ? 'Could not load this client' : 'Loading…'}
        text={missing ? `The broker has no client with the ID “${id}”.` : error ?? 'Client details come from the broker.'}
        action={<Button onClick={back}>Back to Clients</Button>}
      />
    )
  }

  const off = <span className="text-muted-foreground">–</span>
  return (
    <>
      <PageHeader
        title={id}
        description={
          <Badge tone={error ? 'neutral' : client.connected ? 'good' : 'warning'}>
            {error ? 'Unknown' : client.connected ? 'Connected' : 'Disconnected'}
          </Badge>
        }
        action={
          <>
            <Button variant="destructive" className="h-9 px-3.5 text-xs" disabled={!client.connected} onClick={kick}>Kick</Button>
            <Refresh onClick={refresh} />
          </>
        }
      />
      {failure && <p role="alert" className="text-xs text-danger">{failure}</p>}
      {error && <p role="alert" className="text-xs text-danger">Showing the last known details: {error}</p>}

      <Card className="shrink-0">
        <dl aria-label="Connection and session" className="grid grid-cols-2 gap-x-6 gap-y-4 px-5 py-4 md:grid-cols-4">
          <Fact label="Username" value={client.username || off} />
          <Fact className="max-sm:col-span-2" label="Peer IP" value={client.peer ?? off} />
          <Fact label="Protocol version" value={`MQTT ${client.version}`} />
          <Fact label="Keep alive" value={client.keep_alive === null ? off : client.keep_alive === 0 ? 'Off' : `${client.keep_alive} s`} />
          <Fact label="Clean session" value={client.clean_session === null ? off : client.clean_session ? 'Yes' : 'No'} />
          <Fact label="Queued" value={fmt(client.queued)} />
          <Fact label="Inflight" value={fmt(client.inflight)} />
        </dl>
      </Card>

      <section className="flex min-h-0 flex-1 flex-col gap-2">
        <div className="flex shrink-0">
          <Pills
            label="Client data"
            value={tab}
            onChange={setTab}
            options={[
              { value: 'subscriptions', label: `Subscriptions (${client.subscriptions.length})` },
              { value: 'messages', label: messages ? `Messages (${messages.length})` : 'Messages' },
            ]}
          />
        </div>
        {tab === 'subscriptions' ? (
          <Table
            key="subscriptions"
            itemLabel="subscriptions"
            columns={[{ label: 'Topic filter', icon: Hash }, { label: 'QoS', icon: Gauge, className: 'w-28' }]}
            rows={client.subscriptions.map((s) => ({ key: s.filter, cells: [<code className="text-xs" title={s.filter}>{s.filter}</code>, `QoS ${s.qos}`] }))}
            empty="No subscriptions."
          />
        ) : (
          <Table
            key="messages"
            itemLabel="messages"
            columns={[
              { label: 'Packet ID', icon: Layers, className: 'w-28 max-lg:hidden' },
              { label: 'Topic', icon: Hash },
              { label: 'QoS', icon: Gauge, className: 'w-24 max-sm:hidden' },
              { label: 'State', icon: Activity, className: 'w-28' },
              { label: 'Length', icon: Ruler, className: 'w-24 max-xl:hidden', right: true },
              { label: 'Payload preview', icon: FileText, className: 'w-[36%] max-md:hidden' },
            ]}
            rows={(messages ?? []).map((m, i) => ({
              key: `${m.state}-${m.packet_id}-${i}`,
              cells: [
                // A message still waiting has no packet id yet.
                m.packet_id || off,
                <>
                  <code className="block truncate text-xs" title={m.topic}>{m.topic}</code>
                  <span className="block truncate text-[11px] text-muted-foreground md:hidden">{m.payload_preview || '–'}</span>
                </>,
                `QoS ${m.qos}`,
                <DotLabel tone={m.state === 'inflight' ? 'warning' : 'muted'}>{m.state === 'inflight' ? 'Inflight' : m.state === 'queued' ? 'Queued' : m.state}</DotLabel>,
                `${fmt(m.payload_len)} B`,
                m.payload_preview ? <code className="text-xs text-muted-foreground" title={m.payload_preview}>{m.payload_preview}</code> : off,
              ],
            }))}
            empty={!detail ? 'Loading…' : messages ? 'Nothing queued or in flight.' : 'This broker does not report message details yet.'}
          />
        )}
      </section>
    </>
  )
}
