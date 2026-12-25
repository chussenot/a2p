# ucp-discovery Specification

## MODIFIED Requirements

### Requirement: Only registered and public profile addresses
The server SHALL fetch only profile addresses of agents in the registry, once their token was accepted. It SHALL refuse to connect to an address that resolves to a special-use IP, checked at the connection, except loopback when the server itself listens on loopback.

#### Scenario: Private address
- **WHEN** a configured profile's host resolves to `169.254.169.254` or `10.0.0.1`
- **THEN** no connection is made and the answer is 424 `profile_unreachable`
