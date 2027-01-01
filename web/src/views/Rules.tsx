import { Activity, CircleX, Hash, Plus, Send, Type, Workflow } from 'lucide-react'
import { useState } from 'react'
import { Table } from '@/components/DataTable'
import { CodeBlock, CodeEditor, CopyButton, InlineCode } from '@/components/Code'
import { Choice, FormSheet } from '@/components/FormSheet'
import { RuleTester, type Sample } from '@/components/RuleTester'
import { useStoredView, ViewToggle } from '@/components/ViewToggle'
import { EmptyState, PageHeader } from '@/components/Page'
import { Button } from '@/components/ui/button'
import { DotLabel } from '@/components/ui/dot-label'
import { Field } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { api, type Action, type Bridge, type Rule, type RuleView } from '@/lib/api'
import { KINDS } from '@/lib/kinds'
import { BrandIcon } from '@/components/BrandIcon'
import type { BrokerState } from '@/lib/useBroker'
import { useResource } from '@/lib/useResource'
import { cn, fmt } from '@/lib/utils'

const SAMPLE: Sample = { topic: 'sensors/kitchen', payload: '{ "temp": 42 }', clientid: 'device-1', username: 'alice' }

// Each starter comes with a sample message it matches, so Test SQL shows output at once.
const TEMPLATES: { name: string; sql: string; sample: Sample }[] = [
  { name: 'Filter', sql: 'SELECT payload.temp AS temp, clientid\nFROM "sensors/#"\nWHERE payload.temp > 30', sample: SAMPLE },
  { name: 'Transform', sql: 'SELECT\n  upper(clientid) AS device,\n  payload.temp * 1.8 + 32 AS fahrenheit,\n  sha256(username) AS user_hash\nFROM "sensors/#"', sample: SAMPLE },
  { name: 'Case', sql: "SELECT\n  CASE WHEN payload.temp > 40 THEN 'critical' ELSE 'ok' END AS level,\n  topic\nFROM \"sensors/#\"", sample: SAMPLE },
  { name: 'For each', sql: 'FOREACH payload.readings AS r\nDO r.name AS name, r.value AS value\nINCASE r.value > 0\nFROM "batch/#"', sample: { ...SAMPLE, topic: 'batch/line-1', payload: '{\n  "readings": [\n    { "name": "a", "value": 1 },\n    { "name": "b", "value": 0 }\n  ]\n}' } },
  { name: 'Window', sql: 'SELECT clientid, count(*) AS messages, avg(payload.temp) AS avg_temp\nFROM "sensors/#"\nGROUP BY clientid, TumblingWindow(ss, 10)', sample: SAMPLE },
]
const NEW: Rule = { id: '', sql: TEMPLATES[0].sql, enabled: true, actions: [], fallback: [] }

const failures = (r: RuleView) => r.failed + r.errors + r.invalid
const status = (r: RuleView) => <DotLabel tone={r.enabled ? 'success' : 'muted'}>{r.enabled ? 'Enabled' : 'Disabled'}</DotLabel>

function RuleCard({ rule: r, onOpen }: { rule: RuleView; onOpen: () => void }) {
  return (
    <article className="card-hover relative flex min-w-0 flex-col gap-3 rounded-xl border border-border/80 bg-card p-4">
      <div className="flex items-center gap-3">
        {/* The name's hit area stretches over the whole card. */}
        <button type="button" onClick={onOpen} title={r.id} className="block min-w-0 flex-1 truncate text-left text-sm font-semibold after:absolute after:inset-0 after:rounded-xl">{r.id}</button>
        <span className="shrink-0 text-xs">{status(r)}</span>
        <CopyButton text={r.sql} className="relative z-10" />
      </div>
      <CodeBlock label={`SQL of ${r.id}`} language="sql" code={r.sql} copy={false} className="[&_pre]:h-34 [&_pre]:overflow-hidden" />
      <dl className="mt-auto grid grid-cols-[minmax(0,1fr)_4rem_4rem] gap-2 border-t border-border/70 pt-3">
        {([['Actions', summary(r), ''], ['Passed', fmt(r.passed), ''], ['Failed', fmt(failures(r)), failures(r) ? 'text-danger' : '']] as const).map(([label, value, tone]) => (
          <div key={label} className="min-w-0">
            <dt className="truncate text-[11px] text-muted-foreground">{label}</dt>
            <dd className={cn('truncate text-sm font-medium', tone)} title={value}>{value}</dd>
          </div>
        ))}
      </dl>
    </article>
  )
}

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

