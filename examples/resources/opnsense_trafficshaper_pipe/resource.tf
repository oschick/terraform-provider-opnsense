resource "opnsense_trafficshaper_pipe" "wan_down" {
  description      = "WAN down"
  bandwidth        = 500
  bandwidth_metric = "Mbit"
  scheduler        = "fq_codel"
}
