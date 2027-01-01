import { Radar } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { FormSheet, TextArea } from '@/components/FormSheet'
import { PageHeader } from '@/components/Page'
import { Empty, Failure } from '@/components/Resource'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { DotLabel } from '@/components/ui/dot-label'
import { Field } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { api, type OTelConfig } from '@/lib/api'
import type { BrokerState } from '@/lib/useBroker'
import { useResource } from '@/lib/useResource'
import { fmt } from '@/lib/utils'

export function Telemetry({ broker: { token } }: { broker: BrokerState }) {
  const { data, error, refresh } = useResource(api.otel, token, 3000)
  const [draft, setDraft] = useState<OTelConfig>()
  const [headers, setHeaders] = useState('')
  const edit = () => {
    setHeaders(Object.entries(data!.config.headers ?? {}).map(([k, v]) => `${k}: ${v}`).join('\n'))
    setDraft(data!.config)
  }
  const change = (patch: Partial<OTelConfig>) => setDraft((d) => d && { ...d, ...patch })
  const rows: [string, ReactNode][] = data
    ? [
        ['Exporter', <DotLabel tone={!data.config.enabled ? 'muted' : data.status.last_error ? 'danger' : 'success'}>{!data.config.enabled ? 'Off' : data.status.last_error ? 'Failing' : 'On'}</DotLabel>],
        ['Collector', data.config.endpoint || '–'],
        ['Interval', `${data.config.interval_seconds} s`],
        ['Messages traced', `${Math.round(data.config.sample_ratio * 100)} %`],
        ['Exports', fmt(data.status.exports)],
        ['Spans dropped', fmt(data.status.dropped_spans)],
        ['Last error', data.status.last_error || '–'],
      ]
    : []
  return (
    <>
      <PageHeader
        title="Telemetry"
        description="OpenTelemetry metrics and traces over OTLP HTTP (JSON)."
        action={<Button className="h-9 px-3.5 text-xs" onClick={edit} disabled={!data}>Configure</Button>}
      />
      <Failure text={error} />
      {data ? (
        <Card className="shrink-0">
          <dl className="divide-y divide-edge">
            {rows.map(([label, value]) => (
              <div key={label} className="flex min-h-13 items-center justify-between gap-4 px-5 text-[13px]">
                <dt className="shrink-0 text-muted-foreground">{label}</dt>
                <dd className="min-w-0 truncate">{value}</dd>
              </div>
            ))}
          </dl>
        </Card>
      ) : (
        <Empty loaded={false} icon={Radar} title="" text="" />
      )}
      <FormSheet
        open={!!draft}
        title="OpenTelemetry"
        description="/v1/metrics and /v1/traces are added to the endpoint."
        submit="Save"
        onClose={() => setDraft(undefined)}
        onSubmit={async () => {
          const pairs = headers.split('\n').filter((l) => l.includes(':')).map((l) => [l.slice(0, l.indexOf(':')).trim(), l.slice(l.indexOf(':') + 1).trim()])
          await api.saveOtel({ ...draft!, headers: Object.fromEntries(pairs) })
          await refresh()
        }}
      >
        {draft && (
          <>
            <label className="flex items-center gap-2 text-xs font-medium">
              <input type="checkbox" className="size-4 accent-(--color-primary)" checked={draft.enabled} onChange={(e) => change({ enabled: e.target.checked })} />
              Enabled
            </label>
            <Field label="Collector endpoint">{(id) => <Input id={id} type="url" required={draft.enabled} className="font-mono text-xs" placeholder="http://127.0.0.1:4318" value={draft.endpoint} onChange={(e) => change({ endpoint: e.target.value })} />}</Field>
            <Field label="Service name">{(id) => <Input id={id} maxLength={128} value={draft.service_name} onChange={(e) => change({ service_name: e.target.value })} />}</Field>
            <Field label="Interval (seconds)">{(id) => <Input id={id} type="number" min={1} max={3600} required value={draft.interval_seconds} onChange={(e) => change({ interval_seconds: Number(e.target.value) })} />}</Field>
            <Field label="Share of messages traced" hint="0 to 1.">{(id) => <Input id={id} type="number" min={0} max={1} step={0.01} required value={draft.sample_ratio} onChange={(e) => change({ sample_ratio: Number(e.target.value) })} />}</Field>
            <Field label="Headers" optional hint="One per line, as Name: value. Stored values show as ***.">{(id) => <TextArea id={id} rows={3} value={headers} onChange={(e) => setHeaders(e.target.value)} />}</Field>
          </>
        )}
      </FormSheet>
    </>
  )
}
