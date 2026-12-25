---
title: Command line
description: The commands, configuration and exit codes of the a2p binary.
audience: users
---

# Command line

| Command | Does |
|---|---|
| `a2p serve --config <file>` | Serves agents until SIGTERM or SIGINT, then finishes the requests under way, for at most 50 seconds |
| `a2p database migrate --database <file>` | Applies the missing migrations, each once and whole, and names them |
| `a2p database status --database <file>` | Prints the schema's version, the missing migrations and the number of records of each table. Exits with 1 when one is missing |
| `a2p version`, `--version`, `-v` | Prints `a2p <version>` |
| `a2p help`, `--help`, `-h` | Prints the usage |

The version is the one set at link time, else the module version of a
`go install`ed binary, else `dev`.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Success, or `serve` stopped as asked |
| 1 | `serve` could not start or listen, or cut a request off while stopping; or the command failed. One line on stderr says why |
| 2 | Usage error: no argument, a missing or unknown one. The usage goes to stderr |

## Connection to the database

The file of `--database` has one connection string, of an administrator
([how to get one](../how-to/run-the-database.md)):

```text
postgres://USER:PASSWORD@HOST:PORT/DATABASE?sslmode=verify-full
```

`sslmode` is required, and is `verify-full` or `disable`. A special character of the password is
percent-encoded. The file is read again for each new connection, and its content is never printed.

## Configuration of `serve`

One JSON file. An unknown field, a missing one or a value that is not allowed stops the start, so
that a typing error cannot lift a limit. It is read once: a change needs a restart, which loses
nothing. `scripts/a2p.sh setup` writes a first one ([how](../how-to/run-the-server.md)).

| Field | Value |
|---|---|
| `listen` | Address and port, such as `127.0.0.1:8443`. Without `tls` it must be loopback |
| `public_url` | `https://host[:port]`, without a path: what the profile announces |
| `tls.certificate_file`, `tls.key_file` | PEM files. TLS 1.3 only. Optional on loopback, for development |
| `gitlab.url` | `http[s]://host[:port]`, also the start of the addresses given to agents |
| `gitlab.project_id` | The project that gets the merge requests |
| `gitlab.username` | The server's own account. Merge requests of others are ignored |
| `gitlab.token_file` | Its token, read at each call: a rotation needs no restart |
| `kubernetes.url`, `kubernetes.ca_file` | The API server and its authority |
| `kubernetes.token_file` | The token of the read-only service account, read at each call |
| `log_level` | `debug`, `info` (default), `warn` or `error` |
| `agents[]` | At least one |

Each agent:

| Field | Value |
|---|---|
| `name` | 1 to 39 lower-case letters, digits and hyphens, starting with a letter. Owns what it requests: do not reuse a name |
| `token_sha256` | SHA-256 of its bearer token, in hexadecimal: `printf %s "$token" \| sha256sum` |
| `profile` | The `https` address of its UCP profile, which it sends in `UCP-Agent` |
| `max_open_changes` | Most open merge requests at a time, 5 by default |
| `kinds` | The kinds it may request. `{"namespace": {"max": {"cpu_millicores": 1000}}}` also limits a number; without `max`, the range of the kind applies |

`HTTP_PROXY` and `HTTPS_PROXY` are ignored: the server calls GitLab, Kubernetes and the profiles
directly.

## Health

| Path | Answer |
|---|---|
| `GET /healthz` | 200 while the process serves |
| `GET /readyz` | 200 when GitLab and Kubernetes accept the server's credentials, else 503 with the one that does not. A result is reused for 5 seconds |

## Logs

JSON lines on stderr. Every request has a `request` line with `request_id`, `method`, `route`,
`status`, `duration_ms` and `agent`. Every write, accepted or refused, also has a `write` line, the
audit trail: `agent`, `action`, `capacity`, `outcome` and `merge_request`. `outcome` is `submitted`,
`replayed`, `completed` (the merge request of an earlier request that was cut off) or the code of
the refusal. An agent can choose the id with the header `Request-Id`. No
token or idempotency key is ever logged.
