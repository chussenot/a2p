package capacity

var postgresqlPlans = []Plan{
	{Name: "small", MemoryMiB: 256, StorageMiB: 1024, MaxConnections: 30},
	{Name: "medium", MemoryMiB: 1024, StorageMiB: 4096, MaxConnections: 100},
}

// postgresql is a service (capacity-postgresql): one PostgreSQL with a volume and one database.
var postgresql = service(Kind{
	Name:   "postgresql",
	Prefix: "pg",
	Description: "A PostgreSQL with one database, app, on a volume, at postgresql.a2p-pg-NAME.svc:5432, inside the cluster. " +
		"It serves only the users of its attachments, each with a password: request an attachment to use it. " +
		"Every pod of the cluster can reach its port and a2p does not encrypt the connection, so the password is the only protection. " +
		"It is one pod with one volume and no backup, and a full volume stops the service until an operator enlarges or empties it. " +
		"A pod that does not start shows as reconciling until it starts or the postgresql is released.",
	ConnectsBy: "attachment",
	Interface:  "postgresql",
	SecretKeys: []string{"host", "port", "username", "password", "database", "url", "rotation"},
	Loss:       "the postgresql, its database, its volume and its roles: nothing of them can be restored",
}, postgresqlPlans)
