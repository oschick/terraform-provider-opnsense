resource "opnsense_acmeclient_account" "internal_ca" {
  enabled     = true
  name        = "internal-ca"
  description = "Internal ACME CA"
  email       = "pki@example.net"
  ca          = "custom"
  custom_ca   = "https://ca.example.net/v1/pki/acme/directory"
}
