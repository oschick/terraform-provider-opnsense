resource "opnsense_acmeclient_action" "restart_gui" {
  enabled = true
  name    = "restart-gui"
  type    = "configd_restart_gui"
}
