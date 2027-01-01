import { Activity, Hash, Type, Users } from 'lucide-react'
import { type ReactNode } from 'react'
import { Table } from '@/components/DataTable'
import { Metrics } from '@/components/Metrics'
import { NewBridge, PageHeader } from '@/components/Page'
import { Card, Heading, LINK } from '@/components/ui/card'
import { DotLabel } from '@/components/ui/dot-label'
import type { Client } from '@/lib/api'
import type { BrokerState } from '@/lib/useBroker'
import { KINDS, sourceLabel } from '@/lib/kinds'
import { BrandIcon } from '@/components/BrandIcon'
import { cn, fmt } from '@/lib/utils'
import { ClientName, ClientStatus } from './Lists'

const LISTED = 6

function Figure({ href, label, value, total, note }: { href: string; label: string; value: ReactNode; total?: ReactNode; note: string }) {
  return (
    <a href={href} className="group min-w-0 rounded-md">
      <span className="block truncate text-xs text-muted-foreground group-hover:text-foreground">{label}</span>
      <span className="mt-0.5 block truncate text-2xl/8 font-semibold tracking-[-0.03em]">
        {value}
        {total !== undefined && <span className="font-normal text-muted-foreground/60">/{total}</span>}
      </span>
      <span className="block truncate text-[11px] text-muted-foreground">{note}</span>
    </a>
  )
}

