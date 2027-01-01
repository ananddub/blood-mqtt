import { useEffect, useState } from 'react'
import { api, type Role } from '@/lib/api'
import { Choice, TextArea } from './FormSheet'
import { Button } from './ui/button'
import { Field } from './ui/form'
import { Input } from './ui/input'
import { Sheet, SheetBody, SheetContent, SheetFooter, SheetHeader } from './ui/sheet'

/** Makes a dashboard token. It is shown here only, so the sheet stays open. */
export function NewToken({ open, onClose }: { open: boolean; onClose: () => void }) {
  const [sub, setSub] = useState('')
  const [role, setRole] = useState<Role>('viewer')
  const [hours, setHours] = useState('8')
  const [token, setToken] = useState('')
  const [failure, setFailure] = useState('')
  useEffect(() => {
    setToken('')
    setFailure('')
  }, [open])
  return (
    <Sheet open={open} onClose={onClose}>
      <SheetContent>
        <SheetHeader title="New token" description="Viewers read, operators also kick, ban and trace, admins change everything." />
        <form
          className="flex min-h-0 flex-1 flex-col"
          onSubmit={async (e) => {
            e.preventDefault()
            setFailure('')
            try {
              setToken((await api.createToken({ sub: sub.trim(), role, ttl_seconds: Math.round(Number(hours) * 3600) })).token)
            } catch (x) {
              setFailure(x instanceof Error ? x.message : String(x))
            }
          }}
        >
          <SheetBody>
            <Field label="Name">{(id) => <Input id={id} required maxLength={128} value={sub} onChange={(e) => setSub(e.target.value)} />}</Field>
            <Choice label="Role" value={role} onChange={setRole} options={[['viewer', 'Viewer'], ['operator', 'Operator'], ['admin', 'Admin']]} />
            <Field label="Valid for (hours)" hint="At most 720.">{(id) => <Input id={id} type="number" required min={1} max={720} value={hours} onChange={(e) => setHours(e.target.value)} />}</Field>
            {failure && <p role="alert" className="text-xs text-danger">{failure}</p>}
            {token && (
              <Field label="Token" hint="Copy it now. It is not stored and cannot be revoked before it expires.">
                {(id) => <TextArea id={id} rows={5} readOnly value={token} onFocus={(e) => e.target.select()} />}
              </Field>
            )}
          </SheetBody>
          <SheetFooter>
            <Button type="submit">Create token</Button>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  )
}
