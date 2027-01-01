export type Health = { status: string }
export type Subscription = { filter: string; qos: 0 | 1 | 2 }
/** A live connection, or a stored session whose client is away (`connected: false`). */
export type Client = {
  client_id: string
  username: string
  connected: boolean
  version: '3.1.1' | '5.0'
  peer: string | null
  keep_alive: number | null
  clean_session: boolean | null
  queued: number
  inflight: number
  subscriptions: Subscription[]
}
export type Message = { packet_id: number; topic: string; qos: number; state: string; payload_len: number; payload_preview: string }
/** `messages` is missing on brokers that do not report it yet. */
export type ClientDetail = Client & { messages?: Message[] }
export type Stats = {
  uptime_seconds: number
  bridges: number
  active_bridges: number
  connections: number
  sessions: number
  retained: number
  messages_in: number
  messages_out: number
  events_dropped: number
  events: number
  matched: number
  forwarded: number
  failed: number
  unsupported: number
  clients: Client[]
  topics: { filter: string; subscribers: number }[]
}
export type Bridge = {
  name: string
  kind: Kind
  topic: string
  target: string
  mode?: RedisMode
  endpoint: string
  active: boolean
  matched: number
  forwarded: number
  failed: number
  dropped: number
  queued: number
  last_error?: string
  /** Rules that send to this connector. */
  routes?: { rule: string; topics: string[]; enabled: boolean; fallback?: boolean }[]
}
export type Kind =
  | 'webhook' | 'kafka' | 'rabbitmq' | 'postgres' | 'redis' | 'nats' | 'mqtt'
  | 'mysql' | 'timescaledb' | 'mongodb' | 'clickhouse' | 'influxdb' | 'elasticsearch' | 'opensearch' | 's3'
export type RedisMode = 'publish' | 'stream' | 'list'
export type BridgeInput = { name: string; kind: Kind; url: string; target: string; mode?: RedisMode; headers?: Record<string, string> }
export type TestResult = { valid: boolean; endpoint: string; latency_ms: number }

export type Action = { type: 'bridge' | 'republish'; bridge?: string; topic?: string; payload?: string; qos?: number; retain?: boolean }
export type Rule = { id: string; sql: string; enabled: boolean; schema?: string; actions: Action[] | null; fallback?: Action[] | null }
export type RuleView = Rule & { matched: number; passed: number; errors: number; invalid: number; succeeded: number; failed: number; fallbacks: number; last_error?: string }
export type RuleSample = { sql: string; topic: string; payload: string; clientid: string; username: string; schema?: string }
export type RuleTest = { matched: boolean; reason?: string; output?: Record<string, unknown>; outputs?: Record<string, unknown>[]; note?: string }
export type Schema = { name: string; type: 'json' | 'avro' | 'protobuf'; definition: string; message?: string }
export type Ban = { by: 'clientid' | 'ip'; value: string; reason?: string; until?: number }
export type Backend = { id?: string; type: 'builtin' | 'jwt' | 'http' | 'postgres' | 'redis'; url?: string; headers?: Record<string, string>; query?: string; acl_query?: string; prefix?: string }
export type AclRule = { who: 'anyone' | 'user' | 'client'; name: string; access: 'publish' | 'subscribe' | 'all'; effect: 'allow' | 'deny'; topic: string }
export type Acl = { fallback: 'allow' | 'deny'; rules: AclRule[]; pending: boolean; applied_rules: number }

export type Delayed = { id: string; topic: string; client_id: string; qos: number; size: number; due: number }
export type Rewrite = { id: string; filter: string; pattern: string; target: string }
export type AutoSub = { topic: string; qos: number }
export type Trace = { id: string; client_id?: string; topic?: string; started: number; total: number }
export type TraceEntry = { seq: number; time: number; event: string; client_id?: string; topic?: string; qos: number; size: number; detail?: string }
export type SlowClient = { client_id: string; username: string; queued: number; inflight: number; peak_queued: number; since: number; backlog_seconds: number; active: boolean }
export type AuditEntry = { time: number; actor: string; role: string; method: string; path: string; status: number; remote: string; detail?: Record<string, unknown> }
export type GatewayName = 'quic' | 'stomp' | 'coap'
export type GatewayConfig = { enabled: boolean; listen: string; cert_file?: string; key_file?: string; allow_0rtt?: boolean }
export type Gateway = GatewayConfig & { name: GatewayName; running: boolean; clients: number; messages_in: number; messages_out: number; refused: number; error?: string; note?: string }
export type OTelConfig = { enabled: boolean; endpoint: string; headers?: Record<string, string>; interval_seconds: number; sample_ratio: number; service_name: string }
export type OTel = { config: OTelConfig; status: { exports: number; dropped_spans: number; queued_spans: number; last_error: string } }
export type Role = 'viewer' | 'operator' | 'admin'
export type Me = { sub: string; role: Role }

export class ApiError extends Error {
  constructor(message: string, readonly status: number) {
    super(message)
  }
}

