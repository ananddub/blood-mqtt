import { CircleAlert, CircleCheck, LoaderCircle, PlugZap } from 'lucide-react'
import { useState, type CSSProperties } from 'react'
import { api, type BridgeInput, type Kind, type RedisMode } from '@/lib/api'
import { KINDS } from '@/lib/kinds'
import { cn } from '@/lib/utils'
import { BrandTile } from './BrandIcon'
import { Button } from './ui/button'
import { Field } from './ui/form'
import { Input } from './ui/input'
import { Sheet, SheetBody, SheetContent, SheetFooter, SheetHeader } from './ui/sheet'

type Preset = {
  kind: Kind
  blurb: string
  url: string
  target?: { label: string; placeholder: string; required: boolean; hint?: string }
  /** One short line under the URL. */
  note?: string
}

const PRESETS: Preset[] = [
  { kind: 'webhook', blurb: 'POST each message as JSON', url: 'https://hooks.example.com/mqtt', note: 'Test sends one request marked X-Blood-MQTT-Test.' },
  { kind: 'kafka', blurb: 'Produce to a topic, keyed by MQTT topic', url: 'kafka://127.0.0.1:9092', target: { label: 'Kafka topic', placeholder: 'mqtt-events', required: true }, note: 'Use kafkas:// for TLS and user:password@ for SASL PLAIN.' },
  { kind: 'rabbitmq', blurb: 'Publish to an exchange with confirms', url: 'amqp://user:password@127.0.0.1:5672/', target: { label: 'Exchange', placeholder: 'amq.topic', required: false }, note: 'The routing key is the MQTT topic with dots for slashes.' },
  { kind: 'postgres', blurb: 'Insert topic and payload rows', url: 'postgres://user:password@127.0.0.1:5432/iot', target: { label: 'Table', placeholder: 'readings', required: true, hint: 'Columns: topic text, payload text.' } },
  { kind: 'redis', blurb: 'Publish, add to a stream or push to a list', url: 'redis://127.0.0.1:6379/0', target: { label: 'Channel prefix', placeholder: 'mqtt', required: false } },
  { kind: 'nats', blurb: 'Publish to a subject', url: 'nats://127.0.0.1:4222', target: { label: 'Subject prefix', placeholder: 'mqtt', required: false } },
  { kind: 'mqtt', blurb: 'Republish to another MQTT broker', url: 'mqtt://user:password@broker.example.com:1883', target: { label: 'Topic prefix', placeholder: 'site-a', required: false } },
  { kind: 'mysql', blurb: 'Insert topic and payload rows', url: 'mysql://user:password@127.0.0.1:3306/iot', target: { label: 'Table', placeholder: 'readings', required: true, hint: 'Columns: topic text, payload text.' }, note: 'Add ?tls=true for TLS.' },
  { kind: 'timescaledb', blurb: 'Insert timestamped rows into a hypertable', url: 'postgres://user:password@127.0.0.1:5432/iot', target: { label: 'Table', placeholder: 'readings', required: true, hint: 'Columns: time timestamptz, topic text, payload text.' } },
  { kind: 'mongodb', blurb: 'Insert one document per message', url: 'mongodb://user:password@127.0.0.1:27017/iot?authSource=admin', target: { label: 'Collection', placeholder: 'readings', required: true }, note: 'The path names the database.' },
  { kind: 'clickhouse', blurb: 'Insert rows over the HTTP interface', url: 'http://default:password@127.0.0.1:8123', target: { label: 'Table', placeholder: 'iot.readings', required: true, hint: 'Columns: topic, payload; optionally clientid, qos.' } },
  { kind: 'influxdb', blurb: 'Write points with the line protocol', url: 'http://TOKEN@127.0.0.1:8086?org=my-org', target: { label: 'Bucket', placeholder: 'mqtt', required: true }, note: 'Numeric payloads are also stored as the field value.' },
  { kind: 'elasticsearch', blurb: 'Index one document per message', url: 'https://user:password@127.0.0.1:9200', target: { label: 'Index', placeholder: 'mqtt', required: true } },
  { kind: 'opensearch', blurb: 'Index one document per message', url: 'https://user:password@127.0.0.1:9200', target: { label: 'Index', placeholder: 'mqtt', required: true } },
  { kind: 's3', blurb: 'Store each payload as an object', url: 'https://ACCESS_KEY:SECRET_KEY@s3.amazonaws.com?region=us-east-1', target: { label: 'Bucket or bucket/prefix', placeholder: 'my-bucket/mqtt', required: true }, note: 'Path-style requests, signed with SigV4. Percent-encode / in the secret.' },
]

