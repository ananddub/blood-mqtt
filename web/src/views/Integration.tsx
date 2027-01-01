import { Search, Trash2, Workflow } from 'lucide-react'
import { useState } from 'react'
import { DeleteBridge } from '@/components/DeleteBridge'
import { Details } from '@/components/Details'
import { FlowDiagram } from '@/components/FlowDiagram'
import { EmptyState, NewBridge, PageHeader } from '@/components/Page'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Sheet, SheetBody, SheetContent, SheetFooter, SheetHeader } from '@/components/ui/sheet'
import { useBridgeFilter } from '@/lib/bridgeFilter'
import { KINDS, sources } from '@/lib/kinds'
import { BrandIcon } from '@/components/BrandIcon'
import type { BrokerState } from '@/lib/useBroker'
import { useLast } from '@/lib/useLast'
import { fmt } from '@/lib/utils'

export function Integration({ broker: { stats, bridges, error, refresh }, onAdd }: { broker: BrokerState; onAdd: () => void }) {
  const filter = useBridgeFilter(bridges)
  const [selected, setSelected] = useState<string>()
  const [removing, setRemoving] = useState<string>()
  const bridge = bridges?.find((b) => b.name === selected)
  const shown = useLast(bridge)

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
      <Sheet open={!!bridge} onClose={() => setSelected(undefined)}>
        <SheetContent>
          <SheetHeader title={shown?.name ?? ''} description="Connector details" />
          {shown && (
            <>
              <SheetBody>
                <Details rows={[
                  ['Status', <Badge tone={error ? 'neutral' : shown.active ? 'good' : 'warning'}>{error ? 'Unknown' : shown.active ? 'Active' : 'Disabled'}</Badge>],
                  ['Topic filter', shown.topic ? <code className="text-xs">{shown.topic}</code> : 'Via Rules'],
                  ['Rules', shown.routes?.length
                    ? <span className="flex flex-col items-end gap-1">{shown.routes.map((r) => (
                        <a key={r.rule} href="#rules" className="text-xs hover:text-primary">{r.rule} · <code>{r.topics.join(', ')}</code>{r.fallback && ' (fallback)'}{!r.enabled && ' (disabled)'}</a>
                      ))}</span>
                    : sources(shown).length ? '–' : 'None yet'],
                  ['Kind', <span className="flex items-center justify-end gap-2"><BrandIcon kind={shown.kind} className="size-4" />{KINDS[shown.kind]?.label ?? shown.kind}</span>],
                  ['Target', shown.target || '–'],
                  ['Endpoint', shown.endpoint],
                  ['Forwarded', fmt(shown.forwarded)],
                  ['Failed', fmt(shown.failed)],
                  ['Dropped', fmt(shown.dropped)],
                  ['Queued', fmt(shown.queued)],
                  ['Last error', shown.last_error ?? '–'],
                ]} />
              </SheetBody>
              <SheetFooter>
                <Button variant="destructive" onClick={() => { setSelected(undefined); setRemoving(shown.name) }}><Trash2 />Delete</Button>
              </SheetFooter>
            </>
          )}
        </SheetContent>
      </Sheet>
      <DeleteBridge name={removing} onClose={() => setRemoving(undefined)} onDeleted={refresh} />
    </>
  )
}
