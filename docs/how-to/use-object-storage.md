---
title: Use object storage from a pod
description: For the author of an agent. Request a bucket and an access to it, use it from a pod without a key, change what the pod may do, and release both without losing or leaving anything.
audience: users
---

# Use object storage from a pod

**Unproven.** No account of AWS and no project of Google Cloud has seen what is on this page. The commands in the pod were tried against a stand-in for each, which believes every token. The way in GKE was not tried,
and neither was how to [bring back what was deleted](#bring-back-what-was-deleted): both are as Google describes them, for [GKE](https://docs.cloud.google.com/kubernetes-engine/docs/how-to/workload-identity),
for [former versions](https://docs.cloud.google.com/storage/docs/using-versioned-objects) and for [soft delete](https://docs.cloud.google.com/storage/docs/use-soft-deleted-objects).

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

Choose the plan with care: it cannot be changed afterwards, and a program for S3 cannot use one that says that it is Cloud Storage. [Follow](request-capacity.md#follow-it) `object-storage.stems` until it is `ready`. Then:

```bash
call "$a2p/v1/capacities" --header "Idempotency-Key: $(openssl rand -hex 16)" --data \
  '{"kind":"access","name":"encoder","parameters":{"service":"object-storage.stems","namespace":"team-a","service_account":"encoder","role":"read-write"}}'
```

Every pod that runs as the ServiceAccount `encoder` of that namespace will have this access. Request one for each ServiceAccount, with the least `role` that it needs.

Once `access.encoder` is `ready`, read what the pod must know:

```bash
call "$a2p/v1/capacities/object-storage.stems" | jq .capacity.connection
call "$a2p/v1/capacities/access.encoder" | jq .capacity.connection
```

| `interface` of the access | `audience` of the access | Go on with |
|---|---|---|
| `aws-role` | `sts.amazonaws.com` | [On AWS](#on-aws) |
| `gcp-principal` | `//iam.googleapis.com/…` | [On Google Cloud](#on-google-cloud) |
| `gcp-principal` | `PROJECT.svc.id.goog` | [On Google Cloud, in GKE](#on-google-cloud-in-gke) |

## On AWS

Save this as `client.yaml`, with your four values, `bucket`, `region`, `role_arn` and `audience`, in the place of those of this example:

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

## On Google Cloud

The pod shows the token of its ServiceAccount, and a file without a secret tells the library how. Save this as `client.yaml`, with your `bucket`, and with your `audience` in both places. `GOOGLE_CLOUD_PROJECT` is the number
in the audience:

```yaml
apiVersion: v1
kind: ServiceAccount
metadata: {name: encoder, namespace: a2p-ns-team-a}
---
apiVersion: v1
kind: ConfigMap
metadata: {name: google, namespace: a2p-ns-team-a}
data:
  credentials.json: |
    {
      "type": "external_account",
      "audience": "//iam.googleapis.com/projects/210987654321/locations/global/workloadIdentityPools/a2p-workloads/providers/cluster",
      "subject_token_type": "urn:ietf:params:oauth:token-type:jwt",
      "token_url": "https://sts.googleapis.com/v1/token",
      "token_info_url": "https://sts.googleapis.com/v1/introspect",
      "credential_source": {"file": "/var/run/secrets/a2p/token"}
    }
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
        - {name: GOOGLE_APPLICATION_CREDENTIALS, value: /var/run/secrets/a2p/credentials.json}
        - {name: GOOGLE_CLOUD_PROJECT, value: "210987654321"}
      resources:
        requests: {cpu: 10m, memory: 128Mi}
        limits: {memory: 512Mi}
      volumeMounts:
        - {name: google, mountPath: /var/run/secrets/a2p, readOnly: true}
  volumes:
    - name: google
      projected:
        sources:
          - configMap: {name: google}
          - serviceAccountToken:
              audience: //iam.googleapis.com/projects/210987654321/locations/global/workloadIdentityPools/a2p-workloads/providers/cluster
              expirationSeconds: 3600
              path: token
```

- `IMAGE` is any image that the cluster has, with a client of Cloud Storage. The commands here need `gcloud`.
- The libraries of Google find the file by `GOOGLE_APPLICATION_CREDENTIALS`, and take a new session before one ends. Each has [a version from which it can](https://docs.cloud.google.com/iam/docs/workload-identity-federation-with-kubernetes#deploy).
- That of Python does not start without a project. What you do with objects does not use it.
- Do not ask for the bucket itself, as `get_bucket` of Python does: an access has no right to its settings. `bucket` does without.

`gcloud` does not look at the variable, so sign in once in each new pod:

```bash
kubectl apply -f client.yaml
kubectl -n a2p-ns-team-a wait pod/client --for=condition=Ready --timeout=120s
kubectl -n a2p-ns-team-a exec client -- sh -c 'gcloud auth login --cred-file="$GOOGLE_APPLICATION_CREDENTIALS"'
kubectl -n a2p-ns-team-a exec client -- sh -c \
  'echo hello | gcloud storage cp - "gs://$BUCKET/greeting" && gcloud storage cat "gs://$BUCKET/greeting"'
```

It prints `hello` at the end.

| It says | Look at |
|---|---|
| `There was a problem refreshing your current auth tokens` | The `audience`, in both places. When it is that of the access, ask the owner whether Google [has the keys of the cluster](prepare-a-gcp-project.md#before-you-begin) |
| `does not have permission`, or `403` | Try again in the first minutes after the access became `ready`. Then compare the namespace and the ServiceAccount that the message ends with, the `role`, and the name of the bucket |
| `404` for the bucket, or your objects are gone | The condition `Available` of the storage, [as on AWS](#on-aws) |

### On Google Cloud, in GKE

GKE gives each pod the session of its ServiceAccount. Use the file above without the ConfigMap, the volume, its mount and both variables `GOOGLE_*`, and do not sign in. What is left to look at:

- In a cluster of the mode Standard, add `nodeSelector: {iam.gke.io/gke-metadata-server-enabled: "true"}` to the `spec` of the pod. Autopilot refuses it, and does not need it.
- A pod with `hostNetwork: true` gets the identity of its node, and has no access.
- In the first seconds of a pod there may be no session yet: [try again](https://docs.cloud.google.com/kubernetes-engine/docs/concepts/workload-identity#restrictions).

### Bring back what was deleted

An access with `read-write` can do it. Each version of an object has a number, after the `#`:

```bash
gcloud storage ls --all-versions "gs://$BUCKET/greeting"                                  # former versions
gcloud storage cp "gs://$BUCKET/greeting#1798502400000000" "gs://$BUCKET/greeting"

gcloud storage ls --soft-deleted "gs://$BUCKET/**"                                        # versions that were deleted or have expired
gcloud storage restore "gs://$BUCKET/greeting#1798502400000000"
```

The second pair works for the days of soft delete that the plan says. For [the bucket itself](recover.md#a-bucket-that-was-deleted-in-google-cloud), ask the owner.

## Change what the pod may do

`role` is the only parameter that can change. Send all four:

```bash
call --request PUT "$a2p/v1/capacities/access.encoder" --header "Idempotency-Key: $(openssl rand -hex 16)" --data \
  '{"parameters":{"service":"object-storage.stems","namespace":"team-a","service_account":"encoder","role":"read-only"}}'
```

The pod keeps running. Do not count on the moment at which a lower role reaches a session that the pod already has: [nobody has measured it](../reference/capacity-api.md#access).

## Release it

**Delete the objects while you still have an access**: a bucket that is not empty is not removed, and without an access you cannot empty it any more. In this order:

1. Copy what you keep. There is no backup.
2. Delete the objects, with an access whose `role` is `read-write`. The second command must print nothing. On AWS:

   ```bash
   kubectl -n a2p-ns-team-a exec client -- sh -c 'aws s3 rm "s3://$BUCKET" --recursive'
   kubectl -n a2p-ns-team-a exec client -- sh -c 'aws s3 ls "s3://$BUCKET" --recursive'
   ```

   On Google Cloud, with the former versions:

   ```bash
   kubectl -n a2p-ns-team-a exec client -- sh -c 'gcloud storage rm --all-versions "gs://$BUCKET/**"'
   kubectl -n a2p-ns-team-a exec client -- sh -c 'gcloud storage ls --all-versions "gs://$BUCKET"'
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

**The storage is then `failed` with `release_failed` for some days**, on Google Cloud only when you left former versions. What you deleted is still there as a former version, for the days of the plan.
The release ends by itself once the last one has expired. Until then the name is not free. If you cannot wait, or left objects in it, ask the owner to [empty the bucket](empty-a-bucket.md).

Google keeps the bucket and what was deleted in it for [some more days](../reference/capacity-api.md#object-storage). That does not hold up the release.

`in_use` names the accesses that you must release first.
