import { Activity, Hash, Inbox, Network, Search, Type, User, Users } from 'lucide-react'
import { useState } from 'react'
import { Table } from '@/components/DataTable'
import { EmptyState, PageHeader, Refresh, SearchBox, Select, Toolbar } from '@/components/Page'
import { Button } from '@/components/ui/button'
import { DotLabel } from '@/components/ui/dot-label'
import type { Client } from '@/lib/api'
import type { BrokerState } from '@/lib/useBroker'

export const ClientStatus = ({ client }: { client: Client }) => (
  <DotLabel tone={client.connected ? 'success' : 'warning'}>{client.connected ? 'Connected' : 'Disconnected'}</DotLabel>
)

/** Phones have no room for a status column, so it sits under the ID there. */
export const ClientName = ({ client }: { client: Client }) => (
  <>
    <span className="block truncate" title={client.client_id}>{client.client_id}</span>
    <span className="block text-[11px] font-normal text-muted-foreground sm:hidden">
      <ClientStatus client={client} />
    </span>
  </>
)

export function Clients({ broker: { stats, refresh }, onClient }: { broker: BrokerState; onClient: (client: Client) => void }) {
  const [query, setQuery] = useState('')
  const [user, setUser] = useState<'all' | 'named' | 'anonymous'>('all')
  const [status, setStatus] = useState<'all' | 'connected' | 'disconnected'>('all')
  const all = stats?.clients ?? []
  const q = query.trim().toLowerCase()
  const shown = all.filter((c) => (user === 'all' || !!c.username === (user === 'named')) && (status === 'all' || c.connected === (status === 'connected')) && `${c.client_id} ${c.username} ${c.peer ?? ''}`.toLowerCase().includes(q))
  const clear = () => {
    setQuery('')
    setUser('all')
    setStatus('all')
  }
  return (
    <>
      <PageHeader title="Clients" description="Connected clients and stored sessions on this broker." action={<Refresh onClick={refresh} />} />
      <Toolbar onClear={q || user !== 'all' || status !== 'all' ? clear : undefined}>
        <SearchBox value={query} onChange={setQuery} placeholder="Search clients by ID, username, or IP..." />
        <Select
          label="Status"
          value={status}
          onChange={setStatus}
          options={[
            { value: 'all', label: 'All statuses' },
            { value: 'connected', label: 'Connected' },
            { value: 'disconnected', label: 'Disconnected' },
          ]}
        />
        <Select
          label="Username"
          value={user}
          onChange={setUser}
          options={[
            { value: 'all', label: 'All users' },
            { value: 'named', label: 'With username' },
            { value: 'anonymous', label: 'Anonymous' },
          ]}
        />
      </Toolbar>
      {shown.length ? (
        <Table
          chevron
          itemLabel="clients"
          resetKey={`${q}|${user}|${status}`}
          columns={[
            { label: 'Client ID', icon: Type },
            { label: 'Username', icon: User, className: 'max-md:hidden' },
            { label: 'Status', icon: Activity, className: 'w-36 max-sm:hidden' },
            { label: 'Protocol', icon: Network, className: 'w-28 max-xl:hidden' },
            { label: 'Queued', icon: Inbox, className: 'w-24 max-lg:hidden', right: true },
            { label: 'Subs', icon: Hash, className: 'w-20 max-sm:hidden', right: true },
          ]}
          rows={shown.map((c) => ({ key: c.client_id, onClick: () => onClient(c), cells: [<ClientName client={c} />, c.username || '–', <ClientStatus client={c} />, `MQTT ${c.version}`, c.queued, c.subscriptions.length] }))}
        />
      ) : all.length ? (
        <EmptyState icon={Search} title="No matching clients" text="Try adjusting your search or filters." action={<Button onClick={clear}>Clear filters</Button>} />
      ) : (
        <EmptyState icon={Users} title={stats ? 'No clients connected' : 'No data yet'} text={stats ? 'Clients appear here as soon as they connect to the broker.' : 'Sign in and wait for the broker to answer.'} />
      )}
    </>
  )
}

export function Topics({ broker: { stats, refresh } }: { broker: BrokerState }) {
  const [query, setQuery] = useState('')
  const [type, setType] = useState<'all' | 'wildcard' | 'exact'>('all')
  const all = stats?.topics ?? []
  const wildcard = (filter: string) => /[+#]/.test(filter)
  const q = query.trim().toLowerCase()
  const shown = all.filter((t) => (type === 'all' || wildcard(t.filter) === (type === 'wildcard')) && t.filter.toLowerCase().includes(q))
  const clear = () => {
    setQuery('')
    setType('all')
  }
  return (
    <>
      <PageHeader title="Topics" description="Topic filters that clients are subscribed to." action={<Refresh onClick={refresh} />} />
      <Toolbar onClear={q || type !== 'all' ? clear : undefined}>
        <SearchBox value={query} onChange={setQuery} placeholder="Search topic filters..." />
        <Select
          label="Filter type"
          value={type}
          onChange={setType}
          options={[
            { value: 'all', label: 'All types' },
            { value: 'wildcard', label: 'Wildcard' },
            { value: 'exact', label: 'Exact' },
          ]}
        />
      </Toolbar>
      {shown.length ? (
        <Table
          itemLabel="topic filters"
          resetKey={`${q}|${type}`}
          columns={[
            { label: 'Topic filter', icon: Hash },
            { label: 'Type', icon: Type, className: 'w-36 max-sm:hidden' },
            { label: 'Subscribers', icon: Users, className: 'w-40 max-sm:w-32', right: true },
          ]}
          rows={shown.map((t) => ({ key: t.filter, cells: [<code className="text-xs">{t.filter}</code>, wildcard(t.filter) ? 'Wildcard' : 'Exact', t.subscribers] }))}
        />
      ) : all.length ? (
        <EmptyState icon={Search} title="No matching topics" text="Try adjusting your search or filters." action={<Button onClick={clear}>Clear filters</Button>} />
      ) : (
        <EmptyState icon={Hash} title={stats ? 'No subscriptions' : 'No data yet'} text={stats ? 'Topic filters appear here when a client subscribes.' : 'Sign in and wait for the broker to answer.'} />
      )}
    </>
  )
}
