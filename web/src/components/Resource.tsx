import type { LucideIcon } from 'lucide-react'
import type { ReactNode } from 'react'
import { EmptyState } from './Page'

export const Failure = ({ text }: { text?: string }) => (text ? <p role="alert" className="text-xs text-danger">{text}</p> : null)

export const Remove = ({ label, icon: Icon, onClick }: { label: string; icon: LucideIcon; onClick: () => void }) => (
  <button type="button" aria-label={label} title={label} onClick={onClick} className="flex size-7 items-center justify-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground">
    <Icon className="size-3.5" />
  </button>
)

/** What a list shows without rows: waiting for data, or really empty. */
export const Empty = ({ loaded, icon, title, text, action }: { loaded: boolean; icon: LucideIcon; title: string; text: string; action?: ReactNode }) => (
  <EmptyState icon={icon} title={loaded ? title : 'No data yet'} text={loaded ? text : 'Sign in and wait for the broker to answer.'} action={loaded && action} />
)

export const clock = (ms: number) => new Date(ms).toLocaleString()

export const errorText = (e: unknown) => (e instanceof Error ? e.message : String(e))
