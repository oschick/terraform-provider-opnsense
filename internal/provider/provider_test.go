package provider_test

import (
	"context"

	"github.com/browningluke/terraform-provider-opnsense/internal/acctest"
	"github.com/browningluke/terraform-provider-opnsense/internal/provider"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	fwprovider "github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestProvider(t *testing.T) {
	opnsense, err := provider.NewProvider(context.Background())
	if opnsense == nil || err != nil {
		t.Fatal("provider.New() returned nil")
	}
}

func TestProvider_Configure(t *testing.T) {
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccProviderConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					func(s *terraform.State) error {
						return nil
					},
				),
			},
		},
	})
}

const testAccProviderConfig = `
provider "opnsense" {
  # Configuration will be loaded from environment variables
  # OPNSENSE_URI, OPNSENSE_API_KEY, OPNSENSE_API_SECRET
}
`

func TestProtectedUsersCannotBeEmpty(t *testing.T) {
	ctx := context.Background()
	p, _ := provider.NewProvider(ctx)
	resp := &fwprovider.SchemaResponse{}
	p.Schema(ctx, fwprovider.SchemaRequest{}, resp)
	setAttr := resp.Schema.Attributes["protected_users"].(schema.SetAttribute)
	for name, tt := range map[string]struct {
		value types.Set
		fails bool
	}{
		"empty": {types.SetValueMust(types.StringType, []attr.Value{}), true},
		"one":   {types.SetValueMust(types.StringType, []attr.Value{types.StringValue("automation")}), false},
		"unset": {types.SetNull(types.StringType), false}, // fails closed in the resources instead
	} {
		vresp := &validator.SetResponse{}
		for _, v := range setAttr.Validators {
			v.ValidateSet(ctx, validator.SetRequest{Path: path.Root("protected_users"), ConfigValue: tt.value}, vresp)
		}
		if vresp.Diagnostics.HasError() != tt.fails {
			t.Errorf("%s: validation error = %t, want %t", name, vresp.Diagnostics.HasError(), tt.fails)
		}
	}
}
