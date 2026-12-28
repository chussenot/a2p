# agent-access

## ADDED Requirements

### Requirement: a2p has no identity in a cloud
The server and its commands SHALL NOT hold, request or accept a credential, a role or a token of a cloud, for any purpose, reading included. A configuration that contains one SHALL be refused as an unknown member. What a2p knows of a cloud SHALL come from its engines.

#### Scenario: Server that was taken over
- **WHEN** someone has all files, tokens and network access of the server
- **THEN** they can propose merge requests and read what a2p reads, and get no session in any account or project

#### Scenario: Client of a cloud in the code
- **WHEN** a package of a2p other than the program of the pipeline imports a library of a cloud
- **THEN** the tests fail
