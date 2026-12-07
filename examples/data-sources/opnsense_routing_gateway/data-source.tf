# Fails at plan time when the gateway is renamed or missing.
data "opnsense_routing_gateway" "wan" {
  name = "WAN_GW"
}

# Dynamic gateways have no UUID: `id` is null.
data "opnsense_routing_gateway" "slaac" {
  name = "WAN_SLAAC"
}
