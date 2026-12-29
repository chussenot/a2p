package capacity

var rabbitmqPlans = []Plan{
	{Name: "small", MemoryMiB: 384, StorageMiB: 1024},
	{Name: "medium", MemoryMiB: 1024, StorageMiB: 4096},
}

// rabbitmq is a service (capacity-rabbitmq): one RabbitMQ with a volume and the virtual host /.
var rabbitmq = service(Kind{
	Name:   "rabbitmq",
	Prefix: "rmq",
	Description: "A RabbitMQ with one virtual host, /, on a volume, at rabbitmq.a2p-rmq-NAME.svc:5672 for AMQP 0-9-1, inside the cluster. " +
		"It serves only the users of its attachments, each with a password: request an attachment to use it. " +
		"It stops accepting messages when it uses 40 percent of the memory of its plan. " +
		"Every pod of the cluster can reach its port and a2p does not encrypt the connection, so the password is the only protection. " +
		"It is one pod with one volume and no backup, and a full volume stops the service until an operator enlarges or empties it. " +
		"A pod that does not start shows as reconciling until it starts or the rabbitmq is released.",
	ConnectsBy: "attachment",
	Interface:  "amqp",
	SecretKeys: []string{"host", "port", "username", "password", "vhost", "url", "rotation"},
	Loss:       "the rabbitmq, its queues, its messages, its volume and its users: nothing of them can be restored",
}, rabbitmqPlans)
