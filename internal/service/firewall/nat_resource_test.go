package firewall_test

import (
	"fmt"
	"testing"

	"github.com/browningluke/terraform-provider-opnsense/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccFirewallNatResourceStaticPort(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccFirewallNatResourceConfig(true, "Testing NAT static port"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("opnsense_firewall_nat.test", "static_port", "true"),
					resource.TestCheckResourceAttrSet("opnsense_firewall_nat.test", "id"),
				),
			},
			{
				ResourceName:      "opnsense_firewall_nat.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: testAccFirewallNatResourceConfig(false, "Testing NAT static port"),
				Check:  resource.TestCheckResourceAttr("opnsense_firewall_nat.test", "static_port", "false"),
			},
		},
	})
}

func testAccFirewallNatResourceConfig(staticPort bool, description string) string {
	return fmt.Sprintf(`
resource "opnsense_firewall_nat" "test" {
  interface   = "wan"
  protocol    = "any"
  static_port = %[1]t
  target = {
    ip = "wanip"
  }
  description = %[2]q
}
`, staticPort, description)
}
