resource "opnsense_quagga_ospf6_interface" "example" {
  interface_name = "wan"
  # The UUID of an OSPFv3 area item; the provider has no OSPFv3 area resource.
  area = "00000000-0000-0000-0000-000000000000"
}
