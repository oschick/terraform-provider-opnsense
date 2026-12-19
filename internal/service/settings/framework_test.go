package settings

import (
	"context"
	"errors"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These tests drive the real framework server (PlanResourceChange and
// ApplyResourceChange through the protocol), so attribute handling, plan
// modifiers, ModifyPlan and the framework's own plan checks all run. They do
// not run OpenTofu core's AssertObjectCompatible; the property it checks is
// asserted here directly: an attribute planned known keeps that value, and
// `applied` is planned unknown whenever the apply can end false.

type testProvider struct{ res func() resource.Resource }

func (testProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "opnsense"
}
func (testProvider) Schema(context.Context, provider.SchemaRequest, *provider.SchemaResponse) {}
func (testProvider) Configure(context.Context, provider.ConfigureRequest, *provider.ConfigureResponse) {
}
func (testProvider) DataSources(context.Context) []func() datasource.DataSource { return nil }
func (p testProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{p.res}
}

type fwHarness struct {
	t   *testing.T
	srv tfprotov6.ProviderServer
	typ tftypes.Type
}

func newHarness(t *testing.T, tr transport) *fwHarness {
	t.Helper()
	srv := providerserver.NewProtocol6(testProvider{res: func() resource.Resource { return &settingsResource{tr: tr} }})()
	schemaResp, err := srv.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	require.NoError(t, err)
	require.Empty(t, schemaResp.Diagnostics)
	sch := schemaResp.ResourceSchemas["opnsense_settings"]
	require.NotNil(t, sch)
	return &fwHarness{t: t, srv: srv, typ: sch.ValueType()}
}

func (h *fwHarness) obj(id any, path string, values map[string]string, applied any) tftypes.Value {
	vals := map[string]tftypes.Value{}
	for k, v := range values {
		vals[k] = tftypes.NewValue(tftypes.String, v)
	}
	return tftypes.NewValue(h.typ, map[string]tftypes.Value{
		"id":        tftypes.NewValue(tftypes.String, id),
		"path":      tftypes.NewValue(tftypes.String, path),
		"model_key": tftypes.NewValue(tftypes.String, "mdnsrepeater"),
		"values":    tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, vals),
		"apply": tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, []tftypes.Value{
			tftypes.NewValue(tftypes.String, "mdnsrepeater/service/reconfigure"),
		}),
		"applied":          tftypes.NewValue(tftypes.Bool, applied),
		"wait_for_aliases": tftypes.NewValue(tftypes.Set{ElementType: tftypes.String}, nil),
	})
}

func (h *fwHarness) dv(v tftypes.Value) *tfprotov6.DynamicValue {
	d, err := tfprotov6.NewDynamicValue(h.typ, v)
	require.NoError(h.t, err)
	return &d
}

func (h *fwHarness) decode(d *tfprotov6.DynamicValue) map[string]tftypes.Value {
	v, err := d.Unmarshal(h.typ)
	require.NoError(h.t, err)
	var m map[string]tftypes.Value
	require.NoError(h.t, v.As(&m))
	return m
}

func (h *fwHarness) plan(prior, proposed, config tftypes.Value) *tfprotov6.PlanResourceChangeResponse {
	resp, err := h.srv.PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{
		TypeName: "opnsense_settings", PriorState: h.dv(prior), ProposedNewState: h.dv(proposed), Config: h.dv(config),
	})
	require.NoError(h.t, err)
	for _, d := range resp.Diagnostics {
		require.NotEqual(h.t, tfprotov6.DiagnosticSeverityError, d.Severity, "%s: %s", d.Summary, d.Detail)
	}
	return resp
}

const planPath = "mdnsrepeater/settings"

