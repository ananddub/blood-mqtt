import { Search } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { NewToken } from '@/components/NewToken'
import { EmptyState, PageHeader, Pills, SearchBox, Toolbar } from '@/components/Page'
import { Button } from '@/components/ui/button'
import { Card, Heading } from '@/components/ui/card'
import { DotLabel } from '@/components/ui/dot-label'
import { api } from '@/lib/api'
import type { BrokerState } from '@/lib/useBroker'
import { useResource } from '@/lib/useResource'

const Rows = ({ rows }: { rows: [string, ReactNode][] }) => (
  <Card>
    <dl className="divide-y divide-edge">
      {rows.map(([label, value]) => (
        <div key={label} className="flex min-h-13 items-center justify-between gap-4 px-5 text-[13px]">
          <dt className="text-muted-foreground">{label}</dt>
          <dd className="min-w-0 truncate">{value}</dd>
        </div>
      ))}
    </dl>
  </Card>
)

type Group = 'all' | 'login' | 'broker'

export function Settings({ broker: { token, setToken, health, stats, error }, onLogin }: { broker: BrokerState; onLogin: () => void }) {
  const [query, setQuery] = useState('')
  const [group, setGroup] = useState<Group>('all')
  const { data: me } = useResource(api.me, token)
  const [minting, setMinting] = useState(false)
  const role = me ? `${me.role} (${me.sub})` : '–'
  const q = query.trim().toLowerCase()
  const session = !token ? 'Signed out' : stats ? 'Signed in' : error ? 'Not accepted' : 'Checking…'
  // Each row carries the text it can be found by.
  const sections = [
    {
      id: 'login' as const,
      title: 'Admin login',
      rows: [
        ['Session', <DotLabel tone={!token ? 'muted' : stats ? 'success' : error ? 'danger' : 'muted'}>{session}</DotLabel>, session],
        ['Storage', 'This browser tab only', 'This browser tab only'],
        ['Role', role, role],
      ] as [string, ReactNode, string][],
    },
    {
      id: 'broker' as const,
      title: 'Broker',
      rows: [
        ['Health', <DotLabel tone={health ? 'success' : 'danger'}>{health?.status ?? 'unreachable'}</DotLabel>, health?.status ?? 'unreachable'],
      ] as [string, ReactNode, string][],
    },
  ]
  const shown = sections
    .filter((s) => group === 'all' || s.id === group)
    .map((s) => ({ ...s, rows: s.rows.filter(([label, , text]) => `${label} ${text}`.toLowerCase().includes(q)) }))
    .filter((s) => s.rows.length)
  const clear = () => {
    setQuery('')
    setGroup('all')
  }
  return (
    <>
      <PageHeader
        title="Auth & Settings"
        description="Admin token for this tab, and the broker’s health."
        action={
          <>
            {token && <Button variant="destructive" className="h-9 px-3.5 text-xs" onClick={() => setToken('')}>Sign out</Button>}
            {me?.role === 'admin' && <Button variant="outline" className="h-9 px-3.5 text-xs" onClick={() => setMinting(true)}>New token</Button>}
            <Button className="h-9 px-3.5 text-xs" onClick={onLogin}>{token ? 'Change token' : 'Sign in'}</Button>
          </>
        }
      />
      <Toolbar onClear={q || group !== 'all' ? clear : undefined}>
        <SearchBox value={query} onChange={setQuery} placeholder="Search settings..." />
        <Pills
          label="Section"
          value={group}
          onChange={setGroup}
          options={[{ value: 'all', label: 'All' }, { value: 'login', label: 'Admin login' }, { value: 'broker', label: 'Broker' }]}
        />
      </Toolbar>
      {shown.length ? (
        <div className="grid shrink-0 items-start gap-4 lg:grid-cols-2">
          {shown.map((s) => (
            <section key={s.id} className="flex flex-col gap-2">
              <Heading title={s.title} />
              <Rows rows={s.rows.map(([label, value]) => [label, value])} />
            </section>
          ))}
        </div>
      ) : (
        <EmptyState icon={Search} title="No matching settings" text="Try adjusting your search or filters." action={<Button onClick={clear}>Clear filters</Button>} />
      )}
      <NewToken open={minting} onClose={() => setMinting(false)} />
    </>
  )
}