const summary = (r: Rule) => (r.actions ?? []).map((a) => (a.type === 'bridge' ? a.bridge : `→ ${a.topic}`)).join(', ') || '–'

export function Rules({ broker: { token, bridges } }: { broker: BrokerState }) {
  const { data: rules, error, refresh } = useResource(api.rules, token, 3000)
  const { data: schemas } = useResource(api.schemas, token)
  const [draft, setDraft] = useState<Rule>()
  const [existing, setExisting] = useState(false)
  const [sample, setSample] = useState(SAMPLE)
  const [view, setView] = useStoredView('rules-view')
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
        <div className="flex shrink-0 justify-end"><ViewToggle view={view} onChange={setView} /></div>
      ) : null}
      {rules?.length && view === 'grid' ? (
        // The negative margin and padding keep card shadows and focus rings inside the scroll box.
        <div className="-m-1 min-h-80 flex-1 overflow-y-auto p-1">
          <div className="grid gap-4 lg:grid-cols-2 2xl:grid-cols-3">
            {rules.map((r) => <RuleCard key={r.id} rule={r} onOpen={() => edit(r)} />)}
          </div>
        </div>
      ) : rules?.length ? (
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
              <span className="block min-w-0">
                <span className="block truncate font-medium" title={r.id}>{r.id}</span>
                {/* The SQL column is hidden on phones. */}
                <InlineCode code={r.sql} language="sql" className="mt-0.5 font-normal sm:hidden" />
              </span>,
              <InlineCode code={r.sql} language="sql" />,
              <span className="block truncate" title={summary(r)}>{summary(r)}</span>,
              <span title={`${r.matched} matched the topic`}>{fmt(r.passed)}</span>,
              <span className={failures(r) ? 'text-danger' : undefined} title={r.last_error}>{fmt(failures(r))}</span>,
              status(r),
            ],
          }))}
        />
      ) : (
        <EmptyState icon={Workflow} title={rules ? 'No rules yet' : 'No data yet'} text={rules ? 'Create a rule to route messages with SQL.' : 'Sign in and wait for the broker to answer.'} action={rules && add} />
      )}
      <FormSheet
        wide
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
            <div className="flex flex-col gap-2">
              <div role="group" aria-label="SQL templates" className="flex flex-wrap items-center gap-1.5">
                <span className="mr-1 text-[11px] text-muted-foreground">Templates</span>
                {TEMPLATES.map((t) => (
                  <button key={t.name} type="button" aria-pressed={draft.sql === t.sql} onClick={() => { change({ sql: t.sql }); setSample(t.sample) }} className="h-6 rounded-full border border-border px-2.5 text-[11px] font-medium text-muted-foreground transition-colors duration-150 hover:border-primary/50 hover:text-foreground aria-pressed:border-primary/60 aria-pressed:bg-primary/10 aria-pressed:text-primary">
                    {t.name}
                  </button>
                ))}
              </div>
              <CodeEditor label="SQL" language="sql" rows={6} value={draft.sql} onChange={(sql) => change({ sql })} />
              <p className="text-[11px] text-muted-foreground">
                Suggestions appear as you type (Ctrl+Space lists all). Also: IN, IS NULL, LIKE, =~, BETWEEN; SlidingWindow and CountWindow; count, sum, avg, min, max, first, last.
              </p>
            </div>
            <label className="flex items-center gap-2 text-xs font-medium">
              <input type="checkbox" className="size-4 accent-(--color-primary)" checked={draft.enabled} onChange={(e) => change({ enabled: e.target.checked })} />
              Enabled
            </label>
            <Choice label="Require schema" value={draft.schema ?? ''} onChange={(schema) => change({ schema })} options={[['', 'None'], ...(schemas ?? []).map((s) => [s.name, s.name] as const)]} />
            <RuleTester sql={draft.sql} schema={draft.schema} sample={sample} onChange={setSample} />
            <Actions title="Actions" hint="Run for every message the statement selects." value={draft.actions ?? []} bridges={bridges ?? []} onChange={(actions) => change({ actions })} />
            <Actions title="Fallback / dead letter" hint="Run when a connector gives up. ${error} and ${bridge} name the failure." value={draft.fallback ?? []} bridges={bridges ?? []} onChange={(fallback) => change({ fallback })} />
          </>
        )}
      </FormSheet>
    </>
  )
}
