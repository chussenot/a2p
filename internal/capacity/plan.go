package capacity

import (
	"fmt"
	"strings"
)

// Plan is a row of the table of plans of a kind: a size with a name. The server writes the
// name and the settings into the file of the Capacity, so that a reviewer reads real numbers.
// The settings of a plan that was released never change: another size is another plan.
type Plan struct {
	Name                  string
	MemoryMiB, StorageMiB int
	// MaxConnections is the most connections, for a kind that limits them.
	MaxConnections int
}

func (p Plan) size() string {
	if p.MaxConnections > 0 {
		return fmt.Sprintf("%d MiB of memory, %d MiB of storage and %d connections", p.MemoryMiB, p.StorageMiB, p.MaxConnections)
	}
	return fmt.Sprintf("%d MiB of memory and %d MiB of storage", p.MemoryMiB, p.StorageMiB)
}

var redisPlans = []Plan{
	{Name: "small", MemoryMiB: 64, StorageMiB: 512},
	{Name: "medium", MemoryMiB: 256, StorageMiB: 2048},
}

// planParameter is the parameter plan of a kind with these plans: its listed values, and a
// description that states the settings of each, and what no plan of a service has (ADR-0014).
// A change cannot change it: the claim of a volume does not shrink, and not every storage
// class can make one larger.
func planParameter(plans []Plan) Parameter {
	p := Parameter{Name: planName, Type: "string", Required: true, Minimum: len(plans[0].Name), Immutable: true}
	var sizes []string
	for _, plan := range plans {
		p.Values = append(p.Values, plan.Name)
		p.Minimum, p.Maximum = min(p.Minimum, len(plan.Name)), max(p.Maximum, len(plan.Name))
		sizes = append(sizes, plan.Name+" has "+plan.size())
	}
	p.Description = "The size, which cannot be changed afterwards: " + strings.Join(sizes, ", ") + ". No plan has backups or a second pod."
	return p
}
