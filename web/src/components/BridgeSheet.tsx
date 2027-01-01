import { Trash2 } from 'lucide-react'
import type { Bridge } from '@/lib/api'
import { KINDS, sources } from '@/lib/kinds'
import { useLast } from '@/lib/useLast'
import { fmt } from '@/lib/utils'
import { BrandIcon } from './BrandIcon'
import { Details } from './Details'
import { Badge } from './ui/badge'
import { Button } from './ui/button'
import { Sheet, SheetBody, SheetContent, SheetFooter, SheetHeader } from './ui/sheet'

/** A connector's details; closed while `bridge` is undefined. */
export function BridgeSheet({ bridge, stale, onClose, onDelete }: { bridge?: Bridge; stale: boolean; onClose: () => void; onDelete: (name: string) => void }) {
  const shown = useLast(bridge)
  return (
    <Sheet open={!!bridge} onClose={onClose}>
      <SheetContent>
        <SheetHeader title={shown?.name ?? ''} description="Connector details" />
        {shown && (
          <>
            <SheetBody>
              <Details rows={[
                ['Status', <Badge tone={stale ? 'neutral' : shown.active ? 'good' : 'warning'}>{stale ? 'Unknown' : shown.active ? 'Active' : 'Disabled'}</Badge>],
                ['Topic filter', shown.topic ? <code className="text-xs">{shown.topic}</code> : 'Via Rules'],
                ['Rules', shown.routes?.length
                  ? <span className="flex flex-col items-end gap-1">{shown.routes.map((r) => (
                      <a key={r.rule} href="#rules" className="text-xs hover:text-primary">{r.rule} · <code>{r.topics.join(', ')}</code>{r.fallback && ' (fallback)'}{!r.enabled && ' (disabled)'}</a>
                    ))}</span>
                  : sources(shown).length ? '–' : 'None yet'],
                ['Kind', <span className="flex items-center justify-end gap-2"><BrandIcon kind={shown.kind} className="size-4" />{KINDS[shown.kind]?.label ?? shown.kind}</span>],
                ['Target', shown.target || '–'],
                ['Endpoint', shown.endpoint],
                ['Matched', fmt(shown.matched)],
                ['Forwarded', fmt(shown.forwarded)],
                ['Failed', fmt(shown.failed)],
                ['Dropped', fmt(shown.dropped)],
                ['Queued', fmt(shown.queued)],
                ['Last error', shown.last_error ?? '–'],
              ]} />
            </SheetBody>
            <SheetFooter>
              <Button variant="destructive" onClick={() => onDelete(shown.name)}><Trash2 />Delete</Button>
            </SheetFooter>
          </>
        )}
      </SheetContent>
    </Sheet>
  )
}
