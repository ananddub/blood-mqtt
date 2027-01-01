import { useState } from 'react'
import { api } from '@/lib/api'
import { useLast } from '@/lib/useLast'
import { Button } from './ui/button'
import { Sheet, SheetBody, SheetContent, SheetFooter, SheetHeader } from './ui/sheet'

/** Confirms and deletes the bridge called `name`; closed while `name` is undefined. */
export function DeleteBridge({ name, onClose, onDeleted }: { name?: string; onClose: () => void; onDeleted: () => unknown }) {
  const [failure, setFailure] = useState('')
  const [busy, setBusy] = useState(false)
  const shown = useLast(name)
  const close = () => {
    setFailure('')
    onClose()
  }
  const remove = async () => {
    setBusy(true)
    try {
      await api.remove(name!)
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
        <SheetHeader title="Delete connector?" description={shown ?? ''} />
        <SheetBody className="gap-3">
          <p className="text-muted-foreground">It stops forwarding at once.</p>
          {failure && <p role="alert" className="text-danger">{failure}</p>}
        </SheetBody>
        <SheetFooter>
          <Button variant="destructive" onClick={remove} disabled={busy}>Delete connector</Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
