resource "opnsense_quagga_ospf6_network" "example" {
  ip_addr  = "2001:db8::"
  net_mask = "32"
  # The UUID of an OSPFv3 area item; the provider has no OSPFv3 area resource.
  area = "00000000-0000-0000-0000-000000000000"
}
