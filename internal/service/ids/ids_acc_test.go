package ids_test

import (
	"testing"

	"github.com/browningluke/terraform-provider-opnsense/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccIDS_RulesetsPolicy enables one ET Open ruleset (the VM downloads it) and adds a disabled policy on one of
// its classtypes. Intrusion detection itself stays disabled. Descriptions carry the acc-ids- prefix.
func TestAccIDS_RulesetsPolicy(t *testing.T) {
	const (
		rulesets = "opnsense_ids_rulesets.test"
		policy   = "opnsense_ids_policy.test"
	)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccIDSConfig("0", "alert"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rulesets, "id", "ids_rulesets"),
					resource.TestCheckResourceAttr(rulesets, "enabled.#", "1"),
					resource.TestCheckTypeSetElemAttr(rulesets, "enabled.*", "emerging-scan.rules"),
					resource.TestCheckResourceAttr(policy, "enabled", "false"),
					resource.TestCheckResourceAttr(policy, "prio", "0"),
					resource.TestCheckResourceAttr(policy, "classtype.#", "1"),
					resource.TestCheckTypeSetElemAttr(policy, "classtype.*", "attempted-recon"),
					resource.TestCheckResourceAttr(policy, "new_action", "alert"),
					resource.TestCheckResourceAttrSet(policy, "id"),
				),
			},
			{
				Config: testAccIDSConfig("5", "disable"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(policy, "prio", "5"),
					resource.TestCheckResourceAttr(policy, "new_action", "disable"),
				),
			},
			{ResourceName: policy, ImportState: true, ImportStateVerify: true},
			{ResourceName: rulesets, ImportState: true, ImportStateId: "ids_rulesets", ImportStateVerify: true},
		},
	})
}

func testAccIDSConfig(prio, action string) string {
	return `
resource "opnsense_ids_rulesets" "test" {
  enabled = ["emerging-scan.rules"]
}

resource "opnsense_ids_policy" "test" {
  enabled     = false
  prio        = ` + prio + `
  classtype   = ["attempted-recon"]
  new_action  = "` + action + `"
  description = "acc-ids-policy"

  depends_on = [opnsense_ids_rulesets.test]
}
`
}