const GROUPS: { title: string; kinds: Kind[] }[] = [
  { title: 'Messaging and HTTP', kinds: ['webhook', 'mqtt', 'kafka', 'rabbitmq', 'nats', 'redis'] },
  { title: 'Databases', kinds: ['postgres', 'mysql', 'timescaledb', 'mongodb', 'clickhouse', 'influxdb'] },
  { title: 'Search and storage', kinds: ['elasticsearch', 'opensearch', 's3'] },
]

/** Kinds reached over HTTP, which can send extra headers. */
const HTTP_KINDS: Kind[] = ['webhook', 'clickhouse', 'influxdb', 'elasticsearch', 'opensearch', 's3']

const MODES: { value: RedisMode; label: string }[] = [
  { value: 'publish', label: 'Publish to a channel' },
  { value: 'stream', label: 'Add to a stream (XADD)' },
  { value: 'list', label: 'Push to a list (RPUSH)' },
]

/** `Name: value` lines; throws on a line without a colon. */
function parseHeaders(text: string) {
  const out: Record<string, string> = {}
  for (const line of text.split('\n').filter((l) => l.trim())) {
    const colon = line.indexOf(':')
    if (colon < 1) throw new Error('Write each header as Name: value')
    out[line.slice(0, colon).trim()] = line.slice(colon + 1).trim()
  }
  return out
}

function Form({ preset, onBack, onCreated }: { preset: Preset; onBack: () => void; onCreated: () => void }) {
  const [form, setForm] = useState({ name: '', url: '', target: '' })
  const [mode, setMode] = useState<RedisMode>('publish')
  const [headers, setHeaders] = useState('')
  const keyed = preset.kind === 'redis' && mode !== 'publish'
  const target = keyed ? { label: mode === 'stream' ? 'Stream key' : 'List key', placeholder: 'mqtt:events', required: true } : preset.target
  const [status, setStatus] = useState<{ ok: boolean; text: string }>()
  const [busy, setBusy] = useState<'test' | 'create'>()
  const input = (): BridgeInput => ({
    ...form,
    kind: preset.kind,
    name: form.name.trim(),
    url: form.url.trim(),
    target: form.target.trim(),
    ...(preset.kind === 'redis' && { mode }),
    ...(HTTP_KINDS.includes(preset.kind) && headers.trim() && { headers: parseHeaders(headers) }),
  })
  const run = async (action: 'test' | 'create', work: () => Promise<void>) => {
    setBusy(action)
    setStatus(undefined)
    try {
      await work()
    } catch (e) {
      setStatus({ ok: false, text: e instanceof Error ? e.message : String(e) })
    }
    setBusy(undefined)
  }
  const field = (key: keyof typeof form, label: string, placeholder: string, { optional, pattern, hint }: { optional?: boolean; pattern?: string; hint?: string } = {}) => (
    <Field label={label} optional={optional} hint={hint}>
      {(id) => (
        <Input
          id={id}
          className={key === 'name' ? undefined : 'font-mono text-xs'}
          required={!optional}
          pattern={pattern}
          maxLength={key === 'name' ? 64 : undefined}
          placeholder={placeholder}
          autoComplete="off"
          spellCheck={false}
          value={form[key]}
          onChange={(e) => {
            setForm({ ...form, [key]: e.target.value })
            setStatus(undefined)
          }}
        />
      )}
    </Field>
  )
  return (
    <form
      className="flex min-h-0 flex-1 flex-col"
      onSubmit={(e) => {
        e.preventDefault()
        const test = (e.nativeEvent as SubmitEvent).submitter?.getAttribute('value') === 'test'
        run(test ? 'test' : 'create', async () => {
          if (test) {
            const r = await api.test(input())
            setStatus({ ok: true, text: `Connected to ${r.endpoint} in ${r.latency_ms} ms.` })
          } else {
            await api.create(input())
            onCreated()
          }
        })
      }}
    >
      <SheetBody>
        <div className="flex items-center gap-3 rounded-xl border border-border bg-card p-3">
          <BrandTile kind={preset.kind} />
          <div className="min-w-0 flex-1">
            <p className="truncate text-sm font-semibold">{KINDS[preset.kind].label}</p>
            <p className="text-xs leading-5 text-muted-foreground">{preset.blurb}</p>
          </div>
          <Button variant="ghost" size="sm" onClick={onBack} aria-label="Change connector type">Change</Button>
        </div>
        {field('name', 'Name', 'my-connector', { pattern: '[A-Za-z0-9_.\\-]+' })}
        {field('url', 'URL', preset.url, { hint: preset.note })}
        {preset.kind === 'redis' && (
          <Field label="Mode">
            {(id) => (
              <select id={id} value={mode} onChange={(e) => { setMode(e.target.value as RedisMode); setStatus(undefined) }} className="h-9 w-full rounded-md border border-input bg-card px-2 text-[13px] outline-none focus:border-primary focus:ring-2 focus:ring-primary/30">
                {MODES.map((m) => <option key={m.value} value={m.value}>{m.label}</option>)}
              </select>
            )}
          </Field>
        )}
        {target && field('target', target.label, target.placeholder, { optional: !target.required, hint: target.hint })}
        {HTTP_KINDS.includes(preset.kind) && (
          <Field label="Headers" optional hint="One per line, as Name: value.">
            {(id) => (
              <textarea id={id} rows={3} value={headers} spellCheck={false} placeholder="Authorization: Bearer …" onChange={(e) => { setHeaders(e.target.value); setStatus(undefined) }} className="w-full min-w-0 rounded-md border border-input bg-card px-3 py-2 font-mono text-xs outline-none placeholder:text-muted-foreground/60 focus:border-primary focus:ring-2 focus:ring-primary/30" />
            )}
          </Field>
        )}
      </SheetBody>
      <SheetFooter className="flex-col items-stretch gap-3">
        {status && (
          <p role="status" className={cn('flex max-h-24 items-start gap-2 overflow-y-auto rounded-md border px-3 py-2 text-xs leading-5 [overflow-wrap:anywhere]', status.ok ? 'border-primary/30 bg-primary/10 text-primary' : 'border-danger/30 bg-danger/10 text-danger')}>
            {status.ok ? <CircleCheck className="mt-0.5 size-4 shrink-0" /> : <CircleAlert className="mt-0.5 size-4 shrink-0" />}
            <span className="min-w-0">{status.text}</span>
          </p>
        )}
        <div className="flex items-center justify-between gap-2">
          {/* The first submit button in the form, so Enter tests and never creates. */}
          <Button type="submit" variant="outline" size="icon" className="w-9" value="test" disabled={!!busy} aria-label="Test connection" title="Test connection">
            {busy === 'test' ? <LoaderCircle className="animate-spin" /> : <PlugZap />}
          </Button>
          <Button type="submit" value="create" disabled={!!busy}>
            {busy === 'create' && <LoaderCircle className="animate-spin" />}Create connector
          </Button>
        </div>
      </SheetFooter>
    </form>
  )
}

