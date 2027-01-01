import { Copy, FileJson, Layers, Pencil, Plus, Trash2, Type } from 'lucide-react'
import { useState } from 'react'
import { Table } from '@/components/DataTable'
import { CodeEditor, InlineCode, copyText } from '@/components/Code'
import { Choice, FormSheet } from '@/components/FormSheet'
import { DeleteSheet } from '@/components/DeleteSheet'
import { ResourceCard } from '@/components/ResourceCard'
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

function SchemaCard({ schema: s, onOpen, onDelete }: { schema: Schema; onOpen: () => void; onDelete: () => void }) {
  return (
    <ResourceCard
      icon={<FileJson className="size-5" />}
      name={s.name}
      subtitle={TYPES[s.type]}
      onOpen={onOpen}
      actions={[
        { label: 'Edit', icon: Pencil, onSelect: onOpen },
        // After the menu has closed, so it no longer holds the focus.
        { label: 'Copy', icon: Copy, onSelect: () => setTimeout(() => copyText(s.definition), 200) },
        { label: 'Delete', icon: Trash2, onSelect: onDelete, destructive: true },
      ]}
    >
      <InlineCode code={s.definition} language={language(s)} />
    </ResourceCard>
  )
}

export function Schemas({ broker: { token } }: { broker: BrokerState }) {
  const { data: schemas, error, refresh } = useResource(api.schemas, token)
  const [draft, setDraft] = useState<Schema>()
  const [existing, setExisting] = useState(false)
  const [removing, setRemoving] = useState<string>()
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
          <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
            {schemas.map((s) => <SchemaCard key={s.name} schema={s} onOpen={() => edit(s)} onDelete={() => setRemoving(s.name)} />)}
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
      <DeleteSheet kind="schema" note="Rules that require it will stop matching." name={removing} remove={api.removeSchema} onClose={() => setRemoving(undefined)} onDeleted={refresh} />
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
