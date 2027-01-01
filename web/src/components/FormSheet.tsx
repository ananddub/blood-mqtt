import * as Menu from '@radix-ui/react-dropdown-menu'
import { Check, ChevronDown } from 'lucide-react'
import { useEffect, useRef, useState, type ComponentProps, type FormEvent, type ReactNode } from 'react'
import { cn } from '@/lib/utils'
import { Button } from './ui/button'
import { Field } from './ui/form'
import { Sheet, SheetBody, SheetContent, SheetFooter, SheetHeader } from './ui/sheet'

const BOX = 'w-full min-w-0 rounded-md border border-input bg-card px-3 text-[13px] outline-none placeholder:text-muted-foreground/60 focus:border-primary focus:ring-2 focus:ring-primary/30'

export const TextArea = ({ className, ...props }: ComponentProps<'textarea'>) => (
  <textarea spellCheck={false} className={cn(BOX, 'py-2 font-mono text-xs leading-5', className)} {...props} />
)

/** A form's dropdown: a floating menu as wide as its trigger, in place of the browser's own list. */
export function Choice<T extends string>({ label, value, options, onChange, required }: { required?: boolean; label: string; value: T; options: readonly (readonly [value: T, text: string, icon?: ReactNode])[]; onChange: (value: T) => void }) {
  const [, text, icon] = options.find((o) => o[0] === value) ?? [value, value]
  const trigger = useRef<HTMLButtonElement>(null)
  return (
    <Field label={label}>
      {(id) => (
        <span className="relative block">
          <Menu.Root>
            <Menu.Trigger ref={trigger} id={id} type="button" aria-label={`${label}: ${text}`} className={cn(BOX, 'group flex h-9 cursor-pointer items-center gap-2 text-left transition-colors duration-150 hover:border-foreground/30 data-[state=open]:border-primary data-[state=open]:ring-2 data-[state=open]:ring-primary/30')}>
              {icon}
              <span className={cn('min-w-0 flex-1 truncate', !value && 'text-muted-foreground')}>{text}</span>
              <ChevronDown aria-hidden className="size-3.5 shrink-0 text-muted-foreground transition-transform duration-200 group-data-[state=open]:rotate-180" />
            </Menu.Trigger>
            <Menu.Portal>
              <Menu.Content align="start" sideOffset={6} collisionPadding={12} className="popup-pop z-[60] max-h-[min(18rem,var(--radix-dropdown-menu-content-available-height))] w-(--radix-dropdown-menu-trigger-width) overflow-y-auto rounded-xl border border-input bg-card p-1 shadow-[0_2px_4px_-1px_rgba(0,0,0,0.3),0_16px_32px_-8px_rgba(0,0,0,0.6)]">
                <Menu.RadioGroup value={value} onValueChange={(next) => onChange(next as T)}>
                  {options.map(([v, itemText, itemIcon]) => (
                    <Menu.RadioItem key={v} value={v} className="flex min-h-8 cursor-pointer items-center gap-2 rounded-lg px-2.5 py-1.5 text-[13px] outline-none! select-none data-[highlighted]:bg-muted data-[state=checked]:bg-primary/10 data-[state=checked]:font-medium">
                      {itemIcon}
                      <span className="min-w-0 flex-1 truncate">{itemText}</span>
                      <Menu.ItemIndicator><Check className="size-3.5 text-primary" /></Menu.ItemIndicator>
                    </Menu.RadioItem>
                  ))}
                </Menu.RadioGroup>
              </Menu.Content>
            </Menu.Portal>
          </Menu.Root>
          {/* A button cannot be `required`, so this carries the browser's form validation. */}
          {required && <input aria-hidden tabIndex={-1} required value={value} onChange={() => {}} onFocus={() => trigger.current?.focus()} className="pointer-events-none absolute inset-x-0 bottom-0 h-px opacity-0" />}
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
