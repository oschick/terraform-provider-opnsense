resource "opnsense_auth_user" "exporter" {
  name              = "exporter"
  full_name         = "Metrics exporter"
  group_memberships = [opnsense_auth_group.exporters.gid]
}
