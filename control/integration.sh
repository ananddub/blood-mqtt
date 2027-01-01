#!/usr/bin/env bash
# Delivers to a real server of every connector kind (except the webhook) in
# throwaway Docker containers, on loopback ports, and removes them afterwards.
set -euo pipefail
cd "$(dirname "$0")"
p="blood-mqtt-it-$$"
names=()
cleanup() { [ ${#names[@]} -eq 0 ] || docker rm -f "${names[@]}" >/dev/null; }
trap cleanup EXIT
run() { # name host-port container-port image [args]
  local name="$p-$1" host="$2" port="$3"; shift 3
  names+=("$name")
  docker run -d --name "$name" -p "127.0.0.1:$host:$port" "$@" >/dev/null
}
run redis 26379 6379 redis:alpine
run nats 24222 4222 nats:alpine
run rabbit 25672 5672 rabbitmq:alpine
names+=("$p-pg"); docker run -d --name "$p-pg" -p 127.0.0.1:25432:5432 -e POSTGRES_PASSWORD=itpass postgres:alpine >/dev/null
names+=("$p-mqtt"); docker run -d --name "$p-mqtt" -p 127.0.0.1:21883:1883 eclipse-mosquitto:2 mosquitto -c /mosquitto-no-auth.conf >/dev/null
names+=("$p-kafka"); docker run -d --name "$p-kafka" -p 127.0.0.1:29092:29092 redpandadata/redpanda:latest \
  redpanda start --mode dev-container --smp 1 --kafka-addr PLAINTEXT://0.0.0.0:29092 --advertise-kafka-addr PLAINTEXT://127.0.0.1:29092 >/dev/null
run mysql 23306 3306 -e MYSQL_ROOT_PASSWORD=itpass -e MYSQL_DATABASE=bloodmqtt mysql:8.4
run timescale 25433 5432 -e POSTGRES_PASSWORD=itpass timescale/timescaledb:latest-pg17
run mongo 27018 27017 mongo:8
run clickhouse 28123 8123 -e CLICKHOUSE_PASSWORD=itpass clickhouse/clickhouse-server:latest
run influx 28086 8086 -e DOCKER_INFLUXDB_INIT_MODE=setup -e DOCKER_INFLUXDB_INIT_USERNAME=it -e DOCKER_INFLUXDB_INIT_PASSWORD=itpassword \
  -e DOCKER_INFLUXDB_INIT_ORG=bloodmqtt -e DOCKER_INFLUXDB_INIT_BUCKET=bloodmqtt -e DOCKER_INFLUXDB_INIT_ADMIN_TOKEN=it-token influxdb:2
run elastic 29200 9200 -e discovery.type=single-node -e xpack.security.enabled=false -e 'ES_JAVA_OPTS=-Xms512m -Xmx512m' \
  docker.elastic.co/elasticsearch/elasticsearch:9.1.0
run opensearch 29201 9200 -e discovery.type=single-node -e DISABLE_SECURITY_PLUGIN=true -e DISABLE_INSTALL_DEMO_CONFIG=true \
  -e 'OPENSEARCH_JAVA_OPTS=-Xms512m -Xmx512m' opensearchproject/opensearch:latest
run minio 29000 9000 -e MINIO_ROOT_USER=itaccess -e MINIO_ROOT_PASSWORD=itsecret123 cgr.dev/chainguard/minio:latest server /tmp/data

BLOOD_MQTT_TEST_MYSQL_URL=mysql://root:itpass@127.0.0.1:23306/bloodmqtt \
BLOOD_MQTT_TEST_TIMESCALE_URL='postgres://postgres:itpass@127.0.0.1:25433/postgres?sslmode=disable' \
BLOOD_MQTT_TEST_MONGO_URL='mongodb://127.0.0.1:27018/bloodmqtt?directConnection=true' \
BLOOD_MQTT_TEST_CLICKHOUSE_URL=http://default:itpass@127.0.0.1:28123 \
BLOOD_MQTT_TEST_INFLUX_URL='http://it-token@127.0.0.1:28086?org=bloodmqtt' \
BLOOD_MQTT_TEST_ELASTICSEARCH_URL=http://127.0.0.1:29200 \
BLOOD_MQTT_TEST_OPENSEARCH_URL=http://127.0.0.1:29201 \
BLOOD_MQTT_TEST_S3_URL=http://itaccess:itsecret123@127.0.0.1:29000 \
BLOOD_MQTT_TEST_REDIS_URL=redis://127.0.0.1:26379/0 \
BLOOD_MQTT_TEST_NATS_URL=nats://127.0.0.1:24222 \
BLOOD_MQTT_TEST_RABBITMQ_URL=amqp://guest:guest@127.0.0.1:25672/ \
BLOOD_MQTT_TEST_POSTGRES_URL='postgres://postgres:itpass@127.0.0.1:25432/postgres?sslmode=disable' \
BLOOD_MQTT_TEST_MQTT_URL=mqtt://127.0.0.1:21883 \
BLOOD_MQTT_TEST_KAFKA_URL=kafka://127.0.0.1:29092 \
go test -count=1 -v -run 'Sink' -timeout 10m ./...
