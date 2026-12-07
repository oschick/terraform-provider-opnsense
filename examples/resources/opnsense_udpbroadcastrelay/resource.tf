resource "opnsense_udpbroadcastrelay" "ssdp" {
  interfaces          = ["lan", "opt3"]
  multicast_addresses = ["239.255.255.250"]
  listen_port         = 1900
  instance_id         = 1
  description         = "SSDPDiscovery"
}
