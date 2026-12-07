package dhcrelay_test

import (
	"testing"

	"github.com/browningluke/terraform-provider-opnsense/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// The relay stays disabled: the lab LAN may run its own DHCP server, and a
// relay on that interface must never start. The destination uses the
// documentation range.
func TestAccDhcrelayRelayResource(t *testing.T) {
	const dest = "opnsense_dhcrelay_destination.test"
	const relay = "opnsense_dhcrelay_relay.test"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccDhcrelayConfig(`["192.0.2.10"]`, "", false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(dest, "name", "iac_acc_dhcrelay"),
					resource.TestCheckResourceAttr(dest, "servers.#", "1"),
					resource.TestCheckTypeSetElemAttr(dest, "servers.*", "192.0.2.10"),
					resource.TestCheckResourceAttrSet(dest, "id"),
					resource.TestCheckResourceAttr(relay, "enabled", "false"),
					resource.TestCheckResourceAttr(relay, "interface", "lan"),
					resource.TestCheckResourceAttrPair(relay, "destination", dest, "id"),
					resource.TestCheckResourceAttr(relay, "agent_info", "false"),
					resource.TestCheckResourceAttr(relay, "circuit_id", ""),
					resource.TestCheckResourceAttrSet(relay, "id"),
				),
			},
			{ResourceName: dest, ImportState: true, ImportStateVerify: true},
			{ResourceName: relay, ImportState: true, ImportStateVerify: true},
			{
				Config: testAccDhcrelayConfig(`["192.0.2.11", "192.0.2.10"]`, "iac-circuit", true),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(dest, "servers.#", "2"),
					resource.TestCheckTypeSetElemAttr(dest, "servers.*", "192.0.2.10"),
					resource.TestCheckTypeSetElemAttr(dest, "servers.*", "192.0.2.11"),
					resource.TestCheckResourceAttr(relay, "enabled", "false"),
					resource.TestCheckResourceAttr(relay, "agent_info", "true"),
					resource.TestCheckResourceAttr(relay, "circuit_id", "iac-circuit"),
				),
			},
			{ResourceName: dest, ImportState: true, ImportStateVerify: true},
			{ResourceName: relay, ImportState: true, ImportStateVerify: true},
		},
	})
}

func testAccDhcrelayConfig(servers, circuitID string, agentInfo bool) string {
	agent := "false"
	if agentInfo {
		agent = "true"
	}
	return `
resource "opnsense_dhcrelay_destination" "test" {
  name    = "iac_acc_dhcrelay"
  servers = ` + servers + `
}

resource "opnsense_dhcrelay_relay" "test" {
  enabled     = false
  interface   = "lan"
  destination = opnsense_dhcrelay_destination.test.id
  agent_info  = ` + agent + `
  circuit_id  = "` + circuitID + `"
}
`
}
