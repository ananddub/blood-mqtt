import { useState } from 'react'
import type { BrokerState } from '@/lib/useBroker'
import { Button } from './ui/button'
import { Field } from './ui/form'
import { PasswordInput } from './ui/input'
import { Sheet, SheetBody, SheetContent, SheetFooter, SheetHeader } from './ui/sheet'

function Form({ setToken, onClose }: { setToken: (t: string) => void; onClose: () => void }) {
  const [value, setValue] = useState('')
  return (
    <form
      className="flex min-h-0 flex-1 flex-col"
      onSubmit={(e) => {
        e.preventDefault()
        if (value.trim()) setToken(value.trim())
        onClose()
      }}
    >
      <SheetBody>
        <Field label="Admin token" hint="An admin JWT, kept in this browser tab only.">
          {(id) => <PasswordInput id={id} label="Token" autoComplete="off" placeholder="Paste token" value={value} onChange={(e) => setValue(e.target.value)} />}
        </Field>
      </SheetBody>
      <SheetFooter>
        <Button type="submit" disabled={!value.trim()}>Connect</Button>
      </SheetFooter>
    </form>
  )
}

export function TokenSheet({ open, onClose, broker: { setToken } }: { open: boolean; onClose: () => void; broker: BrokerState }) {
  return (
    <Sheet open={open} onClose={onClose}>
      <SheetContent>
        <SheetHeader title="Admin sign-in" description="Unlock stats, clients and connectors." />
        <Form setToken={setToken} onClose={onClose} />
      </SheetContent>
    </Sheet>
  )
}
