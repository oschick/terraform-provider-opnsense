resource "opnsense_quagga_ospf_area" "example" {
  area_id = "0.0.0.1"
  type    = "stub"
}

resource "opnsense_quagga_ospf_interface" "example" {
  interface_name = "wan"
  area           = opnsense_quagga_ospf_area.example.id
}
