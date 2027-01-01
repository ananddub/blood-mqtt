import { Ban as BanIcon, Clock, KeyRound, Layers, Plus, ShieldCheck, Trash2, Type, User } from 'lucide-react'
import { useState } from 'react'
import { Table } from '@/components/DataTable'
import { Choice, FormSheet, TextArea } from '@/components/FormSheet'
import { EmptyState, PageHeader, Pills } from '@/components/Page'
import { Button } from '@/components/ui/button'
import { Field } from '@/components/ui/form'
import { Input, PasswordInput } from '@/components/ui/input'
import { api, type AclRule, type Backend, type Ban } from '@/lib/api'
import type { BrokerState } from '@/lib/useBroker'
import { useResource } from '@/lib/useResource'

type Tab = 'banned' | 'users' | 'acl' | 'backends'
const BACKENDS = { builtin: 'Built-in users', jwt: 'JWT', http: 'HTTP webhook', postgres: 'PostgreSQL', redis: 'Redis' } as const

const Remove = ({ label, onClick }: { label: string; onClick: () => void }) => (
  <Button size="icon" variant="ghost" aria-label={label} title={label} onClick={onClick}><Trash2 /></Button>
)

export function Access({ broker: { token } }: { broker: BrokerState }) {
  const [tab, setTab] = useState<Tab>('banned')
  const banned = useResource(api.banned, token, 3000)
  const users = useResource(api.users, token)
  const acl = useResource(api.acl, token)
  const backends = useResource(api.backends, token)
  const [adding, setAdding] = useState(false)
  const [failure, setFailure] = useState('')
  const [busy, setBusy] = useState(false)
  const [ban, setBan] = useState({ by: 'clientid' as Ban['by'], value: '', reason: '', seconds: '' })
  const [user, setUser] = useState({ username: '', password: '' })
  const [rule, setRule] = useState<AclRule>({ who: 'anyone', name: '', access: 'all', effect: 'deny', topic: '' })
  const [backend, setBackend] = useState<Backend>({ type: 'http' })
  const [headers, setHeaders] = useState('')

  const act = async (work: () => Promise<unknown>) => {
    setBusy(true)
    setFailure('')
    try {
      await work()
    } catch (e) {
      setFailure(e instanceof Error ? e.message : String(e))
    }
    setBusy(false)
  }
  const saveAcl = async (rules: AclRule[], fallback = acl.data!.fallback) => {
    await api.saveAcl({ fallback, rules })
    await acl.refresh()
  }
  const saveBackends = async (list: Backend[]) => {
    await api.saveBackends(list)
    await backends.refresh()
  }
  const open = () => {
    setBan({ by: 'clientid', value: '', reason: '', seconds: '' })
    setUser({ username: '', password: '' })
    setRule({ who: 'anyone', name: '', access: 'all', effect: 'deny', topic: '' })
    setBackend({ type: 'http' })
    setHeaders('')
    setAdding(true)
  }
  const title = { banned: 'Ban', users: 'User', acl: 'ACL Rule', backends: 'Backend' }[tab]
  const loaded = { banned: banned.data, users: users.data, acl: acl.data, backends: backends.data }[tab]
  const add = <Button className="h-9 gap-1.5 px-3.5 text-xs" onClick={open} disabled={!loaded}><Plus />New {title}</Button>
  const empty = (heading: string, text: string) => <EmptyState icon={ShieldCheck} title={loaded ? heading : 'No data yet'} text={loaded ? text : 'Sign in and wait for the broker to answer.'} action={loaded && add} />
  const input = (label: string, value: string, set: (v: string) => void, props: { required?: boolean; placeholder?: string; hint?: string; type?: string } = {}) => (
    <Field label={label} optional={!props.required} hint={props.hint}>
      {(id) => <Input id={id} className="font-mono text-xs" autoComplete="off" spellCheck={false} required={props.required} type={props.type} min={props.type === 'number' ? 1 : undefined} placeholder={props.placeholder} value={value} onChange={(e) => set(e.target.value)} />}
    </Field>
  )

  return (
    <>
      <PageHeader title="Access Control" description="Who may connect, what they may publish and subscribe to, and who is banned." action={add} />
      <div className="flex shrink-0 flex-wrap items-center gap-2">
        <Pills label="Section" value={tab} onChange={setTab} options={[{ value: 'banned', label: 'Banned' }, { value: 'users', label: 'Users' }, { value: 'acl', label: 'ACL' }, { value: 'backends', label: 'Auth backends' }]} />
        {tab === 'acl' && acl.data && (
          <>
            <label className="flex items-center gap-2 text-xs text-muted-foreground">
              When no rule matches
              <select className="h-8 rounded-lg border border-border bg-card px-2 text-[13px] text-foreground" value={acl.data.fallback} onChange={(e) => act(() => saveAcl(acl.data!.rules, e.target.value as 'allow' | 'deny'))}>
                <option value="allow">allow</option>
                <option value="deny">deny</option>
              </select>
            </label>
            <Button variant={acl.data.pending ? 'default' : 'outline'} disabled={busy} title="Restarts the broker: clients reconnect" onClick={() => act(async () => { await api.applyAcl(); await acl.refresh() })}>
              Apply (restarts broker)
            </Button>
            {acl.data.pending && <span role="status" className="text-xs text-warning">Changes are not applied yet</span>}
          </>
        )}
      </div>
      {[failure, banned.error, users.error, acl.error, backends.error].filter(Boolean).slice(0, 1).map((e) => <p key={e} role="alert" className="text-xs text-danger">{e}</p>)}

      {tab === 'banned' && (banned.data?.length ? (
        <Table
          key="banned"
          itemLabel="bans"
          columns={[{ label: 'Value', icon: BanIcon }, { label: 'By', icon: Layers, className: 'w-28' }, { label: 'Reason', icon: Type, className: 'w-[30%] max-lg:hidden' }, { label: 'Until', icon: Clock, className: 'w-48 max-sm:hidden' }, { label: '', className: 'w-14' }]}
          rows={banned.data.map((b) => ({
            key: `${b.by}:${b.value}`,
            cells: [<code className="text-xs">{b.value}</code>, b.by === 'ip' ? 'IP' : 'Client ID', b.reason || '–', b.until ? new Date(b.until * 1000).toLocaleString() : 'Forever', <Remove label={`Unban ${b.value}`} onClick={() => act(async () => { await api.unban(b); await banned.refresh() })} />],
          }))}
        />
      ) : empty('Nobody is banned', 'Ban a client ID or an IP address to disconnect it and keep it out.'))}

      {tab === 'users' && (users.data?.length ? (
        <Table
          key="users"
          itemLabel="users"
          columns={[{ label: 'Username', icon: User }, { label: '', className: 'w-14' }]}
          rows={users.data.map((u) => ({ key: u.username, cells: [u.username, <Remove label={`Delete ${u.username}`} onClick={() => act(async () => { await api.removeUser(u.username); await users.refresh() })} />] }))}
        />
      ) : empty('No built-in users', 'Add a user that signs in with a password.'))}

      {tab === 'acl' && (acl.data?.rules.length ? (
        <Table
          key="acl"
          itemLabel="rules"
          columns={[{ label: 'Who', icon: User, className: 'w-[26%]' }, { label: 'Effect', icon: ShieldCheck, className: 'w-24' }, { label: 'Access', icon: KeyRound, className: 'w-28 max-sm:hidden' }, { label: 'Topic filter', icon: Type }, { label: '', className: 'w-14' }]}
          rows={acl.data.rules.map((r, i) => ({
            key: i,
            cells: [r.who === 'anyone' ? 'Anyone' : `${r.who} ${r.name}`, <span className={r.effect === 'deny' ? 'text-danger' : 'text-primary'}>{r.effect}</span>, r.access, <code className="text-xs">{r.topic}</code>, <Remove label={`Delete rule ${i + 1}`} onClick={() => act(() => saveAcl(acl.data!.rules.filter((_, n) => n !== i)))} />],
          }))}
        />
      ) : empty('No access rules', 'Every client may publish and subscribe everywhere.'))}

      {tab === 'backends' && (backends.data?.length ? (
        <Table
          key="backends"
          itemLabel="backends"
          columns={[{ label: 'Order', className: 'w-20' }, { label: 'Backend', icon: KeyRound, className: 'w-48' }, { label: 'Endpoint', icon: Type }, { label: '', className: 'w-14' }]}
          rows={backends.data.map((b, i) => ({
            key: i,
            cells: [i + 1, BACKENDS[b.type], <span className="text-muted-foreground">{b.url ?? '–'}</span>, <Remove label={`Remove ${BACKENDS[b.type]}`} onClick={() => act(() => saveBackends(backends.data!.filter((_, n) => n !== i)))} />],
          }))}
        />
      ) : empty('No backends', 'Without a backend every login is refused.'))}

      <FormSheet
        open={adding}
        title={`New ${title}`}
        description={{ banned: 'It is disconnected at once.', users: 'An existing username gets the new password.', acl: 'The first matching rule decides. Apply to enforce it.', backends: 'Backends are asked in order; the first that knows the user decides.' }[tab]}
        submit={`Add ${title}`}
        onClose={() => setAdding(false)}
        onSubmit={async () => {
          if (tab === 'banned') {
            await api.ban({ by: ban.by, value: ban.value.trim(), reason: ban.reason, seconds: Number(ban.seconds) || 0 })
            await banned.refresh()
          } else if (tab === 'users') {
            await api.saveUser(user.username, user.password)
            await users.refresh()
          } else if (tab === 'acl') {
            await saveAcl([...acl.data!.rules, rule])
          } else {
            const pairs = headers.split('\n').filter((l) => l.includes(':')).map((l) => [l.slice(0, l.indexOf(':')).trim(), l.slice(l.indexOf(':') + 1).trim()])
            await saveBackends([...backends.data!, { ...backend, ...(backend.type === 'http' && pairs.length && { headers: Object.fromEntries(pairs) }) }])
          }
        }}
      >
        {tab === 'banned' && (
          <>
            <Choice label="Ban by" value={ban.by} onChange={(by) => setBan({ ...ban, by })} options={[['clientid', 'Client ID'], ['ip', 'IP address']]} />
            {input(ban.by === 'ip' ? 'IP address' : 'Client ID', ban.value, (value) => setBan({ ...ban, value }), { required: true })}
            {input('Reason', ban.reason, (reason) => setBan({ ...ban, reason }))}
            {input('Duration in seconds', ban.seconds, (seconds) => setBan({ ...ban, seconds }), { type: 'number', hint: 'Empty bans until removed.' })}
          </>
        )}
        {tab === 'users' && (
          <>
            {input('Username', user.username, (username) => setUser({ ...user, username }), { required: true })}
            <Field label="Password" hint="At least 8 characters.">
              {(id) => <PasswordInput id={id} label="Password" required minLength={8} autoComplete="new-password" value={user.password} onChange={(e) => setUser({ ...user, password: e.target.value })} />}
            </Field>
          </>
        )}
        {tab === 'acl' && (
          <>
            <Choice label="Who" value={rule.who} onChange={(who) => setRule({ ...rule, who })} options={[['anyone', 'Anyone'], ['user', 'Username'], ['client', 'Client ID']]} />
            {rule.who !== 'anyone' && input('Name', rule.name, (name) => setRule({ ...rule, name }), { required: true })}
            <Choice label="Effect" value={rule.effect} onChange={(effect) => setRule({ ...rule, effect })} options={[['deny', 'Deny'], ['allow', 'Allow']]} />
            <Choice label="Access" value={rule.access} onChange={(access) => setRule({ ...rule, access })} options={[['all', 'Publish and subscribe'], ['publish', 'Publish'], ['subscribe', 'Subscribe']]} />
            {input('Topic filter', rule.topic, (topic) => setRule({ ...rule, topic }), { required: true, placeholder: 'secret/#' })}
          </>
        )}
        {tab === 'backends' && (
          <>
            <Choice label="Type" value={backend.type} onChange={(type) => setBackend({ type })} options={Object.entries(BACKENDS) as [Backend['type'], string][]} />
            {['http', 'postgres', 'redis'].includes(backend.type) && input('URL', backend.url ?? '', (url) => setBackend({ ...backend, url }), { required: true, placeholder: backend.type === 'http' ? 'https://auth.example.com/mqtt' : `${backend.type}://user:password@127.0.0.1` })}
            {backend.type === 'http' && (
              <Field label="Headers" optional hint="One per line, as Name: value.">{(id) => <TextArea id={id} rows={3} value={headers} onChange={(e) => setHeaders(e.target.value)} />}</Field>
            )}
            {backend.type === 'postgres' && (
              <>
                {input('Password hash query', backend.query ?? '', (query) => setBackend({ ...backend, query }), { placeholder: 'SELECT password_hash FROM mqtt_user WHERE username = $1' })}
                {input('ACL query', backend.acl_query ?? '', (acl_query) => setBackend({ ...backend, acl_query }), { placeholder: 'SELECT username, access, effect, topic FROM mqtt_acl', hint: 'Loaded on Apply.' })}
              </>
            )}
            {backend.type === 'redis' && input('Key prefix', backend.prefix ?? '', (prefix) => setBackend({ ...backend, prefix }), { placeholder: 'mqtt_user:' })}
          </>
        )}
      </FormSheet>
    </>
  )
}
