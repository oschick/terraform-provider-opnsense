resource "opnsense_ids_rulesets" "et_open" {
  enabled = [
    "emerging-malware.rules",
    "emerging-scan.rules",
  ]
}
