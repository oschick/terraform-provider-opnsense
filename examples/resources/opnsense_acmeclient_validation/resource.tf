resource "opnsense_acmeclient_validation" "http" {
  enabled                = true
  name                   = "http-01"
  method                 = "http01"
  http_service           = "opnsense"
  http_opn_autodiscovery = true
}