export function ConnectorGallery({ open, onClose, onCreated }: { open: boolean; onClose: () => void; onCreated: () => void }) {
  const [preset, setPreset] = useState<Preset>()
  const close = () => {
    setPreset(undefined)
    onClose()
  }
  return (
    <Sheet open={open} onClose={close}>
      <SheetContent>
        <SheetHeader
          title={preset ? `New ${KINDS[preset.kind].label} connector` : 'Add connector'}
          description={preset ? 'Rules decide which messages go to it.' : 'Choose a destination. Rules decide which messages go to it.'}
        />
        {preset ? (
          <Form preset={preset} onBack={() => setPreset(undefined)} onCreated={() => { close(); onCreated() }} />
        ) : (
          <SheetBody>
            {GROUPS.map((group) => (
              <section key={group.title}>
                <h3 className="mb-2.5 text-xs font-medium text-muted-foreground">{group.title}</h3>
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  {PRESETS.filter((p) => group.kinds.includes(p.kind)).map((p) => (
                    <button
                      key={p.kind}
                      type="button"
                      onClick={() => setPreset(p)}
                      style={{ '--brand': KINDS[p.kind].color } as CSSProperties}
                      className="group relative flex flex-col gap-3 overflow-hidden rounded-xl border border-border bg-card p-4 text-left transition-colors duration-150 outline-none hover:border-[color-mix(in_srgb,var(--brand)_55%,transparent)] focus-visible:ring-2 focus-visible:ring-primary/60"
                    >
                      <span aria-hidden className="pointer-events-none absolute inset-0 bg-[radial-gradient(circle_at_20%_20%,color-mix(in_srgb,var(--brand)_14%,transparent),transparent_65%)] opacity-0 transition-opacity duration-200 group-hover:opacity-100 group-focus-visible:opacity-100" />
                      <span className="relative flex items-center gap-3">
                        <BrandTile kind={p.kind} />
                        <span className="min-w-0 truncate text-sm font-semibold">{KINDS[p.kind].label}</span>
                      </span>
                      <span className="relative line-clamp-2 min-h-10 text-xs leading-5 text-muted-foreground">{p.blurb}</span>
                    </button>
                  ))}
                </div>
              </section>
            ))}
          </SheetBody>
        )}
      </SheetContent>
    </Sheet>
  )
}
