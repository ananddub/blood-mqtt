import { FileJson, Layers, Plus, Type } from 'lucide-react'
import { useState } from 'react'
import { Table } from '@/components/DataTable'
import { CodeBlock, CodeEditor, CopyButton, InlineCode } from '@/components/Code'
import { Choice, FormSheet } from '@/components/FormSheet'
import { useStoredView, ViewToggle } from '@/components/ViewToggle'
import { EmptyState, PageHeader } from '@/components/Page'
import { Button } from '@/components/ui/button'
import { Field } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { api, type Schema } from '@/lib/api'
import { formatJson, type CodeLanguage } from '@/lib/code'
import type { BrokerState } from '@/lib/useBroker'
import { useResource } from '@/lib/useResource'

const TYPES = { json: 'JSON Schema', avro: 'Avro', protobuf: 'Protobuf' } as const
const SAMPLE = {
  json: '{\n  "type": "object",\n  "required": ["temp"],\n  "properties": { "temp": { "type": "number" } }\n}',
  avro: '{\n  "type": "record",\n  "name": "Reading",\n  "fields": [{ "name": "temp", "type": "int" }]\n}',
  protobuf: 'Base64 of: protoc --include_imports --descriptor_set_out=out.desc your.proto',
}

// A protobuf definition is base64, everything else is JSON.
const language = (s: Schema): CodeLanguage => (s.type === 'protobuf' ? 'text' : 'json')
const pretty = (s: Schema) => (s.type === 'protobuf' ? s.definition : formatJson(s.definition))

function SchemaCard({ schema: s, onOpen }: { schema: Schema; onOpen: () => void }) {
  return (
    <article className="card-hover relative flex min-w-0 flex-col gap-3 rounded-xl border border-border/80 bg-card p-4">
      <div className="flex items-center gap-3">
        {/* The name's hit area stretches over the whole card. */}
        <button type="button" onClick={onOpen} title={s.name} className="block min-w-0 flex-1 truncate text-left text-sm font-semibold after:absolute after:inset-0 after:rounded-xl">{s.name}</button>
        <span className="shrink-0 text-xs text-muted-foreground">{TYPES[s.type]}</span>
        <CopyButton text={s.definition} className="relative z-10" />
      </div>
      <CodeBlock label={`Definition of ${s.name}`} language={language(s)} code={pretty(s)} copy={false} className="[&_pre]:h-54 [&_pre]:overflow-hidden" />
    </article>
  )
}

export function Schemas({ broker: { token } }: { broker: BrokerState }) {
  const { data: schemas, error, refresh } = useResource(api.schemas, token)
  const [draft, setDraft] = useState<Schema>()
  const [existing, setExisting] = useState(false)
  const [view, setView] = useStoredView('schemas-view')
  const edit = (s?: Schema) => {
    setExisting(!!s)
    setDraft(s ? { ...s, definition: pretty(s) } : { name: '', type: 'json', definition: '', message: '' })
  }
  const change = (patch: Partial<Schema>) => setDraft((d) => d && { ...d, ...patch })
  const add = <Button className="h-9 gap-1.5 px-3.5 text-xs" onClick={() => edit()} disabled={!schemas}><Plus />New Schema</Button>
  return (
    <>
      <PageHeader title="Schema Registry" description="Payload schemas that rules validate and decode with." action={add} />
      {error && <p role="alert" className="text-xs text-danger">{error}</p>}
      {schemas?.length ? (
        <div className="flex shrink-0 justify-end"><ViewToggle view={view} onChange={setView} /></div>
      ) : null}
      {schemas?.length && view === 'grid' ? (
        // The negative margin and padding keep card shadows and focus rings inside the scroll box.
        <div className="-m-1 min-h-80 flex-1 overflow-y-auto p-1">
          <div className="grid gap-4 lg:grid-cols-2 2xl:grid-cols-3">
            {schemas.map((s) => <SchemaCard key={s.name} schema={s} onOpen={() => edit(s)} />)}
          </div>
        </div>
      ) : schemas?.length ? (
        <Table
          itemLabel="schemas"
          chevron
          columns={[{ label: 'Name', icon: Type, className: 'w-[24%]' }, { label: 'Type', icon: Layers, className: 'w-36' }, { label: 'Definition', icon: FileJson, className: 'max-sm:hidden' }]}
          rows={schemas.map((s) => ({
            key: s.name,
            onClick: () => edit(s),
            cells: [
              <span className="block min-w-0">
                <span className="block truncate font-medium" title={s.name}>{s.name}</span>
                {/* The definition column is hidden on phones. */}
                <InlineCode code={s.definition} language={language(s)} className="mt-0.5 font-normal sm:hidden" />
              </span>,
              TYPES[s.type],
              <InlineCode code={s.definition} language={language(s)} />,
            ],
          }))}
        />
      ) : (
        <EmptyState icon={FileJson} title={schemas ? 'No schemas yet' : 'No data yet'} text={schemas ? 'Register a schema and require it in a rule.' : 'Sign in and wait for the broker to answer.'} action={schemas && add} />
      )}
      <FormSheet
        wide
        open={!!draft}
        title={existing ? `Schema ${draft?.name}` : 'New schema'}
        description="Rules can require it, or call schema_check and schema_decode."
        submit="Save schema"
        onClose={() => setDraft(undefined)}
        onSubmit={async () => { await api.saveSchema(draft!); await refresh() }}
        onDelete={existing ? async () => { await api.removeSchema(draft!.name); await refresh() } : undefined}
      >
        {draft && (
          <>
            <Field label="Name">{(id) => <Input id={id} required readOnly={existing} pattern="[A-Za-z0-9_.\-]+" maxLength={64} value={draft.name} onChange={(e) => change({ name: e.target.value })} />}</Field>
            <Choice label="Type" value={draft.type} onChange={(type) => change({ type })} options={[['json', TYPES.json], ['avro', TYPES.avro], ['protobuf', TYPES.protobuf]]} />
            {draft.type === 'protobuf' && (
              <Field label="Message name">{(id) => <Input id={id} required className="font-mono text-xs" placeholder="package.Reading" value={draft.message ?? ''} onChange={(e) => change({ message: e.target.value })} />}</Field>
            )}
            <CodeEditor
              label={draft.type === 'protobuf' ? 'Descriptor set (base64)' : 'Definition'}
              language={language(draft)}
              rows={14}
              placeholder={SAMPLE[draft.type]}
              value={draft.definition}
              onChange={(definition) => change({ definition })}
              actions={draft.type !== 'protobuf' && <button type="button" className="rounded-md px-1.5 text-[11px] font-medium text-muted-foreground hover:text-foreground" onClick={() => change({ definition: formatJson(draft.definition) })}>Format</button>}
            />
          </>
        )}
      </FormSheet>
    </>
  )
}
