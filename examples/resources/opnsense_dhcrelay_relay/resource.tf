resource "opnsense_dhcrelay_relay" "media" {
  interface   = "opt3"
  destination = opnsense_dhcrelay_destination.technitium.id
}
