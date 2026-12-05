package quagga_test

import (
	"testing"

	"github.com/browningluke/terraform-provider-opnsense/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccQuaggaOSPFInterfaceResource(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccQuaggaOSPFInterfaceResourceConfig("wan", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("opnsense_quagga_ospf_interface.test", "interface_name", "wan"),
					resource.TestCheckResourceAttrPair("opnsense_quagga_ospf_interface.test", "area", "opnsense_quagga_ospf_area.test", "id"),
					resource.TestCheckResourceAttr("opnsense_quagga_ospf_interface.test", "enabled", "true"),
					resource.TestCheckResourceAttrSet("opnsense_quagga_ospf_interface.test", "id"),
				),
			},
			{
				ResourceName:      "opnsense_quagga_ospf_interface.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: testAccQuaggaOSPFInterfaceResourceConfig("wan", "broadcast"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("opnsense_quagga_ospf_interface.test", "network_type", "broadcast"),
				),
			},
		},
	})
}

func testAccQuaggaOSPFInterfaceResourceConfig(interfaceName, networkType string) string {
	config := `
resource "opnsense_quagga_ospf_area" "test" {
  area_id = "0.0.0.1"
  type    = "stub"
}

resource "opnsense_quagga_ospf_interface" "test" {
  interface_name = "` + interfaceName + `"
  area           = opnsense_quagga_ospf_area.test.id
`
	if networkType != "" {
		config += `  network_type   = "` + networkType + `"` + "\n"
	}
	config += `}
`
	return config
}
