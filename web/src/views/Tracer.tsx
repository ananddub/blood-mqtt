import { Clock, FileText, Hash, Logs, Plus, Square, Tag, User } from 'lucide-react'
import { useCallback, useState } from 'react'
import { Table } from '@/components/DataTable'
import { FormSheet } from '@/components/FormSheet'
import { PageHeader, Pills } from '@/components/Page'
import { Empty, Failure, errorText } from '@/components/Resource'
import { Button } from '@/components/ui/button'
import { Field } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { api } from '@/lib/api'
import type { BrokerState } from '@/lib/useBroker'
import { useResource } from '@/lib/useResource'

export function Tracer({ broker: { token } }: { broker: BrokerState }) {
  const traces = useResource(api.traces, token, 3000)
  const [picked, setPicked] = useState('')
  // A stopped trace leaves the first of the others showing.
  const trace = traces.data?.find((t) => t.id === picked) ?? traces.data?.[0]
  const id = trace?.id
  const load = useCallback(async () => (id ? api.traceEntries(id) : []), [id])
  const entries = useResource(load, token, 1500)
  const [adding, setAdding] = useState(false)
  const [draft, setDraft] = useState({ client_id: '', topic: '' })
  const [failure, setFailure] = useState('')
  const label = (t: { client_id?: string; topic?: string }) => [t.client_id, t.topic].filter(Boolean).join(' · ')
  const add = <Button className="h-9 gap-1.5 px-3.5 text-xs" onClick={() => { setDraft({ client_id: '', topic: '' }); setAdding(true) }} disabled={!traces.data}><Plus />New Trace</Button>
  const stop = async () => {
    setFailure('')
    try {
      await api.stopTrace(id!)
      await traces.refresh()
    } catch (e) {
      setFailure(errorText(e))
    }
  }
  return (
    <>
      <PageHeader title="Log Tracer" description="Follow a client or a topic. The last 500 events are kept in memory; connects and subscriptions are noticed within 2 seconds." action={add} />
      <Failure text={failure || traces.error || entries.error} />
      {trace && (
        <div className="flex shrink-0 flex-wrap items-center gap-2">
          <Pills label="Trace" value={trace.id} onChange={setPicked} options={traces.data!.map((t) => ({ value: t.id, label: label(t) }))} />
          <Button variant="outline" size="sm" onClick={stop}><Square />Stop trace</Button>
        </div>
      )}
      {entries.data?.length ? (
        <Table
          key={id}
          itemLabel="events"
          columns={[
            { label: 'Time', icon: Clock, className: 'w-28 max-sm:hidden' },
            { label: 'Event', icon: Tag, className: 'w-32' },
            { label: 'Client', icon: User, className: 'w-[18%] max-md:hidden' },
            { label: 'Topic', icon: Hash, className: 'w-[22%]' },
            { label: 'Detail', icon: FileText, className: 'max-sm:hidden' },
          ]}
          rows={[...entries.data].reverse().map((e) => ({
            key: e.seq,
            cells: [
              new Date(e.time).toLocaleTimeString(),
              e.event,
              <span className="block truncate" title={e.client_id}>{e.client_id || '–'}</span>,
              <span className="block truncate" title={e.topic}>{e.topic || '–'}</span>,
              <code className="block truncate text-xs text-muted-foreground" title={e.detail}>{e.detail || (e.size ? `${e.size} bytes` : '–')}</code>,
            ],
          }))}
        />
      ) : (
        <Empty loaded={!!traces.data} icon={Logs} title={trace ? 'Waiting for events' : 'No traces running'} text={trace ? `Nothing yet for ${label(trace)}.` : 'Start one to watch what a client or topic does.'} action={!trace && add} />
      )}
      <FormSheet
        open={adding}
        title="New trace"
        description="Give a client ID, a topic filter or both."
        submit="Start trace"
        onClose={() => setAdding(false)}
        onSubmit={async () => {
          const made = await api.startTrace({ client_id: draft.client_id.trim(), topic: draft.topic.trim() })
          await traces.refresh()
          setPicked(made.id)
        }}
      >
        <Field label="Client ID" optional>{(x) => <Input id={x} className="font-mono text-xs" value={draft.client_id} onChange={(e) => setDraft({ ...draft, client_id: e.target.value })} />}</Field>
        <Field label="Topic filter" optional>{(x) => <Input id={x} className="font-mono text-xs" placeholder="sensors/#" value={draft.topic} onChange={(e) => setDraft({ ...draft, topic: e.target.value })} />}</Field>
      </FormSheet>
    </>
  )
}
