import { Eye, EyeOff } from 'lucide-react'
import { useState, type ComponentProps } from 'react'
import { cn } from '@/lib/utils'

export function Input({ className, ...props }: ComponentProps<'input'>) {
  return (
    <input
      className={cn(
        'h-9 w-full min-w-0 rounded-md border border-input bg-card px-3 text-[13px] transition-colors outline-none placeholder:text-muted-foreground/60 hover:border-zinc-600 focus:border-primary focus:ring-2 focus:ring-primary/30 focus-visible:outline-none',
        className,
      )}
      {...props}
    />
  )
}

export function PasswordInput({ label, className, ...props }: ComponentProps<'input'> & { label: string }) {
  const [visible, setVisible] = useState(false)
  const action = `${visible ? 'Hide' : 'Show'} ${label.toLowerCase()}`
  return (
    <div className="relative">
      <Input {...props} type={visible ? 'text' : 'password'} spellCheck={false} className={cn('pr-10', className)} />
      <button
        type="button"
        aria-label={action}
        aria-pressed={visible}
        title={action}
        onClick={() => setVisible(!visible)}
        className="absolute top-1/2 right-1 flex size-7 -translate-y-1/2 items-center justify-center rounded-md text-muted-foreground hover:text-foreground"
      >
        {visible ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
      </button>
    </div>
  )
}
