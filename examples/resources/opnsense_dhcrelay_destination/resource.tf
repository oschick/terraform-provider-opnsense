resource "opnsense_dhcrelay_destination" "technitium" {
  name    = "Technitium"
  servers = ["192.0.2.53"]
}
