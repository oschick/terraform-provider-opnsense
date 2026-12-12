package trafficshaper_test

import (
	"testing"

	"github.com/browningluke/terraform-provider-opnsense/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccTrafficShaper_PipeQueueRule builds a pipe, a queue and a rule that targets the queue. Everything stays
// disabled, so the lab's ipfw stays off. Descriptions carry the acc-trafficshaper- prefix so leftovers are recognisable.
func TestAccTrafficShaper_PipeQueueRule(t *testing.T) {
	const (
		pipe  = "opnsense_trafficshaper_pipe.test"
		queue = "opnsense_trafficshaper_queue.test"
		rule  = "opnsense_trafficshaper_rule.test"
	)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccTrafficShaperConfig("10", "out"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(pipe, "enabled", "false"),
					resource.TestCheckResourceAttr(pipe, "description", "acc-trafficshaper-pipe"),
					resource.TestCheckResourceAttr(queue, "enabled", "false"),
					resource.TestCheckResourceAttr(queue, "description", "acc-trafficshaper-queue"),
					resource.TestCheckResourceAttrPair(queue, "pipe", pipe, "id"),
					resource.TestCheckResourceAttr(rule, "enabled", "false"),
					resource.TestCheckResourceAttr(rule, "description", "acc-trafficshaper-rule"),
					resource.TestCheckResourceAttr(rule, "interface", "wan"),
					resource.TestCheckResourceAttr(rule, "sequence", "10"),
					resource.TestCheckResourceAttr(rule, "direction", "out"),
					resource.TestCheckResourceAttr(rule, "source.#", "1"),
					resource.TestCheckTypeSetElemAttr(rule, "source.*", "10.99.9.0/24"),
					resource.TestCheckResourceAttrPair(rule, "target", queue, "id"),
					resource.TestCheckResourceAttrSet(rule, "id"),
				),
			},
			{
				Config: testAccTrafficShaperConfig("20", "in"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rule, "sequence", "20"),
					resource.TestCheckResourceAttr(rule, "direction", "in"),
					resource.TestCheckResourceAttrPair(rule, "target", queue, "id"),
				),
			},
			{ResourceName: rule, ImportState: true, ImportStateVerify: true},
		},
	})
}

func testAccTrafficShaperConfig(sequence, direction string) string {
	return `
resource "opnsense_trafficshaper_pipe" "test" {
  enabled   = false
  bandwidth = 1
  description = "acc-trafficshaper-pipe"
}

resource "opnsense_trafficshaper_queue" "test" {
  enabled     = false
  pipe        = opnsense_trafficshaper_pipe.test.id
  description = "acc-trafficshaper-queue"
}

resource "opnsense_trafficshaper_rule" "test" {
  enabled     = false
  sequence    = ` + sequence + `
  interface   = "wan"
  direction   = "` + direction + `"
  source      = ["10.99.9.0/24"]
  target      = opnsense_trafficshaper_queue.test.id
  description = "acc-trafficshaper-rule"
}
`
}
