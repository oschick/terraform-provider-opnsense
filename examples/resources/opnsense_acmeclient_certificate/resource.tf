resource "opnsense_acmeclient_certificate" "firewall" {
  enabled           = true
  name              = "fw.example.net"
  alt_names         = ["fw.lan.example.net"]
  account           = opnsense_acmeclient_account.internal_ca.id
  validation_method = opnsense_acmeclient_validation.http.id
  restart_actions   = [opnsense_acmeclient_action.restart_gui.id]
  key_length        = "key_ec256"
  auto_renewal      = true
  renew_interval    = 60

  # Deleting runs remove-cert and wipes the acme.sh state of the certificate.
  lifecycle {
    prevent_destroy = true
  }
}
