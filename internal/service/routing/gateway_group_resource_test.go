package routing_test

import (
	"strconv"
	"testing"

	"github.com/browningluke/terraform-provider-opnsense/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// The test creates its own gateways (unmonitored, on documentation addresses)
// and leaves every interface alone.
func TestAccRoutingGatewayGroupResource(t *testing.T) {
	const res = "opnsense_routing_gateway_group.test"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccRoutingGatewayGroupConfig(1, 2, "down", false, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(res, "name", "iac_acc_gwgrp"),
					resource.TestCheckResourceAttr(res, "trigger", "down"),
					resource.TestCheckResourceAttr(res, "pool_options", ""),
					resource.TestCheckResourceAttr(res, "members.#", "2"),
					resource.TestCheckTypeSetElemNestedAttrs(res, "members.*", map[string]string{"gateway": "iac_acc_gw_a", "tier": "1"}),
					resource.TestCheckTypeSetElemNestedAttrs(res, "members.*", map[string]string{"gateway": "iac_acc_gw_b", "tier": "2"}),
					resource.TestCheckResourceAttrSet(res, "id"),
				),
			},
			{
				ResourceName:      res,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: testAccRoutingGatewayGroupConfig(2, 1, "downloss", false, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(res, "trigger", "downloss"),
					resource.TestCheckResourceAttr(res, "members.#", "2"),
					resource.TestCheckTypeSetElemNestedAttrs(res, "members.*", map[string]string{"gateway": "iac_acc_gw_a", "tier": "2"}),
					resource.TestCheckTypeSetElemNestedAttrs(res, "members.*", map[string]string{"gateway": "iac_acc_gw_b", "tier": "1"}),
				),
			},
			// Gateway a (tier 2) is disabled: core drops it from the options the
			// get endpoint offers, but the stored member must stay.
			{
				Config: testAccRoutingGatewayGroupConfig(2, 1, "downloss", true, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(res, "members.#", "2"),
					resource.TestCheckTypeSetElemNestedAttrs(res, "members.*", map[string]string{"gateway": "iac_acc_gw_a", "tier": "2"}),
				),
			},
			{
				ResourceName:      res,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: testAccRoutingGatewayGroupConfig(2, 1, "downloss", true, "updated"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(res, "description", "updated"),
					resource.TestCheckResourceAttr(res, "members.#", "2"),
					resource.TestCheckTypeSetElemNestedAttrs(res, "members.*", map[string]string{"gateway": "iac_acc_gw_a", "tier": "2"}),
					resource.TestCheckTypeSetElemNestedAttrs(res, "members.*", map[string]string{"gateway": "iac_acc_gw_b", "tier": "1"}),
				),
			},
		},
	})
}

func testAccRoutingGatewayGroupConfig(tierA, tierB int, trigger string, disableA bool, description string) string {
	gateway := func(name, addr string, disabled bool) string {
		return `
resource "opnsense_routing_gateway" "` + name + `" {
  name            = "iac_acc_gw_` + name + `"
  interface       = "lan"
  ipprotocol      = "inet"
  gateway         = "` + addr + `"
  priority        = 255
  weight          = 1
  disabled        = ` + strconv.FormatBool(disabled) + `
  defaultgw       = false
  fargw           = true
  monitor_disable = true
}
`
	}
	return gateway("a", "192.0.2.1", disableA) + gateway("b", "192.0.2.2", false) + `
resource "opnsense_routing_gateway_group" "test" {
  name    = "iac_acc_gwgrp"
  trigger = "` + trigger + `"
  description = "` + description + `"
  members = [
    { gateway = opnsense_routing_gateway.a.name, tier = ` + strconv.Itoa(tierA) + ` },
    { gateway = opnsense_routing_gateway.b.name, tier = ` + strconv.Itoa(tierB) + ` },
  ]
}
`
}
