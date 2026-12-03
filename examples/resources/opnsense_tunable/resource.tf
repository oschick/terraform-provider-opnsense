resource "opnsense_tunable" "example" {
  tunable     = "net.inet.ip.forwarding"
  value       = "1"
  description = "Forward IPv4 packets"
}
