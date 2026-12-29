# ucp-discovery

## MODIFIED Requirements

### Requirement: Only registered and public profile addresses
The server SHALL fetch only profile addresses of agents in the registry, once their token was accepted. It SHALL refuse to connect to an address that resolves to a special-use IP, checked at the connection, except in networks that the configuration lists for this, and loopback when the server itself listens on loopback. No configuration SHALL open link-local addresses, or those where AWS or Google Cloud gives credentials to a machine.

#### Scenario: Private address
- **WHEN** a configured profile's host resolves to `169.254.169.254` or `10.0.0.1`
- **THEN** no connection is made and the answer is 424 `profile_unreachable`

#### Scenario: Network of the company
- **WHEN** the configuration lists `10.20.0.0/16` and the profiles of two agents resolve to `10.20.0.1` and `10.21.0.1`
- **THEN** the first one is fetched, and no connection is made for the second

#### Scenario: Metadata of a cloud
- **WHEN** the configuration lists a network that contains `169.254.169.254`
- **THEN** the server does not start
