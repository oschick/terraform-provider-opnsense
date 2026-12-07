# The private key comes from a secret store, never from the repository.
variable "site_b_private_key" {
  type      = string
  sensitive = true
}

resource "opnsense_ipsec_key_pair" "site_b" {
  name        = "site-b"
  key_type    = "ecdsa"
  public_key  = file("${path.module}/site-b.pub.pem")
  private_key = var.site_b_private_key
}
