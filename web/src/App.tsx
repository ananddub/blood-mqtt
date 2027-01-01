import { useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { ConnectorGallery } from './components/ConnectorGallery'
import { GROUPS, Sidebar } from './components/Sidebar'
import { TokenSheet } from './components/TokenSheet'
import { Button } from './components/ui/button'
import type { Client } from './lib/api'
import { useBroker } from './lib/useBroker'
import { cn, duration } from './lib/utils'
import { Access } from './views/Access'
import { Audit } from './views/Audit'
import { Gateways } from './views/Gateways'
import { Routing } from './views/Routing'
import { Slow } from './views/Slow'
import { Telemetry } from './views/Telemetry'
import { Tracer } from './views/Tracer'
import { Bridges } from './views/Bridges'
import { ClientDetail } from './views/ClientDetail'
import { Integration } from './views/Integration'
import { Clients, Topics } from './views/Lists'
import { Overview } from './views/Overview'
import { Rules } from './views/Rules'
import { Schemas } from './views/Schemas'
import { Settings } from './views/Settings'

const PAGES = GROUPS.flatMap((g) => g.items.map((i) => ({ ...i, group: g.label })))

const openClient = ({ client_id }: Client) => {
  location.hash = `clients/${encodeURIComponent(client_id)}`
}

// A hand-typed address may not be valid percent-encoding.
const decode = (text: string) => {
  try {
    return decodeURIComponent(text)
  } catch {
    return text
  }
}

const subscribe = (cb: () => void) => {
  window.addEventListener('hashchange', cb)
  return () => window.removeEventListener('hashchange', cb)
}

export default function App() {
  const broker = useBroker()
  const [login, setLogin] = useState(false)
  const [adding, setAdding] = useState(false)
  const hash = useSyncExternalStore(subscribe, () => location.hash.slice(1))
  const slash = hash.indexOf('/')
  const section = slash === -1 ? hash : hash.slice(0, slash)
  const detail = slash === -1 ? '' : hash.slice(slash + 1)
  const page = PAGES.find((n) => n.id === section) ?? PAGES[0]
  const clientId = page.id === 'clients' && detail ? decode(detail) : undefined
  const { health, stats, error, token } = broker
  const scroller = useRef<HTMLDivElement>(null)
  useEffect(() => {
    scroller.current?.scrollTo(0, 0)
  }, [hash])

  const [status, dot] = !health
    ? ['Offline', 'bg-danger']
    : error
      ? ['Not synced', 'bg-warning']
      : stats ? ['Live', 'bg-primary'] : ['Online', 'bg-primary']

  return (
    <div className="flex h-dvh overflow-clip bg-sidebar">
      <Sidebar current={page.id} uptime={duration(stats?.uptime_seconds)} />
      {/* The page floats as an inset panel on the sidebar surface. */}
      <main className="my-2 mr-2 flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden rounded-2xl border border-border/70 bg-background">
        <header className="flex h-12 shrink-0 items-center justify-between gap-3 border-b border-border px-4 sm:px-6">
          <nav aria-label="Breadcrumb" className="flex min-w-0 items-center gap-2 text-sm text-muted-foreground">
            <span className="max-sm:hidden">{page.group}</span>
            <span aria-hidden className="max-sm:hidden">/</span>
            {clientId === undefined ? (
              <span aria-current="page" className="truncate font-medium text-foreground">{page.label}</span>
            ) : (
              <>
                <a href="#clients" className="shrink-0 rounded-sm transition-colors hover:text-foreground">{page.label}</a>
                <span aria-hidden>/</span>
                <span aria-current="page" className="truncate font-medium text-foreground" title={clientId}>{clientId}</span>
              </>
            )}
          </nav>
          <div className="flex shrink-0 items-center gap-3">
            <span role="status" aria-label={`Broker: ${status}`} className="flex items-center gap-1.5 text-xs text-muted-foreground">
              <span className={cn('size-1.5 rounded-full', dot)} />
              <span className="max-sm:hidden">{status}</span>
            </span>
            {!token && (
              <Button variant="outline" size="sm" onClick={() => setLogin(true)}>
                Sign in
              </Button>
            )}
          </div>
        </header>
        <div
          ref={scroller}
          className="relative flex min-h-0 flex-1 flex-col overflow-x-hidden overflow-y-auto overscroll-contain px-4 pt-4 sm:px-6 sm:pt-6"
        >
        <div
          data-slot="app-content"
          className="flex min-h-0 w-full min-w-0 flex-1 flex-col gap-4 after:-mt-4 after:block after:h-4 after:shrink-0 after:content-[''] sm:after:h-6"
        >
          {!token && (
            <div className="shrink-0 rounded-lg border border-warning/40 bg-warning/10 px-4 py-3 text-warning">
              Sign in with an admin token to see stats and bridges.
            </div>
          )}
          {error && (
            <div role="alert" className="shrink-0 rounded-lg border border-danger/40 bg-danger/10 px-4 py-3 text-danger">
              {error}{stats && ' — showing the last data received.'}
            </div>
          )}
          {page.id === 'overview' && <Overview broker={broker} onClient={openClient} onAdd={() => setAdding(true)} />}
          {page.id === 'integration' && <Integration broker={broker} onAdd={() => setAdding(true)} />}
          {page.id === 'bridges' && <Bridges broker={broker} onAdd={() => setAdding(true)} />}
          {page.id === 'clients' && clientId === undefined && <Clients broker={broker} onClient={openClient} />}
          {clientId !== undefined && <ClientDetail key={clientId} id={clientId} broker={broker} />}
          {page.id === 'topics' && <Topics broker={broker} />}
          {page.id === 'rules' && <Rules broker={broker} />}
          {page.id === 'schemas' && <Schemas broker={broker} />}
          {page.id === 'access' && <Access broker={broker} />}
          {page.id === 'tracer' && <Tracer broker={broker} />}
          {page.id === 'slow' && <Slow broker={broker} />}
          {page.id === 'routing' && <Routing broker={broker} />}
          {page.id === 'gateways' && <Gateways broker={broker} />}
          {page.id === 'audit' && <Audit broker={broker} />}
          {page.id === 'telemetry' && <Telemetry broker={broker} />}
          {page.id === 'settings' && <Settings broker={broker} onLogin={() => setLogin(true)} />}
        </div>
        </div>
      </main>
      <TokenSheet open={login} onClose={() => setLogin(false)} broker={broker} />
      <ConnectorGallery open={adding} onClose={() => setAdding(false)} onCreated={broker.refresh} />
    </div>
  )
}
