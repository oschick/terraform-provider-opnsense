resource "opnsense_trafficshaper_queue" "voice" {
  description = "Voice"
  pipe        = opnsense_trafficshaper_pipe.wan_down.id
  weight      = 80
}
