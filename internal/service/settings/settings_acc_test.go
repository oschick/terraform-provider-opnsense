package settings_test

import (
	"testing"

	"github.com/browningluke/terraform-provider-opnsense/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccSettingsResource_CoreFirmware manages three keys of the core/firmware
// singleton with no apply endpoints: core/firmware has no reconfigure, its set
// applies itself. The singleton cannot be destroyed, so the test leaves the last
// values live; the CI and lab OPNsense are throwaway VMs.
func TestAccSettingsResource_CoreFirmware(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccSettingsFirmwareConfig("1", "1"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("opnsense_settings.firmware", "id", "core/firmware"),
					resource.TestCheckResourceAttr("opnsense_settings.firmware", "values.mirror", firmwareMirror),
					resource.TestCheckResourceAttr("opnsense_settings.firmware", "values.reboot", "1"),
					resource.TestCheckResourceAttr("opnsense_settings.firmware", "values.aux", "1"),
					resource.TestCheckResourceAttr("opnsense_settings.firmware", "applied", "true"),
					resource.TestCheckNoResourceAttr("opnsense_settings.firmware", "apply"),
				),
			},
			{
				Config: testAccSettingsFirmwareConfig("0", "0"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("opnsense_settings.firmware", "values.reboot", "0"),
					resource.TestCheckResourceAttr("opnsense_settings.firmware", "values.aux", "0"),
					resource.TestCheckResourceAttr("opnsense_settings.firmware", "applied", "true"),
				),
			},
		},
	})
}

const firmwareMirror = "https://mirror.ams1.nl.leaseweb.net/opnsense"

func testAccSettingsFirmwareConfig(reboot, aux string) string {
	return `
resource "opnsense_settings" "firmware" {
  path      = "core/firmware"
  model_key = "firmware"
  values = {
    mirror = "` + firmwareMirror + `"
    reboot = "` + reboot + `"
    aux    = "` + aux + `"
  }
}
`
}

// TestAccSettingsResource_WaitForAliases waits for a host alias the test
// creates first, so the check passes at once: a new alias is in the alias cache
// as soon as the config is saved. core/firmware has no apply endpoints, so a
// missing alias would fail after the wait without a re-apply.
func TestAccSettingsResource_WaitForAliases(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "opnsense_firewall_alias" "wait" {
  name    = "acc_settings_wait"
  type    = "host"
  content = ["192.0.2.10"]
}

resource "opnsense_settings" "firmware" {
  path      = "core/firmware"
  model_key = "firmware"
  values = {
    mirror = "` + firmwareMirror + `"
  }
  wait_for_aliases = [opnsense_firewall_alias.wait.name]
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("opnsense_settings.firmware", "wait_for_aliases.#", "1"),
					resource.TestCheckTypeSetElemAttr("opnsense_settings.firmware", "wait_for_aliases.*", "acc_settings_wait"),
					resource.TestCheckResourceAttr("opnsense_settings.firmware", "applied", "true"),
				),
			},
		},
	})
}
