---
title: "ADR-0008: UCP describes Capacity, ACP does not"
description: Which agent protocol the server speaks, what it claims of it, and why there is no Agentic Commerce Protocol endpoint.
audience: contributors
---

# ADR-0008: UCP describes Capacity, ACP does not

Status: Accepted

## Context

Two open protocols let agents deal with a business. Both were read at a fixed version:

- **Universal Commerce Protocol (UCP)**, version `2026-08-25`. A business publishes a profile
  at `/.well-known/ucp` with its services and capabilities. Anybody may define capabilities
  under a domain they control, and the negotiation, errors and envelopes apply to them.
- **Agentic Commerce Protocol (ACP)**, snapshot `2026-04-17`, in beta. It defines carts, checkout
  sessions, delegated payment and authentication, product feeds and order webhooks. Its
  extensions add to a checkout. Discovery is a proposal that no snapshot contains.

## Decision

- **UCP, REST binding only**, for discovery and for the shared conventions. Capacity is the
  service `io.github.chussenot.platform` and the capability
  `io.github.chussenot.platform.capacity`, with schemas under `chussenot.github.io`, the host
  that the name requires.
- **No ACP endpoint.** ACP has no operation that means "provision this", and none that means
  "is it ready?". Capacity has no price, buyer, cart or payment. An endpoint would have to
  present a request as a checkout and a merge as an order: a client that believed it would
  act on facts that are not true.
- **No ACP dependency, and no simulation** of a payment or an entitlement.
- **Only what is tested is claimed.** The server declares no `dev.ucp.*` capability. The
  reference page says which rules of UCP were verified and which were not.

## When to come back to it

If Capacity is ever sold: ACP or UCP's own checkout would then end with a paid order, and the
fulfilment of that order would be a request to this API. The boundary stays where it is.
Or if ACP publishes a contract for provisioning.

## Consequences

- A client that speaks ACP only cannot use the server.
- An agent needs a UCP profile of its own that declares the capability: UCP asks for it on
  every request.
- An answer to an understood request that cannot be satisfied has the status 200 with an
  error inside, which is UCP's convention and surprises at first.
- A new version of UCP is a change to propose, not an update to accept.

Sources: [UCP 2026-08-25](https://github.com/Universal-Commerce-Protocol/ucp/tree/v2026-08-25),
[ACP 2026-04-17](https://github.com/agentic-commerce-protocol/agentic-commerce-protocol/tree/main/spec/2026-04-17).
