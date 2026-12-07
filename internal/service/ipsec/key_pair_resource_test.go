package ipsec_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"testing"

	"github.com/browningluke/terraform-provider-opnsense/internal/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// throwawayKeyPair generates a key pair for one test run; nothing is stored.
func throwawayKeyPair(t *testing.T, priv, pub any) (string, string) {
	t.Helper()
	pubDER, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER}))
}

// The test never attaches the key pairs to a connection. The keys come from
// the heredocs with a trailing newline, so every step also checks that the
// normalised read-back plans no diff.
func TestAccIpsecKeyPairResource(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rsaPub, rsaPriv := throwawayKeyPair(t, rsaKey, &rsaKey.PublicKey)
	ecPub, ecPriv := throwawayKeyPair(t, ecKey, &ecKey.PublicKey)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccPreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccKeyPairConfig("iac_acc_rsa", "iac_acc_ecdsa", rsaPub, rsaPriv, ecPub, ecPriv),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("opnsense_ipsec_key_pair.rsa", "name", "iac_acc_rsa"),
					resource.TestCheckResourceAttr("opnsense_ipsec_key_pair.rsa", "key_type", "rsa"),
					resource.TestCheckResourceAttr("opnsense_ipsec_key_pair.rsa", "key_size", "2048"),
					resource.TestCheckResourceAttrSet("opnsense_ipsec_key_pair.rsa", "fingerprint"),
					resource.TestCheckResourceAttrSet("opnsense_ipsec_key_pair.rsa", "id"),
					resource.TestCheckResourceAttr("opnsense_ipsec_key_pair.ecdsa", "key_type", "ecdsa"),
					resource.TestCheckResourceAttr("opnsense_ipsec_key_pair.ecdsa", "key_size", "256"),
					resource.TestCheckResourceAttrSet("opnsense_ipsec_key_pair.ecdsa", "fingerprint"),
				),
			},
			{
				ResourceName:      "opnsense_ipsec_key_pair.rsa",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:      "opnsense_ipsec_key_pair.ecdsa",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: testAccKeyPairConfig("iac_acc_rsa_renamed", "iac_acc_ecdsa", rsaPub, rsaPriv, ecPub, ecPriv),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("opnsense_ipsec_key_pair.rsa", "name", "iac_acc_rsa_renamed"),
					resource.TestCheckResourceAttr("opnsense_ipsec_key_pair.rsa", "key_size", "2048"),
				),
			},
		},
	})
}

func testAccKeyPairConfig(rsaName, ecName, rsaPub, rsaPriv, ecPub, ecPriv string) string {
	return fmt.Sprintf(`
resource "opnsense_ipsec_key_pair" "rsa" {
  name        = %q
  key_type    = "rsa"
  public_key  = <<-EOT
%sEOT
  private_key = <<-EOT
%sEOT
}

resource "opnsense_ipsec_key_pair" "ecdsa" {
  name        = %q
  key_type    = "ecdsa"
  public_key  = <<-EOT
%sEOT
  private_key = <<-EOT
%sEOT
}
`, rsaName, rsaPub, rsaPriv, ecName, ecPub, ecPriv)
}
