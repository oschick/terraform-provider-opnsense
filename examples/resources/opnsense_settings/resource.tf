# Adopts the mDNS repeater settings singleton: writes only the declared keys
# that differ from the live values, then calls the apply endpoint.
# Destroy removes the resource from state only.
resource "opnsense_settings" "mdnsrepeater" {
  path      = "mdnsrepeater/settings"
  model_key = "mdnsrepeater"
  values = {
    enabled    = "1"
    interfaces = "lan,opt3,opt8"
  }
  apply = ["mdnsrepeater/service/reconfigure"]
}
