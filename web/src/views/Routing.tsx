import { Clock, Hash, Plus, Regex, Route, Send, Timer, Trash2, Type, User } from 'lucide-react'
import { useState } from 'react'
import { Table } from '@/components/DataTable'
import { Choice, FormSheet } from '@/components/FormSheet'
import { PageHeader, Pills } from '@/components/Page'
import { Empty, Failure, Remove, clock, errorText } from '@/components/Resource'
import { Button } from '@/components/ui/button'
import { Field } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { api, type Rewrite } from '@/lib/api'
import type { BrokerState } from '@/lib/useBroker'
import { useResource } from '@/lib/useResource'

type Tab = 'delayed' | 'rewrites' | 'auto'
const NO_REWRITE: Rewrite = { id: '', filter: '', pattern: '', target: '' }

export function Routing({ broker: { token } }: { broker: BrokerState }) {
  const [tab, setTab] = useState<Tab>('delayed')
  const delayed = useResource(api.delayed, token, 2000)
  const rewrites = useResource(api.rewrites, token)
  const auto = useResource(api.autoSubs, token)
  const [adding, setAdding] = useState(false)
  const [rewrite, setRewrite] = useState(NO_REWRITE)
  const [sub, setSub] = useState({ topic: '', qos: '1' })
  const [failure, setFailure] = useState('')
  const act = async (work: () => Promise<unknown>) => {
    setFailure('')
    try {
      await work()
    } catch (e) {
      setFailure(errorText(e))
    }
  }
  const open = () => {
    setRewrite(NO_REWRITE)
    setSub({ topic: '', qos: '1' })
    setAdding(true)
  }
  const title = tab === 'rewrites' ? 'Rewrite' : 'Subscription'
  const add = tab !== 'delayed' && <Button className="h-9 gap-1.5 px-3.5 text-xs" onClick={open} disabled={tab === 'rewrites' ? !rewrites.data : !auto.data}><Plus />New {title}</Button>
  const input = (label: string, key: 'filter' | 'pattern' | 'target', placeholder: string, hint?: string) => (
    <Field label={label} hint={hint}>
      {(id) => <Input id={id} required className="font-mono text-xs" placeholder={placeholder} value={rewrite[key]} onChange={(e) => setRewrite({ ...rewrite, [key]: e.target.value })} />}
    </Field>
  )
  return (
    <>
      <PageHeader title="Delayed & Rewrite" description="Delayed publishing, topic rewrites and subscriptions every client gets." action={add} />
      <div className="flex shrink-0">
        <Pills label="Section" value={tab} onChange={setTab} options={[{ value: 'delayed', label: 'Delayed' }, { value: 'rewrites', label: 'Rewrites' }, { value: 'auto', label: 'Auto-subscribe' }]} />
      </div>
      <Failure text={failure || delayed.error || rewrites.error || auto.error} />

      {tab === 'delayed' && (delayed.data?.length ? (
        <Table
          key="delayed"
          itemLabel="messages"
          columns={[{ label: 'Topic', icon: Hash }, { label: 'From', icon: User, className: 'w-[22%] max-md:hidden' }, { label: 'Size', icon: Type, className: 'w-24 max-sm:hidden' }, { label: 'Due', icon: Clock, className: 'w-48' }, { label: '', className: 'w-14' }]}
          rows={delayed.data.map((d) => ({
            key: d.id,
            cells: [d.topic, d.client_id, `${d.size} B`, clock(d.due), <Remove icon={Trash2} label={`Cancel message to ${d.topic}`} onClick={() => act(async () => { await api.removeDelayed(d.id); await delayed.refresh() })} />],
          }))}
        />
      ) : <Empty loaded={!!delayed.data} icon={Timer} title="Nothing is waiting" text="Publish to $delayed/{seconds}/{topic}. Waiting messages are kept in memory only." />)}

      {tab === 'rewrites' && (rewrites.data?.length ? (
        <Table
          key="rewrites"
          itemLabel="rewrites"
          columns={[{ label: 'ID', icon: Type, className: 'w-[18%] max-md:hidden' }, { label: 'Filter', icon: Hash }, { label: 'Pattern', icon: Regex, className: 'max-sm:hidden' }, { label: 'New topic', icon: Send }, { label: '', className: 'w-14' }]}
          rows={rewrites.data.map((r) => ({
            key: r.id,
            cells: [r.id, <code className="text-xs">{r.filter}</code>, <code className="text-xs">{r.pattern}</code>, <code className="text-xs">{r.target}</code>, <Remove icon={Trash2} label={`Delete ${r.id}`} onClick={() => act(async () => { await api.removeRewrite(r.id); await rewrites.refresh() })} />],
          }))}
        />
      ) : <Empty loaded={!!rewrites.data} icon={Route} title="No rewrites" text="A rewrite also publishes a matching message under a new topic; the original is still delivered." action={add} />)}

      {tab === 'auto' && (auto.data?.length ? (
        <Table
          key="auto"
          itemLabel="subscriptions"
          columns={[{ label: 'Topic filter', icon: Hash }, { label: 'QoS', icon: Send, className: 'w-24' }, { label: '', className: 'w-14' }]}
          rows={auto.data.map((a, i) => ({
            key: i,
            cells: [<code className="text-xs">{a.topic}</code>, a.qos, <Remove icon={Trash2} label={`Delete ${a.topic}`} onClick={() => act(async () => { await api.saveAutoSubs(auto.data!.filter((_, n) => n !== i)); await auto.refresh() })} />],
          }))}
        />
      ) : <Empty loaded={!!auto.data} icon={Plus} title="No auto-subscriptions" text="Subscribe every client to a topic as it connects." action={add} />)}

      <FormSheet
        open={adding}
        title={`New ${title.toLowerCase()}`}
        description={tab === 'rewrites' ? 'Topics matching the filter and pattern are republished.' : '${clientid} and ${username} are replaced.'}
        submit={`Add ${title.toLowerCase()}`}
        onClose={() => setAdding(false)}
        onSubmit={async () => {
          if (tab === 'rewrites') {
            await api.createRewrite(rewrite)
            await rewrites.refresh()
          } else {
            await api.saveAutoSubs([...auto.data!, { topic: sub.topic.trim(), qos: Number(sub.qos) }])
            await auto.refresh()
          }
        }}
      >
        {tab === 'rewrites' ? (
          <>
            {input('Topic filter', 'filter', 'old/#')}
            {input('Pattern', 'pattern', '^old/(.+)$', 'A regular expression over the topic.')}
            {input('New topic', 'target', 'new/$1', '$1, $2 are the pattern’s groups.')}
          </>
        ) : (
          <>
            <Field label="Topic filter">{(id) => <Input id={id} required className="font-mono text-xs" placeholder="devices/${clientid}/commands" value={sub.topic} onChange={(e) => setSub({ ...sub, topic: e.target.value })} />}</Field>
            <Choice label="QoS" value={sub.qos} onChange={(qos) => setSub({ ...sub, qos })} options={[['0', '0'], ['1', '1'], ['2', '2']]} />
          </>
        )}
      </FormSheet>
    </>
  )
}
