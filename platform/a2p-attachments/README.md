# Attachments requested by agents

`a2p serve` writes here, through merge requests: one file per attachment, `<name>.json`, an Argo CD
Application that installs the chart [`platform/attachment/`](../attachment/). Do not edit them by
hand. The Application [`a2p-attachments`](../apps/a2p-attachments.yaml) applies them.

An attachment gives the pods of one namespace of an agent a user and a password of one of its
services, in the Secret `a2p-att-<alias>` of the namespace `a2p-ns-<namespace>`. A job makes the
password in the cluster, after each synchronization of everything, unless the Secret has the
rotation of the file and a password that the service accepts: no file here has one. Removing the
file drops the user.

The file of the attachment `orders-team-a` of the agent `agt-0123456789abcdef0123456789abcdef`, which attaches the redis
`orders` to the namespace `team-a`:

```json
{
  "apiVersion": "argoproj.io/v1alpha1",
  "kind": "Application",
  "metadata": {
    "name": "a2p-att-orders-team-a",
    "namespace": "argocd",
    "annotations": {
      "a2p.chussenot.github.io/owner": "agt-0123456789abcdef0123456789abcdef"
    },
    "finalizers": [
      "resources-finalizer.argocd.argoproj.io",
      "post-delete-finalizer.argocd.argoproj.io",
      "post-delete-finalizer.argocd.argoproj.io/cleanup"
    ]
  },
  "spec": {
    "project": "default",
    "source": {
      "repoURL": "http://gitlab.gitlab.svc/root/a2p.git",
      "targetRevision": "main",
      "path": "platform/attachment",
      "helm": {
        "valuesObject": {
          "name": "orders-team-a",
          "owner": "agt-0123456789abcdef0123456789abcdef",
          "serviceKind": "redis",
          "service": "orders",
          "serviceNamespace": "a2p-redis-orders",
          "namespace": "team-a",
          "alias": "cache",
          "rotation": 1
        }
      }
    },
    "destination": {
      "server": "https://kubernetes.default.svc"
    },
    "syncPolicy": {
      "automated": {
        "prune": true,
        "selfHeal": true
      },
      "retry": {
        "limit": 5,
        "backoff": {
          "duration": "10s",
          "factor": 2,
          "maxDuration": "1m"
        }
      }
    }
  }
}
```

The three finalizers are needed. Argo CD adds the two of the job that drops the user by itself, and
`a2p-attachments` removes what the file does not have: without them here, the Application is deleted
without that job, and the user stays in the service.
