provider "opnsense" {
  # The users automation logs in with; the provider never writes them or their groups.
  protected_users = ["automation"]
}

resource "opnsense_auth_group" "exporters" {
  name            = "exporters"
  description     = "Metrics exporters"
  privileges      = ["page-status-dashboard"]
  source_networks = ["192.0.2.0/24"]
}
