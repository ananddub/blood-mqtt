import { FileJson, Layers, Plus, Type } from 'lucide-react'
import { useState } from 'react'
import { Table } from '@/components/DataTable'
import { Choice, FormSheet, TextArea } from '@/components/FormSheet'
import { EmptyState, PageHeader } from '@/components/Page'
import { Button } from '@/components/ui/button'
import { Field } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { api, type Schema } from '@/lib/api'
import type { BrokerState } from '@/lib/useBroker'
import { useResource } from '@/lib/useResource'

const TYPES = { json: 'JSON Schema', avro: 'Avro', protobuf: 'Protobuf' } as const
const SAMPLE = {
  json: '{\n  "type": "object",\n  "required": ["temp"],\n  "properties": { "temp": { "type": "number" } }\n}',
  avro: '{"type":"record","name":"Reading","fields":[{"name":"temp","type":"int"}]}',
  protobuf: 'Base64 of: protoc --include_imports --descriptor_set_out=out.desc your.proto',
}

export function Schemas({ broker: { token } }: { broker: BrokerState }) {
  const { data: schemas, error, refresh } = useResource(api.schemas, token)
  const [draft, setDraft] = useState<Schema>()
  const [existing, setExisting] = useState(false)
  const edit = (s?: Schema) => {
    setExisting(!!s)
    setDraft(s ?? { name: '', type: 'json', definition: '', message: '' })
  }
  const change = (patch: Partial<Schema>) => setDraft((d) => d && { ...d, ...patch })
  const add = <Button className="h-9 gap-1.5 px-3.5 text-xs" onClick={() => edit()} disabled={!schemas}><Plus />New Schema</Button>
  return (
    <>
      <PageHeader title="Schema Registry" description="Payload schemas that rules validate and decode with." action={add} />
      {error && <p role="alert" className="text-xs text-danger">{error}</p>}
      {schemas?.length ? (
        <Table
          itemLabel="schemas"
          chevron
          columns={[{ label: 'Name', icon: Type, className: 'w-[24%]' }, { label: 'Type', icon: Layers, className: 'w-36' }, { label: 'Definition', icon: FileJson, className: 'max-sm:hidden' }]}
          rows={schemas.map((s) => ({
            key: s.name,
            onClick: () => edit(s),
            cells: [<span className="font-medium">{s.name}</span>, TYPES[s.type], <code className="block truncate text-xs text-muted-foreground">{s.definition.replace(/\s+/g, ' ')}</code>],
          }))}
        />
      ) : (
        <EmptyState icon={FileJson} title={schemas ? 'No schemas yet' : 'No data yet'} text={schemas ? 'Register a schema and require it in a rule.' : 'Sign in and wait for the broker to answer.'} action={schemas && add} />
      )}
      <FormSheet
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
            <Field label={draft.type === 'protobuf' ? 'Descriptor set (base64)' : 'Definition'}>
              {(id) => <TextArea id={id} rows={14} required placeholder={SAMPLE[draft.type]} value={draft.definition} onChange={(e) => change({ definition: e.target.value })} />}
            </Field>
          </>
        )}
      </FormSheet>
    </>
  )
}
