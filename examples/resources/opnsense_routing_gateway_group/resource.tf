resource "opnsense_routing_gateway_group" "wan" {
  name    = "WAN_GW_Group"
  trigger = "downloss"

  members = [
    { gateway = opnsense_routing_gateway.wan.name, tier = 1 },
    { gateway = opnsense_routing_gateway.wan2.name, tier = 1 },
    { gateway = opnsense_routing_gateway.lte.name, tier = 2 },
  ]

  pool_options = "round-robin"
  description  = "Uplinks"
}
