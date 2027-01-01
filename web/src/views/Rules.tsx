import { Activity, CircleX, Hash, Plus, Send, Type, Workflow, Play } from 'lucide-react'
import { useState } from 'react'
import { Table } from '@/components/DataTable'
import { Choice, FormSheet, TextArea } from '@/components/FormSheet'
import { EmptyState, PageHeader } from '@/components/Page'
import { Button } from '@/components/ui/button'
import { DotLabel } from '@/components/ui/dot-label'
import { Field } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { api, type Action, type Bridge, type Rule, type RuleTest, type RuleView } from '@/lib/api'
import { KINDS } from '@/lib/kinds'
import { BrandIcon } from '@/components/BrandIcon'
import type { BrokerState } from '@/lib/useBroker'
import { useResource } from '@/lib/useResource'
import { fmt } from '@/lib/utils'

const NEW: Rule = { id: '', sql: 'SELECT payload.temp AS temp, clientid\nFROM "sensors/#"\nWHERE payload.temp > 30', enabled: true, actions: [], fallback: [] }

function Actions({ title, hint, value, bridges, onChange }: { title: string; hint: string; value: Action[]; bridges: Bridge[]; onChange: (next: Action[]) => void }) {
  const set = (i: number, patch: Partial<Action>) => onChange(value.map((a, n) => (n === i ? { ...a, ...patch } : a)))
  return (
    <fieldset className="flex flex-col gap-3">
      <legend className="mb-1 text-xs font-medium">{title}</legend>
      <p className="text-[11px] text-muted-foreground">{hint}</p>
      {value.map((a, i) => (
        <div key={i} className="flex flex-col gap-3 rounded-lg border border-border bg-card/60 p-3">
          <Choice label="Action" value={a.type} onChange={(type) => set(i, { type })} options={[['bridge', 'Send to a connector'], ['republish', 'Republish over MQTT']]} />
          {a.type === 'bridge' ? (
            <Choice label="Connector" required icon={bridges.filter((b) => b.name === a.bridge).map((b) => <BrandIcon key={b.name} kind={b.kind} className="size-4" />)[0]} value={a.bridge ?? ''} onChange={(bridge) => set(i, { bridge })} options={[['', bridges.length ? 'Choose…' : 'Add a connector first'], ...bridges.map((b) => [b.name, `${b.name} (${KINDS[b.kind]?.label ?? b.kind})`] as const)]} />
          ) : (
            <Field label="Topic" hint="${field} is replaced, e.g. alerts/${clientid}.">
              {(id) => <Input id={id} required className="font-mono text-xs" value={a.topic ?? ''} onChange={(e) => set(i, { topic: e.target.value })} />}
            </Field>
          )}
          <Field label="Payload" optional hint="Empty sends the selected fields as JSON.">
            {(id) => <Input id={id} className="font-mono text-xs" value={a.payload ?? ''} onChange={(e) => set(i, { payload: e.target.value })} />}
          </Field>
          <Button variant="ghost" size="sm" className="self-end" onClick={() => onChange(value.filter((_, n) => n !== i))}>Remove action</Button>
        </div>
      ))}
      <Button variant="outline" size="sm" className="self-start" onClick={() => onChange([...value, { type: 'bridge', bridge: bridges[0]?.name }])}><Plus />Add action</Button>
    </fieldset>
  )
}

function Tester({ sql, schema }: { sql: string; schema?: string }) {
  const [sample, setSample] = useState({ topic: 'sensors/kitchen', payload: '{"temp": 42}', clientid: 'device-1', username: 'alice' })
  const [result, setResult] = useState<RuleTest>()
  const [failure, setFailure] = useState('')
  const run = async () => {
    setFailure('')
    setResult(undefined)
    try {
      setResult(await api.testRule({ ...sample, sql, schema }))
    } catch (e) {
      setFailure(e instanceof Error ? e.message : String(e))
    }
  }
  const input = (key: 'topic' | 'clientid' | 'username', label: string) => (
    <Field label={label}>
      {(id) => <Input id={id} className="font-mono text-xs" value={sample[key]} onChange={(e) => setSample({ ...sample, [key]: e.target.value })} />}
    </Field>
  )
  return (
    <fieldset className="flex flex-col gap-3 rounded-lg border border-dashed border-border p-3">
      <legend className="px-1 text-xs font-medium">SQL tester</legend>
      {input('topic', 'Sample topic')}
      <Field label="Sample payload">{(id) => <TextArea id={id} rows={3} value={sample.payload} onChange={(e) => setSample({ ...sample, payload: e.target.value })} />}</Field>
      <div className="grid grid-cols-2 gap-3">{input('clientid', 'Client ID')}{input('username', 'Username')}</div>
      <Button variant="outline" className="h-9" onClick={run}><Play />Test SQL</Button>
      {failure && <p role="alert" className="text-xs text-danger">{failure}</p>}
      {result && (result.matched
        ? <>
            {result.note && <p role="status" className="text-[11px] text-muted-foreground">{result.note}</p>}
            <pre aria-label="Rule output" className="overflow-x-auto rounded-md border border-primary/30 bg-primary/5 p-3 text-xs text-primary">{JSON.stringify(result.outputs ?? result.output, null, 2)}</pre>
          </>
        : <p role="status" className="text-xs text-warning">No match: {result.reason}</p>)}
    </fieldset>
  )
}

