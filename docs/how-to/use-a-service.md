---
title: Use a service from a pod
description: For the author of an agent. Request a data service, attach it to a namespace, use it from a pod, replace its password and release everything in the right order, with curl and kubectl.
audience: users
---

# Use a service from a pod

For the author of an agent. The service here is a `redis`. For another kind, put its name in the place of `redis` in the commands: only the
[pod that uses it](#use-it-from-a-pod) differs. The limits of each kind, such as who can reach its port and what is kept, are in
[Services](../reference/capacity-api.md#services).

## Before you start

- [Request a Capacity](request-capacity.md) works for you, and `a2p` and `call` are defined as there.
- Your profile declares the version `2026-12-25` or `2027-01-01` of the capability. In `2026-12-24`, these kinds do not exist.
- `call "$a2p/v1/kinds"` shows the kind of the service and `attachment`. If not, ask the owner of the platform to
  [allow them](manage-agents.md#change-what-an-agent-may-request).
- You have the namespace `team-a`, `ready`, and may start pods in `a2p-ns-team-a`. a2p gives no access to Kubernetes: ask the owner.

## Request the service, then the attachment

```bash
call "$a2p/v1/capacities" --header "Idempotency-Key: $(openssl rand -hex 16)" --data \
  '{"kind":"redis","name":"orders","parameters":{"plan":"small"}}'
```

Choose the plan with care: it cannot be changed afterwards. [Follow](request-capacity.md#follow-it) `redis.orders`
until it is `ready`: an attachment to a service that is not merged is refused, and one to a service that does not run yet can end `degraded`. Then:

```bash
call "$a2p/v1/capacities" --header "Idempotency-Key: $(openssl rand -hex 16)" --data \
  '{"kind":"attachment","name":"orders-team-a","parameters":{"service":"redis.orders","namespace":"team-a","alias":"orders","rotation":1}}'
```

Once `attachment.orders-team-a` is `ready`, the Secret `a2p-att-orders` is in the namespace `a2p-ns-team-a`. This tells you
where it is, not what it has:

```bash
call "$a2p/v1/capacities/attachment.orders-team-a" | jq .capacity.connection
```

## Use it from a pod

Save the manifest of your service, below, as `client.yaml`, and start it:

```bash
kubectl apply -f client.yaml
kubectl -n a2p-ns-team-a wait pod/client --for=condition=Ready --timeout=120s
```

Then run the command under that manifest.

- `envFrom` makes a variable of each key of the Secret. Those of each kind: [`attachment`](../reference/capacity-api.md#attachment).
- `IMAGE` is any image with a client of the service that the cluster has. The kind cluster of this repository downloads nothing: there, take
  the one that the service runs, `image:` in `platform/KIND/values.yaml`.
- The requests and the limits of all your pods must fit what you requested for the namespace. A container that states none counts
  with 50m, and 64Mi requested and 128Mi as its limit.
- `url` has the password: do not log it.

### `redis`

```yaml
apiVersion: v1
kind: Pod
metadata: {name: client, namespace: a2p-ns-team-a}
spec:
  automountServiceAccountToken: false
  containers:
    - name: client
      image: IMAGE
      imagePullPolicy: IfNotPresent
      command: [sleep, infinity]
      envFrom:
        - secretRef: {name: a2p-att-orders}
      resources:
        requests: {cpu: 10m, memory: 32Mi}
        limits: {memory: 32Mi}
```

```bash
kubectl -n a2p-ns-team-a exec client -- sh -c \
  'REDISCLI_AUTH="$password" redis-cli -h "$host" -p "$port" --user "$username" SET greeting hello'
```

It answers `OK`.

### `postgresql`

```yaml
apiVersion: v1
kind: Pod
metadata: {name: client, namespace: a2p-ns-team-a}
spec:
  automountServiceAccountToken: false
  containers:
    - name: client
      image: IMAGE
      imagePullPolicy: IfNotPresent
      command: [sleep, infinity]
      envFrom:
        - secretRef: {name: a2p-att-orders}
      resources:
        requests: {cpu: 10m, memory: 64Mi}
        limits: {memory: 64Mi}
```

```bash
kubectl -n a2p-ns-team-a exec client -- sh -c \
  'PGPASSWORD="$password" psql --host="$host" --port="$port" --username="$username" --dbname="$database" \
    --command="CREATE TABLE greeting (word text)" --command="INSERT INTO greeting VALUES ('"'hello'"')" --command="TABLE greeting"'
```

It prints the row `hello`. A pool of connections must fit the [number of the plan](../reference/capacity-api.md#postgresql), which all the
attachments of the service share.

### `mysql`

```yaml
apiVersion: v1
kind: Pod
metadata: {name: client, namespace: a2p-ns-team-a}
spec:
  automountServiceAccountToken: false
  containers:
    - name: client
      image: IMAGE
      imagePullPolicy: IfNotPresent
      command: [sleep, infinity]
      envFrom:
        - secretRef: {name: a2p-att-orders}
      resources:
        requests: {cpu: 10m, memory: 64Mi}
        limits: {memory: 64Mi}
```

```bash
kubectl -n a2p-ns-team-a exec client -- sh -c \
  'MYSQL_PWD="$password" mysql --host="$host" --port="$port" --user="$username" --database="$database" \
    --execute="CREATE TABLE greeting (word text); INSERT INTO greeting VALUES (\"hello\"); TABLE greeting"'
```

It prints `word`, then `hello`. A program that refuses TLS needs [one more option](../reference/capacity-api.md#mysql).

### `rabbitmq`

```yaml
apiVersion: v1
kind: Pod
metadata: {name: client, namespace: a2p-ns-team-a}
spec:
  automountServiceAccountToken: false
  containers:
    - name: client
      image: IMAGE
      imagePullPolicy: IfNotPresent
      command: [sleep, infinity]
      envFrom:
        - secretRef: {name: a2p-att-orders}
      resources:
        requests: {cpu: 10m, memory: 128Mi}
        limits: {memory: 128Mi}
```

RabbitMQ's image has no command that speaks AMQP, but it has the AMQP client of Erlang. This declares a durable queue, publishes a message and
gets it back:

```bash
kubectl -n a2p-ns-team-a exec -i client -- sh <<'EOF'
erl -noshell -pa "$RABBITMQ_HOME"/plugins/*/ebin -eval "$(cat <<'ERLANG'
  {ok, Address} = amqp_uri:parse(os:getenv("url")),
  {ok, Connection} = amqp_connection:start(Address),
  {ok, Channel} = amqp_connection:open_channel(Connection),
  Queue = <<"greetings">>,
  amqp_channel:call(Channel, {'queue.declare', 0, Queue, false, true, false, false, false, []}),
  Properties = erlang:make_tuple(15, undefined, [{1, 'P_basic'}, {5, 2}]),
  amqp_channel:call(Channel, {'basic.publish', 0, <<>>, Queue, false, false}, {amqp_msg, Properties, <<"hello">>}),
  timer:sleep(500),
  {_, {amqp_msg, _, Message}} = amqp_channel:call(Channel, {'basic.get', 0, Queue, true}),
  io:format("~s~n", [Message]),
  halt().
ERLANG
)"
EOF
```

It prints `hello`.

### `kafka`

The tools of Kafka read the login from a file, which this pod writes when it starts:

```yaml
apiVersion: v1
kind: Pod
metadata: {name: client, namespace: a2p-ns-team-a}
spec:
  automountServiceAccountToken: false
  containers:
    - name: client
      image: IMAGE
      imagePullPolicy: IfNotPresent
      command:
        - sh
        - -c
        - |
          umask 077
          cat >/tmp/client.properties <<EOF
          security.protocol=$protocol
          sasl.mechanism=$mechanism
          sasl.jaas.config=org.apache.kafka.common.security.scram.ScramLoginModule required username="$username" password="$password";
          EOF
          exec sleep infinity
      env:
        - {name: KAFKA_HEAP_OPTS, value: -Xmx64m}
      envFrom:
        - secretRef: {name: a2p-att-orders}
      resources:
        requests: {cpu: 10m, memory: 256Mi}
        limits: {memory: 256Mi}
```

Create the topic first: a message does not.

```bash
kubectl -n a2p-ns-team-a exec client -- sh -c '
  cd /opt/kafka/bin
  set -- --bootstrap-server "$bootstrap" --command-config /tmp/client.properties
  ./kafka-topics.sh "$@" --create --topic greetings
  echo hello | ./kafka-console-producer.sh "$@" --topic greetings
  ./kafka-console-consumer.sh "$@" --topic greetings --from-beginning --max-messages 1'
```

Among other lines, it prints `hello`. In a program, give `bootstrap`, `protocol`, `mechanism`, `username` and `password` to its Kafka client: there is no `url`.

## Replace the password

Do it when somebody may have read the Secret, or when the attachment is `degraded`. Send every parameter, with a greater `rotation`:

```bash
call --request PUT "$a2p/v1/capacities/attachment.orders-team-a" --header "Idempotency-Key: $(openssl rand -hex 16)" \
  --data '{"parameters":{"service":"redis.orders","namespace":"team-a","alias":"orders","rotation":2}}'
```

After the merge, the former password is refused at once, the connections opened with it are closed (by a `kafka` [within a minute](../reference/capacity-api.md#kafka)), and logins fail for some seconds. When the attachment is `ready` again, start again each pod
that read the Secret at its start, as the one above did:

```bash
kubectl -n a2p-ns-team-a delete pod client
kubectl apply -f client.yaml
```

A `rotation` never goes down: the next one is 3. The data of the service stays.

A new password ends what somebody could do with the former one, not what they left in the service. In a `postgresql`, a trigger or a function runs with
the rights of whoever uses it, and can change that user's password. After a leak, look at them (`\df` and `\dy` in `psql`), or move to another service.

If the attachment is `degraded` and a greater rotation does not help, its message says what is missing. When its service or its namespace is gone, release it;
for the rest, ask the owner.

## Release it

In this order, each time waiting for `released`:

1. Stop the pods that use it.
2. Release the attachment, which ends the user and its Secret. The data stays in the service:

   ```bash
   call --request POST "$a2p/v1/capacities/attachment.orders-team-a/release" --header "Idempotency-Key: $(openssl rand -hex 16)"
   ```

   In a `mysql`, first make again, through another attachment, the views, routines, triggers and events that this one made, if you keep the
   service: they [stop working](../reference/capacity-api.md#mysql) with its user.
3. Release the service. **Its data is destroyed, and there is no backup**:

   ```bash
   call --request POST "$a2p/v1/capacities/redis.orders/release" --header "Idempotency-Key: $(openssl rand -hex 16)"
   ```

4. Release the namespace, if you no longer need it.

The outcome `in_use` names the attachments that you must release first. An attachment that stays `releasing` for more than 20 minutes needs
the [owner](run-the-server.md#end-an-attachment-that-cannot-be-removed).
