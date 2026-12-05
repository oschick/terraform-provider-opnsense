package interfaces

import (
	"fmt"
	"sync"

	"github.com/browningluke/opnsense-go/pkg/api"
)

// coreInterfaces are the assignments that carry the firewall's uplink and
// default LAN. Changing or deleting them needs allow_core_interfaces.
var coreInterfaces = map[string]bool{"wan": true, "lan": true, "wwan": true}

// AssignmentGuard holds the provider's lockout settings for
// opnsense_interfaces_assignment.
type AssignmentGuard struct {
	// AllowCore permits changing and deleting the core interfaces.
	AllowCore bool
	// Protected lists interface keys and devices refused for every operation.
	Protected []string
}

// guards maps each configured provider instance's client to its guard. The
// provider hands resources only the *api.Client, so the guard is looked up by
// that pointer; every provider instance (alias) has its own client.
var guards sync.Map

// RegisterAssignmentGuard records the guard of the provider instance that owns c.
func RegisterAssignmentGuard(c *api.Client, g AssignmentGuard) {
	guards.Store(c, g)
}

// AssignmentGuardFor returns the guard registered for c. An unregistered
// client gets the zero guard: core interfaces refused, nothing else protected.
func AssignmentGuardFor(c *api.Client) AssignmentGuard {
	if g, ok := guards.Load(c); ok {
		return g.(AssignmentGuard)
	}
	return AssignmentGuard{}
}

// check refuses an operation on the interface with key (empty for one not yet
// created) and the given devices. Protected keys and devices are refused for
// every operation; core interfaces only when the operation writes.
func (g AssignmentGuard) check(key string, writes bool, devices ...string) error {
	for _, p := range g.Protected {
		if p == key && key != "" {
			return fmt.Errorf("interface %q is listed in the provider's protected_interfaces; it can't be imported, read or changed with this resource. Remove it from the configuration and the state", key)
		}
		for _, d := range devices {
			if d != "" && p == d {
				return fmt.Errorf("device %q is listed in the provider's protected_interfaces; an assignment using it can't be imported, read or changed with this resource. Remove it from the configuration and the state", d)
			}
		}
	}
	if writes && coreInterfaces[key] && !g.AllowCore {
		return fmt.Errorf("interface %q is a core interface; changing or deleting it needs allow_core_interfaces = true on the provider", key)
	}
	return nil
}
