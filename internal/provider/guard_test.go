package provider

import (
	"context"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/terraform-provider-opnsense/internal/service/interfaces"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// configure runs the provider's Configure with the given guard attributes and
// returns the client it hands to resources.
func configure(t *testing.T, allowCore, protected tftypes.Value) (*api.Client, provider.ConfigureResponse) {
	t.Helper()
	ctx := context.Background()
	p := &opnsenseProvider{}
	var sr provider.SchemaResponse
	p.Schema(ctx, provider.SchemaRequest{}, &sr)
	typ := sr.Schema.Type().TerraformType(ctx).(tftypes.Object)

	vals := map[string]tftypes.Value{}
	for name, at := range typ.AttributeTypes {
		vals[name] = tftypes.NewValue(at, nil)
	}
	vals["uri"] = tftypes.NewValue(tftypes.String, "https://192.0.2.10")
	vals["api_key"] = tftypes.NewValue(tftypes.String, "key")
	vals["api_secret"] = tftypes.NewValue(tftypes.String, "secret")
	vals["allow_core_interfaces"] = allowCore
	vals["protected_interfaces"] = protected

	var resp provider.ConfigureResponse
	p.Configure(ctx, provider.ConfigureRequest{Config: tfsdk.Config{Schema: sr.Schema, Raw: tftypes.NewValue(typ, vals)}}, &resp)
	c, _ := resp.ResourceData.(*api.Client)
	return c, resp
}

func TestConfigureRegistersAssignmentGuard(t *testing.T) {
	list := tftypes.List{ElementType: tftypes.String}

	c, resp := configure(t, tftypes.NewValue(tftypes.Bool, true),
		tftypes.NewValue(list, []tftypes.Value{tftypes.NewValue(tftypes.String, "opt5"), tftypes.NewValue(tftypes.String, "vtnet0")}))
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	require.NotNil(t, c)
	assert.Equal(t, interfaces.AssignmentGuard{AllowCore: true, Protected: []string{"opt5", "vtnet0"}}, interfaces.AssignmentGuardFor(c))

	c, resp = configure(t, tftypes.NewValue(tftypes.Bool, nil), tftypes.NewValue(list, nil))
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.Equal(t, interfaces.AssignmentGuard{}, interfaces.AssignmentGuardFor(c), "unset means core interfaces refused, nothing protected")

	t.Setenv("OPNSENSE_ALLOW_CORE_INTERFACES", "true")
	c, _ = configure(t, tftypes.NewValue(tftypes.Bool, nil), tftypes.NewValue(list, nil))
	assert.False(t, interfaces.AssignmentGuardFor(c).AllowCore, "never read from the environment")

	_, resp = configure(t, tftypes.NewValue(tftypes.Bool, tftypes.UnknownValue), tftypes.NewValue(list, nil))
	assert.True(t, resp.Diagnostics.HasError(), "an unknown guard setting is refused")
}
