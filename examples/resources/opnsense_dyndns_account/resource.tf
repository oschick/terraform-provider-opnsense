resource "opnsense_dyndns_account" "home" {
  enabled         = true
  service         = "custom"
  protocol        = "dyndns2"
  server          = "ddns.example.net"
  username        = "home"
  password        = var.ddns_password
  hostnames       = ["home.example.net"]
  wildcard        = false
  checkip         = "if"
  interface       = "wan"
  checkip_timeout = 10
  force_ssl       = true
  ttl             = 300
  description     = "Home address"
}
