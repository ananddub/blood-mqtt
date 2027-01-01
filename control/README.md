# Blood MQTT Platform: Go control plane

One binary: it runs the Blood broker (built in, as a child process, see
[`../bridge`](../bridge)), delivers published messages to bridges and serves the
admin API and the [dashboard](../web).

```sh
./build.sh                                   # needs blood, bun and go
cp blood-mqtt.example.toml blood-mqtt.toml   # then set jwt.secret
../blood_mqtt_platform blood-mqtt.toml       # MQTT on 1883, dashboard on http://127.0.0.1:8080
go test ./...                                # run build.sh once first: it fills internal/assets/files/
./integration.sh                             # a real server of every connector kind (Docker)
```

`go build -o ../blood_mqtt_platform ./cmd/blood-mqtt-platform` alone rebuilds the
Go code with whatever `internal/assets/files/` holds; run `build.sh` after changing the web UI or the Blood sources.

## Layout

| Path | Holds |
| --- | --- |
| `cmd/blood-mqtt-platform` | entrypoint: flags and wiring |
| `internal/api` | REST API, role checks, dashboard serving |
| `internal/control` | ties the saved state to the rule engine and the broker |
| `internal/config` | `blood-mqtt.toml`: types, validation, rewriting |
| `internal/store` | `<config>.state.json`: what the dashboard edits |
| `internal/core` | broker process supervision, IPC feed, kick and publish |
| `internal/connectors` | the sink connectors, delivery queues and counters |
| `internal/rules` | SQL, functions, windows, schemas, rewrites, delayed publish |
| `internal/auth` | JWT, roles, login chain, access rules, bans |
| `internal/gateway` | QUIC, STOMP and CoAP listeners |
| `internal/observability` | OTLP export, tracer, slow subscribers, audit log |
| `internal/types`, `internal/redact` | shared message and topic types; secret scrubbing |
| `internal/assets` | embeds the broker core and built dashboard |
| `internal/testutil` | helpers shared by tests |

## Signing in

An admin token is an HS256 JWT signed with `jwt.secret` (or
`BLOOD_MQTT_JWT_SECRET`), with `sub`, `exp` and `"role": "admin"`. With the
default `jwt` login, an MQTT client sends such a token as its CONNECT password:
`sub` must equal the username and `role` must be `mqtt` or `admin`.

## API

| Route | Access | Returns |
| --- | --- | --- |
| `/` | open | dashboard |
| `GET /api/health` | open | status (`ok` or `degraded`) |
| `GET /api/stats` | token | live broker snapshot and bridge counters |
| `GET /api/clients/{id}` | token | one client (id percent-encoded) |
| `GET`/`POST /api/bridges`, `DELETE /api/bridges/{name}` | token | bridges, with credentials removed |
| `POST /api/bridges/test` | token | connects to check a configuration; nothing is saved |

## Bridges

A bridge is a reusable **connector**: kind, URL and target. Which messages go to
it is decided by rules (`SELECT … FROM "<filter>"` with a `bridge` action). A
`topic` is optional, kept for existing configurations and API clients: when set,
matching messages are also sent directly. `GET /api/bridges` lists the rules that
use each one in `routes`.

| kind | url | target |
| --- | --- | --- |
| webhook | `http(s)://` (optional `headers`) | unused |
| kafka | `kafka://` or `kafkas://[user:pass@]host:9092[,host]` | topic |
| rabbitmq | `amqp(s)://` | exchange, default `amq.topic` |
| postgres | `postgres://` | table with `topic text, payload text` |
| redis | `redis(s)://`, `mode` = `publish`, `stream` or `list` | channel prefix, or key |
| nats | `nats://` or `tls://` | subject prefix |
| mqtt | `mqtt(s)://` | topic prefix |
| mysql | `mysql://user:pass@host:3306/db` (`?tls=true`) | table with `topic, payload` |
| timescaledb | `postgres://` | table with `time timestamptz, topic text, payload text` |
| mongodb | `mongodb://` or `mongodb+srv://`, path = database | collection |
| clickhouse | `http(s)://user:pass@host:8123` | `table` or `db.table` with `topic, payload` |
| influxdb | `http(s)://TOKEN@host:8086?org=name` (v2 API) | bucket; measurement `mqtt` |
| elasticsearch, opensearch | `http(s)://user:pass@host:9200` | index |
| s3 | `http(s)://KEY:SECRET@endpoint?region=` | `bucket[/prefix]`, path style, one object per message |

