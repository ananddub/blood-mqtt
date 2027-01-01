import { Activity, ArrowDown, ArrowUp, Network, Plug, Server, Users } from 'lucide-react'
import { useState } from 'react'
import { Table } from '@/components/DataTable'
import { FormSheet } from '@/components/FormSheet'
import { PageHeader } from '@/components/Page'
import { Empty, Failure } from '@/components/Resource'
import { DotLabel } from '@/components/ui/dot-label'
import { Field } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { api, type Gateway, type GatewayConfig, type GatewayName } from '@/lib/api'
import type { BrokerState } from '@/lib/useBroker'
import { useResource } from '@/lib/useResource'
import { fmt } from '@/lib/utils'

const ABOUT: Record<GatewayName, { label: string; text: string }> = {
  quic: { label: 'MQTT over QUIC', text: 'TLS 1.3 over UDP, ALPN mqtt. Each stream is one MQTT connection.' },
  stomp: { label: 'STOMP', text: 'TCP. login and passcode sign in; a destination is a topic.' },
  coap: { label: 'CoAP', text: 'UDP. coap://host/mqtt/<topic>?u=user&p=password. Credentials are not encrypted.' },
}

export function Gateways({ broker: { token } }: { broker: BrokerState }) {
  const { data, error, refresh } = useResource(api.gateways, token, 3000)
  const [editing, setEditing] = useState<GatewayName>()
  const [draft, setDraft] = useState<GatewayConfig>({ enabled: false, listen: '' })
  const edit = (g: Gateway) => {
    setDraft({ enabled: g.enabled, listen: g.listen, cert_file: g.cert_file, key_file: g.key_file, allow_0rtt: g.allow_0rtt })
    setEditing(g.name)
  }
  const check = (label: string, value: boolean, set: (v: boolean) => void) => (
    <label className="flex items-center gap-2 text-xs font-medium">
      <input type="checkbox" className="size-4 accent-(--color-primary)" checked={value} onChange={(e) => set(e.target.checked)} />
      {label}
    </label>
  )
  const file = (label: string, key: 'cert_file' | 'key_file') => (
    <Field label={label} optional hint="A PEM file on the server. Empty makes a self-signed certificate.">
      {(id) => <Input id={id} className="font-mono text-xs" value={draft[key] ?? ''} onChange={(e) => setDraft({ ...draft, [key]: e.target.value.trim() })} />}
    </Field>
  )
  const failed = data?.find((g) => g.error)
  return (
    <>
      <PageHeader title="Gateways" description="Other protocols into the same broker, with the same logins, access rules and bans." />
      <Failure text={error || (failed && `${ABOUT[failed.name].label}: ${failed.error}`)} />
      {data ? (
        <Table
          itemLabel="gateways"
          chevron
          columns={[
            { label: 'Gateway', icon: Network },
            { label: 'Listen', icon: Server, className: 'w-44 max-md:hidden' },
            { label: 'Clients', icon: Users, className: 'w-24 max-sm:hidden' },
            { label: 'In', icon: ArrowDown, className: 'w-24 max-lg:hidden' },
            { label: 'Out', icon: ArrowUp, className: 'w-24 max-lg:hidden' },
            { label: 'Refused', icon: Plug, className: 'w-24 max-lg:hidden' },
            { label: 'Status', icon: Activity, className: 'w-32 max-sm:w-24' },
          ]}
          rows={data.map((g) => ({
            key: g.name,
            onClick: () => edit(g),
            cells: [
              <span className="font-medium">{ABOUT[g.name].label}</span>,
              <code className="text-xs">{g.listen}</code>,
              fmt(g.clients),
              // A QUIC stream is piped through unread.
              g.name === 'quic' ? '–' : fmt(g.messages_in),
              g.name === 'quic' ? '–' : fmt(g.messages_out),
              fmt(g.refused),
              <DotLabel tone={g.running ? 'success' : g.error ? 'danger' : 'muted'}>{g.running ? 'Listening' : g.error ? 'Failed' : 'Off'}</DotLabel>,
            ],
          }))}
        />
      ) : (
        <Empty loaded={false} icon={Network} title="" text="" />
      )}
      <FormSheet
        open={!!editing}
        title={editing ? ABOUT[editing].label : ''}
        description={editing ? ABOUT[editing].text : ''}
        submit="Save gateway"
        onClose={() => setEditing(undefined)}
        onSubmit={async () => { await api.saveGateway(editing!, draft); await refresh() }}
      >
        {check('Enabled', draft.enabled, (enabled) => setDraft({ ...draft, enabled }))}
        <Field label="Listen address" hint="127.0.0.1 serves this machine only; 0.0.0.0 serves the network.">
          {(id) => <Input id={id} required className="font-mono text-xs" value={draft.listen} onChange={(e) => setDraft({ ...draft, listen: e.target.value.trim() })} />}
        </Field>
        {editing === 'quic' && (
          <>
            {file('Certificate file', 'cert_file')}
            {file('Key file', 'key_file')}
            {check('Accept 0-RTT data (it can be replayed)', !!draft.allow_0rtt, (allow_0rtt) => setDraft({ ...draft, allow_0rtt }))}
            {data?.find((g) => g.name === 'quic')?.note && <p className="text-[11px] break-all text-muted-foreground">{data.find((g) => g.name === 'quic')!.note}</p>}
          </>
        )}
      </FormSheet>
    </>
  )
}