const summary = (r: Rule) => (r.actions ?? []).map((a) => (a.type === 'bridge' ? a.bridge : `→ ${a.topic}`)).join(', ') || '–'

export function Rules({ broker: { token, bridges } }: { broker: BrokerState }) {
  const { data: rules, error, refresh } = useResource(api.rules, token, 3000)
  const { data: schemas } = useResource(api.schemas, token)
  const [draft, setDraft] = useState<Rule>()
  const [existing, setExisting] = useState(false)
  const edit = (r: RuleView | undefined) => {
    setExisting(!!r)
    setDraft(r ? { id: r.id, sql: r.sql, enabled: r.enabled, schema: r.schema, actions: r.actions ?? [], fallback: r.fallback ?? [] } : NEW)
  }
  const change = (patch: Partial<Rule>) => setDraft((d) => d && { ...d, ...patch })
  const add = <Button className="h-9 gap-1.5 px-3.5 text-xs" onClick={() => edit(undefined)} disabled={!rules}><Plus />New Rule</Button>
  return (
    <>
      <PageHeader title="Rules" description="SQL rules that filter, transform and route published messages." action={add} />
      {error && <p role="alert" className="text-xs text-danger">{error}</p>}
      {rules?.length ? (
        <Table
          itemLabel="rules"
          chevron
          columns={[
            { label: 'Rule', icon: Type, className: 'w-[14%] max-sm:w-auto' },
            { label: 'SQL', icon: Hash, className: 'max-sm:hidden' },
            { label: 'Actions', icon: Workflow, className: 'w-[18%] max-lg:hidden' },
            { label: 'Passed', icon: Send, className: 'w-28 max-md:hidden' },
            { label: 'Failed', icon: CircleX, className: 'w-24 max-md:hidden' },
            { label: 'Status', icon: Activity, className: 'w-28' },
          ]}
          rows={rules.map((r) => ({
            key: r.id,
            onClick: () => edit(r),
            cells: [
              <span className="font-medium" title={r.id}>{r.id}</span>,
              <code className="block truncate text-xs" title={r.sql}>{r.sql.replace(/\s+/g, ' ')}</code>,
              <span className="block truncate" title={summary(r)}>{summary(r)}</span>,
              <span title={`${r.matched} matched the topic`}>{fmt(r.passed)}</span>,
              <span className={r.failed + r.errors + r.invalid ? 'text-danger' : undefined} title={r.last_error}>{fmt(r.failed + r.errors + r.invalid)}</span>,
              <DotLabel tone={r.enabled ? 'success' : 'muted'}>{r.enabled ? 'Enabled' : 'Disabled'}</DotLabel>,
            ],
          }))}
        />
      ) : (
        <EmptyState icon={Workflow} title={rules ? 'No rules yet' : 'No data yet'} text={rules ? 'Create a rule to route messages with SQL.' : 'Sign in and wait for the broker to answer.'} action={rules && add} />
      )}
      <FormSheet
        open={!!draft}
        title={existing ? `Rule ${draft?.id}` : 'New rule'}
        description="SELECT or FOREACH … FROM &quot;topic filter&quot; WHERE …"
        submit={existing ? 'Save rule' : 'Create rule'}
        onClose={() => setDraft(undefined)}
        onSubmit={async () => {
          await (existing ? api.updateRule : api.createRule)(draft!)
          await refresh()
        }}
        onDelete={existing ? async () => { await api.removeRule(draft!.id); await refresh() } : undefined}
      >
        {draft && (
          <>
            {!existing && (
              <Field label="ID" optional>{(id) => <Input id={id} pattern="[A-Za-z0-9_.\-]+" maxLength={64} placeholder="high-temperature" value={draft.id} onChange={(e) => change({ id: e.target.value })} />}</Field>
            )}
            <Field label="SQL">{(id) => <TextArea id={id} rows={5} required value={draft.sql} onChange={(e) => change({ sql: e.target.value })} />}</Field>
            <p className="text-[11px] text-muted-foreground">
              Also: CASE … END, IN, IS NULL, LIKE, =~, BETWEEN; FOREACH payload.list AS x DO … INCASE … FROM …; GROUP BY clientid, TumblingWindow(ss, 10) with count, sum, avg, min, max, first, last.
            </p>
            <label className="flex items-center gap-2 text-xs font-medium">
              <input type="checkbox" className="size-4 accent-(--color-primary)" checked={draft.enabled} onChange={(e) => change({ enabled: e.target.checked })} />
              Enabled
            </label>
            <Choice label="Require schema" value={draft.schema ?? ''} onChange={(schema) => change({ schema })} options={[['', 'None'], ...(schemas ?? []).map((s) => [s.name, s.name] as const)]} />
            <Tester sql={draft.sql} schema={draft.schema} />
            <Actions title="Actions" hint="Run for every message the statement selects." value={draft.actions ?? []} bridges={bridges ?? []} onChange={(actions) => change({ actions })} />
            <Actions title="Fallback / dead letter" hint="Run when a connector gives up. ${error} and ${bridge} name the failure." value={draft.fallback ?? []} bridges={bridges ?? []} onChange={(fallback) => change({ fallback })} />
          </>
        )}
      </FormSheet>
    </>
  )
}
