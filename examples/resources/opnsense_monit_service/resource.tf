resource "opnsense_monit_test" "ping" {
  name      = "ping_failed"
  type      = "NetworkPing"
  condition = "failed ping"
  action    = "alert"
}

resource "opnsense_monit_service" "upstream" {
  enabled       = true
  name          = "upstream"
  type          = "network"
  address       = "192.0.2.1"
  timeout       = 300
  start_timeout = 30

  tests   = [opnsense_monit_test.ping.id]
  depends = []
}
