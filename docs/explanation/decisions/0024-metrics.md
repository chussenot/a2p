---
title: "ADR-0024: a2p offers metrics for Prometheus, on an address of its own"
description: Why the server gets a metrics library, why that of Prometheus and not OpenTelemetry's, what a metric may name, and what is computed only when somebody asks.
audience: contributors
---

# ADR-0024: a2p offers metrics for Prometheus, on an address of its own

Status: Accepted

## Context

a2p can stop doing its work without failing: a request that never gets its merge request, observations that stand still, a token that nobody renewed. The log says so to someone who reads it. An alert needs numbers, and their history.

| | client_golang | OpenTelemetry's SDK | By hand |
|---|---|---|---|
| What reads it | Prometheus, and every collector of OpenTelemetry | A collector that a2p is told about, or Prometheus through client_golang | As client_golang |
| New modules in the program | 9 | More: its own, and those 9 with the reader for Prometheus | None |
| Configuration of a2p | An address | An address or a collector, its credential, an interval | An address |
| When what reads it is away | Nothing happens | A queue, a loss | Nothing happens |
| To maintain | A version | Several, that must fit together | The format, histograms, escaping, counting from several goroutines |

## Decision

- **`github.com/prometheus/client_golang`**, the second direct dependency of the module. A platform with OpenTelemetry reads `/metrics` with the receiver of its collector, so nothing is decided for it.
- **An address of its own**, `metrics_listen`, in plain HTTP and without a credential, and none without that member. The address of agents answers `/metrics` with 404. Who can reach the other one is decided by the network that it is put in.
- **No metric names an agent, a Capacity or a request.** They are many, and whoever reads metrics may not know them. A test reads all labels and refuses one that it does not know.
- **What the database knows is read when somebody asks for it**, in one snapshot. Every server gives the same numbers, and an alert takes the worst. Nothing is counted twice, and a server that started a moment ago has them all.
- **Only the database is asked.** GitLab and Kubernetes are not: metrics are for the time when one of them is away. So whoever makes the GitLab token writes its end into a file, which also saves a permission: to read its own end, a fine-grained token needs the right to read every token of its user.

## Alternatives not kept

- **OpenTelemetry's SDK with a push.** It is the better choice for traces, which a2p does not have. Then it can come beside this one.
- **By hand.** A hundred lines for counters and gauges. Histograms, and a format that changes with what the reader accepts, are what the library is for.
- **A loop that computes the numbers every 30 seconds.** One more thing that can stand still, and numbers that are old when they are read.
- **`/metrics` beside the API, with the token of a reader.** A reader sees names, so Prometheus would hold a secret that it does not need.

## Consequences

- The program has 9 more modules, and its size grows by about a fifth.
- One reading is a snapshot of the living Capacities, with a look at the events of each: a few milliseconds for hundreds. For tens of thousands it needs a table of its own.
- An alert must take the maximum over the servers, not their sum.
- `promtool` is among the tools, to test the rules.
