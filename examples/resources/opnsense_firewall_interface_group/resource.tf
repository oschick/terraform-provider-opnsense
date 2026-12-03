data "opnsense_interfaces_overview_all" "all" {}

locals {
  # Look the members up by description instead of hardcoding optN.
  iot_members = [for i in data.opnsense_interfaces_overview_all.all.interfaces : i.identifier if contains(["IOT", "GUEST"], i.description)]
}

resource "opnsense_firewall_interface_group" "iot" {
  name        = "iot_grp"
  members     = local.iot_members
  description = "IoT and guest networks"
}