func TestFrameworkCreateApplyFailureWarnsAndKeepsAppliedFalse(t *testing.T) {
	tr := newFake(mdnsLive)
	tr.postErr = map[string]error{"mdnsrepeater/service/reconfigure": errors.New("boom")}
	h := newHarness(t, tr)

	null := tftypes.NewValue(h.typ, nil)
	config := h.obj(nil, planPath, map[string]string{"enabled": "0"}, nil)
	// OpenTofu proposes unknown for computed attributes on create.
	proposed := h.obj(tftypes.UnknownValue, planPath, map[string]string{"enabled": "0"}, tftypes.UnknownValue)

	planResp := h.plan(null, proposed, config)
	planned := h.decode(planResp.PlannedState)
	assert.False(t, planned["applied"].IsKnown(), "applied is planned unknown, so a false result is consistent")

	applyResp, err := h.srv.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName: "opnsense_settings", PriorState: h.dv(null), PlannedState: planResp.PlannedState, Config: h.dv(config),
	})
	require.NoError(t, err)
	require.Len(t, applyResp.Diagnostics, 1)
	assert.Equal(t, tfprotov6.DiagnosticSeverityWarning, applyResp.Diagnostics[0].Severity, "a warning, so the resource is not tainted")
	assert.Contains(t, applyResp.Diagnostics[0].Detail, "boom")

	got := h.decode(applyResp.NewState)
	var applied bool
	require.NoError(t, got["applied"].As(&applied))
	assert.False(t, applied)
	for name, p := range planned {
		if p.IsKnown() {
			assert.True(t, p.Equal(got[name]), "known planned value %s must be kept", name)
		}
	}
}

func TestFrameworkPlanOfApplied(t *testing.T) {
	vals := map[string]string{"enabled": "1", "interfaces": "lan,opt3"}
	for name, tc := range map[string]struct {
		priorApplied bool
		planned      map[string]string
		wantUnknown  bool
		wantValues   map[string]string
	}{
		"no change keeps true":         {true, vals, false, vals},
		"prior false plans unknown":    {false, vals, true, vals},
		"changed value plans unknown":  {true, map[string]string{"enabled": "0", "interfaces": "lan,opt3"}, true, map[string]string{"enabled": "0", "interfaces": "lan,opt3"}},
		"order-only change is no diff": {true, map[string]string{"enabled": "1", "interfaces": "opt3,lan"}, false, vals},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, newFake(mdnsLive))
			prior := h.obj(planPath, planPath, vals, tc.priorApplied)
			config := h.obj(nil, planPath, tc.planned, nil)
			proposed := h.obj(planPath, planPath, tc.planned, tc.priorApplied)

			planned := h.decode(h.plan(prior, proposed, config).PlannedState)
			assert.Equal(t, tc.wantUnknown, !planned["applied"].IsKnown())
			if !tc.wantUnknown {
				var applied bool
				require.NoError(t, planned["applied"].As(&applied))
				assert.Equal(t, tc.priorApplied, applied)
			}
			var raw map[string]tftypes.Value
			require.NoError(t, planned["values"].As(&raw))
			gotValues := map[string]string{}
			for k, v := range raw {
				var str string
				require.NoError(t, v.As(&str))
				gotValues[k] = str
			}
			assert.Equal(t, tc.wantValues, gotValues)
		})
	}
}

func TestFrameworkCreateWithoutApplyWritesOnly(t *testing.T) {
	tr := newFake(mdnsLive)
	h := newHarness(t, tr)

	noApply := func(v tftypes.Value) tftypes.Value {
		var m map[string]tftypes.Value
		require.NoError(t, v.As(&m))
		m["apply"] = tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, nil)
		return tftypes.NewValue(h.typ, m)
	}
	null := tftypes.NewValue(h.typ, nil)
	config := noApply(h.obj(nil, planPath, map[string]string{"enabled": "0"}, nil))
	proposed := noApply(h.obj(tftypes.UnknownValue, planPath, map[string]string{"enabled": "0"}, tftypes.UnknownValue))

	planResp := h.plan(null, proposed, config)
	applyResp, err := h.srv.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName: "opnsense_settings", PriorState: h.dv(null), PlannedState: planResp.PlannedState, Config: h.dv(config),
	})
	require.NoError(t, err)
	assert.Empty(t, applyResp.Diagnostics)

	got := h.decode(applyResp.NewState)
	var applied bool
	require.NoError(t, got["applied"].As(&applied))
	assert.True(t, applied)
	assert.True(t, got["apply"].IsNull())
	require.Len(t, tr.posts, 1)
	assert.Equal(t, "mdnsrepeater/settings/set", tr.posts[0].endpoint)
}
