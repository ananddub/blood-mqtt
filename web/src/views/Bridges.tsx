import { Activity, CircleX, Eye, Globe, Hash, Layers, Plug, Search, Send, Target, Trash2, Type } from 'lucide-react'
import { useState } from 'react'
import { BridgeSheet } from '@/components/BridgeSheet'
import { DeleteBridge } from '@/components/DeleteBridge'
import { Table } from '@/components/DataTable'
import { EmptyState, NewBridge, PageHeader } from '@/components/Page'
import { useStoredView, ViewToggle } from '@/components/ViewToggle'
import { ResourceCard } from '@/components/ResourceCard'
import { Button } from '@/components/ui/button'
import { DotLabel } from '@/components/ui/dot-label'
import { useBridgeFilter } from '@/lib/bridgeFilter'
import { KINDS, sourceLabel, sources } from '@/lib/kinds'
import { BrandIcon } from '@/components/BrandIcon'
import type { Bridge } from '@/lib/api'
import type { BrokerState } from '@/lib/useBroker'
import { fmt } from '@/lib/utils'

function ConnectorCard({ bridge: b, stale, onOpen, onDelete }: { bridge: Bridge; stale: boolean; onOpen: () => void; onDelete: () => void }) {
  return (
    <ResourceCard
      icon={<BrandIcon kind={b.kind} className="size-7" />}
      name={b.name}
      subtitle={KINDS[b.kind]?.label ?? b.kind}
      onOpen={onOpen}
      actions={[
        { label: 'Inspect', icon: Eye, onSelect: onOpen },
        { label: 'Delete', icon: Trash2, onSelect: onDelete, destructive: true },
      ]}
      footer={
        <>
          <DotLabel tone={stale ? 'muted' : b.active ? 'success' : 'warning'}>{stale ? 'Unknown' : b.active ? 'Active' : 'Disabled'}</DotLabel>
          <span className="truncate tabular-nums">
            {fmt(b.forwarded)} forwarded
            {b.failed > 0 && <span className="text-danger" title={b.last_error}> · {fmt(b.failed)} failed</span>}
          </span>
        </>
      }
    >
      <code title={`${sourceLabel(b)} → ${b.endpoint}`}>{b.endpoint}</code>
    </ResourceCard>
  )
}

export function Bridges({ broker: { bridges, error, refresh }, onAdd }: { broker: BrokerState; onAdd: () => void }) {
  const [view, pickView] = useStoredView('bridges-view')
  const { shown, toolbar, clear, key } = useBridgeFilter(bridges, <ViewToggle view={view} onChange={pickView} />)
  const [selected, setSelected] = useState<string>()
  const selectedBridge = bridges?.find((b) => b.name === selected)
  const [removing, setRemoving] = useState<string>()
  return (
    <>
      <PageHeader title="Bridges & Connectors" description="Forward MQTT messages to message queues, databases, object storage, webhooks and MQTT brokers." action={<NewBridge onClick={onAdd} disabled={!bridges} />} />
      {toolbar}
      {shown.length && view === 'grid' ? (
        // The negative margin and padding keep card shadows and focus rings inside the scroll box.
        <div className="-m-1 min-h-80 flex-1 overflow-y-auto p-1">
          <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
            {shown.map((b) => (
              <ConnectorCard key={b.name} bridge={b} stale={!!error} onOpen={() => setSelected(b.name)} onDelete={() => setRemoving(b.name)} />
            ))}
          </div>
        </div>
      ) : shown.length ? (
      <Table
        itemLabel="connectors"
        resetKey={key}
        columns={[
          { label: 'Name', icon: Type, className: 'w-[18%] max-lg:w-auto' },
          { label: 'Kind', icon: Layers, className: 'w-28 max-lg:hidden' },
          { label: 'Topic filter', icon: Hash, className: 'w-[18%] max-lg:w-[30%] max-sm:hidden' },
          { label: 'Target', icon: Target, className: 'w-[11%] max-xl:hidden' },
          { label: 'Endpoint', icon: Globe, className: 'max-lg:hidden' },
          { label: 'Forwarded', icon: Send, className: 'w-28 max-lg:hidden' },
          { label: 'Failed', icon: CircleX, className: 'w-24 max-lg:hidden' },
          { label: 'Status', icon: Activity, className: 'w-32 max-sm:w-24' },
          { label: '', className: 'w-14' },
        ]}
        rows={shown.map((b) => ({
          key: b.name,
          cells: [
            <span className="flex min-w-0 items-center gap-2.5">
              <BrandIcon kind={b.kind} className="size-4" />
              <span className="truncate font-medium" title={b.name}>{b.name}</span>
            </span>,
            KINDS[b.kind]?.label ?? b.kind,
            sources(b).length
              ? <code className="block truncate text-xs" title={sourceLabel(b)}>{sourceLabel(b)}</code>
              : <span className="text-muted-foreground" title="Add this connector to a rule action">Via Rules</span>,
            b.target || '–',
            <span className="text-muted-foreground" title={b.endpoint}>{b.endpoint}</span>,
            <span className="tabular-nums" title={b.dropped ? `${b.dropped} dropped because the queue was full` : undefined}>{fmt(b.forwarded)}</span>,
            <span className={b.failed ? 'text-danger tabular-nums' : 'tabular-nums'} title={b.last_error}>{fmt(b.failed)}</span>,
            <DotLabel tone={error ? 'muted' : b.active ? 'success' : 'warning'}>{error ? 'Unknown' : b.active ? 'Active' : 'Disabled'}</DotLabel>,
            <Button size="icon" variant="ghost" aria-label={`Delete ${b.name}`} title="Delete" onClick={() => setRemoving(b.name)}><Trash2 /></Button>,
          ],
        }))}
      />
      ) : bridges?.length ? (
        <EmptyState icon={Search} title="No matching connectors" text="Try adjusting your search or filters." action={<Button onClick={clear}>Clear filters</Button>} />
      ) : (
        <EmptyState icon={Plug} title={bridges ? 'No connectors yet' : 'No data yet'} text={bridges ? 'Create a connector to start forwarding messages.' : 'Sign in and wait for the broker to answer.'} action={bridges && <NewBridge onClick={onAdd} />} />
      )}
      <BridgeSheet bridge={selectedBridge} stale={!!error} onClose={() => setSelected(undefined)} onDelete={(name) => { setSelected(undefined); setRemoving(name) }} />
      <DeleteBridge name={removing} onClose={() => setRemoving(undefined)} onDeleted={refresh} />
    </>
  )
}
