---
title: Use object storage from a pod
description: For the author of an agent. Request a bucket and an access to it, use it from a pod without a key, change what the pod may do, and release both without losing or leaving anything.
audience: users
---

# Use object storage from a pod

**Unproven.** No account of AWS has seen what is on this page. The commands in the pod were tried against a stand-in for AWS, which does not look at the token.

For the author of an agent. The limits of both kinds are in [`object-storage`](../reference/capacity-api.md#object-storage) and [`access`](../reference/capacity-api.md#access).

## Before you start

- [Request a Capacity](request-capacity.md) works for you, and `a2p` and `call` are defined as there.
- Your profile declares the version [`2027-01-01`](move-to-2027-01-01.md) of the capability. In a former one, these kinds do not exist.
- `call "$a2p/v1/kinds"` shows `object-storage`, with the plan `standard` here, and `access`. If not, ask the owner of the platform to
  [allow them](manage-agents.md#change-what-an-agent-may-request).
- You have the namespace `team-a`, `ready`, and may make ServiceAccounts and pods in `a2p-ns-team-a`. a2p gives no access to Kubernetes: ask the owner.

## Request the bucket, then the access

```bash
call "$a2p/v1/capacities" --header "Idempotency-Key: $(openssl rand -hex 16)" --data \
  '{"kind":"object-storage","name":"stems","parameters":{"plan":"standard"}}'
```

Choose the plan with care: it cannot be changed afterwards. [Follow](request-capacity.md#follow-it) `object-storage.stems` until it is `ready`. Then:

```bash
call "$a2p/v1/capacities" --header "Idempotency-Key: $(openssl rand -hex 16)" --data \
  '{"kind":"access","name":"encoder","parameters":{"service":"object-storage.stems","namespace":"team-a","service_account":"encoder","role":"read-write"}}'
```

Every pod that runs as the ServiceAccount `encoder` of that namespace will have this access. Request one for each ServiceAccount, with the least `role` that it needs.

Once `access.encoder` is `ready`, read what the pod must know:

```bash
call "$a2p/v1/capacities/object-storage.stems" | jq .capacity.connection.attributes     # bucket, region
call "$a2p/v1/capacities/access.encoder" | jq .capacity.connection.attributes           # role_arn, audience
```

## Use it from a pod

Save this as `client.yaml`, with your four values in the place of those of this example:

```yaml
apiVersion: v1
kind: ServiceAccount
metadata: {name: encoder, namespace: a2p-ns-team-a}
---
apiVersion: v1
kind: Pod
metadata: {name: client, namespace: a2p-ns-team-a}
spec:
  serviceAccountName: encoder
  automountServiceAccountToken: false
  containers:
    - name: client
      image: IMAGE
      imagePullPolicy: IfNotPresent
      command: [sleep, infinity]
      env:
        - {name: BUCKET, value: a2p-os-stems-3f9a1c20b7e4}
        - {name: AWS_REGION, value: eu-west-1}
        - {name: AWS_DEFAULT_REGION, value: eu-west-1}
        - {name: AWS_ROLE_ARN, value: "arn:aws:iam::111122223333:role/a2p/aws-dev-eu/a2p-acc-encoder-77b0e4159c2d"}
        - {name: AWS_WEB_IDENTITY_TOKEN_FILE, value: /var/run/secrets/a2p/token}
      resources:
        requests: {cpu: 10m, memory: 128Mi}
        limits: {memory: 256Mi}
      volumeMounts:
        - {name: token, mountPath: /var/run/secrets/a2p, readOnly: true}
  volumes:
    - name: token
      projected:
        sources:
          - serviceAccountToken: {audience: sts.amazonaws.com, expirationSeconds: 3600, path: token}
```

- `IMAGE` is any image that the cluster has, with a client of S3. The commands here need the command line of AWS.
- The libraries of AWS read the two variables of the region, `AWS_ROLE_ARN` and `AWS_WEB_IDENTITY_TOKEN_FILE` by themselves, and take a new session before one ends. Give your program no key.
- Some read `AWS_REGION` and some `AWS_DEFAULT_REGION`: set both.
- Kubernetes replaces the token in the file before it ends. A program that reads it itself must read it again each time.
- The requests and the limits of all your pods must fit what you requested for the namespace.

```bash
kubectl apply -f client.yaml
kubectl -n a2p-ns-team-a wait pod/client --for=condition=Ready --timeout=120s
kubectl -n a2p-ns-team-a exec client -- sh -c \
  'echo hello | aws s3 cp - "s3://$BUCKET/greeting" && aws s3 cp "s3://$BUCKET/greeting" -'
```

It prints `hello`.

| It says | Look at |
|---|---|
| `AccessDenied` for `AssumeRoleWithWebIdentity` | The namespace and the ServiceAccount of the pod, and the `audience`: all three must be those of the access. When they are, ask the owner whether AWS [trusts the cluster](prepare-an-aws-account.md#before-you-begin) |
| `AccessDenied` for an object | The `role` of the access, and the name of the bucket |
| `NoSuchBucket`, or your objects are gone | The condition `Available` of the storage: it says when a bucket was deleted and [made again](../reference/capacity-api.md#object-storage), empty |

## Change what the pod may do

`role` is the only parameter that can change. Send all four:

```bash
call --request PUT "$a2p/v1/capacities/access.encoder" --header "Idempotency-Key: $(openssl rand -hex 16)" --data \
  '{"parameters":{"service":"object-storage.stems","namespace":"team-a","service_account":"encoder","role":"read-only"}}'
```

The pod keeps running. Do not count on the moment at which a lower role reaches a session that the pod already has: nobody has measured it.

## Release it

**Delete the objects while you still have an access**: a bucket that is not empty is not removed, and without an access you cannot empty it any more. In this order:

1. Copy what you keep. There is no backup.
2. Delete the objects, with an access whose `role` is `read-write`. The second command must print nothing:

   ```bash
   kubectl -n a2p-ns-team-a exec client -- sh -c 'aws s3 rm "s3://$BUCKET" --recursive'
   kubectl -n a2p-ns-team-a exec client -- sh -c 'aws s3 ls "s3://$BUCKET" --recursive'
   ```

3. Stop the pods, release every access to the storage, and wait for `released`:

   ```bash
   call --request POST "$a2p/v1/capacities/access.encoder/release" --header "Idempotency-Key: $(openssl rand -hex 16)"
   ```

4. Release the storage:

   ```bash
   call --request POST "$a2p/v1/capacities/object-storage.stems/release" --header "Idempotency-Key: $(openssl rand -hex 16)"
   ```

5. Release the namespace, if you no longer need it.

**The storage is then `failed` with `release_failed` for some days.** What you deleted is still there as a former version, for the days of the plan. The release ends by itself once the last one has
expired. Until then the name is not free. If you cannot wait, or left objects in it, ask the owner to [empty the bucket](empty-a-bucket.md).

`in_use` names the accesses that you must release first.
