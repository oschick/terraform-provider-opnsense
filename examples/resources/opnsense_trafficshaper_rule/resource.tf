resource "opnsense_trafficshaper_rule" "bulk_down" {
  description = "Bulk host, download"
  interface   = "wan"
  sequence    = 10
  direction   = "in"
  destination = ["192.0.2.10/32"]
  target      = opnsense_trafficshaper_queue.bulk.id
}
