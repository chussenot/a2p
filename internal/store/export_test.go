package store

// The tests are in a package of their own, because storetest imports this one.
var (
	Embedded    = embedded
	MigrateFrom = migrate
)

const AgentEvents = agentEvents