The HTTP kinds also take `headers`. InfluxDB stores text payloads only, and
adds a `value` field when the payload is a number.

Delivery is asynchronous: 4 workers per bridge, 1024 queued messages each,
3 attempts, order kept per topic. A full queue drops and counts. The queue is in
memory, and a retry after a lost acknowledgement can deliver twice.

`POST /api/bridges/test` connects for real. Only a webhook is sent anything: one
request marked `X-Blood-MQTT-Test: true`.

Adding or deleting a bridge rewrites the config file (owner-only; TOML comments
are lost). Bridge URLs and headers are stored there in plain text.

## Rules

```sql
SELECT payload.temp AS temp, clientid FROM "sensors/#" WHERE payload.temp > 30
```

Fields: `payload.a.b[0]` (indexes start at 0), `topic`, `clientid`, `username`,
`qos`, `timestamp` (ms). Strings use single quotes, topic filters double quotes.
A missing field is null.

### Operators and clauses

| form | notes |
| --- | --- |
| `CASE WHEN c THEN x [WHEN …] [ELSE y] END` | no `ELSE` gives null |
| `CASE v WHEN a THEN x [WHEN …] [ELSE y] END` | null equals nothing |
| `x [NOT] IN (a, b)` | |
| `x IS [NOT] NULL` | |
| `x [NOT] LIKE 'ab%_'` | `\%` and `\_` are literal |
| `x =~ 're'`, `x !~ 're'` | Go (RE2) regular expression, unanchored |
| `x [NOT] BETWEEN a AND b` | inclusive; numbers or strings |

Null or a value of the wrong type makes `IN`, `LIKE`, `=~` and `BETWEEN` false,
with or without `NOT`.

### FOREACH

```sql
FOREACH payload.sensors AS s
DO s.name AS name, s.temp AS temp, clientid
INCASE s.temp > 30
FROM "devices/#" WHERE payload.type = 'batch'
```

The actions run once for each item `INCASE` keeps. Without `AS` the item is
`item`; without `DO` (or with `DO *`) the output is the item's fields. `WHERE`
is checked once, on the whole message. `${s.name}` works in templates. At most
1000 items and 8 MiB of output per message.

### Windows and aggregates

```sql
SELECT clientid, count(*) AS n, avg(payload.temp) AS avg
FROM "sensors/#" WHERE payload.temp IS NOT NULL
GROUP BY clientid, TumblingWindow(ss, 10)
```

| window | fires |
| --- | --- |
| `TumblingWindow(unit, length)` | once per `length`; windows do not overlap |
| `SlidingWindow(unit, length, step)` | every `step`, over the last `length` (also `HoppingWindow`) |
| `CountWindow(n)` | on every `n` matching messages |

`unit` is `ms`, `ss`, `mi` or `hh` (10 ms to 24 hours). The window may stand
after `GROUP BY` or alone after `FROM`/`WHERE`. It gathers the messages first and
then groups them, so `CountWindow(100)` counts all groups together. A time window
opens with its first message, not on a clock boundary; an empty one says nothing.
`SlidingWindow`'s third argument is the step, unlike eKuiper's delay.

Aggregates, in the `SELECT` list only: `count(*) count(x) sum avg min max first
last`. They skip nulls; fields outside them come from the group's last message.
In a windowed rule `first`/`last` are these, not the array functions (nest them,
`first(last(payload.list))`, for both).

A window holds at most 10 000 messages and 16 MiB, **in memory**: a restart,
deleting or disabling the rule, or changing its statement or schema drops what is
open, unsent. Changing only the actions keeps it. A failed aggregate output goes
to `fallback` like any other.

### Functions

| group | functions |
| --- | --- |
| string | `upper lower trim contains startswith endswith split substr strlen concat replace(s, find, with) sprintf(fmt, …) join(sep, array)` |
| regex | `regex_match(s, re) regex_replace(s, re, with) regex_extract(s, re)` (the captured groups) |
| math, type | `abs round floor ceil int float str bool len is_null is_not_null is_str is_num is_bool is_array is_map` |
| array, map | `nth(n, array)` (from 1), `first last map_get(key, map [, default]) map_put(key, value, map)`; keys may be `a.b` |
| date, time | `now_timestamp([unit]) now_rfc3339([unit]) format_date(unit, offset, format [, ts]) date_to_unix_ts(unit, [offset,] format, date)` |
| hash, encoding | `md5 sha sha256 base64_encode base64_decode hex_encode hex_decode uuid_v4` |
| other | `coalesce topic_level json_encode json_decode schema_check schema_decode` |

