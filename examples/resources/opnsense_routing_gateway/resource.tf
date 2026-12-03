data "opnsense_interfaces_overview_all" "all" {}

locals {
  # Look the interface up by its description instead of hardcoding optN.
  wan2 = one([for i in data.opnsense_interfaces_overview_all.all.interfaces : i.identifier if i.description == "WAN2"])
}

resource "opnsense_routing_gateway" "wan2" {
  name       = "WAN2_GW"
  interface  = local.wan2
  ipprotocol = "inet"
  gateway    = "192.0.2.1"
  priority   = 255
  weight     = 1

  disabled        = false
  defaultgw       = false
  fargw           = false
  monitor_disable = false
  monitor         = "198.51.100.1"
  description     = "Second uplink"
}
