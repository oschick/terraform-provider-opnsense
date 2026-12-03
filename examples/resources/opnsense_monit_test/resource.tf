resource "opnsense_monit_test" "ping" {
  name      = "ping_failed"
  type      = "NetworkPing"
  condition = "failed ping"
  action    = "alert"
}
