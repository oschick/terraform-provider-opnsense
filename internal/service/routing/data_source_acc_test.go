package routing_test

import (
	"testing"

	"github.com/browningluke/terraform-provider-opnsense/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// The test creates its own gateway; the lookups of the lab's WAN_GW gateway
// and WAN_GW_Group group only read.
func TestAccRoutingGatewayDataSource(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "opnsense_routing_gateway" "test" {
  name            = "iac_acc_gw_ds"
  interface       = "lan"
  ipprotocol      = "inet"
  gateway         = "192.0.2.1"
  priority        = 255
  weight          = 1
  disabled        = false
  defaultgw       = false
  fargw           = true
  monitor_disable = true
}

data "opnsense_routing_gateway" "created" {
  name = opnsense_routing_gateway.test.name
}

data "opnsense_routing_gateway" "lab" {
  name = "WAN_GW"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair("data.opnsense_routing_gateway.created", "id", "opnsense_routing_gateway.test", "id"),
					resource.TestCheckResourceAttr("data.opnsense_routing_gateway.created", "gateway", "192.0.2.1"),
					resource.TestCheckResourceAttr("data.opnsense_routing_gateway.created", "interface", "lan"),
					resource.TestCheckResourceAttr("data.opnsense_routing_gateway.created", "priority", "255"),
					resource.TestCheckResourceAttr("data.opnsense_routing_gateway.lab", "name", "WAN_GW"),
					resource.TestCheckResourceAttrSet("data.opnsense_routing_gateway.lab", "id"),
				),
			},
		},
	})
}

func TestAccRoutingGatewayGroupDataSource(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
data "opnsense_routing_gateway_group" "lab" {
  name = "WAN_GW_Group"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.opnsense_routing_gateway_group.lab", "name", "WAN_GW_Group"),
					resource.TestCheckResourceAttrSet("data.opnsense_routing_gateway_group.lab", "id"),
					resource.TestCheckResourceAttrSet("data.opnsense_routing_gateway_group.lab", "members.#"),
				),
			},
		},
	})
}
