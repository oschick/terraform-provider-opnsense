# Alert on the high-severity classtypes, disable every other rule.
resource "opnsense_ids_policy" "high_severity" {
  prio        = 0
  classtype   = ["trojan-activity", "command-and-control"]
  new_action  = "alert"
  description = "High severity: alert"

  depends_on = [opnsense_ids_rulesets.et_open]
}

resource "opnsense_ids_policy" "rest" {
  prio        = 1
  classtype   = [] # matches every rule
  new_action  = "disable"
  description = "Everything else: disabled"

  depends_on = [opnsense_ids_rulesets.et_open]
}
