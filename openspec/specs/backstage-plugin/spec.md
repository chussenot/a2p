# backstage-plugin Specification

## Purpose

How Backstage shows the Capacities of a2p: a provider that turns the catalog into entities, and a card. This specification covers the entities and their annotations, what the card shows, what happens when a2p does not answer, and that nothing of it can write or is needed by an agent.

## Requirements

### Requirement: Capacities are Resources of Backstage
The entity provider SHALL give Backstage one `Resource` for each Capacity of the catalog of a2p, named like its id in the namespace `a2p`, with the kind as its type, the agent as its owner, and `dependsOn` for each Capacity it depends on. It SHALL give one `Group` for each agent that owns one, named like the agent's id there, with the agent's name as its display name. It SHALL replace all its entities at each reading, so that a Capacity that left the catalog leaves Backstage.

#### Scenario: Attachment
- **WHEN** the catalog has `redis.orders`, `namespace.team-a` and the attachment `team-a-cache` of one agent
- **THEN** Backstage has three Resources, the attachment depends on the two others, and the three are owned by the Group of that agent

#### Scenario: Resource of another source with the same name
- **WHEN** another source of Backstage has a Resource `namespace.team-a` in the namespace `default`
- **THEN** it stays as it is, and the Resource of a2p is another one, in the namespace `a2p`

#### Scenario: Released
- **WHEN** a Capacity was released and the provider has read the catalog again
- **THEN** its Resource is gone

#### Scenario: Reading that fails
- **WHEN** a2p does not answer, gives any answer but 200, as a 401 after the reader was revoked or a 503, or gives an answer that is not valid against the schema of the catalog
- **THEN** the entities stay as they were, and the error is logged without the token

### Requirement: What a Resource shows
A Resource of a2p SHALL carry, as annotations and links, the phase, its reason, the time of its observation, the provisioner, the plan when the kind has one, the address of its latest merge request, and its `connection`: host and port, or the namespace, the name and the keys of a Secret. It SHALL carry no value of a Secret, and the provider SHALL have none to carry.

#### Scenario: Attachment
- **WHEN** the Resource of an attachment is read
- **THEN** it names the Secret and its keys, and has no password

### Requirement: Names of the annotations
The annotations SHALL begin with `a2p.chussenot.github.io/` and be `phase`, `reason`, `observed-at`, `provisioner`, `plan`, `merge-request`, `on-main`, and for a connection `host` and `port`, or `secret-namespace`, `secret-name` and `secret-keys`, the keys in one value with commas between them. One that has no value SHALL be absent; `on-main` SHALL be `true` or `false`. The annotation of a Component SHALL be `a2p.chussenot.github.io/namespace`.

#### Scenario: Attachment to a redis
- **WHEN** the Resource of an attachment whose namespace is `team-a` and whose alias is `cache` is read
- **THEN** `secret-namespace` is `a2p-ns-team-a`, `secret-name` is `a2p-att-cache`, `secret-keys` is `host,port,username,password,url,rotation`, and it has no `host`

### Requirement: The card
The frontend plugin SHALL have one card. On a Resource of a2p it SHALL show kind, plan, phase, reason, age of the observation, owner, provisioner, connection, what it depends on, what depends on it, and the link to its merge request when it has one. On a Component with the annotation `a2p.chussenot.github.io/namespace` it SHALL show that namespace and the attachments into it, with their services. A phase `unknown`, or older than three minutes by the browser's clock, SHALL be shown as stale.

#### Scenario: Application
- **WHEN** a Component names the namespace `team-a`, which has an attachment to a redis
- **THEN** its card shows the namespace, the attachment and the redis, each with its phase

#### Scenario: Name that no Capacity has
- **WHEN** a Component names a namespace that the catalog does not have
- **THEN** the card says that it was not found, and nothing is created

#### Scenario: Dependency that Backstage does not have
- **WHEN** a Resource depends on a Capacity that left the catalog, or that the provider has not read yet
- **THEN** the card shows its id as text, marked as not found

#### Scenario: Page left open
- **WHEN** the card was shown and the page stays open
- **THEN** it shows what the entity had when it was loaded, with the age counted at that moment: it does not read again by itself

#### Scenario: Server stopped
- **WHEN** a2p has not answered for more than three minutes
- **THEN** the card shows the last phases as stale

### Requirement: The plugin can only read
The provider SHALL call a2p with `GET` on the catalog only, with a reader's token that it reads from a file at each run. It SHALL refuse an address that is not `https`, verify the certificate against the trust store of Node, and have no setting that turns this off. The frontend plugin SHALL call the catalog of Backstage only, and SHALL have no control that requests, changes or releases a Capacity. The annotation of a Component SHALL give no right and create no relation.

#### Scenario: Address without TLS
- **WHEN** the provider is configured with `http://` or meets a certificate that it cannot verify
- **THEN** it sends no token, keeps the former entities and logs the error

#### Scenario: Token
- **WHEN** the configuration, the logs and the entities of Backstage are searched after a run
- **THEN** the reader's token is in none of them

#### Scenario: Agent's token given by mistake
- **WHEN** the provider is given an agent's token
- **THEN** a2p answers 401, no Capacity is added, and former entities stay, as for a reading that fails

### Requirement: Agents work without Backstage
Nothing of a2p SHALL call Backstage or need it. TypeScript SHALL exist in `backstage/` only, and its checks SHALL run inside the existing mise tasks `lint` (types and lint) and `test` (tests and build), each of which first installs the dependencies exactly as the lock file has them. The task `build`, which the server and the scenarios need, SHALL stay that of the Go binary alone.

#### Scenario: Backstage absent
- **WHEN** no Backstage runs
- **THEN** every scenario of the services succeeds

#### Scenario: One task alone
- **WHEN** a contributor runs `mise run test` alone on a fresh clone
- **THEN** the dependencies are installed from the lock file and the tests of `backstage/` run

#### Scenario: Server without Node
- **WHEN** `mise run build`, `mise run serve` or a scenario of a service runs
- **THEN** nothing of `backstage/` is installed or built

#### Scenario: One command
- **WHEN** a contributor runs `mise run check`
- **THEN** the types, the lint, the tests and the build of `backstage/` are part of it

### Requirement: The test application is not a product
`backstage/packages/` SHALL hold the smallest application that loads the module and the plugin, for the tests of this repository. The documentation SHALL say that it is not a Backstage to deploy, and how to add the two packages to one.

#### Scenario: Reader of the documentation
- **WHEN** someone wants a2p in their own Backstage
- **THEN** the how-to gives the two packages, the configuration and the command that makes the reader's token
