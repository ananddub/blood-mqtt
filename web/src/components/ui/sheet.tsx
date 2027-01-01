import * as D from '@radix-ui/react-dialog'
import { X } from 'lucide-react'
import { useRef, type ComponentProps, type ReactNode } from 'react'
import { cn } from '@/lib/utils'

/** Right-side slide-over, after OpenOxide's: a panel floating inside the viewport edges. */
export function Sheet({ open, onClose, children }: { open: boolean; onClose: () => void; children: ReactNode }) {
  return (
    <D.Root open={open} onOpenChange={(o) => !o && onClose()}>
      {children}
    </D.Root>
  )
}

export function SheetContent({ className, children }: { className?: string; children: ReactNode }) {
  // There is no Dialog.Trigger, so remember what to give focus back to.
  const opener = useRef<Element | null>(null)
  const panel = useRef<HTMLDivElement>(null)
  return (
    <D.Portal>
      <D.Overlay className="sheet-overlay fixed inset-0 z-50 bg-black/50 backdrop-blur-[2px]" />
      <D.Content
        ref={panel}
        className={cn("sheet-panel fixed inset-y-3 right-3 z-50 flex h-[calc(100dvh-1.5rem)] w-[calc(100%-1.5rem)] flex-col overflow-hidden rounded-[14px] border border-border bg-popover bg-clip-padding text-[13px] shadow-[0_1px_1px_rgba(0,0,0,0.02),0_8px_24px_rgba(0,0,0,0.12),0_24px_64px_rgba(0,0,0,0.24)] outline-none! sm:w-[512px]", className)}
        onOpenAutoFocus={(e) => {
          // Focus the panel, not its close button, so no ring shows on open.
          e.preventDefault()
          opener.current = document.activeElement
          panel.current?.focus()
        }}
        onCloseAutoFocus={(e) => {
          e.preventDefault()
          if (opener.current instanceof HTMLElement || opener.current instanceof SVGElement) opener.current.focus()
        }}
      >
        {children}
      </D.Content>
    </D.Portal>
  )
}

export function SheetHeader({ title, description }: { title: string; description: string }) {
  return (
    <div className="flex shrink-0 items-start gap-3 border-b border-border px-6 py-5">
      <div className="min-w-0 flex-1">
        <D.Title className="text-[17px] leading-6 font-semibold tracking-[-0.01em] [overflow-wrap:anywhere]">{title}</D.Title>
        <D.Description className="text-xs leading-5 text-muted-foreground [overflow-wrap:anywhere]">{description}</D.Description>
      </div>
      <D.Close aria-label="Close" className="-mt-1.5 -mr-2.5 flex size-7 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground">
        <X className="size-4" />
      </D.Close>
    </div>
  )
}

export function SheetBody({ className, ...props }: ComponentProps<'div'>) {
  return <div className={cn('flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto px-6 py-5 [&>*]:shrink-0', className)} {...props} />
}

export function SheetFooter({ className, ...props }: ComponentProps<'div'>) {
  return <div className={cn('flex shrink-0 items-center justify-end gap-2 border-t border-border bg-card/40 px-6 py-4 [&_button]:h-9', className)} {...props} />
}
