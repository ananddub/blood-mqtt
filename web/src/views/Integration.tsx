import { Search, Workflow } from 'lucide-react'
import { useState } from 'react'
import { BridgeSheet } from '@/components/BridgeSheet'
import { DeleteBridge } from '@/components/DeleteBridge'
import { FlowDiagram } from '@/components/FlowDiagram'
import { EmptyState, NewBridge, PageHeader } from '@/components/Page'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { useBridgeFilter } from '@/lib/bridgeFilter'
import type { BrokerState } from '@/lib/useBroker'

export function Integration({ broker: { stats, bridges, error, refresh }, onAdd }: { broker: BrokerState; onAdd: () => void }) {
  const filter = useBridgeFilter(bridges)
  const [selected, setSelected] = useState<string>()
  const [removing, setRemoving] = useState<string>()
  const bridge = bridges?.find((b) => b.name === selected)

  return (
    <>
      <PageHeader title="Flow Diagram" description="How topics travel through the router to each sink. Select a sink for details." action={<NewBridge onClick={onAdd} disabled={!bridges} />} />
      {filter.toolbar}
      {bridges && stats && filter.shown.length ? (
        <Card className="flex min-h-[420px] flex-1 flex-col bg-card/40">
          <FlowDiagram bridges={filter.shown} stats={stats} stale={!!error} selected={selected} onSelect={setSelected} />
        </Card>
      ) : bridges?.length && stats ? (
        <EmptyState icon={Search} title="No matching connectors" text="Try adjusting your search or filters." action={<Button onClick={filter.clear}>Clear filters</Button>} />
      ) : (
        <EmptyState icon={Workflow} title={bridges && stats ? 'No connectors yet' : 'No data yet'} text={bridges && stats ? 'Create a connector to see messages flow.' : 'Sign in and wait for the broker to answer.'} action={bridges && stats && <NewBridge onClick={onAdd} />} />
      )}
      <BridgeSheet bridge={bridge} stale={!!error} onClose={() => setSelected(undefined)} onDelete={(name) => { setSelected(undefined); setRemoving(name) }} />
      <DeleteBridge name={removing} onClose={() => setRemoving(undefined)} onDeleted={refresh} />
    </>
  )
}
