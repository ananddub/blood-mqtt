import { useState } from 'react'
import { useLast } from '@/lib/useLast'
import { Button } from './ui/button'
import { Sheet, SheetBody, SheetContent, SheetFooter, SheetHeader } from './ui/sheet'

/** Confirms and deletes the `kind` called `name`; closed while `name` is undefined. */
export function DeleteSheet({ kind, note, name, remove, onClose, onDeleted }: { kind: string; note: string; name?: string; remove: (name: string) => Promise<unknown>; onClose: () => void; onDeleted: () => unknown }) {
  const [failure, setFailure] = useState('')
  const [busy, setBusy] = useState(false)
  const shown = useLast(name)
  const close = () => {
    setFailure('')
    onClose()
  }
  const run = async () => {
    setBusy(true)
    try {
      await remove(name!)
      close()
      await onDeleted()
    } catch (e) {
      setFailure(e instanceof Error ? e.message : String(e))
    }
    setBusy(false)
  }
  return (
    <Sheet open={name !== undefined} onClose={close}>
      <SheetContent>
        <SheetHeader title={`Delete ${kind}?`} description={shown ?? ''} />
        <SheetBody className="gap-3">
          <p className="text-muted-foreground">{note}</p>
          {failure && <p role="alert" className="text-danger">{failure}</p>}
        </SheetBody>
        <SheetFooter>
          <Button variant="destructive" onClick={run} disabled={busy}>Delete {kind}</Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
