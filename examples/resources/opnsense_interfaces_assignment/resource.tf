provider "opnsense" {
  # Never let this resource touch the interface that carries the API path:
  # its key, its device and the device's parent trunk.
  protected_interfaces = ["wan", "igb0"]
}

resource "opnsense_interfaces_vlan" "guest" {
  description = "guest"
  tag         = 20
  parent      = "igb1"
  device      = "vlan0.20"
}

resource "opnsense_interfaces_assignment" "guest" {
  device       = opnsense_interfaces_vlan.guest.device
  description  = "GUEST"
  enabled      = true
  ipv4_type    = "staticv4"
  ipv4_address = "192.0.2.1/24"
  # Locked by default, like in the web UI; set false before a destroy.
  lock = false
}
