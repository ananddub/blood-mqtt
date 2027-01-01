import type { Bridge, Kind } from './api'
import webhook from '@/assets/brands/webhook.svg'
import kafka from '@/assets/brands/kafka.svg'
import rabbitmq from '@/assets/brands/rabbitmq.svg'
import postgres from '@/assets/brands/postgres.svg'
import redis from '@/assets/brands/redis.svg'
import nats from '@/assets/brands/nats.svg'
import mqtt from '@/assets/brands/mqtt.svg'
import mysql from '@/assets/brands/mysql.svg'
import timescaledb from '@/assets/brands/timescaledb.svg'
import mongodb from '@/assets/brands/mongodb.svg'
import clickhouse from '@/assets/brands/clickhouse.svg'
import influxdb from '@/assets/brands/influxdb.svg'
import elasticsearch from '@/assets/brands/elasticsearch.svg'
import opensearch from '@/assets/brands/opensearch.svg'
import s3 from '@/assets/brands/s3.svg'

/** `color` is the brand's own, for hover accents. */
export const KINDS: Record<Kind, { label: string; logo: string; color: string }> = {
  webhook: { label: 'Webhook', logo: webhook, color: '#E0567C' },
  kafka: { label: 'Kafka', logo: kafka, color: '#d4d4d8' },
  rabbitmq: { label: 'RabbitMQ', logo: rabbitmq, color: '#FF6600' },
  postgres: { label: 'PostgreSQL', logo: postgres, color: '#5b8fc4' },
  redis: { label: 'Redis', logo: redis, color: '#FF4438' },
  nats: { label: 'NATS', logo: nats, color: '#27AAE1' },
  mqtt: { label: 'MQTT', logo: mqtt, color: '#b35cb3' },
  mysql: { label: 'MySQL', logo: mysql, color: '#4DB8D6' },
  timescaledb: { label: 'TimescaleDB', logo: timescaledb, color: '#FDB515' },
  mongodb: { label: 'MongoDB', logo: mongodb, color: '#00ED64' },
  clickhouse: { label: 'ClickHouse', logo: clickhouse, color: '#FFCC00' },
  influxdb: { label: 'InfluxDB', logo: influxdb, color: '#4aabf4' },
  elasticsearch: { label: 'Elasticsearch', logo: elasticsearch, color: '#3CBEB1' },
  opensearch: { label: 'OpenSearch', logo: opensearch, color: '#00A3E0' },
  s3: { label: 'S3 Storage', logo: s3, color: '#6CAE3E' },
}

/** The topic filters that reach a connector: its own, if it has one, and those of enabled rules. */
export const sources = (b: Bridge) => [
  ...new Set([...(b.topic ? [b.topic] : []), ...(b.routes ?? []).filter((r) => r.enabled && !r.fallback).flatMap((r) => r.topics)]),
]

export const sourceLabel = (b: Bridge) => sources(b).join(', ') || 'Via Rules'
