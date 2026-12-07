# Fails at plan time when the group is renamed or missing.
data "opnsense_routing_gateway_group" "wan" {
  name = "WAN_GW_Group"
}
