package capacity

var kafkaPlans = []Plan{
	{Name: "small", MemoryMiB: 768, StorageMiB: 2048},
	{Name: "medium", MemoryMiB: 2048, StorageMiB: 8192},
}

// kafka is a service (capacity-kafka): one Kafka broker with a volume.
var kafka = service(Kind{
	Name:   "kafka",
	Prefix: "kafka",
	Description: "A Kafka of one broker, on a volume, at kafka.a2p-kafka-NAME.svc:9092, inside the cluster. " +
		"It serves only the users of its attachments, each with a password: request an attachment to use it. " +
		"Messages are kept seven days, whatever their size, in segments of 64 MiB. A topic is not created by a first message, and has one copy. " +
		"Every pod of the cluster can reach its port and a2p does not encrypt the connection, so the password is the only protection. " +
		"It is one pod with one volume and no backup, and a full volume stops the service until an operator enlarges or empties it. " +
		"A pod that does not start shows as reconciling until it starts or the kafka is released.",
	ConnectsBy: "attachment",
	Interface:  "kafka",
	SecretKeys: []string{"host", "port", "bootstrap", "username", "password", "mechanism", "protocol", "rotation"},
	Loss:       "the kafka, its topics, its messages, its volume and its users: nothing of them can be restored",
}, kafkaPlans)
