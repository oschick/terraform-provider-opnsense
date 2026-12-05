resource "opnsense_quagga_ospf_area" "example" {
  area_id = "0.0.0.1"
  type    = "stub"
}

resource "opnsense_quagga_ospf_network" "example" {
  ip_addr  = "10.0.0.0"
  area     = opnsense_quagga_ospf_area.example.id
  net_mask = "24"
}
