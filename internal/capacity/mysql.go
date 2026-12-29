package capacity

var mysqlPlans = []Plan{
	{Name: "small", MemoryMiB: 512, StorageMiB: 2048, MaxConnections: 30},
	{Name: "medium", MemoryMiB: 1536, StorageMiB: 8192, MaxConnections: 100},
}

// mysql is a service (capacity-mysql): one MySQL with a volume and one database.
var mysql = service(Kind{
	Name:   "mysql",
	Prefix: "mysql",
	Description: "A MySQL with one database, app, on a volume, at mysql.a2p-mysql-NAME.svc:3306, inside the cluster. " +
		"It serves only the users of its attachments, each with a password: request an attachment to use it. " +
		"The name of an attachment to it has 28 characters at most. " +
		"Every pod of the cluster can reach its port and a2p does not encrypt the connection, so the password is the only protection. " +
		"A client that refuses TLS must ask for the server's public key. " +
		"A view, routine, trigger or event defined through an attachment fails after the release of that attachment until it is made again. " +
		"It is one pod with one volume and no backup, and a full volume stops the service until an operator enlarges or empties it. " +
		"A pod that does not start shows as reconciling until it starts or the mysql is released.",
	ConnectsBy:     "attachment",
	Interface:      "mysql",
	SecretKeys:     []string{"host", "port", "username", "password", "database", "url", "rotation"},
	attachmentName: 28, // the user is att_<name>, and an account of MySQL has 32 characters at most
	Loss:           "the mysql, its database, its volume and its accounts: nothing of them can be restored",
}, mysqlPlans)
