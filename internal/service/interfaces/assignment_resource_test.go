package interfaces_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/errs"
	"github.com/browningluke/opnsense-go/pkg/interfaces"
	"github.com/browningluke/terraform-provider-opnsense/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// TestAccInterfacesAssignmentResource assigns a VLAN on vtnet1 to a new
// interface, changes it and removes both. The provider protects wan and
// vtnet0, so the test can't touch the interface that carries the API path.
func TestAccInterfacesAssignmentResource(t *testing.T) {
	const addr = "opnsense_interfaces_assignment.test"
	var key string

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			c := &interfaces.Controller{Api: api.NewClient(api.Options{
				Uri:           os.Getenv("OPNSENSE_URI"),
				APIKey:        os.Getenv("OPNSENSE_API_KEY"),
				APISecret:     os.Getenv("OPNSENSE_API_SECRET"),
				AllowInsecure: true,
			})}
			_, err := c.GetAssignment(context.Background(), key)
			var notFound *errs.NotFoundError
			if key == "" || !errors.As(err, &notFound) {
				return fmt.Errorf("interface %q still assigned after destroy (err: %v)", key, err)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: testAccAssignmentConfig(`
  description = "iac_acc"
  enabled     = false`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(addr, "id", regexp.MustCompile(`^opt[0-9]+$`)),
					resource.TestCheckResourceAttr(addr, "device", "vlan0.4093"),
					resource.TestCheckResourceAttr(addr, "description", "iac_acc"),
					resource.TestCheckResourceAttr(addr, "enabled", "false"),
					resource.TestCheckResourceAttr(addr, "lock", "true"),
					resource.TestCheckResourceAttr(addr, "ipv4_type", ""),
					func(s *terraform.State) error {
						key = s.RootModule().Resources[addr].Primary.ID
						return nil
					},
				),
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: testAccAssignmentConfig(`
  description  = "iac_acc_changed"
  enabled      = true
  ipv4_type    = "staticv4"
  ipv4_address = "192.0.2.1/24"
  lock         = false`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "lock", "false"),
					resource.TestCheckResourceAttr(addr, "description", "iac_acc_changed"),
					resource.TestCheckResourceAttr(addr, "enabled", "true"),
					resource.TestCheckResourceAttr(addr, "ipv4_type", "staticv4"),
					resource.TestCheckResourceAttr(addr, "ipv4_address", "192.0.2.1/24"),
				),
			},
			// The guard refuses to import a protected interface; an import
			// step never applies, so wan is only read at most.
			{
				Config: testAccAssignmentConfig(`
  description  = "iac_acc_changed"
  enabled      = true
  ipv4_type    = "staticv4"
  ipv4_address = "192.0.2.1/24"
  lock         = false`) + `
resource "opnsense_interfaces_assignment" "wan" {
  device = "vtnet0"
}
`,
				ResourceName:  "opnsense_interfaces_assignment.wan",
				ImportState:   true,
				ImportStateId: "wan",
				ExpectError:   regexp.MustCompile(`protected_interfaces`),
			},
		},
	})
}

func testAccAssignmentConfig(attrs string) string {
	return fmt.Sprintf(`
provider "opnsense" {
  protected_interfaces = ["wan", "vtnet0"]
}

resource "opnsense_interfaces_vlan" "test" {
  description = "iac-acc"
  tag         = 4093
  parent      = "vtnet1"
  device      = "vlan0.4093"
}

resource "opnsense_interfaces_assignment" "test" {
  device = opnsense_interfaces_vlan.test.device
%s
}
`, attrs)
}