export function Overview({ broker: { token, health, stats, bridges, history, error }, onClient, onAdd }: { broker: BrokerState; onClient: (client: Client) => void; onAdd: () => void }) {
  const clients = stats?.clients ?? []
  const topics = stats?.topics ?? []
  const sinks = bridges ?? []
  const none = (empty: string) => (stats ? empty : 'No data yet.')
  const problems = [
    !!stats?.failed && { href: '#integration', text: `${fmt(stats.failed)} forwards failed` },
    !!stats?.events_dropped && { href: '#integration', text: `${fmt(stats.events_dropped)} events dropped` },
  ].filter((p) => !!p)
  const [headline, beacon] = !health
    ? ['Broker is unreachable', 'bg-danger']
    : !token
      ? ['Sign in to see your broker', 'bg-muted-foreground']
      : error || !stats
        ? [error ? 'Data is out of date' : 'Connecting…', 'bg-warning']
        : problems.length
          ? [`${problems.length === 1 ? '1 thing needs' : `${problems.length} things need`} attention`, 'bg-warning']
          : ['All systems operational', 'bg-primary']

  const delivery: [string, number | undefined, string][] = [
    ['Forwarded', stats?.forwarded, 'bg-primary'],
    ['Failed', stats?.failed, 'bg-danger'],
    ['Events dropped', stats?.events_dropped, 'bg-warning'],
    ['Unsupported', stats?.unsupported, 'bg-muted-foreground'],
  ]
  const attempts = delivery.reduce((sum, [, v]) => sum + (v ?? 0), 0)

  return (
    <>
      <PageHeader
        title="Overview"
        description={
          <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <span className="flex items-center gap-1.5 text-foreground">
              <span aria-hidden className={cn('size-2 rounded-full', beacon)} />
              {headline}
            </span>
            {problems.map((p) => <a key={p.text} href={p.href} className="rounded-sm text-warning underline-offset-2 hover:underline">{p.text} →</a>)}
          </span>
        }
        action={<NewBridge onClick={onAdd} disabled={!bridges} />}
      />

      <Card className="grid shrink-0 grid-cols-2 gap-x-6 gap-y-3 px-5 py-3.5 sm:grid-cols-4">
        <Figure href="#clients" label="Clients" value={fmt(stats?.connections)} note={`sessions: ${fmt(stats?.sessions)}`} />
        <Figure href="#topics" label="Topics" value={fmt(stats?.topics.length)} note={`${fmt(stats?.retained)} retained`} />
        <Figure href="#bridges" label="Connectors" value={fmt(stats?.active_bridges)} total={fmt(stats?.bridges)} note="active" />
        <Figure href="#integration" label="Matched" value={fmt(stats?.matched)} note={`${fmt(stats?.forwarded)} forwarded`} />
      </Card>

      <section className="flex shrink-0 flex-col gap-2">
        <Heading title="Throughput" note="live, every 2s" />
        <Metrics history={history} totals={{ in: stats?.messages_in, out: stats?.messages_out, sessions: stats?.sessions }} />
      </section>

      <div className="grid gap-4 max-lg:shrink-0 lg:min-h-[220px] lg:flex-1 lg:grid-cols-[minmax(0,1fr)_17rem] 2xl:grid-cols-[minmax(0,1fr)_21rem]">
        <div className="grid min-h-0 min-w-0 gap-4 lg:grid-cols-2">
          <section className="flex min-h-0 min-w-0 flex-col gap-2">
            <Heading title="Clients" note={stats?.clients.length}><a href="#clients" className={LINK}>All clients →</a></Heading>
            <Table
              compact
              chevron
              className="lg:min-h-0 lg:flex-1"
              columns={[
                { label: 'Client ID', icon: Type },
                { label: 'Status', icon: Activity, className: 'w-32 max-sm:hidden' },
              ]}
              rows={clients.slice(0, LISTED).map((c) => ({
                key: c.client_id,
                onClick: () => onClient(c),
                cells: [<ClientName client={c} />, <ClientStatus client={c} />],
              }))}
              empty={none('No clients connected.')}
            />
          </section>
          <section className="flex min-h-0 min-w-0 flex-col gap-2">
            <Heading title="Topics" note={stats?.topics.length}><a href="#topics" className={LINK}>All topics →</a></Heading>
            <Table
              compact
              className="lg:min-h-0 lg:flex-1"
              columns={[{ label: 'Topic filter', icon: Hash }, { label: 'Subscribers', icon: Users, className: 'w-32', right: true }]}
              rows={topics.slice(0, LISTED).map((t) => ({ key: t.filter, cells: [<code className="text-xs">{t.filter}</code>, t.subscribers] }))}
              empty={none('No subscriptions.')}
            />
          </section>
        </div>

        <section className="flex min-h-0 min-w-0 flex-col gap-2">
          <Heading title="Delivery"><a href="#bridges" className={LINK}>All connectors →</a></Heading>
          <Card className="flex min-h-0 flex-1 flex-col">
            <div className="shrink-0 border-b border-border/80 px-4 py-3">
              <p className="text-[11px] text-muted-foreground">
                <span className="mr-1 text-xl font-semibold tracking-[-0.02em] text-foreground">{fmt(stats?.forwarded)}</span>
                forwarded since start
              </p>
              <div aria-hidden className="mt-2.5 flex h-1.5 gap-0.5 overflow-hidden rounded-full bg-muted">
                {delivery.map(([label, v, tone]) => !!v && <span key={label} className={tone} style={{ flexGrow: v / attempts }} />)}
              </div>
              <dl className="mt-2.5 space-y-1 text-xs">
                {delivery.map(([label, v, tone]) => (
                  <div key={label} className="flex items-center justify-between gap-3">
                    <dt className="flex items-center gap-1.5 text-muted-foreground"><span aria-hidden className={cn('size-1.5 rounded-full', tone)} />{label}</dt>
                    <dd>{fmt(v)}</dd>
                  </div>
                ))}
              </dl>
            </div>
            {!sinks.length && <p className="px-4 py-8 text-center text-xs text-muted-foreground">{bridges ? 'No connectors yet.' : 'No data yet.'}</p>}
            <ul className="min-h-0 flex-1 overflow-y-auto py-1">
              {sinks.slice(0, LISTED).map((b) => (
                <li key={b.name} className="flex min-h-13 items-center justify-between gap-3 px-4 transition-colors duration-150 hover:bg-hover">
                  <span className="flex min-w-0 items-center gap-3">
                    <BrandIcon kind={b.kind} className="size-4" />
                    <span className="min-w-0">
                      <span className="block truncate text-[13px]/5 font-medium" title={b.name}>{b.name}</span>
                      <span className="block truncate text-[11px]/4 text-muted-foreground">{KINDS[b.kind]?.label ?? b.kind} · {sourceLabel(b)}</span>
                    </span>
                  </span>
                  <DotLabel className="shrink-0 text-xs text-muted-foreground" tone={error ? 'muted' : b.active ? 'success' : 'warning'}>
                    {error ? 'Unknown' : b.active ? 'Active' : 'Disabled'}
                  </DotLabel>
                </li>
              ))}
            </ul>
          </Card>
        </section>
      </div>
    </>
  )
}
