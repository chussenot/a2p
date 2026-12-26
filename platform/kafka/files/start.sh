#!/bin/sh
# start.sh CONFIGURATION DATA MEMORY HOST COMMAND: the start of a kafka, which templates/kafka.yaml gives
# to `sh -c`. Writes into CONFIGURATION, a directory in the pod's memory, the settings of one broker that is
# its own controller and that clients reach as HOST. The first time, makes its data in DATA, on the
# volume. Then runs COMMAND with these settings and a heap of half of MEMORY, in mebibytes.
set -eu
umask 077
configuration="$1" data="$2" memory="$3" host="$4"
shift 4

# Written at each start, so that a change of the chart reaches a kafka that exists. What a container
# that was killed left there, as the compression libraries that Java unpacks, would fill the directory.
rm -rf "${configuration:?}"/*
# SERVICE is the listener of the Service: nobody without a password. The two others are for this pod only:
# whoever comes there is ANONYMOUS, the administrator, which nobody can be on the first.
# Kafka closes no connection on demand. One must authenticate again within 30 seconds, or its next
# request ends it, and one that asks nothing for 30 seconds is closed: a minute after a password was
# replaced or a user dropped, no connection of before is left. A login that began before and ends later has 30 seconds too.
cat >"$configuration/server.properties" <<CONF
process.roles=broker,controller
node.id=1
controller.quorum.voters=1@127.0.0.1:9093
listeners=SERVICE://:9092,LOCAL://127.0.0.1:9091,CONTROLLER://127.0.0.1:9093
advertised.listeners=SERVICE://$host:9092,LOCAL://127.0.0.1:9091
listener.security.protocol.map=SERVICE:SASL_PLAINTEXT,LOCAL:PLAINTEXT,CONTROLLER:PLAINTEXT
controller.listener.names=CONTROLLER
inter.broker.listener.name=LOCAL
sasl.enabled.mechanisms=SCRAM-SHA-512
listener.name.service.scram-sha-512.sasl.jaas.config=org.apache.kafka.common.security.scram.ScramLoginModule required;
connections.max.reauth.ms=30000
connections.max.idle.ms=30000
authorizer.class.name=org.apache.kafka.metadata.authorizer.StandardAuthorizer
allow.everyone.if.no.acl.found=false
super.users=User:ANONYMOUS
log.dirs=$data
log.segment.bytes=67108864
log.retention.hours=168
auto.create.topics.enable=false
offsets.topic.replication.factor=1
transaction.state.log.replication.factor=1
transaction.state.log.min.isr=1
share.coordinator.state.topic.replication.factor=1
share.coordinator.state.topic.min.isr=1
CONF
# Kafka's own writes files beside the program, which cannot be written.
cat >"$configuration/log4j2.properties" <<'CONF'
appender.console.type=Console
appender.console.name=console
appender.console.layout.type=PatternLayout
appender.console.layout.pattern=[%d] %p %m (%c)%n
rootLogger.level=INFO
rootLogger.appenderRef.console.ref=console
CONF
export KAFKA_LOG4J_OPTS="-Dlog4j2.configurationFile=$configuration/log4j2.properties" LOG_DIR="$configuration"
# Not empty: Kafka would open a port for JMX, on every address. No file of the garbage collector.
export KAFKA_JMX_OPTS=" " EXTRA_ARGS="-name kafkaServer"
# A broker without memory left ends, and is started again, instead of staying up half-dead.
export KAFKA_OPTS=-XX:+ExitOnOutOfMemoryError PATH="$PATH:/opt/kafka/bin"

if [ ! -e "$data/meta.properties" ]; then
  cluster="$(head -c 16 /dev/urandom | base64 | tr +/ AB | tr -d =)"
  [ ${#cluster} = 22 ] || { echo "start: no identifier could be made" >&2; exit 1; }
  # What it says is of no use in the log unless it fails.
  said="$(KAFKA_HEAP_OPTS=-Xmx128m kafka-storage.sh format --cluster-id "$cluster" \
    --config "$configuration/server.properties" 2>&1)" || { printf '%s\n' "$said" >&2; exit 1; }
fi

export KAFKA_HEAP_OPTS="-Xms$((memory / 2))m -Xmx$((memory / 2))m"
exec "$@" "$configuration/server.properties"
