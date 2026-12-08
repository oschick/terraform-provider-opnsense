package interfaces

import (
	"context"
	"fmt"
	"regexp"
	"sync"
	"time"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/interfaces"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
)

// coreInterfaces are the assignments that carry the firewall's uplink and
// default LAN. Changing or deleting them needs allow_core_interfaces.
var coreInterfaces = map[string]bool{"wan": true, "lan": true, "wwan": true}

// assignmentKeyRe matches the keys core gives assignments.
var assignmentKeyRe = regexp.MustCompile(`^(wan|lan|wwan|opt[0-9]+)$`)

// deviceNameRe matches FreeBSD interface names as OPNsense uses them, e.g.
// vtnet0, igb1, vlan0.20, vlan01, qinq0.3.4, lagg0, wg1, and the legacy VLAN
// form vtnet0_vlan17.
var deviceNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]*[0-9]+(\.[0-9]+)*$`)

// ValidProtectedEntry reports whether s is an interface key or a device name.
// Anything else (an uppercase description, a typo with spaces) would never
// match and silently protect nothing, so the provider rejects it.
func ValidProtectedEntry(s string) bool {
	return assignmentKeyRe.MatchString(s) || deviceNameRe.MatchString(s)
}

// AssignmentGuard holds the provider's lockout settings for
// opnsense_interfaces_assignment.
type AssignmentGuard struct {
	// AllowCore permits changing and deleting the core interfaces, and tracking
	// a core interface for IPv6. It never unlocks a protected interface.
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

// AssignmentGuardFor returns the guard registered for c and whether there is one.
func AssignmentGuardFor(c *api.Client) (AssignmentGuard, bool) {
	g, ok := guards.Load(c)
	if !ok {
		return AssignmentGuard{}, false
	}
	return g.(AssignmentGuard), true
}

func (g AssignmentGuard) protects(s string) bool {
	for _, p := range g.Protected {
		if s != "" && p == s {
			return true
		}
	}
	return false
}

// check refuses an operation on the interface with key (empty for one not yet
// created) and the given devices. Protected keys and devices are refused for
// every operation; core interfaces only when the operation writes.
func (g AssignmentGuard) check(key string, writes bool, devices ...string) error {
	if g.protects(key) {
		return fmt.Errorf("interface %q is listed in the provider's protected_interfaces; it can't be imported, read or changed with this resource. Remove it from the configuration and the state", key)
	}
	for _, d := range devices {
		if g.protects(d) {
			return fmt.Errorf("device %q is listed in the provider's protected_interfaces; an assignment using it can't be imported, read or changed with this resource. Remove it from the configuration and the state", d)
		}
	}
	if writes && coreInterfaces[key] && !g.AllowCore {
		return fmt.Errorf("interface %q is a core interface; changing or deleting it needs allow_core_interfaces = true on the provider", key)
	}
	return nil
}

// checkTrack refuses IPv6 tracking of a protected interface, and of a core
// interface without allow_core_interfaces: applying it can restart the DHCPv6
// client on the tracked interface.
func (g AssignmentGuard) checkTrack(track string) error {
	if g.protects(track) {
		return fmt.Errorf("ipv6_track_interface %q is listed in the provider's protected_interfaces and can't be tracked; tracking it can restart its DHCPv6 client", track)
	}
	if track == "" || g.AllowCore || !coreInterfaces[track] {
		return nil
	}
	return fmt.Errorf("ipv6_track_interface %q is a core interface; tracking it can restart its DHCPv6 client and needs allow_core_interfaces = true on the provider", track)
}

// WarnUnmatchedProtected warns about protected entries that match no live
// interface key or device; such an entry is most likely a typo. A failed
// lookup is a warning too, since the guard itself still applies.
func WarnUnmatchedProtected(ctx context.Context, c *api.Client, protected []string) diag.Diagnostics {
	var diags diag.Diagnostics
	if len(protected) == 0 {
		return diags
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	info, err := (&interfaces.Controller{Api: c}).OverviewGet(ctx)
	if err != nil {
		diags.AddWarning("Protected interfaces not checked",
			fmt.Sprintf("Could not list the live interfaces to check protected_interfaces against them: %s", err))
		return diags
	}
	live := map[string]bool{}
	for _, row := range info.Rows {
		live[row.Identifier] = true
		live[row.Device] = true
	}
	for _, p := range protected {
		if !live[p] {
			diags.AddAttributeWarning(path.Root("protected_interfaces"), "Protected interface not found",
				fmt.Sprintf("%q matches no interface key or device on this OPNsense; check it for a typo.", p))
		}
	}
	return diags
}
