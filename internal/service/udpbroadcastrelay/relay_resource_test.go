package udpbroadcastrelay_test

import (
	"testing"

	"github.com/browningluke/terraform-provider-opnsense/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// Needs the os-udpbroadcastrelay plugin on the firewall. The relay stays
// disabled, so no process starts; the lab only has lan and wan.
func TestAccUdpbroadcastrelayResource(t *testing.T) {
	const res = "opnsense_udpbroadcastrelay.test"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccUdpbroadcastrelayConfig(`["239.255.255.250"]`, "", "iac acc relay"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(res, "enabled", "false"),
					resource.TestCheckResourceAttr(res, "interfaces.#", "2"),
					resource.TestCheckTypeSetElemAttr(res, "interfaces.*", "lan"),
					resource.TestCheckTypeSetElemAttr(res, "interfaces.*", "wan"),
					resource.TestCheckResourceAttr(res, "multicast_addresses.#", "1"),
					resource.TestCheckTypeSetElemAttr(res, "multicast_addresses.*", "239.255.255.250"),
					resource.TestCheckResourceAttr(res, "source_address", ""),
					resource.TestCheckResourceAttr(res, "listen_port", "1900"),
					resource.TestCheckResourceAttr(res, "instance_id", "62"),
					resource.TestCheckResourceAttr(res, "revert_ttl", "false"),
					resource.TestCheckResourceAttr(res, "description", "iac acc relay"),
					resource.TestCheckResourceAttrSet(res, "id"),
				),
			},
			{ResourceName: res, ImportState: true, ImportStateVerify: true},
			{
				Config: testAccUdpbroadcastrelayConfig(`["239.255.255.250", "224.0.0.251"]`, "192.0.2.1", "iac acc relay updated"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(res, "multicast_addresses.#", "2"),
					resource.TestCheckTypeSetElemAttr(res, "multicast_addresses.*", "224.0.0.251"),
					resource.TestCheckResourceAttr(res, "source_address", "192.0.2.1"),
					resource.TestCheckResourceAttr(res, "description", "iac acc relay updated"),
				),
			},
			{ResourceName: res, ImportState: true, ImportStateVerify: true},
		},
	})
}

func testAccUdpbroadcastrelayConfig(multicast, source, description string) string {
	return `
resource "opnsense_udpbroadcastrelay" "test" {
  enabled             = false
  interfaces          = ["wan", "lan"]
  multicast_addresses = ` + multicast + `
  source_address      = "` + source + `"
  listen_port         = 1900
  instance_id         = 62
  description         = "` + description + `"
}
`
}
