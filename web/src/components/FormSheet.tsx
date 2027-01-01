import { useEffect, useRef, useState, type ComponentProps, type FormEvent, type ReactNode } from 'react'
import { cn } from '@/lib/utils'
import { Button } from './ui/button'
import { Field } from './ui/form'
import { Sheet, SheetBody, SheetContent, SheetFooter, SheetHeader } from './ui/sheet'

const BOX = 'w-full min-w-0 rounded-md border border-input bg-card px-3 text-[13px] outline-none placeholder:text-muted-foreground/60 focus:border-primary focus:ring-2 focus:ring-primary/30'

export const TextArea = ({ className, ...props }: ComponentProps<'textarea'>) => (
  <textarea spellCheck={false} className={cn(BOX, 'py-2 font-mono text-xs leading-5', className)} {...props} />
)

export function Choice<T extends string>({ label, value, options, onChange, required, icon }: { icon?: ReactNode; required?: boolean; label: string; value: T; options: readonly (readonly [T, string])[]; onChange: (value: T) => void }) {
  return (
    <Field label={label}>
      {(id) => (
        <span className="relative block">
          {icon && <span className="pointer-events-none absolute top-1/2 left-2.5 flex -translate-y-1/2">{icon}</span>}
          <select id={id} required={required} className={cn(BOX, 'h-9 px-2', icon && 'pl-8')} value={value} onChange={(e) => onChange(e.target.value as T)}>
            {options.map(([v, text]) => <option key={v} value={v}>{text}</option>)}
          </select>
        </span>
      )}
    </Field>
  )
}

const message = (e: unknown) => (e instanceof Error ? e.message : String(e))

/**
 * A right-side form. `onSubmit` saves and the sheet closes; a failure stays on
 * screen. `onDelete` adds a Delete button that asks a second time.
 */
export function FormSheet({ open, title, description, submit, onSubmit, onDelete, onClose, wide, children }: {
  /** Room for a code editor. */
  wide?: boolean
  open: boolean
  title: string
  description: string
  submit: string
  onSubmit: () => Promise<unknown>
  onDelete?: () => Promise<unknown>
  onClose: () => void
  children: ReactNode
}) {
  const [failure, setFailure] = useState('')
  const [busy, setBusy] = useState(false)
  const [confirming, setConfirming] = useState(false)
  // Keeps the heading while the sheet slides away.
  // A ref, not useLast: these are new values on every render, so storing them in state never settles.
  const shown = useRef({ title, description, children })
  if (open) shown.current = { title, description, children }
  useEffect(() => {
    setFailure('')
    setConfirming(false)
  }, [open])
  const run = async (work: () => Promise<unknown>) => {
    setBusy(true)
    setFailure('')
    try {
      await work()
      onClose()
    } catch (e) {
      setFailure(message(e))
    }
    setBusy(false)
  }
  return (
    <Sheet open={open} onClose={onClose}>
      <SheetContent className={wide ? 'sm:w-[640px]' : undefined}>
        <SheetHeader title={shown.current.title} description={shown.current.description} />
        <form className="flex min-h-0 flex-1 flex-col" onSubmit={(e: FormEvent) => { e.preventDefault(); run(onSubmit) }}>
          <SheetBody>
            {shown.current.children}
            {failure && <p role="alert" className="text-xs text-danger">{failure}</p>}
          </SheetBody>
          <SheetFooter>
            {onDelete && (
              <Button variant="destructive" className="mr-auto" disabled={busy} onClick={() => (confirming ? run(onDelete) : setConfirming(true))}>
                {confirming ? 'Confirm delete' : 'Delete'}
              </Button>
            )}
            <Button type="submit" disabled={busy}>{submit}</Button>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  )
}