Time units are `'second'`, `'millisecond'`, `'microsecond'`, `'nanosecond'`;
`now_timestamp()` is milliseconds (EMQX: seconds). Offsets are `'Z'`, `'local'`,
`'+05:30'` or seconds, and formats use `%Y %m %d %H %M %S %3N %6N %N %z %:z`.
Hashes and encoders given `payload` use the bytes as received.

An action sends to a connector (`bridge`) or publishes over MQTT (`republish`);
`${field}` is replaced in topic and payload. `fallback` actions run when a
connector gives up (`${error}`, `${bridge}`). `POST /api/rules/test` runs a statement on a
sample (`outputs` lists what `FOREACH` or a window would send; a window is
previewed over that one sample).
A rule may require a schema (`json`, `avro`, `protobuf`); JSON Schemas cannot
`$ref` outside themselves.

## Delayed publish, rewrite, auto-subscribe

- `$delayed/{seconds}/{topic}`: at most 30 days, 10 000 messages and 64 MiB,
  **held in memory** (a restart loses them). The ACL is checked on the real topic.
- `/api/rewrites` **republishes** a match under the new name; the original is
  still delivered.
- `PUT /api/auto-subscribe`: the client receives an unrequested SUBACK.

What this program publishes itself is not run through rules, rewrites or delayed
publishing, so they cannot loop.

## Access control

`/api/auth` is an ordered chain of `builtin`, `jwt`, `http`, `postgres`, `redis`;
the first backend that knows the user decides, and with no backend every login
is refused. `http` only authenticates. A slow backend holds up the broker for up
to 2 s.

ACL changes take effect on `POST /api/acl/apply`, which **restarts the broker**:
clients reconnect, and sessions and retained messages are lost. ACL rows from
PostgreSQL and Redis are loaded then too.

Bans (`/api/banned`, by client ID or IP) and auto-subscriptions are applied by a
sweep every 100 ms, so a banned client is briefly connected before being dropped.

Rules, schemas, users, bans and backends (with their secrets) are stored in
`<config>.state.json`, owner-only.

## Roles and audit

A dashboard token's `role` claim is `viewer` (read), `operator` (also kick, ban,
trace, test rules, cancel delayed messages) or `admin`. `POST /api/tokens` makes
one (at most 30 days; there is no revocation short of changing `jwt.secret`).
Every change, and every refused one, is appended to `<config>.audit.jsonl`
(`GET /api/audit`, newest 1000). Only names and switches from a request are
recorded.

## Observability

- `/api/traces`: up to 10 traces by client ID and/or topic filter, 500 events
  each, in memory. Publishes are exact; connects, disconnects and subscriptions
  come from sampling every 2 s, so shorter visits are missed.
- `/api/slow-subscribers`: connections with queued or 16+ in-flight QoS 1/2
  messages for two samples. The broker reports neither delivery latency nor
  per-client QoS 0 drops, so "backlog" is how long the queue has not cleared.
- `/api/otel`: OTLP over HTTP with JSON. Metrics every interval; `sample_ratio`
  of publishes become `mqtt.publish` spans with `bridge.deliver` children.

## Gateways

Off until enabled with `PUT /api/gateways/{quic|stomp|coap}`
(`{"enabled":true,"listen":"127.0.0.1:61613"}`). Each client signs in to the
broker with its own credentials, so auth, ACL, client-ID bans and kicks apply;
IP bans are enforced at the gateway. In the client list their address is
127.0.0.1, so ACL and logs cannot tell it apart.

| gateway | transport | notes |
| --- | --- | --- |
| quic | MQTT over QUIC, TLS 1.3, ALPN `mqtt` | one MQTT connection per stream; self-signed certificate unless `cert_file`/`key_file`; `allow_0rtt` is off because early data can be replayed |
| stomp | TCP, STOMP 1.0–1.2 | destination = topic (`/topic/` optional); no transactions, heart-beats or client acks |
| coap | UDP | `POST`/`PUT` publish (`PUT` retains), `GET` + Observe subscribes: `coap://host/mqtt/<topic>?u=&p=&c=`; no block-wise transfer, no DTLS |

STOMP and CoAP are unencrypted: keep them on a trusted network. As with any
MQTT 3.1.1 client, a publish the ACL denies is dropped silently.