export const tokenStore = {
  // The .env.local token is for the dev server only: a build would ship it to every visitor.
  get: () => sessionStorage.getItem('token') ?? ((import.meta.env.DEV && import.meta.env.VITE_DEV_TOKEN) || ''),
  set: (t: string) => (t ? sessionStorage.setItem('token', t) : sessionStorage.removeItem('token')),
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = {}
  const token = tokenStore.get()
  if (token) headers.Authorization = `Bearer ${token}`
  if (body) headers['Content-Type'] = 'application/json'
  const res = await fetch(path, {
    method,
    headers,
    body: body ? JSON.stringify(body) : undefined,
    signal: AbortSignal.timeout(8000),
  })
  const data = res.status === 204 ? null : await res.json().catch(() => null)
  if (!res.ok) throw new ApiError(data?.message ?? `${path} answered ${res.status}`, res.status)
  if (res.status !== 204 && data === null) throw new ApiError(`${path} returned no JSON`, res.status)
  return data as T
}

export const api = {
  health: () => call<Health>('GET', '/api/health'),
  stats: () => call<Stats>('GET', '/api/stats'),
  client: (id: string) => call<ClientDetail>('GET', `/api/clients/${encodeURIComponent(id)}`),
  bridges: () => call<Bridge[]>('GET', '/api/bridges'),
  create: (b: BridgeInput) => call<Bridge>('POST', '/api/bridges', b),
  test: (b: BridgeInput) => call<TestResult>('POST', '/api/bridges/test', b),
  remove: (name: string) => call<null>('DELETE', `/api/bridges/${encodeURIComponent(name)}`),
  rules: () => call<RuleView[]>('GET', '/api/rules'),
  createRule: (r: Rule) => call<Rule>('POST', '/api/rules', r),
  updateRule: (r: Rule) => call<Rule>('PUT', `/api/rules/${encodeURIComponent(r.id)}`, r),
  removeRule: (id: string) => call<null>('DELETE', `/api/rules/${encodeURIComponent(id)}`),
  testRule: (sample: RuleSample) => call<RuleTest>('POST', '/api/rules/test', sample),
  schemas: () => call<Schema[]>('GET', '/api/schemas'),
  saveSchema: (x: Schema) => call<Schema>('POST', '/api/schemas', x),
  removeSchema: (name: string) => call<null>('DELETE', `/api/schemas/${encodeURIComponent(name)}`),
  kick: (id: string) => call<null>('POST', `/api/clients/${encodeURIComponent(id)}/kick`),
  banned: () => call<Ban[]>('GET', '/api/banned'),
  ban: (b: Ban & { seconds?: number }) => call<Ban>('POST', '/api/banned', b),
  unban: (b: Ban) => call<null>('DELETE', `/api/banned/${b.by}/${encodeURIComponent(b.value)}`),
  backends: () => call<Backend[]>('GET', '/api/auth'),
  saveBackends: (list: Backend[]) => call<Backend[]>('PUT', '/api/auth', list),
  users: () => call<{ username: string }[]>('GET', '/api/auth/users'),
  saveUser: (username: string, password: string) => call<{ username: string }>('POST', '/api/auth/users', { username, password }),
  removeUser: (name: string) => call<null>('DELETE', `/api/auth/users/${encodeURIComponent(name)}`),
  acl: () => call<Acl>('GET', '/api/acl'),
  saveAcl: (acl: Pick<Acl, 'fallback' | 'rules'>) => call<Acl>('PUT', '/api/acl', acl),
  applyAcl: () => call<Acl>('POST', '/api/acl/apply'),
  delayed: () => call<Delayed[]>('GET', '/api/delayed'),
  removeDelayed: (id: string) => call<null>('DELETE', `/api/delayed/${encodeURIComponent(id)}`),
  rewrites: () => call<Rewrite[]>('GET', '/api/rewrites'),
  createRewrite: (r: Rewrite) => call<Rewrite>('POST', '/api/rewrites', r),
  removeRewrite: (id: string) => call<null>('DELETE', `/api/rewrites/${encodeURIComponent(id)}`),
  autoSubs: () => call<AutoSub[]>('GET', '/api/auto-subscribe'),
  saveAutoSubs: (list: AutoSub[]) => call<AutoSub[]>('PUT', '/api/auto-subscribe', list),
  traces: () => call<Trace[]>('GET', '/api/traces'),
  startTrace: (t: { client_id: string; topic: string }) => call<Trace>('POST', '/api/traces', t),
  traceEntries: (id: string) => call<TraceEntry[]>('GET', `/api/traces/${encodeURIComponent(id)}`),
  stopTrace: (id: string) => call<null>('DELETE', `/api/traces/${encodeURIComponent(id)}`),
  slow: () => call<SlowClient[]>('GET', '/api/slow-subscribers'),
  audit: () => call<AuditEntry[]>('GET', '/api/audit'),
  gateways: () => call<Gateway[]>('GET', '/api/gateways'),
  saveGateway: (name: GatewayName, config: GatewayConfig) => call<Gateway[]>('PUT', `/api/gateways/${name}`, config),
  otel: () => call<OTel>('GET', '/api/otel'),
  saveOtel: (config: OTelConfig) => call<OTel>('PUT', '/api/otel', config),
  me: () => call<Me>('GET', '/api/me'),
  createToken: (t: { sub: string; role: Role; ttl_seconds: number }) => call<{ token: string }>('POST', '/api/tokens', t),
}
