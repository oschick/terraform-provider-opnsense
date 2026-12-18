package ids_test

import (
	"context"
	"os"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/opnsense-go/pkg/ids"
	"github.com/browningluke/terraform-provider-opnsense/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccIDS_RulesetsPolicy enables one ET Open ruleset (the VM downloads it) and adds a disabled policy on one of
// its classtypes. Intrusion detection itself stays disabled. Descriptions carry the acc-ids- prefix. The rulesets
// enabled before the test are enabled and downloaded again afterwards.
func TestAccIDS_RulesetsPolicy(t *testing.T) {
	const (
		rulesets = "opnsense_ids_rulesets.test"
		policy   = "opnsense_ids_policy.test"
	)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t); restoreRulesetsOnCleanup(t) },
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

// restoreRulesetsOnCleanup records the enabled rulesets and re-enables them after the test, whose destroy disables
// the set it declared.
func restoreRulesetsOnCleanup(t *testing.T) {
	t.Helper()
	c := &ids.Controller{Api: api.NewClient(api.Options{
		Uri:           os.Getenv("OPNSENSE_URI"),
		APIKey:        os.Getenv("OPNSENSE_API_KEY"),
		APISecret:     os.Getenv("OPNSENSE_API_SECRET"),
		AllowInsecure: true,
	})}
	ctx := context.Background()
	list, err := c.ListRulesets(ctx)
	if err != nil {
		t.Fatalf("listing the rulesets before the test: %s", err)
	}
	var before []string
	for name, rs := range list {
		if rs.Enabled == "1" {
			before = append(before, name)
		}
	}
	t.Cleanup(func() {
		if len(before) == 0 {
			return
		}
		if err := c.ToggleRulesets(ctx, before, true); err != nil {
			t.Errorf("restoring the enabled rulesets: %s", err)
			return
		}
		if err := c.UpdateRules(ctx); err != nil {
			t.Errorf("downloading the restored rulesets: %s", err)
		}
	})
}
