resource "opnsense_syslog_destination" "central" {
  enabled   = true
  transport = "udp4"
  hostname  = "192.0.2.10"
  port      = 514

  level    = ["info", "notice", "warn", "err"]
  facility = []
  program  = []

  description = "Central log receiver"
}
