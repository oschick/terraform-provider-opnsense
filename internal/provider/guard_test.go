package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/browningluke/opnsense-go/pkg/api"
	"github.com/browningluke/terraform-provider-opnsense/internal/service/interfaces"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// overviewServer serves the interfaces overview with wan/vtnet0, lan/vtnet1 and
// the unassigned trunk vtnet2.
func overviewServer(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/interfaces/overview/interfaces_info" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"total":3,"rowCount":3,"current":1,"rows":[
			{"identifier":"wan","device":"vtnet0"},{"identifier":"lan","device":"vtnet1"},{"identifier":"","device":"vtnet2"}]}`)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func strList(vals ...string) tftypes.Value {
	list := tftypes.List{ElementType: tftypes.String}
	if vals == nil {
		return tftypes.NewValue(list, nil)
	}
	elems := make([]tftypes.Value, len(vals))
	for i, v := range vals {
		elems[i] = tftypes.NewValue(tftypes.String, v)
	}
	return tftypes.NewValue(list, elems)
}

// configure runs the provider's Configure with the given guard attributes and
// returns the client it hands to resources.
func configure(t *testing.T, uri string, allowCore, protected tftypes.Value) (*api.Client, provider.ConfigureResponse) {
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
	vals["uri"] = tftypes.NewValue(tftypes.String, uri)
	vals["api_key"] = tftypes.NewValue(tftypes.String, "key")
	vals["api_secret"] = tftypes.NewValue(tftypes.String, "secret")
	vals["retries"] = tftypes.NewValue(tftypes.Number, 1)
	vals["allow_core_interfaces"] = allowCore
	vals["protected_interfaces"] = protected

	var resp provider.ConfigureResponse
	p.Configure(ctx, provider.ConfigureRequest{Config: tfsdk.Config{Schema: sr.Schema, Raw: tftypes.NewValue(typ, vals)}}, &resp)
	c, _ := resp.ResourceData.(*api.Client)
	return c, resp
}

func TestConfigureRegistersAssignmentGuard(t *testing.T) {
	uri := overviewServer(t)

	c, resp := configure(t, uri, tftypes.NewValue(tftypes.Bool, true), strList("wan", "vtnet0", "vtnet2"))
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.Zero(t, resp.Diagnostics.WarningsCount(), "every entry matches a live key or device")
	g, ok := interfaces.AssignmentGuardFor(c)
	require.True(t, ok)
	assert.Equal(t, interfaces.AssignmentGuard{AllowCore: true, Protected: []string{"wan", "vtnet0", "vtnet2"}}, g)

	// Unset: no lookup (the URI is unreachable), core refused, nothing protected.
	c, resp = configure(t, "http://127.0.0.1:1", tftypes.NewValue(tftypes.Bool, nil), strList())
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.Zero(t, resp.Diagnostics.WarningsCount())
	g, ok = interfaces.AssignmentGuardFor(c)
	require.True(t, ok)
	assert.Equal(t, interfaces.AssignmentGuard{}, g)

	t.Setenv("OPNSENSE_ALLOW_CORE_INTERFACES", "true")
	c, _ = configure(t, uri, tftypes.NewValue(tftypes.Bool, nil), strList())
	g, _ = interfaces.AssignmentGuardFor(c)
	assert.False(t, g.AllowCore, "never read from the environment")

	_, resp = configure(t, uri, tftypes.NewValue(tftypes.Bool, tftypes.UnknownValue), strList())
	assert.True(t, resp.Diagnostics.HasError(), "an unknown guard setting is refused")
}

func TestConfigureProtectedInterfacesFailClosed(t *testing.T) {
	uri := overviewServer(t)

	for _, typo := range []string{"WAN", "vtnet 0", "opt", "Lan_Mgmt", ""} {
		_, resp := configure(t, uri, tftypes.NewValue(tftypes.Bool, nil), strList("wan", typo))
		assert.True(t, resp.Diagnostics.HasError(), "%q must be rejected", typo)
	}

	_, resp := configure(t, uri, tftypes.NewValue(tftypes.Bool, nil), strList("wan", "opt9", "igb7"))
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	assert.Equal(t, 2, resp.Diagnostics.WarningsCount(), "opt9 and igb7 match nothing live")

	_, resp = configure(t, "http://127.0.0.1:1", tftypes.NewValue(tftypes.Bool, nil), strList("wan"))
	require.False(t, resp.Diagnostics.HasError(), "an unreachable lookup does not block the guard")
	assert.Equal(t, 1, resp.Diagnostics.WarningsCount())
}
