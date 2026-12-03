resource "opnsense_tailscale_subnet" "lan" {
  subnet      = "192.0.2.0/24"
  description = "LAN"

  lifecycle {
    prevent_destroy = true
  }
}
